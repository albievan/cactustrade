package httpapi

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"net/http"
	"strings"
	"testing"
)

// post sends body as JSON with the session cookie and the given headers; it returns the
// status, the headers and the raw body.
func (x *agentTC) post(path, body string, hdr ...string) (int, http.Header, []byte) {
	x.t.Helper()
	req, _ := http.NewRequestWithContext(context.Background(), "POST", x.srv.URL+path, strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := x.c.Do(req)
	if err != nil {
		x.t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, resp.Header, b
}

// TestExportTable (R113): the rows the web app sends come back as a file in each format,
// as an attachment; a bad table or format is refused; a signed-out caller is refused.
func TestExportTable(t *testing.T) {
	x := newAgentTC(t)
	const table = `{"title":"Orders and fills","format":"%s","columns":["Time","What"],"rows":[["2026-12-08 20:55","=1+1"]]}`
	for _, f := range []string{"xlsx", "csv", "json", "xml", "html", "sqlite"} {
		code, h, b := x.post("/api/v1/tables/export", strings.Replace(table, "%s", f, 1), x.csrfHdr()...)
		if code != 200 {
			t.Fatalf("%s: %d %s", f, code, b)
		}
		cd := h.Get("Content-Disposition")
		if !strings.HasPrefix(cd, `attachment; filename="cactustrade-orders-and-fills-`) || !strings.HasSuffix(cd, "."+f+`"`) {
			t.Fatalf("%s: disposition %q", f, cd)
		}
		if h.Get("X-Content-Type-Options") != "nosniff" || len(b) == 0 {
			t.Fatalf("%s: headers %v, %d bytes", f, h, len(b))
		}
		switch f {
		case "csv":
			if !strings.Contains(string(b), "'=1+1") {
				t.Fatalf("csv formula not neutralised: %s", b)
			}
		case "xlsx":
			if _, err := zip.NewReader(bytes.NewReader(b), int64(len(b))); err != nil {
				t.Fatalf("xlsx not a zip: %v", err)
			}
		case "sqlite":
			if !bytes.HasPrefix(b, []byte("SQLite format 3\x00")) {
				t.Fatalf("not a SQLite file: %q", b[:16])
			}
		}
	}
	if code, _, b := x.post("/api/v1/tables/export", strings.Replace(table, "%s", "pdf", 1), x.csrfHdr()...); code != 400 && code != 422 {
		t.Fatalf("unknown format: %d %s", code, b)
	}
	short := `{"title":"t","format":"csv","columns":["a","b"],"rows":[["1"]]}`
	if code, _, b := x.post("/api/v1/tables/export", short, x.csrfHdr()...); code != 422 {
		t.Fatalf("short row: %d %s", code, b)
	}
	x.c.Jar = nil
	if code, _, _ := x.post("/api/v1/tables/export", strings.Replace(table, "%s", "csv", 1)); code != 401 {
		t.Fatalf("signed out: %d", code)
	}
}
