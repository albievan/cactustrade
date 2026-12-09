package httpapi

import (
	"bytes"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/albievan/cactustrade/internal/adapters/tablefile"
)

// ExportTable turns the rows the web app shows into a file (R113): Excel, CSV, JSON, XML,
// HTML or a SQLite database. Only formatting: nothing is read from or written to the store.
// The file is built in memory first so a failure is a problem response, never a cut file.
func (s *Server) ExportTable(w http.ResponseWriter, r *http.Request) {
	if err := s.svc.CanExportTable(state(r).principal); err != nil {
		s.fail(w, r, err)
		return
	}
	var req ExportTableJSONRequestBody
	if !decodeLimit(w, r, &req, maxRequestBody) {
		return
	}
	f := tablefile.Format(req.Format)
	if !f.Valid() {
		writeProblem(w, r, http.StatusUnprocessableEntity, "Unknown format", "format: xlsx, csv, json, xml, html or sqlite", "")
		return
	}
	t := tablefile.Table{Title: req.Title, Columns: req.Columns, Rows: req.Rows}
	var b bytes.Buffer
	if err := tablefile.Write(r.Context(), &b, t, f, ""); err != nil {
		if errors.Is(err, tablefile.ErrInvalid) {
			writeProblem(w, r, http.StatusUnprocessableEntity, "Invalid table", err.Error(), "")
			return
		}
		s.fail(w, r, err)
		return
	}
	h := w.Header()
	h.Set("Content-Type", f.ContentType())
	h.Set("Content-Disposition", `attachment; filename="`+tablefile.FileName(req.Title, f, time.Now())+`"`)
	h.Set("Content-Length", strconv.Itoa(b.Len()))
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(b.Bytes())
}
