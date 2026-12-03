package storetest

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports"
)

// runKnowledge covers what accounts learn after the close (PLAN R85, migrations 00026–00029):
// outcomes, knowledge versions with their track records, and the learning setting.
func runKnowledge(t *testing.T, s ports.Store, ownerID string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	acct := domain.Account{ID: "acc-know", Name: "Knowledge", OwnerID: ownerID, Mode: domain.ModeDemo, CreatedAt: t0, UpdatedAt: t0}
	other := domain.Account{ID: "acc-know-2", Name: "Knowledge 2", OwnerID: ownerID, Mode: domain.ModeDemo, CreatedAt: t0, UpdatedAt: t0}
	for _, a := range []domain.Account{acct, other} {
		if err := s.Accounts().Create(ctx, a); err != nil {
			t.Fatal(err)
		}
	}
	k := s.Knowledge()
	outcome := func(account string, id int64, closed time.Time) domain.TradeOutcome {
		return domain.TradeOutcome{
			AccountID: account, PositionID: id, OpenRequestID: "req-k", DecisionID: "dec-k", Instrument: 1001, Symbol: "AAPL",
			Market: domain.MarketNYSE, Direction: domain.Long, Playbook: "trend_breakout", Regime: domain.RegimeTrending,
			Verdict: domain.VerdictReduce, Entry: 99_500_000, Stop: 98_000_000, Open: 100_000_000, Close: 103_000_000,
			OpenedAt: closed.Add(-90 * time.Minute), ClosedAt: closed, HoldSeconds: 5_400, Net: 3_000, Invested: 100_000, Risk: 2_000,
			Rbp: 15_000, SlippageBp: 50, LearnedAt: closed.Add(time.Hour),
		}
	}

	t.Run("trade_outcomes", func(t *testing.T) {
		full := outcome(acct.ID, 7, t0)
		if err := k.UpsertOutcome(ctx, full); err != nil {
			t.Fatal(err)
		}
		got, err := k.Outcomes(ctx, acct.ID, time.Time{}, 0, 10)
		if err != nil || len(got) != 1 || !reflect.DeepEqual(got[0], full) {
			t.Fatalf("Outcomes = %+v %v\nwant %+v", got, err, full)
		}
		// Upsert replaces; a short with unset times and extremes round-trips.
		short := full
		short.Direction, short.Regime, short.Verdict, short.Market, short.Playbook = domain.Short, "", "", "", ""
		short.OpenedAt, short.LearnedAt, short.HoldSeconds = time.Time{}, time.Time{}, 0
		short.Net, short.Rbp, short.SlippageBp, short.Risk = math.MinInt64, domain.OutcomeMinRbp, -domain.OutcomeMaxSlippageBp, math.MaxInt64
		short.Symbol = strings.Repeat("S", 40) // clipped to 32
		if err := k.UpsertOutcome(ctx, short); err != nil {
			t.Fatal(err)
		}
		got, _ = k.Outcomes(ctx, acct.ID, time.Time{}, 0, 10)
		want := short
		want.Symbol = strings.Repeat("S", 32)
		if len(got) != 1 || !reflect.DeepEqual(got[0], want) {
			t.Fatalf("after upsert = %+v\nwant %+v", got, want)
		}
		for _, o := range []domain.TradeOutcome{outcome(acct.ID, 8, t0.Add(time.Hour)), outcome(acct.ID, 9, t0.Add(time.Hour)), outcome(acct.ID, 6, t0.Add(-time.Hour)), outcome(other.ID, 7, t0)} {
			if err := k.UpsertOutcome(ctx, o); err != nil {
				t.Fatal(err)
			}
		}
		ids := func(os []domain.TradeOutcome) []int64 {
			out := []int64{}
			for _, o := range os {
				out = append(out, o.PositionID)
			}
			return out
		}
		for _, c := range []struct {
			name      string
			before    time.Time
			beforePos int64
			limit     int
			want      []int64
		}{
			{"newest close first, ties by position", time.Time{}, 0, 10, []int64{9, 8, 7, 6}},
			{"limit", time.Time{}, 0, 2, []int64{9, 8}},
			{"zero limit", time.Time{}, 0, 0, []int64{}},
			{"before (exclusive)", t0.Add(time.Hour), 0, 10, []int64{7, 6}},
			// The keyset (close time, position id): the tie at +1 h below position 9 is kept.
			{"keyset after (+1 h, 9)", t0.Add(time.Hour), 9, 10, []int64{8, 7, 6}},
			{"keyset after (+1 h, 8)", t0.Add(time.Hour), 8, 1, []int64{7}},
		} {
			got, err := k.Outcomes(ctx, acct.ID, c.before, c.beforePos, c.limit)
			if err != nil || !reflect.DeepEqual(ids(got), c.want) {
				t.Errorf("Outcomes %s = %v %v, want %v", c.name, ids(got), err, c.want)
			}
		}
		if got, _ := k.Outcomes(ctx, other.ID, time.Time{}, 0, 10); len(got) != 1 || got[0].AccountID != other.ID {
			t.Fatalf("other account = %+v", got)
		}
		if err := k.UpsertOutcome(ctx, outcome("nope", 1, t0)); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown account: %v", err)
		}
		bad := full
		bad.Risk = 0
		if err := k.UpsertOutcome(ctx, bad); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("invalid outcome: %v", err)
		}
	})

	t.Run("knowledge_versions", func(t *testing.T) {
		if _, err := k.LatestVersion(ctx, acct.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("latest of none: %v", err)
		}
		if vs, err := k.Versions(ctx, acct.ID, 0, 10); err != nil || len(vs) != 0 {
			t.Fatalf("versions of none: %+v %v", vs, err)
		}
		recs := []domain.TrackRecord{
			{Scope: domain.ScopePlaybookRegime, Key: "trend_breakout/trending", N: 3, Wins: 2, SumRbp: 12_000, SumNet: 4_500},
			{Scope: domain.ScopeInstrument, Key: "1001", N: 40, Wins: 0, SumRbp: math.MinInt64, SumNet: math.MinInt64},
			{Scope: domain.ScopeDirectionMarket, Key: "long/NYSE", N: math.MaxInt64, Wins: math.MaxInt64, SumRbp: math.MaxInt64, SumNet: math.MaxInt64},
			{Scope: domain.ScopeInstrument, Key: "1001X", N: 1}, // keys compare exactly
			{Scope: domain.ScopeInstrument, Key: "1001x", N: 1},
		}
		v1, err := k.CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv-1", AccountID: acct.ID, CreatedAt: t0, Outcomes: 43, Note: strings.Repeat("n", 600)}, recs)
		if err != nil || v1.Seq != 1 || len(v1.Note) != domain.MaxKnowledgeNote {
			t.Fatalf("CreateVersion = %+v %v", v1, err)
		}
		got, err := k.Records(ctx, acct.ID, v1.ID)
		want := []domain.TrackRecord{recs[2], recs[1], recs[3], recs[4], recs[0]} // by scope, then key
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("Records = %+v %v\nwant %+v", got, err, want)
		}
		// A reset writes an empty version (D83); numbering goes on.
		v2, err := k.CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv-2", AccountID: acct.ID, CreatedAt: t0.Add(time.Hour), Reset: true, By: ownerID}, nil)
		if err != nil || v2.Seq != 2 {
			t.Fatalf("reset version = %+v %v", v2, err)
		}
		if got, err := k.Records(ctx, acct.ID, v2.ID); err != nil || len(got) != 0 {
			t.Fatalf("records of the reset = %+v %v", got, err)
		}
		latest, err := k.LatestVersion(ctx, acct.ID)
		if err != nil || !reflect.DeepEqual(latest, v2) {
			t.Fatalf("latest = %+v %v\nwant %+v", latest, err, v2)
		}
		// Another account numbers from 1 and the same keys are its own.
		o1, err := k.CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv-o1", AccountID: other.ID, CreatedAt: t0}, recs[:1])
		if err != nil || o1.Seq != 1 {
			t.Fatalf("other account's version = %+v %v", o1, err)
		}
		vs, err := k.Versions(ctx, acct.ID, 0, 10)
		if err != nil || len(vs) != 2 || !reflect.DeepEqual(vs[0], v2) || !reflect.DeepEqual(vs[1], v1) {
			t.Fatalf("Versions = %+v %v", vs, err)
		}
		if vs, _ := k.Versions(ctx, acct.ID, 0, 1); len(vs) != 1 || vs[0].ID != v2.ID {
			t.Fatalf("Versions limit = %+v", vs)
		}
		// The next page: below the last version's number.
		if vs, err := k.Versions(ctx, acct.ID, v2.Seq, 10); err != nil || len(vs) != 1 || vs[0].ID != v1.ID {
			t.Fatalf("Versions before %d = %+v %v", v2.Seq, vs, err)
		}
		if vs, err := k.Versions(ctx, acct.ID, v1.Seq, 10); err != nil || len(vs) != 0 {
			t.Fatalf("Versions before %d = %+v %v", v1.Seq, vs, err)
		}
		if _, err := k.Records(ctx, other.ID, v1.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("records through another account: %v", err)
		}
		if _, err := k.Records(ctx, acct.ID, "nope"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("records of a missing version: %v", err)
		}
		// Refusals change nothing.
		for name, c := range map[string]struct {
			v    domain.KnowledgeVersion
			recs []domain.TrackRecord
			want error
		}{
			"duplicate id":       {domain.KnowledgeVersion{ID: "kv-1", AccountID: acct.ID, CreatedAt: t0}, nil, domain.ErrConflict},
			"unknown account":    {domain.KnowledgeVersion{ID: "kv-x", AccountID: "nope", CreatedAt: t0}, nil, domain.ErrNotFound},
			"invalid version":    {domain.KnowledgeVersion{ID: "kv-x", AccountID: acct.ID}, nil, domain.ErrInvalid},
			"invalid record":     {domain.KnowledgeVersion{ID: "kv-x", AccountID: acct.ID, CreatedAt: t0}, []domain.TrackRecord{{Scope: "x", Key: "1"}}, domain.ErrInvalid},
			"record named twice": {domain.KnowledgeVersion{ID: "kv-x", AccountID: acct.ID, CreatedAt: t0}, []domain.TrackRecord{recs[0], recs[0]}, domain.ErrInvalid},
		} {
			if _, err := k.CreateVersion(ctx, c.v, c.recs); !errors.Is(err, c.want) {
				t.Errorf("%s: %v, want %v", name, err, c.want)
			}
		}
		if vs, _ := k.Versions(ctx, acct.ID, 0, 10); len(vs) != 2 {
			t.Fatalf("a refused version was stored: %+v", vs)
		}
		if _, err := k.Records(ctx, acct.ID, "kv-x"); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("a refused version's records: %v", err)
		}
	})

	t.Run("knowledge_settings", func(t *testing.T) {
		st, err := k.Settings(ctx, acct.ID)
		if err != nil || st != (domain.KnowledgeSettings{AccountID: acct.ID, Mode: domain.LearnObserve}) {
			t.Fatalf("default settings = %+v %v", st, err)
		}
		apply := domain.KnowledgeSettings{AccountID: acct.ID, Mode: domain.LearnApply, UpdatedAt: t0, UpdatedBy: ownerID}
		if err := k.PutSettings(ctx, apply); err != nil {
			t.Fatal(err)
		}
		if st, err := k.Settings(ctx, acct.ID); err != nil || st != apply {
			t.Fatalf("settings = %+v %v", st, err)
		}
		off := domain.KnowledgeSettings{AccountID: acct.ID, Mode: domain.LearnOff, UpdatedAt: t0.Add(time.Minute), UpdatedBy: "u-other"}
		if err := k.PutSettings(ctx, off); err != nil {
			t.Fatal(err)
		}
		if err := k.PutSettings(ctx, off); err != nil { // the same again (no row changed)
			t.Fatal(err)
		}
		if st, err := k.Settings(ctx, acct.ID); err != nil || st != off {
			t.Fatalf("settings = %+v %v", st, err)
		}
		if st, _ := k.Settings(ctx, other.ID); st.Mode != domain.LearnObserve {
			t.Fatalf("another account's settings = %+v", st)
		}
		if err := k.PutSettings(ctx, domain.KnowledgeSettings{AccountID: "nope", Mode: domain.LearnOff, UpdatedAt: t0}); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("unknown account: %v", err)
		}
		if err := k.PutSettings(ctx, domain.KnowledgeSettings{AccountID: acct.ID, Mode: "on", UpdatedAt: t0}); !errors.Is(err, domain.ErrInvalid) {
			t.Fatalf("invalid mode: %v", err)
		}
	})

	t.Run("knowledge_cascade", func(t *testing.T) {
		if err := s.Accounts().Delete(ctx, acct.ID); err != nil {
			t.Fatal(err)
		}
		if got, err := k.Outcomes(ctx, acct.ID, time.Time{}, 0, 10); err != nil || len(got) != 0 {
			t.Fatalf("outcomes survived their account: %+v %v", got, err)
		}
		if _, err := k.LatestVersion(ctx, acct.ID); !errors.Is(err, domain.ErrNotFound) {
			t.Fatalf("versions survived their account: %v", err)
		}
		if st, err := k.Settings(ctx, acct.ID); err != nil || st.Mode != domain.DefaultLearnMode || !st.UpdatedAt.IsZero() {
			t.Fatalf("settings survived their account: %+v %v", st, err)
		}
		if got, err := k.Outcomes(ctx, other.ID, time.Time{}, 0, 10); err != nil || len(got) != 1 {
			t.Fatalf("another account's outcomes were deleted: %+v %v", got, err)
		}
		if got, err := k.Records(ctx, other.ID, "kv-o1"); err != nil || len(got) != 1 {
			t.Fatalf("another account's records were deleted: %+v %v", got, err)
		}
	})
}

// fillKnowledge writes an outcome and a version with a record of account acct (what a data
// reset wipes).
func fillKnowledge(t *testing.T, s ports.Store, acct string, t0 time.Time) {
	t.Helper()
	ctx := context.Background()
	k := s.Knowledge()
	mustDo(t, "outcome", k.UpsertOutcome(ctx, domain.TradeOutcome{
		AccountID: acct, PositionID: 77, Direction: domain.Long, ClosedAt: t0, Risk: 1, Rbp: 1,
	}))
	_, err := k.CreateVersion(ctx, domain.KnowledgeVersion{ID: "kv-reset-" + acct, AccountID: acct, CreatedAt: t0},
		[]domain.TrackRecord{{Scope: domain.ScopeInstrument, Key: "1001", N: 1}})
	mustDo(t, "knowledge version", err)
}
