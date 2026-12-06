package httpapi

import (
	"net/http"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
)

// Ownership holds (PLAN R97 97.5, D96): positions cactusTrade cannot prove it opened, held for
// a person. Who may resolve them is the use case's rule; this file only maps.

// ListOwnershipHolds lists the account's ownership holds.
func (s *Server) ListOwnershipHolds(w http.ResponseWriter, r *http.Request, params ListOwnershipHoldsParams) {
	v, err := s.svc.OwnershipHolds(r.Context(), state(r).principal, accountParam(params.AccountId))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	out := OwnershipHolds{AccountId: v.AccountID, Holds: make([]OwnershipHold, 0, len(v.Holds)), Open: v.Open, CanResolve: v.CanResolve}
	for _, h := range v.Holds {
		out.Holds = append(out.Holds, toOwnershipHold(h))
	}
	if v.ResolveBlocked != "" {
		out.ResolveBlockedReason = ptr(v.ResolveBlocked)
	}
	if len(v.Ledgers) > 0 {
		ls := make([]T212TickerShares, 0, len(v.Ledgers))
		for _, l := range v.Ledgers {
			x := T212TickerShares{Ticker: l.Ticker, HolderShares: dec(l.Holder), OursShares: dec(l.Ours), Quantity: dec(l.Quantity), UpdatedAt: l.UpdatedAt}
			if l.Symbol != "" {
				x.Symbol = ptr(l.Symbol)
			}
			ls = append(ls, x)
		}
		out.Ledgers = &ls
	}
	writeJSON(w, http.StatusOK, out)
}

// ResolveOwnershipHold records whose a held position is (web session only).
func (s *Server) ResolveOwnershipHold(w http.ResponseWriter, r *http.Request, params ResolveOwnershipHoldParams) {
	var req OwnershipHoldResolve
	if !decode(w, r, &req) {
		return
	}
	var pos int64
	if req.PositionId != nil {
		pos = *req.PositionId
	}
	var ticker string
	if req.Ticker != nil {
		ticker = *req.Ticker
	}
	h, err := s.svc.ResolveOwnershipHold(r.Context(), state(r).principal, accountParam(params.AccountId), pos, ticker, domain.HoldResolution(req.Resolution))
	if err != nil {
		s.fail(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, toOwnershipHold(h))
}

func toOwnershipHold(h app.OwnershipHoldView) OwnershipHold {
	out := OwnershipHold{
		AccountId: h.AccountID, Platform: OwnershipHoldPlatform(h.OnPlatform()), PositionId: h.PositionID, Ticker: h.Ticker,
		Reason: h.Reason, CreatedAt: h.CreatedAt, Resolution: OwnershipHoldResolution(h.Resolution),
		OpenedAt: optTime(h.OpenedAt), ResolvedAt: optTime(h.ResolvedAt),
	}
	if h.Open() {
		out.Resolution = OwnershipHoldResolutionOpen
	}
	if h.Instrument > 0 {
		out.InstrumentId = ptr(int64(h.Instrument))
	}
	if h.Direction != "" {
		out.Direction = ptr(OwnershipHoldDirection(h.Direction))
	}
	if h.Amount != 0 {
		out.AmountCents = ptr(int64(h.Amount))
	}
	if h.Symbol != "" {
		out.Symbol = ptr(h.Symbol)
	}
	if h.ResolvedBy != "" {
		out.ResolvedBy = ptr(h.ResolvedBy)
	}
	return out
}
