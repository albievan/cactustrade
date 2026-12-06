package httpapi

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/albievan/cactustrade/internal/app"
	"github.com/albievan/cactustrade/internal/domain"
	"github.com/albievan/cactustrade/internal/ports/fakes"
)

// TestOwnershipEndpoints (R97 97.5): the holds list (any viewer, API keys included) and the
// resolve (web session with CSRF only; 404 unknown, 409 resolved twice, 400 bad input); the
// rules are the use case's.
func TestOwnershipEndpoints(t *testing.T) {
	x := newAgentTC(t)
	ctx := context.Background()
	csrf := x.csrfHdr()
	key := x.apiKey(t)
	now := time.Date(2026, 11, 23, 15, 0, 0, 0, time.UTC)
	for _, id := range []int64{9101, 9102} {
		h := domain.OwnershipHold{
			AccountID: x.acct, PositionID: id, Instrument: 1, Direction: domain.Long, Amount: 25_00,
			Reason: "cactusTrade's order r1 may have opened it", CreatedAt: now,
		}
		if err := x.store.OwnershipHolds().Add(ctx, h); err != nil {
			t.Fatal(err)
		}
	}
	code, m, _ := x.do("GET", "/api/v1/ownership/holds", "")
	if code != 200 || m["accountId"] != x.acct || m["open"] != 2.0 || m["canResolve"] != true {
		t.Fatalf("list %d %v", code, m)
	}
	hs := m["holds"].([]any)
	first := hs[0].(map[string]any)
	if len(hs) != 2 || first["positionId"] != 9101.0 || first["resolution"] != "open" || first["platform"] != "etoro" ||
		first["direction"] != "long" || first["amountCents"] != 2500.0 || first["ticker"] != "" {
		t.Fatalf("holds %v", hs)
	}
	if code, body := x.bearer("GET", "/api/v1/ownership/holds", "", key); code != 200 || !strings.Contains(body, `"canResolve":false`) {
		t.Fatalf("list with a key %d %s", code, body)
	}
	if code, body := x.bearer("POST", "/api/v1/ownership/holds/resolve", `{"positionId":9101,"resolution":"holder"}`, key); code != 403 {
		t.Fatalf("resolve with a key %d %s", code, body)
	}
	if code, m, _ := x.do("POST", "/api/v1/ownership/holds/resolve", `{"positionId":9101,"resolution":"holder"}`); code != 403 {
		t.Fatalf("without CSRF %d %v", code, m)
	}
	for body, want := range map[string]int{
		`{"positionId":1,"resolution":"holder"}`:          404,
		`{"positionId":9101,"resolution":"maybe"}`:        400,
		`{"positionId":9101}`:                             400,
		`{"positionId":9101,"resolution":"holder","x":1}`: 400,
	} {
		if code, m, _ := x.do("POST", "/api/v1/ownership/holds/resolve", body, csrf...); code != want {
			t.Fatalf("%s: %d %v, want %d", body, code, m, want)
		}
	}
	code, m, _ = x.do("POST", "/api/v1/ownership/holds/resolve?accountId="+x.acct, `{"positionId":9101,"resolution":"holder"}`, csrf...)
	if code != 200 || m["resolution"] != "holder" || m["resolvedBy"] == "" || m["resolvedAt"] == nil {
		t.Fatalf("resolve %d %v", code, m)
	}
	if code, m, _ := x.do("POST", "/api/v1/ownership/holds/resolve", `{"positionId":9101,"resolution":"ours"}`, csrf...); code != 409 {
		t.Fatalf("second resolve %d %v", code, m)
	}
	if code, m, _ := x.do("GET", "/api/v1/ownership/holds", ""); code != 200 || m["open"] != 1.0 {
		t.Fatalf("after resolving %d %v", code, m)
	}
}

// TestOwnershipLedgersEndpoint (97.11): on a Trading 212 account the holds list carries, per
// ticker, the holder's shares and what is left of cactusTrade's; an eToro account has none.
func TestOwnershipLedgersEndpoint(t *testing.T) {
	x := newAgentTCWith(t, func(d *app.Deps) { d.T212 = &fakes.T212Sim{Currency: "GBP"} })
	code, m, _ := x.do("POST", "/api/v1/accounts", `{"name":"Practice","mode":"demo","platform":"trading212"}`, x.csrfHdr()...)
	if code != 201 {
		t.Fatalf("create %d %v", code, m)
	}
	pr := m["id"].(string)
	if _, err := x.store.T212Ledgers().Save(context.Background(), domain.T212TickerLedger{
		AccountID: pr, Ticker: "BARCl_EQ", Holder: 5_000_000, Seen: 5_000_000, UpdatedAt: time.Now().UTC(),
	}); err != nil {
		t.Fatal(err)
	}
	code, m, _ = x.do("GET", "/api/v1/ownership/holds?accountId="+pr, "")
	ls, _ := m["ledgers"].([]any)
	if code != 200 || len(ls) != 1 {
		t.Fatalf("holds %d %v", code, m)
	}
	if l := ls[0].(map[string]any); l["ticker"] != "BARCl_EQ" || l["holderShares"] != "5" || l["oursShares"] != "0" || l["quantity"] != "5" {
		t.Fatalf("ledger %v", l)
	}
	if code, m, _ := x.do("GET", "/api/v1/ownership/holds?accountId="+x.acct, ""); code != 200 || m["ledgers"] != nil {
		t.Fatalf("eToro holds %d %v", code, m)
	}
}
