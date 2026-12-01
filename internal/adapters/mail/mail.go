// Package mail is the outgoing e-mail adapter: it implements ports.Mailer with the standard
// library's SMTP client. It sends one message per call (plain text, or MIME multipart/mixed
// with attachments such as statement PDFs) over implicit TLS, a required STARTTLS upgrade or
// (for a test server only) a plain connection. Passwords are never logged and never appear in
// a returned error.
package mail

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"mime"
	"mime/multipart"
	"mime/quotedprintable"
	"net"
	netmail "net/mail"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// DefaultHostname is used in the EHLO greeting and the Message-ID when New gets none.
const DefaultHostname = "cactustrade.local"

// DefaultTimeout bounds a whole SMTP session when the context carries no deadline.
const DefaultTimeout = 30 * time.Second

// Mailer sends mail through an SMTP server. It is safe for concurrent use.
type Mailer struct {
	clock    func() time.Time
	hostname string
	// rootCAs replaces the system roots; nil (production) means the system roots. Only
	// tests set it, to trust their self-signed certificate.
	rootCAs *x509.CertPool
}

var _ ports.Mailer = (*Mailer)(nil)

// New returns a Mailer. clock dates the messages (time.Now when nil); hostname names this
// machine in the EHLO greeting and the Message-ID (DefaultHostname when empty).
func New(clock func() time.Time, hostname string) *Mailer {
	if clock == nil {
		clock = time.Now
	}
	hostname = strings.TrimSpace(hostname)
	if hostname == "" || strings.ContainsAny(hostname, " \t\r\n<>@") {
		hostname = DefaultHostname
	}
	return &Mailer{clock: clock, hostname: hostname}
}

// Send delivers m through server, authenticating with server.Username and password when a
// user name is set. A nil error means the server accepted the message.
func (x *Mailer) Send(ctx context.Context, server domain.SMTPSettings, password string, m domain.Mail) error {
	err := x.send(ctx, server, password, m)
	if err == nil {
		return nil
	}
	ctxErr := ctx.Err()
	if dl, ok := ctx.Deadline(); ctxErr == nil && ok && !time.Now().Before(dl) {
		// The connection deadline (ctx's own) can fire just before ctx reports it.
		ctxErr = context.DeadlineExceeded
	}
	if ctxErr != nil && !errors.Is(err, ctxErr) {
		err = fmt.Errorf("%w (%w)", ctxErr, err)
	}
	return redact(err, password)
}

func (x *Mailer) send(ctx context.Context, server domain.SMTPSettings, password string, m domain.Mail) error {
	if server.TLS != domain.SMTPStartTLS && server.TLS != domain.SMTPTLS && server.TLS != domain.SMTPNone {
		return fmt.Errorf("mail: unknown TLS mode %q", server.TLS)
	}
	if server.Host == "" || server.Port <= 0 || server.Port > 65535 {
		return errors.New("mail: server host and port are required")
	}
	from, to, msg, err := x.build(server.From, m)
	if err != nil {
		return err
	}
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("mail: %w", err)
	}

	addr := net.JoinHostPort(server.Host, strconv.Itoa(server.Port))
	var d net.Dialer
	conn, err := d.DialContext(ctx, "tcp", addr)
	if err != nil {
		return fmt.Errorf("mail: connect to %s: %w", addr, err)
	}
	defer func() { _ = conn.Close() }() // a second close (after QUIT) only returns an error
	deadline, ok := ctx.Deadline()
	if !ok {
		deadline = time.Now().Add(DefaultTimeout)
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return fmt.Errorf("mail: set deadline: %w", err)
	}
	// Close the connection when ctx is cancelled mid-session; blocked reads then fail.
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()

	tlsConfig := &tls.Config{ServerName: server.Host, MinVersion: tls.VersionTLS12, RootCAs: x.rootCAs}
	if server.TLS == domain.SMTPTLS {
		tc := tls.Client(conn, tlsConfig)
		if err := tc.HandshakeContext(ctx); err != nil {
			return fmt.Errorf("mail: TLS handshake with %s: %w", addr, err)
		}
		conn = tc
	}

	c, err := smtp.NewClient(conn, server.Host)
	if err != nil {
		return fmt.Errorf("mail: greeting from %s: %w", addr, err)
	}
	defer c.Close()
	if err := c.Hello(x.hostname); err != nil {
		return fmt.Errorf("mail: EHLO: %w", err)
	}
	if server.TLS == domain.SMTPStartTLS {
		if ok, _ := c.Extension("STARTTLS"); !ok {
			return fmt.Errorf("mail: %s does not offer STARTTLS, which is required", addr)
		}
		if err := c.StartTLS(tlsConfig); err != nil {
			return fmt.Errorf("mail: STARTTLS: %w", err)
		}
	}
	if server.Username != "" {
		// PlainAuth refuses to send the password over an unencrypted non-local connection.
		if err := c.Auth(smtp.PlainAuth("", server.Username, password, server.Host)); err != nil {
			return fmt.Errorf("mail: authenticate as %s: %w", server.Username, err)
		}
	}
	if err := c.Mail(from); err != nil {
		return fmt.Errorf("mail: MAIL FROM: %w", err)
	}
	if err := c.Rcpt(to); err != nil {
		return fmt.Errorf("mail: RCPT TO: %w", err)
	}
	w, err := c.Data()
	if err != nil {
		return fmt.Errorf("mail: DATA: %w", err)
	}
	if _, err := w.Write(msg); err != nil {
		return fmt.Errorf("mail: write message: %w", err)
	}
	if err := w.Close(); err != nil {
		return fmt.Errorf("mail: message refused: %w", err)
	}
	// The server has accepted the message: a failed QUIT must not cause a second delivery.
	_ = c.Quit()
	return nil
}

// build validates the addresses and renders the RFC 5322 message. It returns the envelope
// sender and recipient.
func (x *Mailer) build(fromHeader string, m domain.Mail) (from, to string, msg []byte, err error) {
	for name, v := range map[string]string{"from": fromHeader, "to": m.To, "subject": m.Subject, "id": m.ID} {
		if strings.ContainsAny(v, "\r\n") {
			return "", "", nil, fmt.Errorf("mail: %s contains a line break", name)
		}
	}
	if m.ID == "" || strings.ContainsAny(m.ID, " \t<>@\"()[]\\,;:") {
		return "", "", nil, fmt.Errorf("mail: invalid message id %q", m.ID)
	}
	fa, err := netmail.ParseAddress(fromHeader)
	if err != nil {
		return "", "", nil, fmt.Errorf("mail: invalid From address: %w", err)
	}
	ta, err := netmail.ParseAddress(m.To)
	if err != nil {
		return "", "", nil, fmt.Errorf("mail: invalid To address: %w", err)
	}

	subject := m.Subject
	if !isASCII(subject) {
		subject = mime.QEncoding.Encode("utf-8", subject)
	}
	var b bytes.Buffer
	header := func(k, v string) { b.WriteString(k + ": " + v + "\r\n") }
	header("From", fa.String())
	header("To", ta.String())
	header("Subject", subject)
	header("Date", x.clock().Format(time.RFC1123Z))
	header("Message-ID", "<"+m.ID+"@"+x.hostname+">")
	header("MIME-Version", "1.0")
	if len(m.Attachments) == 0 && m.HTML != "" {
		// R67: plain text and HTML as alternatives; a client shows the last one it can.
		aw := multipart.NewWriter(&b)
		header("Content-Type", `multipart/alternative; boundary="`+aw.Boundary()+`"`)
		b.WriteString("\r\n")
		if err := writeAlternatives(aw, m); err != nil {
			return "", "", nil, err
		}
		return fa.Address, ta.Address, b.Bytes(), nil
	}
	if len(m.Attachments) == 0 {
		header("Content-Type", "text/plain; charset=utf-8")
		header("Content-Transfer-Encoding", "quoted-printable")
		b.WriteString("\r\n")
		if err := writeText(&b, m.Body); err != nil {
			return "", "", nil, err
		}
		return fa.Address, ta.Address, b.Bytes(), nil
	}

	// With attachments (R30): multipart/mixed, the text first, then each file in base64.
	if err := domain.ValidateAttachments(m.Attachments); err != nil {
		return "", "", nil, fmt.Errorf("mail: %w", err)
	}
	mw := multipart.NewWriter(&b) // writes nothing until the first part
	header("Content-Type", `multipart/mixed; boundary="`+mw.Boundary()+`"`)
	b.WriteString("\r\n")
	if m.HTML != "" {
		inner := multipart.NewWriter(io.Discard) // only for a fresh boundary
		pw, err := mw.CreatePart(textproto.MIMEHeader{"Content-Type": {`multipart/alternative; boundary="` + inner.Boundary() + `"`}})
		if err != nil {
			return "", "", nil, fmt.Errorf("mail: %w", err)
		}
		aw := multipart.NewWriter(pw)
		if err := aw.SetBoundary(inner.Boundary()); err != nil {
			return "", "", nil, fmt.Errorf("mail: %w", err)
		}
		if err := writeAlternatives(aw, m); err != nil {
			return "", "", nil, err
		}
	} else {
		tw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type": {"text/plain; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return "", "", nil, fmt.Errorf("mail: %w", err)
		}
		if err := writeText(tw, m.Body); err != nil {
			return "", "", nil, err
		}
	}
	for _, a := range m.Attachments {
		// The name is SafeAttachmentName (checked above): no quoting or encoding needed.
		aw, err := mw.CreatePart(textproto.MIMEHeader{
			"Content-Type":              {a.ContentType + `; name="` + a.Filename + `"`},
			"Content-Disposition":       {`attachment; filename="` + a.Filename + `"`},
			"Content-Transfer-Encoding": {"base64"},
		})
		if err != nil {
			return "", "", nil, fmt.Errorf("mail: %w", err)
		}
		if err := writeBase64(aw, a.Data); err != nil {
			return "", "", nil, err
		}
	}
	if err := mw.Close(); err != nil {
		return "", "", nil, fmt.Errorf("mail: %w", err)
	}
	return fa.Address, ta.Address, b.Bytes(), nil
}

// writeAlternatives writes the plain text, then the HTML, as the parts of aw, and closes it.
func writeAlternatives(aw *multipart.Writer, m domain.Mail) error {
	for _, part := range []struct{ typ, body string }{{"text/plain", m.Body}, {"text/html", m.HTML}} {
		w, err := aw.CreatePart(textproto.MIMEHeader{
			"Content-Type": {part.typ + "; charset=utf-8"}, "Content-Transfer-Encoding": {"quoted-printable"},
		})
		if err != nil {
			return fmt.Errorf("mail: %w", err)
		}
		if err := writeText(w, part.body); err != nil {
			return err
		}
	}
	if err := aw.Close(); err != nil {
		return fmt.Errorf("mail: %w", err)
	}
	return nil
}

// writeText writes body as quoted-printable text with CRLF line breaks, ending in one.
func writeText(w io.Writer, body string) error {
	body = strings.ReplaceAll(body, "\r\n", "\n")
	body = strings.ReplaceAll(body, "\r", "\n")
	if !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	qp := quotedprintable.NewWriter(w) // text mode: writes line breaks as CRLF
	if _, err := qp.Write([]byte(body)); err != nil {
		return fmt.Errorf("mail: encode body: %w", err)
	}
	if err := qp.Close(); err != nil {
		return fmt.Errorf("mail: encode body: %w", err)
	}
	return nil
}

// base64Line is the encoded line length (RFC 2045: at most 76 characters).
const base64Line = 76

// writeBase64 writes data in base64, 76 characters per CRLF-ended line.
func writeBase64(w io.Writer, data []byte) error {
	enc := base64.StdEncoding.EncodeToString(data)
	for len(enc) > 0 {
		n := min(base64Line, len(enc))
		if _, err := io.WriteString(w, enc[:n]+"\r\n"); err != nil {
			return fmt.Errorf("mail: encode attachment: %w", err)
		}
		enc = enc[n:]
	}
	return nil
}

func isASCII(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] >= 0x80 {
			return false
		}
	}
	return true
}

// redact removes the password from an error message (a server could echo it back). The
// redacted error keeps no chain to the original, so the password cannot leak through it.
func redact(err error, password string) error {
	if password == "" || !strings.Contains(err.Error(), password) {
		return err
	}
	return errors.New(strings.ReplaceAll(err.Error(), password, "[redacted]"))
}
