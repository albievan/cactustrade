package tablefile

import (
	"archive/zip"
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func sample() Table {
	return Table{
		Title:   "Orders and fills",
		Columns: []string{"Time", "Side", "What", "Side"},
		Rows: [][]string{
			{"2026-12-08 20:55", "short", "Close request for LSCC", "x"},
			{"2026-12-08 16:20", "long", `=HYPERLINK("http://evil")`, `<b>&"'`},
		},
	}
}

func write(t *testing.T, tb Table, f Format) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := Write(context.Background(), &b, tb, f, t.TempDir()); err != nil {
		t.Fatalf("%s: %v", f, err)
	}
	return b.Bytes()
}

func TestCSVNeutralisesFormulas(t *testing.T) {
	recs, err := csv.NewReader(bytes.NewReader(write(t, sample(), CSV))).ReadAll()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != 3 || recs[0][2] != "What" {
		t.Fatalf("records %q", recs)
	}
	if got := recs[2][2]; got != `'=HYPERLINK("http://evil")` {
		t.Fatalf("formula cell %q, want it prefixed with '", got)
	}
}

func TestJSONKeepsEveryCell(t *testing.T) {
	var v struct {
		Title   string              `json:"title"`
		Columns []string            `json:"columns"`
		Rows    []map[string]string `json:"rows"`
	}
	if err := json.Unmarshal(write(t, sample(), JSON), &v); err != nil {
		t.Fatal(err)
	}
	if v.Title != "Orders and fills" || len(v.Rows) != 2 {
		t.Fatalf("got %+v", v)
	}
	if v.Rows[1]["Side (2)"] != `<b>&"'` || v.Rows[1]["Side"] != "long" {
		t.Fatalf("repeated column lost a cell: %v", v.Rows[1])
	}
	// no rows is still valid JSON
	if err := json.Unmarshal(write(t, Table{Title: "x", Columns: []string{"a"}}, JSON), &v); err != nil || len(v.Rows) != 0 {
		t.Fatalf("empty: %v %v", err, v.Rows)
	}
}

func TestXMLAndHTMLEscape(t *testing.T) {
	x := write(t, sample(), XML)
	d := xml.NewDecoder(bytes.NewReader(x))
	for {
		if _, err := d.Token(); errors.Is(err, io.EOF) {
			break
		} else if err != nil {
			t.Fatalf("xml not well formed: %v\n%s", err, x)
		}
	}
	h := string(write(t, sample(), HTML))
	if strings.Contains(h, "<b>&") || !strings.Contains(h, "&lt;b&gt;&amp;") {
		t.Fatalf("html cell not escaped:\n%s", h)
	}
}

func TestXLSXIsAWorkbookOfInlineStrings(t *testing.T) {
	b := write(t, sample(), XLSX)
	z, err := zip.NewReader(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		c, _ := io.ReadAll(r)
		_ = r.Close()
		names[f.Name] = string(c)
		d := xml.NewDecoder(bytes.NewReader(c))
		for {
			if _, err := d.Token(); errors.Is(err, io.EOF) {
				break
			} else if err != nil {
				t.Fatalf("%s not well formed: %v", f.Name, err)
			}
		}
	}
	for _, n := range []string{"[Content_Types].xml", "_rels/.rels", "xl/workbook.xml", "xl/_rels/workbook.xml.rels", "xl/styles.xml", "xl/worksheets/sheet1.xml"} {
		if _, ok := names[n]; !ok {
			t.Fatalf("missing part %s", n)
		}
	}
	sheet := names["xl/worksheets/sheet1.xml"]
	if strings.Contains(sheet, "<f>") || !strings.Contains(sheet, `r="D3" t="inlineStr"`) {
		t.Fatalf("sheet: %s", sheet)
	}
	if colName(0) != "A" || colName(25) != "Z" || colName(26) != "AA" || colName(39) != "AN" {
		t.Fatal("column names")
	}
	if sheetName("a/b:c") != "a b c" || sheetName("") != "Table" {
		t.Fatal("sheet name")
	}
}

func TestSQLiteHoldsTheRows(t *testing.T) {
	tb := sample()
	tb.Columns[2] = `What"; DROP TABLE meta; --`
	b := write(t, tb, SQLite)
	p := filepath.Join(t.TempDir(), "out.sqlite")
	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", p)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM rows`).Scan(&n); err != nil || n != 2 {
		t.Fatalf("rows %d %v", n, err)
	}
	var title, cell string
	if err := db.QueryRow(`SELECT value FROM meta WHERE key = 'title'`).Scan(&title); err != nil || title != "Orders and fills" {
		t.Fatalf("title %q %v", title, err)
	}
	if err := db.QueryRow(`SELECT "Side (2)" FROM rows WHERE "Side" = 'long'`).Scan(&cell); err != nil || cell != `<b>&"'` {
		t.Fatalf("cell %q %v", cell, err)
	}
}

func TestCheckRefusesBadTables(t *testing.T) {
	long := strings.Repeat("x", MaxCell+1)
	for name, tb := range map[string]Table{
		"no columns":   {Title: "t"},
		"blank column": {Columns: []string{" "}},
		"short row":    {Columns: []string{"a", "b"}, Rows: [][]string{{"1"}}},
		"long cell":    {Columns: []string{"a"}, Rows: [][]string{{long}}},
		"bad utf8":     {Columns: []string{"a"}, Rows: [][]string{{"\xff"}}},
		"long title":   {Title: strings.Repeat("t", MaxTitle+1), Columns: []string{"a"}},
		"many rows":    {Columns: []string{"a"}, Rows: make([][]string, MaxRows+1)},
	} {
		if err := Write(context.Background(), io.Discard, tb, CSV, ""); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err %v, want ErrInvalid", name, err)
		}
	}
	if err := Write(context.Background(), io.Discard, sample(), "pdf", ""); !errors.Is(err, ErrInvalid) {
		t.Errorf("unknown format: %v", err)
	}
}

func TestFormatsAndNames(t *testing.T) {
	for _, f := range Formats {
		if !f.Valid() || f.ContentType() == "application/octet-stream" || f.Ext() == "" {
			t.Errorf("format %s", f)
		}
	}
	if Format("doc").Valid() || Format("doc").ContentType() != "application/octet-stream" {
		t.Error("unknown format")
	}
	at := time.Date(2026, 12, 9, 10, 30, 0, 0, time.UTC)
	if got := FileName("Orders and fills / Crypto", SQLite, at); got != "cactustrade-orders-and-fills-crypto-20261209T103000Z.sqlite" {
		t.Errorf("name %q", got)
	}
	if got := FileName("***", XLSX, at); got != "cactustrade-table-20261209T103000Z.xlsx" {
		t.Errorf("name %q", got)
	}
}
