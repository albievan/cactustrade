package app

import (
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// bulkRow finds the row of account id and kind k.
func bulkRow(t *testing.T, rs []BulkAgentResult, id string, k domain.AgentKind) BulkAgentResult {
	t.Helper()
	for _, r := range rs {
		if r.AccountID == id && r.Kind == k {
			return r
		}
	}
	t.Fatalf("no row for %s/%s in %+v", id, k, rs)
	return BulkAgentResult{}
}

// TestStartStopAllAgents: every agent through the one-account use cases; the crypto agent only
// with its lever on; a killed agent and real-money accounts left out unless asked; refusals
// are reported per agent with a readable reason.
func TestStartStopAllAgents(t *testing.T) {
	ae := newAgentEnv(t) // the share agent of ae.a runs
	ae.cryptoReady(t)
	real, err := ae.svc.CreateAccount(ae.ctx, ae.admin, "Live", domain.ModeReal)
	if err != nil {
		t.Fatal(err)
	}

	rs, err := ae.svc.StartAllAgents(ae.ctx, ae.admin, false)
	if err != nil {
		t.Fatal(err)
	}
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentShares); r.Outcome != BulkAlready || r.State != domain.AgentRunning {
		t.Fatalf("share %+v", r)
	}
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentCrypto); r.Outcome != BulkDone || r.State != domain.AgentRunning {
		t.Fatalf("crypto %+v", r)
	}
	for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
		if r := bulkRow(t, rs, real.ID, k); r.Outcome != BulkSkipped || r.Why != msgBulkRealLeftOut {
			t.Fatalf("real %s %+v", k, r)
		}
	}
	if st := ae.svc.agentStateOf(ae.ctx, real.ID, domain.AgentShares); st == domain.AgentRunning {
		t.Fatal("a real agent started without being asked")
	}

	// Real asked for: still every real-money condition (no gate armed here) → refused, with
	// the use case's reason and no internal prefix.
	rs, err = ae.svc.StartAllAgents(ae.ctx, ae.admin, true)
	if err != nil {
		t.Fatal(err)
	}
	r := bulkRow(t, rs, real.ID, domain.AgentShares)
	if r.Outcome != BulkRefused || r.Why == "" || strings.HasPrefix(r.Why, "app.") || strings.Contains(r.Why, "see the log") {
		t.Fatalf("real asked %+v", r)
	}
	if st := ae.svc.agentStateOf(ae.ctx, real.ID, domain.AgentShares); st == domain.AgentRunning {
		t.Fatal("a real agent started without its conditions")
	}

	// Stop all: both agents of the demo account stop; again: already stopped.
	rs, err = ae.svc.StopAllAgents(ae.ctx, ae.admin)
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []domain.AgentKind{domain.AgentShares, domain.AgentCrypto} {
		if r := bulkRow(t, rs, ae.a.ID, k); r.Outcome != BulkDone || r.State != domain.AgentStopped {
			t.Fatalf("stop %s %+v", k, r)
		}
		if st := ae.svc.agentStateOf(ae.ctx, ae.a.ID, k); st != domain.AgentStopped {
			t.Fatalf("%s is %s", k, st)
		}
	}
	rs, _ = ae.svc.StopAllAgents(ae.ctx, ae.admin)
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentShares); r.Outcome != BulkAlready {
		t.Fatalf("stop again %+v", r)
	}
	audited := 0
	for _, e := range ae.store.AuditEntries() {
		if e.Action == "agent.stop" || e.Action == "agent.crypto_stop" {
			audited++
		}
	}
	if audited < 2 {
		t.Fatalf("stops not audited: %d", audited)
	}

	// The crypto lever off: the crypto agent is skipped; a killed crypto agent is left killed.
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, false); err != nil {
		t.Fatal(err)
	}
	rs, _ = ae.svc.StartAllAgents(ae.ctx, ae.admin, false)
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentCrypto); r.Outcome != BulkSkipped || r.Why != msgBulkLeverOff {
		t.Fatalf("lever off %+v", r)
	}
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentShares); r.Outcome != BulkDone {
		t.Fatalf("share restart %+v", r)
	}
	ae.setCryptoAgent(t, domain.AgentKilled)
	rs, _ = ae.svc.StopAllAgents(ae.ctx, ae.admin)
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentCrypto); r.Outcome != BulkSkipped || ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentCrypto) != domain.AgentKilled {
		t.Fatalf("killed %+v", r)
	}
	if _, err := ae.svc.SetCryptoLever(ae.ctx, ae.admin, ae.a.ID, true); err != nil {
		t.Fatal(err)
	}
	rs, _ = ae.svc.StartAllAgents(ae.ctx, ae.admin, false)
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentCrypto); r.Outcome != BulkSkipped || r.Why != msgBulkKilled {
		t.Fatalf("killed start %+v", r)
	}
}

// TestStartAllAgentsNeedsAPerson: an API key may stop all (like a one-account stop) but every
// start is refused (web session only); a viewer changes nothing.
func TestStartAllAgentsNeedsAPerson(t *testing.T) {
	ae := newAgentEnv(t)
	if _, err := ae.svc.StopAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	rs, err := ae.svc.StartAllAgents(ae.ctx, apiKey(ae.admin), false)
	if err != nil {
		t.Fatal(err)
	}
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentShares); r.Outcome != BulkRefused || ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentShares) != domain.AgentStopped {
		t.Fatalf("API key start %+v", r)
	}
	viewer := ae.user(t, "vic", domain.RoleViewer)
	if err := ae.svc.ShareAccount(ae.ctx, ae.admin, ae.a.ID, "vic", domain.AccessView); err != nil {
		t.Fatal(err)
	}
	if _, err := ae.svc.StartAgent(ae.ctx, ae.admin, ae.a.ID); err != nil {
		t.Fatal(err)
	}
	rs, err = ae.svc.StopAllAgents(ae.ctx, viewer)
	if err != nil {
		t.Fatal(err)
	}
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentShares); r.Outcome != BulkRefused || ae.svc.agentStateOf(ae.ctx, ae.a.ID, domain.AgentShares) != domain.AgentRunning {
		t.Fatalf("viewer stop %+v", r)
	}
	rs, err = ae.svc.StopAllAgents(ae.ctx, apiKey(ae.admin))
	if err != nil {
		t.Fatal(err)
	}
	if r := bulkRow(t, rs, ae.a.ID, domain.AgentShares); r.Outcome != BulkDone {
		t.Fatalf("API key stop %+v", r)
	}
}
