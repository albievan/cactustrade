package mail

import (
	"io"
	"mime"
	"mime/multipart"
	netmail "net/mail"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// readAlternatives reads a multipart/alternative body and returns its parts' types and texts.
func readAlternatives(t *testing.T, r io.Reader, boundary string) (types, bodies []string) {
	t.Helper()
	mr := multipart.NewReader(r, boundary)
	for {
		p, err := mr.NextPart()
		if err == io.EOF {
			return types, bodies
		}
		if err != nil {
			t.Fatal(err)
		}
		b, _ := io.ReadAll(p)
		types = append(types, p.Header.Get("Content-Type"))
		bodies = append(bodies, string(b))
	}
}

// R67: a mail with an HTML part is multipart/alternative (plain text first, then HTML), each
// part quoted-printable and decoding back to what was sent; with attachments the alternatives
// are nested in multipart/mixed before the files.
func TestHTMLMailAlternatives(t *testing.T) {
	html := `<!doctype html><p style="color:#2f7d4f">Bought <b>AAPL</b> — £ 1,000 = ` + strings.Repeat("x", 120) + `</p>`
	for _, withFile := range []bool{false, true} {
		s := startFake(t, &fakeSMTP{}, false)
		m := testMail()
		m.Body = "Bought AAPL — £ 1,000"
		m.HTML = html
		if withFile {
			m.Attachments = []domain.Attachment{{Filename: "s.pdf", ContentType: "application/pdf", Data: []byte("%PDF-1.4\n")}}
		}
		if err := newTestMailer().Send(ctxT(t), server(s.port(t), domain.SMTPNone), "", m); err != nil {
			t.Fatalf("Send: %v", err)
		}
		_, _, data, _, _, _ := s.snapshot()
		for _, l := range strings.Split(data, "\r\n") {
			if len(l) > 998 {
				t.Fatalf("line too long: %d", len(l))
			}
		}
		msg, err := netmail.ReadMessage(strings.NewReader(data))
		if err != nil {
			t.Fatal(err)
		}
		mt, params, _ := mime.ParseMediaType(msg.Header.Get("Content-Type"))
		alt := msg.Body
		boundary := params["boundary"]
		if withFile {
			if mt != "multipart/mixed" {
				t.Fatalf("with a file: %s", mt)
			}
			mr := multipart.NewReader(msg.Body, boundary)
			p, err := mr.NextPart()
			if err != nil {
				t.Fatal(err)
			}
			imt, ip, _ := mime.ParseMediaType(p.Header.Get("Content-Type"))
			if imt != "multipart/alternative" {
				t.Fatalf("first part %s", imt)
			}
			body, _ := io.ReadAll(p)
			alt, boundary = strings.NewReader(string(body)), ip["boundary"]
			if f, err := mr.NextPart(); err != nil || f.FileName() != "s.pdf" {
				t.Fatalf("attachment %v %v", f, err)
			}
		} else if mt != "multipart/alternative" {
			t.Fatalf("without a file: %s", mt)
		}
		types, bodies := readAlternatives(t, alt, boundary)
		if len(types) != 2 || types[0] != "text/plain; charset=utf-8" || types[1] != "text/html; charset=utf-8" {
			t.Fatalf("parts %v", types)
		}
		if bodies[0] != "Bought AAPL — £ 1,000\r\n" || bodies[1] != html+"\r\n" {
			t.Fatalf("bodies %q", bodies)
		}
	}
}
