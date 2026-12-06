package app

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
)

// whatIfMaxTrades bounds the trades the what-if reads (newest first); whatIfPage is the page
// size it reads them in.
const (
	whatIfMaxTrades = 5_000
	whatIfPage      = 500
)

// Markers the agent writes in a decision's risk reason (finishDecision, recordStep): what
// learning did to the trade's entry.
const (
	learnAppliedMark  = "record: apply: "
	learnObservedMark = "record: observe: "
)

// KnowledgeWhatIfView is the Knowledge page's what-if tile: the account's closed trades
// learning turned into outcomes, what they made, and what they would have made in apply mode.
type KnowledgeWhatIfView struct {
	domain.WhatIfApplyResult
	Mode domain.LearnMode
	// Capped is true when the account has more trades than the what-if reads (the newest
	// whatIfMaxTrades are used).
	Capped bool
}

// KnowledgeWhatIf works out what the account's learnt trades would have made with learning in
// apply mode (view access). Each trade is replayed against the knowledge version current when
// it was opened; a trade apply mode already sized keeps its result (domain.WhatIfApplyMode).
func (s *Service) KnowledgeWhatIf(ctx context.Context, p Principal, accountID string) (KnowledgeWhatIfView, error) {
	v, err := s.knowledgeAccount(ctx, p, accountID)
	if err != nil {
		return KnowledgeWhatIfView{}, err
	}
	kr := s.d.Store.Knowledge()
	set, err := kr.Settings(ctx, v.ID)
	if err != nil {
		return KnowledgeWhatIfView{}, fmt.Errorf("app.KnowledgeWhatIf: reading the learning setting: %w", err)
	}
	outcomes, capped, err := s.whatIfOutcomes(ctx, v.ID)
	if err != nil {
		return KnowledgeWhatIfView{}, err
	}
	versions, err := s.whatIfVersions(ctx, v.ID)
	if err != nil {
		return KnowledgeWhatIfView{}, err
	}
	records := map[string][]domain.TrackRecord{}
	trades := make([]domain.WhatIfTrade, 0, len(outcomes))
	for _, o := range outcomes {
		t := domain.WhatIfTrade{Outcome: o, Applied: s.whatIfApplied(ctx, v.ID, o, set)}
		if ver, ok := domain.VersionAt(versions, o.OpenedAt); ok && !ver.Reset {
			recs, seen := records[ver.ID]
			if !seen {
				if recs, err = kr.Records(ctx, v.ID, ver.ID); err != nil {
					return KnowledgeWhatIfView{}, fmt.Errorf("app.KnowledgeWhatIf: reading version %d's records: %w", ver.Seq, err)
				}
				records[ver.ID] = recs
			}
			t.Records = recs
		}
		trades = append(trades, t)
	}
	return KnowledgeWhatIfView{WhatIfApplyResult: domain.WhatIfApplyMode(trades), Mode: set.Mode, Capped: capped}, nil
}

// whatIfOutcomes reads the account's newest outcomes, at most whatIfMaxTrades; capped says
// whether there were more.
func (s *Service) whatIfOutcomes(ctx context.Context, accountID string) ([]domain.TradeOutcome, bool, error) {
	var out []domain.TradeOutcome
	var before time.Time
	var beforePos int64
	for len(out) < whatIfMaxTrades {
		page, err := s.d.Store.Knowledge().Outcomes(ctx, accountID, before, beforePos, whatIfPage)
		if err != nil {
			return nil, false, fmt.Errorf("app.KnowledgeWhatIf: reading the outcomes: %w", err)
		}
		out = append(out, page...)
		if len(page) < whatIfPage {
			return out, false, nil
		}
		last := page[len(page)-1]
		before, beforePos = last.ClosedAt, last.PositionID
	}
	if len(out) > whatIfMaxTrades {
		out = out[:whatIfMaxTrades]
	}
	return out, true, nil
}

// whatIfVersions reads every knowledge version of the account.
func (s *Service) whatIfVersions(ctx context.Context, accountID string) ([]domain.KnowledgeVersion, error) {
	var out []domain.KnowledgeVersion
	var before int64
	for {
		page, err := s.d.Store.Knowledge().Versions(ctx, accountID, before, knowledgeVersionsMax)
		if err != nil {
			return nil, fmt.Errorf("app.KnowledgeWhatIf: reading the versions: %w", err)
		}
		out = append(out, page...)
		if len(page) < knowledgeVersionsMax {
			return out, nil
		}
		before = page[len(page)-1].Seq
	}
}

// whatIfApplied says whether apply mode sized outcome o already: its decision's risk reason
// says what learning did. When the decision is gone (kept for a limited time) or says nothing
// of learning, the account's current mode is used: apply since it was set.
func (s *Service) whatIfApplied(ctx context.Context, accountID string, o domain.TradeOutcome, set domain.KnowledgeSettings) bool {
	d, err := s.d.Store.Decisions().ByRequestID(ctx, accountID, o.OpenRequestID)
	if err == nil {
		switch r := d.Risk.Reason; {
		case strings.Contains(r, learnAppliedMark):
			return true
		case strings.Contains(r, learnObservedMark):
			return false
		}
	} else if !errors.Is(err, domain.ErrNotFound) {
		s.d.Log.WarnContext(ctx, "what-if: reading a decision", "position", o.PositionID, "err", err)
	}
	return set.Mode.Applies() && !set.UpdatedAt.IsZero() && !o.OpenedAt.Before(set.UpdatedAt)
}
