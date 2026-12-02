package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

type longTokens struct{ fakes.Random }

func (r *longTokens) Token() string { return strings.Repeat("t", 40) + r.Random.Token() }

func newMailTC(t *testing.T) (*tc, *fakes.Mailer) {
	t.Helper()
	st := fakes.NewStore()
	clk := &fakes.Clock{T: time.Date(2026, 11, 23, 9, 0, 0, 0, time.UTC)}
	m := &fakes.Mailer{}
	svc, err := app.New(app.Deps{
		Store: st, Secrets: &fakes.SecretStore{Now: clk.Now}, Hasher: fakes.Hasher{}, Random: &longTokens{}, Clock: clk, Mailer: m,
	}, app.Config{Version: "9.9.9", PublicURL: "https://trader.example"})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(New(svc, slog.New(slog.DiscardHandler), Config{CookieSecure: true, OpenAPI: []byte("openapi: 3.0.3\n")}, nil))
	t.Cleanup(srv.Close)
	c := srv.Client()
	c.Jar, _ = cookiejar.New(nil)
	x := &tc{t: t, srv: srv, c: c, store: st, svc: svc}
	t.Cleanup(x.settle) // no handed-off work outlives its test
	x.setupAndLogin()
	return x, m
}

func TestEmailEndpoints(t *testing.T) {
	x, m := newMailTC(t)
	csrf := []string{"X-CSRF-Token", x.csrf}
	if _, p, _ := x.do("GET", "/api/v1/public/status", ""); p["passwordResetAvailable"] != false {
		t.Fatalf("reset available without a server: %v", p)
	}
	code, s, _ := x.do("GET", "/api/v1/email", "")
	if code != 200 || s["host"] != "smtp.gmail.com" || len(s["presets"].([]any)) != 3 || s["passwordSet"] != false {
		t.Fatalf("setup %d %v", code, s)
	}
	body := `{"enabled":true,"host":"smtp.gmail.com","port":587,"username":"me@gmail.com","from":"Bot <bot@example.com>","tls":"starttls","password":"app-pass"}`
	code, s, _ = x.do("PUT", "/api/v1/email", body, csrf...)
	if code != 200 || s["passwordSet"] != true || len(s["warnings"].([]any)) != 1 || s["password"] != nil {
		t.Fatalf("save %d %v", code, s)
	}
	if code, s, _ := x.do("PUT", "/api/v1/email", `{"enabled":true,"host":"","port":587,"username":"","from":"","tls":"starttls"}`, csrf...); code != 400 || s["field"] != "host" {
		t.Fatalf("invalid %d %v", code, s)
	}
	if code, _, _ := x.do("POST", "/api/v1/email/test", `{"to":"me@example.com"}`, csrf...); code != 204 || m.Count() != 1 {
		t.Fatalf("test %d", code)
	}
	m.Err = errors.New("535 5.7.8 bad credentials")
	if code, p, _ := x.do("POST", "/api/v1/email/test", `{"to":"me@example.com"}`, csrf...); code != 502 || !strings.Contains(p["detail"].(string), "535") {
		t.Fatalf("refused test %d %v", code, p)
	}
	m.Err = nil

	// profile and notifications
	if code, p, _ := x.do("GET", "/api/v1/me/profile", ""); code != 200 || p["email"] != "" || p["notify"].(map[string]any)["trades"] != true || p["notifyIntervalMinutes"] != 5.0 {
		t.Fatalf("profile %d %v", code, p)
	}
	// R67: the summary interval, 1-1440 minutes
	if code, p, _ := x.do("PUT", "/api/v1/me/profile", `{"email":"","notify":{"trades":true,"watchlist":false,"alerts":true},"notifyIntervalMinutes":30,"alertsAtOnce":true}`, csrf...); code != 200 || p["notifyIntervalMinutes"] != 30.0 || p["alertsAtOnce"] != true {
		t.Fatalf("interval %d %v", code, p)
	}
	if code, _, _ := x.do("PUT", "/api/v1/me/profile", `{"email":"","notify":{"trades":true,"watchlist":false,"alerts":true},"notifyIntervalMinutes":0}`, csrf...); code != 400 {
		t.Fatalf("interval 0 %d", code)
	}
	if code, p, _ := x.do("PUT", "/api/v1/me/profile", `{"email":"nope","notify":{"trades":true,"watchlist":false,"alerts":true}}`, csrf...); code != 400 || p["field"] != "email" {
		t.Fatalf("bad profile %d %v", code, p)
	}
	if code, p, _ := x.do("PUT", "/api/v1/me/profile", `{"email":"admin@example.com","currentPassword":"a long password","notify":{"trades":false,"watchlist":true,"alerts":true}}`, csrf...); code != 200 || p["notify"].(map[string]any)["watchlist"] != true {
		t.Fatalf("profile %d %v", code, p)
	}
	var out []map[string]any
	if code := x.getJSON("/api/v1/email/outbox", &out); code != 200 || len(out) != 0 {
		t.Fatalf("outbox %d %v", code, out)
	}

	// password reset (signed out)
	if _, p, _ := x.do("GET", "/api/v1/public/status", ""); p["passwordResetAvailable"] != true {
		t.Fatalf("reset not available: %v", p)
	}
	signedIn := x.c.Jar
	x.c.Jar, _ = cookiejar.New(nil) // signed out, as on the sign-in page
	if code, _, _ := x.do("POST", "/api/v1/public/password-reset", `{"username":"ghost"}`); code != 202 {
		t.Fatalf("unknown user %d", code)
	}
	if code, _, _ := x.do("POST", "/api/v1/public/password-reset", `{"username":"admin"}`); code != 202 {
		t.Fatalf("reset %d", code)
	}
	x.settle()
	x.c.Jar = signedIn
	// R73: the outbox lists only mail still waiting, with when it will be sent
	if code := x.getJSON("/api/v1/email/outbox", &out); code != 200 || len(out) != 1 || out[0]["nextAt"] == nil || out[0]["sentAt"] != nil {
		t.Fatalf("outbox before send %d %v", code, out)
	}
	if n, err := x.svc.DeliverMail(context.Background()); n != 1 || err != nil {
		t.Fatalf("deliver %d %v", n, err)
	}
	if code := x.getJSON("/api/v1/email/outbox", &out); code != 200 || len(out) != 0 {
		t.Fatalf("outbox after send %d %v", code, out)
	}
	var sums []map[string]any
	if code := x.getJSON("/api/v1/email/summaries", &sums); code != 200 {
		t.Fatalf("summaries %d %v", code, sums)
	}
	x.c.Jar, _ = cookiejar.New(nil)
	link := m.Sent[len(m.Sent)-1].Body
	token := strings.Fields(link[strings.Index(link, "#token=")+len("#token="):])[0]
	if code, p, _ := x.do("POST", "/api/v1/public/password-reset/confirm", `{"token":"`+strings.Repeat("x", 40)+`","password":"brand new pass 1"}`); code != 400 || p["field"] != "token" {
		t.Fatalf("bad token %d %v", code, p)
	}
	if code, _, _ := x.do("POST", "/api/v1/public/password-reset/confirm", `{"token":"`+token+`","password":"brand new pass 1"}`); code != 204 {
		t.Fatalf("confirm %d", code)
	}
	// every session ended
	x.c.Jar = signedIn
	if code, _, _ := x.do("GET", "/api/v1/me/profile", ""); code != 401 {
		t.Fatalf("old session still works: %d", code)
	}
	x.c.Jar, _ = cookiejar.New(nil)
	// the request limiter: repeated requests are refused
	limited := false
	for range 20 {
		if code, _, _ := x.do("POST", "/api/v1/public/password-reset", `{"username":"admin"}`); code == 429 {
			limited = true
			break
		}
	}
	if !limited {
		t.Fatal("reset requests not rate-limited")
	}
	for _, a := range x.store.AuditEntries() {
		if strings.Contains(a.Details, "app-pass") || strings.Contains(a.Details, token) {
			t.Fatal("secret in the audit log")
		}
	}
	_ = domain.NotifyAlerts
}

// raw sends an anonymous request from address ip (through newSecTC's trusted proxy) and
// returns the status, headers and body.
func (x *tc) raw(ip, method, path, body string) (int, http.Header, []byte) {
	x.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), method, x.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Forwarded-For", ip)
	resp, err := (&http.Client{Transport: x.c.Transport}).Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

// mailsTo is the outbox's mail to addr (without case) with subject.
func mailsTo(t *testing.T, st *fakes.Store, addr, subject string) []domain.OutboxMail {
	t.Helper()
	ms, err := st.Outbox().List(context.Background(), 1000)
	if err != nil {
		t.Fatal(err)
	}
	var out []domain.OutboxMail
	for _, m := range ms {
		if strings.EqualFold(m.To, addr) && m.Subject == subject {
			out = append(out, m)
		}
	}
	return out
}

// createWith creates a user through the app (set-up, not the subject of the test).
func (x *tc) createWith(nu app.NewUser) domain.User {
	x.t.Helper()
	admin := app.Principal{UserID: "x", Role: domain.RoleAdmin, Via: app.ViaSession, Username: "admin"}
	u, err := x.svc.CreateUser(context.Background(), admin, nu)
	if err != nil {
		x.t.Fatalf("create user %s: %v", nu.Username, err)
	}
	return u
}

// TestUsernameReminderEndpoint is PLAN R54.6 (OD44): the same 202 (body and headers) whether
// or not anyone has the address; 400 for a malformed address; 429 per address of the caller
// and per e-mail address (lower-cased, trimmed), never as failed sign-ins; 503 when account
// e-mails are off.
func TestUsernameReminderEndpoint(t *testing.T) {
	x, _ := newSecTC(t, nil)
	x.createWith(app.NewUser{Username: "bob", FirstName: "Bob", LastName: "Baker", Email: "Bob@Example.com", Password: "bob long password", Role: domain.RoleViewer})
	const path = "/api/v1/public/username-reminder"
	cf, hf, bf := x.raw("198.51.100.7", "POST", path, `{"email":"bob@example.com"}`)
	cn, hn, bn := x.raw("198.51.100.7", "POST", path, `{"email":"nobody@example.com"}`)
	x.settle()
	if cf != 202 || cn != 202 {
		t.Fatalf("found %d, not found %d, want 202 both", cf, cn)
	}
	if string(bf) != string(bn) {
		t.Fatalf("bodies differ: %q vs %q", bf, bn)
	}
	hf.Del("Date")
	hn.Del("Date")
	if fmt.Sprint(hf) != fmt.Sprint(hn) {
		t.Fatalf("headers differ:\n%v\n%v", hf, hn)
	}
	if ms := mailsTo(t, x.store, "bob@example.com", domain.UsernameReminderSubject); len(ms) != 1 || !strings.Contains(ms[0].Body, "bob") {
		t.Fatalf("reminder mail: %+v", ms)
	}
	if ms := mailsTo(t, x.store, "nobody@example.com", domain.UsernameReminderSubject); len(ms) != 0 {
		t.Fatalf("mail to nobody: %+v", ms)
	}
	if code, _, b := x.raw("198.51.100.7", "POST", path, `{"email":"nope"}`); code != 400 || !strings.Contains(string(b), `"field":"email"`) {
		t.Fatalf("malformed %d %s", code, b)
	}
	if code, _, _ := x.raw("198.51.100.7", "POST", path, `{"email":"a@example.com","username":"x"}`); code != 400 {
		t.Fatalf("unknown field %d", code)
	}

	// per e-mail address: 5 an hour from anywhere, the key lower-cased and trimmed
	for i := range 5 {
		if code, _, _ := x.raw(fmt.Sprintf("192.0.2.%d", i+1), "POST", path, `{"email":"carol@example.com"}`); code != 202 {
			t.Fatalf("carol #%d = %d", i+1, code)
		}
	}
	if code, h, _ := x.raw("192.0.2.99", "POST", path, `{"email":"  CAROL@example.com "}`); code != 429 || h.Get("Retry-After") == "" {
		t.Fatalf("6th for one address = %d (Retry-After %q), want 429", code, h.Get("Retry-After"))
	}

	// per address of the caller: 20 in 15 minutes
	limited := 0
	for i := range 21 {
		if code, _, _ := x.raw("203.0.113.50", "POST", path, fmt.Sprintf(`{"email":"user%d@example.com"}`, i)); code == 429 {
			limited = i + 1
			break
		}
	}
	if limited != 21 {
		t.Fatalf("limited at request %d, want 21", limited)
	}
	// never failed sign-ins: the address still signs in
	if code, _ := x.from("203.0.113.50", "POST", "/api/v1/auth/login", signIn("admin", adminPassword)); code != 200 {
		t.Fatalf("sign-in from the limited address = %d", code)
	}

	// account e-mails off (no public address): 503, nothing queued, and before sign-in the
	// answer names no setup detail (OD45, C19): no `missing`, no `canFix`, no variable name.
	// The password-reset request answers the same.
	off := newTC(t, nil)
	for _, req := range []struct{ path, body string }{
		{path, `{"email":"bob@example.com"}`},
		{"/api/v1/public/password-reset", `{"username":"admin"}`},
	} {
		code, p, _ := off.do("POST", req.path, req.body)
		rawJSON, _ := json.Marshal(p)
		raw := string(rawJSON)
		if code != 503 || p["detail"] != "E-mail help is not set up on this server; ask an administrator" {
			t.Fatalf("mail off %s %d %v", req.path, code, p)
		}
		if _, ok := p["missing"]; ok {
			t.Fatalf("%s names the missing part before sign-in: %s", req.path, raw)
		}
		for _, leak := range []string{"canFix", "CACTUSTRADE", "public_url", "email_server", "Mailpit", "Setup"} {
			if strings.Contains(raw, leak) {
				t.Fatalf("%s leaks %q before sign-in: %s", req.path, leak, raw)
			}
		}
	}
	if ms, _ := off.store.Outbox().List(context.Background(), 10); len(ms) != 0 {
		t.Fatalf("queued while off: %+v", ms)
	}
}

// TestCreateUserInvite is PLAN R54.6 (OD41): a user created with an e-mail address and no
// password is invited (201, pendingActivation), cannot sign in until the link is used, and
// activates through the reset-confirm endpoint; with account e-mails off a create without a
// password is a 400 that says why.
func TestCreateUserInvite(t *testing.T) {
	x, _ := newSecTC(t, nil)
	x.login("admin", adminPassword)
	csrf := []string{"X-CSRF-Token", x.csrf}
	code, m, _ := x.do("POST", "/api/v1/users", `{"username":"ivy","firstName":"Ivy","lastName":"Iverson","email":"ivy@example.com","role":"viewer"}`, csrf...)
	if code != 201 || m["pendingActivation"] != true || m["email"] != "ivy@example.com" || m["firstName"] != "Ivy" || m["lastName"] != "Iverson" {
		t.Fatalf("invite %d %v", code, m)
	}
	ms := mailsTo(t, x.store, "ivy@example.com", domain.InvitationSubject)
	if len(ms) != 1 || !ms[0].Scrub || !strings.Contains(ms[0].Body, "https://trader.example/activate#token=") {
		t.Fatalf("invitation mail: %+v", ms)
	}
	var list []map[string]any
	if code := x.getJSON("/api/v1/users", &list); code != 200 {
		t.Fatalf("list %d", code)
	}
	for _, u := range list {
		if u["username"] == "ivy" && u["pendingActivation"] != true {
			t.Fatalf("list: %v", u)
		}
	}
	if code, _ := x.from("198.51.100.8", "POST", "/api/v1/auth/login", signIn("ivy", "any long password")); code != 401 {
		t.Fatalf("pending sign-in = %d, want 401", code)
	}
	body := ms[0].Body
	token := strings.Fields(body[strings.Index(body, "#token=")+len("#token="):])[0]
	if code, _ := x.from("198.51.100.8", "POST", "/api/v1/public/password-reset/confirm", `{"token":"`+token+`","password":"ivy long password"}`); code != 204 {
		t.Fatalf("activate %d", code)
	}
	if code, _ := x.from("198.51.100.8", "POST", "/api/v1/auth/login", signIn("ivy", "ivy long password")); code != 200 {
		t.Fatalf("activated sign-in = %d", code)
	}
	if code, _ := x.from("198.51.100.8", "POST", "/api/v1/public/password-reset/confirm", `{"token":"`+token+`","password":"another long one"}`); code != 400 {
		t.Fatalf("link used twice = %d", code)
	}

	// account e-mails off: no password → 400 naming the missing part
	off := newTC(t, nil)
	off.setupAndLogin()
	code, p, _ := off.do("POST", "/api/v1/users", `{"username":"jo","firstName":"Jo","lastName":"Jones","email":"jo@example.com","role":"viewer"}`, "X-CSRF-Token", off.csrf)
	if code != 400 || p["field"] != "password" || !strings.Contains(p["detail"].(string), "CACTUSTRADE_PUBLIC_URL") {
		t.Fatalf("no password, mail off %d %v", code, p)
	}
	code, p, _ = off.do("POST", "/api/v1/users", `{"username":"jo","firstName":"Jo","lastName":"Jones","email":"jo@example.com","password":"jo long password","role":"viewer"}`, "X-CSRF-Token", off.csrf)
	if code != 201 || p["pendingActivation"] != false || p["email"] != "jo@example.com" {
		t.Fatalf("with password, mail off %d %v", code, p)
	}
	// names and e-mail pass through an update
	code, p, _ = off.do("PATCH", "/api/v1/users/"+p["id"].(string), `{"firstName":"Joanna","lastName":"Jonas","email":"joanna@example.com"}`, "X-CSRF-Token", off.csrf)
	if code != 200 || p["firstName"] != "Joanna" || p["lastName"] != "Jonas" || p["email"] != "joanna@example.com" {
		t.Fatalf("update names and e-mail %d %v", code, p)
	}
	_, m, _ = off.do("GET", "/api/v1/auth/me", "")
	mine := m["user"].(map[string]any)
	if code, p, _ := off.do("PATCH", "/api/v1/users/"+mine["id"].(string), `{"email":"mallory@example.com"}`, "X-CSRF-Token", off.csrf); code != 403 {
		t.Fatalf("own e-mail through the admin path %d %v", code, p)
	}
}

// TestResendInvitation is PLAN R54.6: 202 for an invited user, 409 when they already chose a
// password or the hourly limit is reached, 400 without an address, 404 for nobody, 403 for an
// operator, 503 when account e-mails are off.
func TestResendInvitation(t *testing.T) {
	x, _ := newSecTC(t, nil)
	x.login("admin", adminPassword)
	csrf := []string{"X-CSRF-Token", x.csrf}
	inv := func(id string) (int, map[string]any) {
		code, m, _ := x.do("POST", "/api/v1/users/"+id+"/invitation", "", csrf...)
		return code, m
	}
	ivy := x.createWith(app.NewUser{Username: "ivy", FirstName: "Ivy", LastName: "Iverson", Email: "ivy@example.com", Role: domain.RoleViewer})
	if !ivy.PendingActivation {
		t.Fatal("ivy not invited")
	}
	if code, m := inv(ivy.ID); code != 202 {
		t.Fatalf("resend %d %v", code, m)
	}
	if code, m := inv(ivy.ID); code != 202 {
		t.Fatalf("resend #2 %d %v", code, m)
	}
	if n := len(mailsTo(t, x.store, "ivy@example.com", domain.InvitationSubject)); n != 3 {
		t.Fatalf("%d invitations, want 3", n)
	}
	if code, m := inv(ivy.ID); code != 409 || !strings.Contains(fmt.Sprint(m["detail"]), "try again after") {
		t.Fatalf("4th in an hour %d %v", code, m)
	}
	if code, m := inv("nope"); code != 404 {
		t.Fatalf("nobody %d %v", code, m)
	}
	olivia := x.createUser("olivia", "olivia password!", "operator")
	if code, m := inv(olivia.ID); code != 409 {
		t.Fatalf("active user %d %v", code, m)
	}
	una := x.createWith(app.NewUser{Username: "una", FirstName: "Una", LastName: "Udall", Email: "una@example.com", Role: domain.RoleViewer})
	if code, m, _ := x.do("PATCH", "/api/v1/users/"+una.ID, `{"email":""}`, csrf...); code != 200 || m["pendingActivation"] != true || m["email"] != "" {
		t.Fatalf("remove una's address %d %v", code, m)
	}
	if code, m := inv(una.ID); code != 400 || m["field"] != "email" {
		t.Fatalf("no address %d %v", code, m)
	}
	x.c.Jar, _ = cookiejar.New(nil) // signed out, then in as the operator
	x.login("olivia", "olivia password!")
	if code, m, _ := x.do("POST", "/api/v1/users/"+ivy.ID+"/invitation", "", "X-CSRF-Token", x.csrf); code != 403 {
		t.Fatalf("operator %d %v", code, m)
	}

	// account e-mails off: a pending user (stored directly: nobody can be invited while off)
	off := newTC(t, nil)
	off.setupAndLogin()
	p := domain.User{ID: "pending-1", Username: "pat", Role: domain.RoleViewer, Email: "pat@example.com", FirstName: "Pat", LastName: "Parks", PendingActivation: true}
	if err := off.store.Users().Create(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	if code, m, _ := off.do("POST", "/api/v1/users/pending-1/invitation", "", "X-CSRF-Token", off.csrf); code != 503 || m["missing"] != "public_url" {
		t.Fatalf("mail off %d %v", code, m)
	}
}

// TestAccountMailStatus is PLAN R54.6 (OD45): admins see whether account e-mails work and
// why not; an operator is refused.
func TestAccountMailStatus(t *testing.T) {
	x, _ := newSecTC(t, nil)
	x.login("admin", adminPassword)
	code, m, _ := x.do("GET", "/api/v1/users/account-mail", "")
	if code != 200 || m["available"] != true || m["reason"] != "" || m["publicUrl"] != "https://trader.example" || m["missing"] != nil {
		t.Fatalf("on %d %v", code, m)
	}
	x.createUser("olivia", "olivia password!", "operator")
	x.c.Jar, _ = cookiejar.New(nil) // signed out, then in as the operator
	x.login("olivia", "olivia password!")
	if code, m, _ := x.do("GET", "/api/v1/users/account-mail", ""); code != 403 {
		t.Fatalf("operator %d %v", code, m)
	}

	off := newTC(t, nil)
	off.setupAndLogin()
	code, m, _ = off.do("GET", "/api/v1/users/account-mail", "")
	if code != 200 || m["available"] != false || m["missing"] != "public_url" || !strings.Contains(fmt.Sprint(m["reason"]), "CACTUSTRADE_PUBLIC_URL") || m["publicUrl"] != "" {
		t.Fatalf("off %d %v", code, m)
	}
}

// TestAnonymousMailKeysBounded is C28: a reset username longer than the contract's 64 bytes
// or an e-mail address longer than 254 bytes is a 400 before the limiter, so no request can
// make the limiter hold a long key; the longest allowed values still get the usual 202.
func TestAnonymousMailKeysBounded(t *testing.T) {
	x, s := newSecTC(t, nil)
	long := strings.Repeat("a", 243) + "@example.com" // 255 bytes
	tests := []struct {
		name, path, body string
		want             int
		field            string
	}{
		{"username of 65", "/api/v1/public/password-reset", `{"username":"` + strings.Repeat("u", 65) + `"}`, 400, "username"},
		{"username of 64", "/api/v1/public/password-reset", `{"username":"` + strings.Repeat("u", 64) + `"}`, 202, ""},
		{"e-mail of 255", "/api/v1/public/username-reminder", `{"email":"` + long + `"}`, 400, "email"},
		{"e-mail of 254", "/api/v1/public/username-reminder", `{"email":"` + long[1:] + `"}`, 202, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			before := s.limiter.Len()
			code, _, b := x.raw("198.51.100.20", "POST", tt.path, tt.body)
			if code != tt.want {
				t.Fatalf("%s = %d %s, want %d", tt.name, code, b, tt.want)
			}
			grew := s.limiter.Len() > before
			if tt.want == 400 {
				if grew || !strings.Contains(string(b), `"field":"`+tt.field+`"`) {
					t.Fatalf("400 %s, limiter grew %v", b, grew)
				}
				return
			}
			if !grew {
				t.Fatal("an allowed request was not counted")
			}
		})
	}
}
