package httpapi

import (
	"errors"
	"fmt"
	"io"
	"mime"
	"net/http"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// upgradeUploadPath receives a release from the browser (R84): the one request whose body may
// be larger than maxRequestBody (limitBody), up to maxUpgradeBody.
const upgradeUploadPath = "/api/v1/system/upgrade/upload"

// maxUpgradeBody is a release program, its SHA256SUMS and signature, and the form around them.
const maxUpgradeBody = domain.MaxReleaseBinary + 2*domain.MaxReleaseSmall + 64<<10

// uploadReadTime is how long receiving a release may take (the server's ReadTimeout is 30 s);
// uploadWorkTime is the time after it for the checks, the backup and the install.
const (
	uploadReadTime = 15 * time.Minute
	uploadWorkTime = 10 * time.Minute
)

// GetUpgradeStatus says whether a newer release exists and can be installed now.
func (s *Server) GetUpgradeStatus(w http.ResponseWriter, r *http.Request, params GetUpgradeStatusParams) {
	v, err := s.svc.UpgradeStatus(r.Context(), state(r).principal, params.Refresh != nil && *params.Refresh)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := UpgradeStatus{
		Current: v.Current, Build: v.Build, Asset: v.Asset, Latest: optText(v.Latest), LatestError: optText(v.LatestError),
		Newer: v.Newer, CanInstall: v.CanInstall, Reason: optText(v.Reason), Trading: v.Trading, BackupReady: v.BackupReady,
	}
	if out.Trading == nil {
		out.Trading = []string{}
	}
	if v.Job != nil {
		j := toUpgradeJob(*v.Job)
		out.Job = &j
	}
	writeJSON(w, http.StatusOK, out)
}

// StartUpgrade starts downloading and installing a newer release.
func (s *Server) StartUpgrade(w http.ResponseWriter, r *http.Request) {
	var req StartUpgradeRequest
	if !decode(w, r, &req) {
		return
	}
	version := ""
	if req.Version != nil {
		version = *req.Version
	}
	j, err := s.svc.StartUpgrade(r.Context(), state(r).principal, version)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusAccepted, toUpgradeJob(j))
}

// UploadUpgrade installs a release sent from the browser: the parts program, sums and sig.
// The program is streamed to the use case, which checks it before anything is installed.
func (s *Server) UploadUpgrade(w http.ResponseWriter, r *http.Request) {
	// Only an admin's web session gets the time an upload needs; anyone else is answered now.
	if err := s.svc.CanUpgrade(state(r).principal); err != nil {
		s.fail(w, r, err)
		return
	}
	// The server's ReadTimeout (30 s) and WriteTimeout (60 s) would cut the upload, and on
	// HTTP/2 the write deadline also ends the request body's stream: both move to cover the
	// upload, the checks, the backup and the install (as longRequest does for slow calls).
	rc := http.NewResponseController(w)
	now := time.Now()
	for _, err := range []error{rc.SetReadDeadline(now.Add(uploadReadTime)), rc.SetWriteDeadline(now.Add(uploadReadTime + uploadWorkTime))} {
		if err != nil && !errors.Is(err, http.ErrNotSupported) {
			s.fail(w, r, err)
			return
		}
	}
	ct, params, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if err != nil || ct != "multipart/form-data" || params["boundary"] == "" {
		writeProblem(w, r, http.StatusUnsupportedMediaType, "Unsupported media type", "send multipart/form-data with program, sums and sig", "")
		return
	}
	// The small parts come first in the form the web app sends; a program part before them
	// is refused rather than buffered.
	mr, err := r.MultipartReader()
	if err != nil {
		writeProblem(w, r, http.StatusBadRequest, "Invalid input", err.Error(), "")
		return
	}
	var sums, sig []byte
	for {
		part, err := mr.NextPart()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			s.uploadFailed(w, r, err)
			return
		}
		switch part.FormName() {
		case "sums", "sig":
			b, err := io.ReadAll(io.LimitReader(part, domain.MaxReleaseSmall+1))
			if err != nil {
				s.uploadFailed(w, r, err)
				return
			}
			if len(b) > domain.MaxReleaseSmall {
				writeProblem(w, r, http.StatusBadRequest, "Invalid input", part.FormName()+": too large", part.FormName())
				return
			}
			if part.FormName() == "sums" {
				sums = b
			} else {
				sig = b
			}
		case "program":
			if sums == nil || sig == nil {
				writeProblem(w, r, http.StatusBadRequest, "Invalid input", "send sums and sig before program", "program")
				return
			}
			j, err := s.svc.UploadUpgrade(r.Context(), state(r).principal, part, sums, sig)
			if err != nil {
				s.fail(w, r, err)
				return
			}
			writeJSON(w, http.StatusAccepted, toUpgradeJob(j))
			return
		default:
			writeProblem(w, r, http.StatusBadRequest, "Invalid input", fmt.Sprintf("unknown part %q", part.FormName()), "")
			return
		}
	}
	writeProblem(w, r, http.StatusBadRequest, "Invalid input", "program, sums and sig are needed", "program")
}

// uploadFailed answers a form that could not be read: too large (413) or broken (400).
func (s *Server) uploadFailed(w http.ResponseWriter, r *http.Request, err error) {
	var mb *http.MaxBytesError
	if errors.As(err, &mb) {
		writeProblem(w, r, http.StatusRequestEntityTooLarge, "Request too large", "a release is at most 256 MiB", "")
		return
	}
	writeProblem(w, r, http.StatusBadRequest, "Invalid input", "the form could not be read: "+err.Error(), "")
}

func toUpgradeJob(j domain.UpgradeJob) UpgradeJob {
	out := UpgradeJob{
		State: UpgradeJobState(j.State), From: j.From, To: optText(j.To), Error: optText(j.Error), Backup: optText(j.Backup),
		Previous: optText(j.Previous), By: j.By, StartedAt: j.StartedAt,
	}
	if j.Done > 0 || j.Total > 0 {
		out.Done, out.Total = ptr(j.Done), ptr(j.Total)
	}
	return out
}
