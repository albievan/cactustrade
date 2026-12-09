package httpapi

import (
	"net/http"

	"github.com/albievan/cactustrade/internal/app"
)

// The learning hub (PLAN R109): GitHub-shared learnings and watchlists. Handlers only
// translate; the rules are in app/learning_hub.go.

func toLearningHubSetup(h app.LearningHubSetup) LearningHubSetup {
	out := LearningHubSetup{Available: h.Available, Repo: h.Repo, Branch: h.Branch, System: h.System, TokenSet: h.TokenSet, Auto: h.Auto}
	if h.AutoAccount != "" {
		out.AutoAccountId = ptr(h.AutoAccount)
	}
	if !h.AutoAt.IsZero() {
		out.AutoAt, out.AutoSummary, out.AutoFailed = ptr(h.AutoAt), ptr(h.AutoSummary), ptr(h.AutoFailed)
	}
	return out
}

func toSharedLearningFiles(rows []app.SharedLearningRow) []SharedLearningFile {
	out := make([]SharedLearningFile, 0, len(rows))
	for _, r := range rows {
		f := SharedLearningFile{
			Path: r.Path, System: r.System, Own: r.Own, UploadedAt: r.UploadedAt, ImportedAt: r.ImportedAt,
			Records: r.Records, Shares: r.Shares,
		}
		if r.AccountID != "" {
			f.AccountId = ptr(r.AccountID)
		}
		out = append(out, f)
	}
	return out
}

// GetLearningHub returns the hub's settings, uploads, imports and other systems' records.
func (s *Server) GetLearningHub(w http.ResponseWriter, r *http.Request) {
	v, err := s.svc.LearningHubView(r.Context(), state(r).principal)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := LearningHubView{
		Setup: toLearningHubSetup(v.Setup), Uploads: toSharedLearningFiles(v.Uploads), Imported: toSharedLearningFiles(v.Imported),
		Systems: v.Systems, Combined: make([]SharedRecord, 0, len(v.Combined)),
	}
	for _, c := range v.Combined {
		rec := SharedRecord{
			Scope: SharedRecordScope(c.Scope), Key: c.Key, Trades: c.N, Wins: c.Wins, Systems: c.Systems,
			SumR: float32(c.SumRbp) / 10_000, ScoreR: float32(c.Score()) / 10_000,
		}
		if c.Symbol != "" {
			rec.Symbol = ptr(c.Symbol)
		}
		out.Combined = append(out.Combined, rec)
	}
	if !v.LastSync.IsZero() {
		out.LastSyncAt, out.LastSync = ptr(v.LastSync), ptr(v.Summary)
	}
	writeJSON(w, http.StatusOK, out)
}

// SetLearningHub stores the hub's repository, branch and (write-only) token.
func (s *Server) SetLearningHub(w http.ResponseWriter, r *http.Request) {
	var req LearningHubRequest
	if !decode(w, r, &req) {
		return
	}
	branch := ""
	if req.Branch != nil {
		branch = *req.Branch
	}
	h, err := s.svc.SetLearningHub(r.Context(), state(r).principal, req.Repo, branch, req.Token)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLearningHubSetup(h))
}

// SetLearningHubAuto switches the automatic hourly sync and upload on or off for the account.
func (s *Server) SetLearningHubAuto(w http.ResponseWriter, r *http.Request, accountID string) {
	var req LearningHubAutoRequest
	if !decode(w, r, &req) {
		return
	}
	h, err := s.svc.SetLearningHubAuto(r.Context(), state(r).principal, accountID, req.Enabled)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toLearningHubSetup(h))
}

// UploadLearnings uploads the account's learnings and watchlist as a new hub file.
func (s *Server) UploadLearnings(w http.ResponseWriter, r *http.Request, accountID string) {
	up, err := s.svc.UploadLearnings(r.Context(), state(r).principal, accountID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, LearningUpload{Path: up.Path, Records: up.Records, Shares: up.Shares, Already: up.Already})
}

// SyncLearnings imports the other systems' new hub files into the account.
func (s *Server) SyncLearnings(w http.ResponseWriter, r *http.Request, accountID string) {
	res, err := s.svc.SyncLearnings(r.Context(), state(r).principal, accountID)
	if err != nil {
		s.fail(w, r, err)
		return
	}
	skipped := make([]ImportSkip, 0, len(res.Skipped))
	for _, x := range res.Skipped {
		skipped = append(skipped, ImportSkip{Name: x.Name, Reason: x.Reason})
	}
	writeJSON(w, http.StatusOK, LearningSync{
		Files: res.Files, Skipped: skipped, Systems: res.Systems, Records: res.Records, Shares: toImportResult(res.Shares),
		More: res.More, Summary: res.Summary, Upstream: res.Upstream,
	})
}
