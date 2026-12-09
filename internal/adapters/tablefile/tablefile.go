// Package tablefile writes a table (a title, column names, rows of text) as a file people
// can open: Excel (.xlsx), CSV, JSON, XML, HTML or a SQLite database (R113; owner,
// 2026-12-09: "change the order and fills to be a table that can be exported to excel, csv,
// json, xml, html, sqlite db"). It only formats what it is given: it reads nothing else.
//
// Every cell is text. A cell a spreadsheet could take for a formula (starting with =, +, -,
// @, a tab or a carriage return) is prefixed with ' in the CSV and kept as text in the
// workbook (OD17); HTML and XML are escaped; SQLite gets the cells as bound parameters.
package tablefile

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/csv"
	"encoding/json"
	"encoding/xml"
	"errors"
	"fmt"
	"html/template"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	_ "modernc.org/sqlite" // the pure-Go SQLite driver the store already uses
)

// Format is a file format.
type Format string

// The formats.
const (
	XLSX   Format = "xlsx"
	CSV    Format = "csv"
	JSON   Format = "json"
	XML    Format = "xml"
	HTML   Format = "html"
	SQLite Format = "sqlite"
)

// Formats lists every format.
var Formats = []Format{XLSX, CSV, JSON, XML, HTML, SQLite}

// Limits on one table.
const (
	MaxColumns = 40
	MaxRows    = 5000
	MaxCell    = 4000
	MaxTitle   = 100
)

// ErrInvalid is a table or format that cannot be written.
var ErrInvalid = errors.New("tablefile: invalid table")

// Table is what is written.
type Table struct {
	Title   string
	Columns []string
	Rows    [][]string
}

// Valid reports whether f is a known format.
func (f Format) Valid() bool {
	for _, x := range Formats {
		if f == x {
			return true
		}
	}
	return false
}

// ContentType is the file's media type.
func (f Format) ContentType() string {
	switch f {
	case XLSX:
		return "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet"
	case CSV:
		return "text/csv; charset=utf-8"
	case JSON:
		return "application/json"
	case XML:
		return "application/xml; charset=utf-8"
	case HTML:
		return "text/html; charset=utf-8"
	case SQLite:
		return "application/vnd.sqlite3"
	}
	return "application/octet-stream"
}

// Ext is the file name's extension.
func (f Format) Ext() string {
	if f == SQLite {
		return "sqlite"
	}
	return string(f)
}

// Check validates t: 1 to MaxColumns named columns, at most MaxRows rows of exactly as many
// cells, each valid UTF-8 and at most MaxCell bytes.
func (t Table) Check() error {
	switch {
	case len(t.Columns) == 0 || len(t.Columns) > MaxColumns:
		return fmt.Errorf("%w: 1 to %d columns", ErrInvalid, MaxColumns)
	case len(t.Rows) > MaxRows:
		return fmt.Errorf("%w: at most %d rows", ErrInvalid, MaxRows)
	case len(t.Title) > MaxTitle || !utf8.ValidString(t.Title):
		return fmt.Errorf("%w: a title of at most %d characters", ErrInvalid, MaxTitle)
	}
	for _, c := range t.Columns {
		if strings.TrimSpace(c) == "" || len(c) > MaxCell || !utf8.ValidString(c) {
			return fmt.Errorf("%w: every column needs a name", ErrInvalid)
		}
	}
	for i, r := range t.Rows {
		if len(r) != len(t.Columns) {
			return fmt.Errorf("%w: row %d has %d cells for %d columns", ErrInvalid, i+1, len(r), len(t.Columns))
		}
		for _, c := range r {
			if len(c) > MaxCell || !utf8.ValidString(c) {
				return fmt.Errorf("%w: a cell in row %d is too long or not text", ErrInvalid, i+1)
			}
		}
	}
	return nil
}

// FileName is the download's name: cactustrade-<title>-<UTC time>.<ext>, the title kept to
// letters, digits and '-'.
func FileName(title string, f Format, at time.Time) string {
	slug := strings.Map(func(r rune) rune {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9':
			return r
		case r >= 'A' && r <= 'Z':
			return r + ('a' - 'A')
		default:
			return '-'
		}
	}, title)
	for strings.Contains(slug, "--") {
		slug = strings.ReplaceAll(slug, "--", "-")
	}
	slug = strings.Trim(slug, "-")
	if slug == "" {
		slug = "table"
	}
	return "cactustrade-" + slug + "-" + at.UTC().Format("20060102T150405Z") + "." + f.Ext()
}

// Write writes t as f to w. dir is where a SQLite database is built before it is copied to w
// (removed afterwards; "" = the system's temporary folder).
func Write(ctx context.Context, w io.Writer, t Table, f Format, dir string) error {
	if err := t.Check(); err != nil {
		return err
	}
	switch f {
	case XLSX:
		return writeXLSX(w, t)
	case CSV:
		return writeCSV(w, t)
	case JSON:
		return writeJSON(w, t)
	case XML:
		return writeXML(w, t)
	case HTML:
		return writeHTML(w, t)
	case SQLite:
		return writeSQLite(ctx, w, t, dir)
	}
	return fmt.Errorf("%w: unknown format %q", ErrInvalid, f)
}

const formulaStarts = "=+-@\t\r"

// neutralise prefixes a cell a spreadsheet could take for a formula with '.
func neutralise(s string) string {
	if s != "" && strings.ContainsRune(formulaStarts, rune(s[0])) {
		return "'" + s
	}
	return s
}

func writeCSV(w io.Writer, t Table) error {
	cw := csv.NewWriter(w)
	rec := make([]string, len(t.Columns))
	for i, c := range t.Columns {
		rec[i] = neutralise(c)
	}
	if err := cw.Write(rec); err != nil {
		return err
	}
	for _, r := range t.Rows {
		for i, c := range r {
			rec[i] = neutralise(c)
		}
		if err := cw.Write(rec); err != nil {
			return err
		}
	}
	cw.Flush()
	return cw.Error()
}

// writeJSON writes {"title", "columns", "rows": [{column: cell}]}; a repeated column name
// gets " (2)", " (3)" … so no cell is lost.
func writeJSON(w io.Writer, t Table) error {
	keys := uniqueNames(t.Columns)
	var b bytes.Buffer
	b.WriteString("{\n  \"title\": ")
	if err := json.NewEncoder(&b).Encode(t.Title); err != nil {
		return err
	}
	trimNL(&b)
	b.WriteString(",\n  \"columns\": ")
	cols, err := json.Marshal(t.Columns)
	if err != nil {
		return err
	}
	b.Write(cols)
	b.WriteString(",\n  \"rows\": [")
	for i, r := range t.Rows {
		if i > 0 {
			b.WriteString(",")
		}
		b.WriteString("\n    {")
		for j, c := range r {
			if j > 0 {
				b.WriteString(", ")
			}
			k, _ := json.Marshal(keys[j])
			v, _ := json.Marshal(c)
			b.Write(k)
			b.WriteString(": ")
			b.Write(v)
		}
		b.WriteString("}")
	}
	if len(t.Rows) > 0 {
		b.WriteString("\n  ")
	}
	b.WriteString("]\n}\n")
	_, err = w.Write(b.Bytes())
	return err
}

func trimNL(b *bytes.Buffer) {
	if n := b.Len(); n > 0 && b.Bytes()[n-1] == '\n' {
		b.Truncate(n - 1)
	}
}

func uniqueNames(cols []string) []string {
	seen := map[string]int{}
	out := make([]string, len(cols))
	for i, c := range cols {
		seen[c]++
		if n := seen[c]; n > 1 {
			out[i] = c + " (" + strconv.Itoa(n) + ")"
		} else {
			out[i] = c
		}
	}
	return out
}

// writeXML writes <table title=""><columns><column>…</column></columns><row><cell
// column="…">…</cell></row></table>.
func writeXML(w io.Writer, t Table) error {
	type cell struct {
		Column string `xml:"column,attr"`
		Value  string `xml:",chardata"`
	}
	type row struct {
		Cells []cell `xml:"cell"`
	}
	type table struct {
		XMLName xml.Name `xml:"table"`
		Title   string   `xml:"title,attr"`
		Columns []string `xml:"columns>column"`
		Rows    []row    `xml:"row"`
	}
	out := table{Title: t.Title, Columns: t.Columns, Rows: make([]row, 0, len(t.Rows))}
	for _, r := range t.Rows {
		x := row{Cells: make([]cell, len(r))}
		for i, c := range r {
			x.Cells[i] = cell{Column: t.Columns[i], Value: c}
		}
		out.Rows = append(out.Rows, x)
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(out); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}

var htmlPage = template.Must(template.New("t").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><title>{{.Title}}</title>
<style>body{font-family:system-ui,sans-serif;margin:1.5rem;color:#1d2420;background:#fff}
table{border-collapse:collapse;font-size:14px}th,td{border:1px solid #ccc;padding:.3rem .5rem;text-align:left;vertical-align:top}
th{background:#f0f0f0}caption{text-align:left;font-weight:600;margin-bottom:.5rem}</style></head>
<body><table><caption>{{.Title}}</caption>
<thead><tr>{{range .Columns}}<th>{{.}}</th>{{end}}</tr></thead>
<tbody>{{range .Rows}}<tr>{{range .}}<td>{{.}}</td>{{end}}</tr>
{{end}}</tbody></table></body></html>
`))

func writeHTML(w io.Writer, t Table) error {
	return htmlPage.Execute(w, t)
}

// writeSQLite builds a database with one table, "rows", whose columns are the table's (all
// TEXT; names made unique), and a "meta" table with the title; then copies the file to w.
func writeSQLite(ctx context.Context, w io.Writer, t Table, dir string) (err error) {
	tmp, err := os.MkdirTemp(dir, "tablefile-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	path := filepath.Join(tmp, "table.sqlite")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); err == nil {
			err = cerr
		}
	}()
	tx, err := db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = tx.Rollback()
		}
	}()
	if _, err = tx.ExecContext(ctx, `CREATE TABLE meta (key TEXT PRIMARY KEY, value TEXT)`); err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO meta (key, value) VALUES ('title', ?), ('exported_by', 'cactusTrade')`, t.Title); err != nil {
		return err
	}
	create, insert := rowsStatements(uniqueNames(t.Columns))
	if _, err = tx.ExecContext(ctx, create); err != nil {
		return err
	}
	if err = insertRows(ctx, tx, insert, t.Rows); err != nil {
		return err
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	if err = db.Close(); err != nil {
		return err
	}
	root, err := os.OpenRoot(tmp)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	f, err := root.Open("table.sqlite")
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.Copy(w, f)
	return err
}

// rowsStatements builds the CREATE TABLE and INSERT of the rows table. Column names cannot be
// bound parameters, so each is a quoted identifier (quoteIdent); every cell is bound (?).
func rowsStatements(names []string) (create, insert string) {
	var c, i strings.Builder
	c.WriteString("CREATE TABLE rows (")
	i.WriteString("INSERT INTO rows VALUES (")
	for n, name := range names {
		if n > 0 {
			c.WriteString(", ")
			i.WriteString(", ")
		}
		c.WriteString(quoteIdent(name))
		c.WriteString(" TEXT")
		i.WriteString("?")
	}
	c.WriteString(")")
	i.WriteString(")")
	return c.String(), i.String()
}

// quoteIdent quotes an SQL identifier: wrapped in double quotes, an inner double quote doubled
// (SQLite's rule), so any text is one name and never SQL.
func quoteIdent(s string) string {
	return `"` + strings.ReplaceAll(s, `"`, `""`) + `"`
}

// insertRows adds every row with one prepared statement, closed when done.
func insertRows(ctx context.Context, tx *sql.Tx, insert string, rows [][]string) error {
	ins, err := tx.PrepareContext(ctx, insert)
	if err != nil {
		return err
	}
	defer func() { _ = ins.Close() }()
	for _, r := range rows {
		args := make([]any, len(r))
		for i, c := range r {
			args[i] = c
		}
		if _, err := ins.ExecContext(ctx, args...); err != nil {
			return err
		}
	}
	return nil
}
