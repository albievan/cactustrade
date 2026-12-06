import { useState } from "react";
import { Link } from "react-router-dom";
import { amount, api, type CryptoAgent, type CryptoMissing, type Missing } from "../lib/api";
import { ConfirmDialog } from "./ConfirmDialog";
import { FixButton, fixes } from "./FixButton";
import { ProblemAlert } from "./ProblemAlert";
import { StateSince } from "./StateSince";

const stateBadge: Record<CryptoAgent["state"], string> = {
  running: "text-bg-success", paused: "text-bg-warning", stopped: "text-bg-secondary", killed: "text-bg-danger",
};

// The codes the crypto agent shares with the share agent: their fix is the share agent's (R22).
const shared: Partial<Record<CryptoMissing, Missing>> = {
  account_keys: "account_keys", kill_reset: "kill_reset", trading_budget: "trading_budget", reconcile: "reconcile",
};

// Where each crypto-only fix is.
const cryptoFix: Partial<Record<CryptoMissing, { to: string; label: string; title: string; icon: string }>> = {
  crypto_lever: { to: "/risk", label: "Switch on", title: "Switch crypto trading on (Risk limits)", icon: "bi-toggle-on" },
  crypto_coin: { to: "/crypto-watchlist", label: "Add coins", title: "Add a coin to the crypto watchlist", icon: "bi-plus-lg" },
  crypto_cap: { to: "/risk", label: "Set cap", title: "Set a crypto cap above 0 % (Risk limits)", icon: "bi-percent" },
};

// CryptoAgentCard shows an eToro account's crypto agent (R96, owner's decision D94) with its
// own Start, Pause, Stop, Kill and Reset: it is started, stopped and killed apart from the
// share agent, and its kill closes only crypto. Which control works is the server's decision
// (crypto.controls); what keeps it from starting is the server's list (crypto.missing). The
// kill and the reset ask first, in the page (the reset with the typed phrase). On a real-money
// account (R97 96.19b, D98) the card carries a red REAL MONEY banner and the start asks first;
// whether the start is allowed at all stays the server's (controls.start, every real-money
// condition): realMoney only shows and asks, it never enables anything.
export function CryptoAgentCard({ crypto: c, accountId, realMoney = false, currency, budgetCents, cryptoOpenCents, onChanged, onReconcile, onResetKill }: {
  crypto: CryptoAgent;
  accountId: string;
  realMoney?: boolean; // the account trades real money (display and an extra question only)
  currency?: string;
  budgetCents: number;
  cryptoOpenCents?: number; // the open crypto positions now, from the live view's Crypto row (absent: none or not known)
  onChanged: () => Promise<void>;
  onReconcile?: () => void;
  onResetKill?: () => void;
}) {
  const [busy, setBusy] = useState("");
  const [error, setError] = useState<unknown>(null);
  const [note, setNote] = useState("");
  const [dialog, setDialog] = useState<"" | "kill" | "reset" | "start">("");
  if (!c.available) return null; // Trading 212: no crypto (the crypto watchlist page says why)
  const ctl = c.controls;
  const killed = c.state === "killed" || c.killed;
  const off = !!busy;
  async function act(name: string, f: () => Promise<unknown>, done: string) {
    setBusy(name); setError(null); setNote("");
    try {
      await f();
      setNote(done);
    } catch (e) {
      setError(e);
    } finally {
      setDialog("");
      setBusy("");
      await onChanged();
    }
  }
  const capCents = Math.floor((budgetCents * c.capBp) / 10_000);
  const sharedFix: Partial<Record<Missing, () => void>> = { reconcile: onReconcile, kill_reset: onResetKill };
  return (
    <div className="card mb-4 crypto-agent" aria-label="Crypto agent">
      <div className="card-body">
        <div className="d-flex align-items-start gap-3">
          <div className="d-flex flex-column gap-2 align-self-start">
            <div className="btn-group-vertical btn-group-sm" role="group" aria-label="Crypto agent controls">
              <button className="btn btn-outline-success" aria-label="Start the crypto agent"
                title={ctl.startBlockedReason ? "Cannot start: " + ctl.startBlockedReason : "Start the crypto agent"}
                disabled={off || !ctl.start || killed || c.state === "running"}
                onClick={() => realMoney ? setDialog("start") : void act("start", () => api.startCryptoAgent(accountId), "The crypto agent is running.")}>
                <i className="bi bi-play-fill" />
              </button>
              <button className="btn btn-outline-warning" aria-label="Pause the crypto agent" title="Pause: no new crypto entries, exits continue"
                disabled={off || !ctl.pause || c.state !== "running"}
                onClick={() => void act("pause", () => api.pauseCryptoAgent(accountId), "The crypto agent is paused: no new crypto entries; exits continue.")}>
                <i className="bi bi-pause-fill" />
              </button>
              <button className="btn btn-outline-secondary" aria-label="Stop the crypto agent" title="Stop: no new crypto entries, exits continue"
                disabled={off || !ctl.stop || killed || c.state === "stopped"}
                onClick={() => void act("stop", () => api.stopCryptoAgent(accountId), "The crypto agent is stopped: no new crypto entries; exits continue.")}>
                <i className="bi bi-stop-fill" />
              </button>
            </div>
            <button className="btn btn-danger btn-sm" aria-label="Kill the crypto agent"
              title="Kill the crypto agent: stop crypto entries and close cactusTrade's crypto positions (shares untouched)"
              disabled={busy === "kill" || !ctl.kill} onClick={() => setDialog("kill")}>
              <i className="bi bi-x-octagon-fill" />
            </button>
            {killed && ctl.reset && (
              <button className="btn btn-outline-danger btn-sm" aria-label="Reset the crypto agent" title="Reset the crypto kill (admin)"
                disabled={off} onClick={() => setDialog("reset")}>
                <i className="bi bi-arrow-counterclockwise" />
              </button>
            )}
          </div>
          <div className="flex-grow-1 min-w-0">
            <div className="d-flex flex-wrap align-items-center gap-2 mb-2">
              <h2 className="h5 mb-0"><i className="bi bi-currency-bitcoin me-1" aria-hidden="true" />Crypto agent</h2>
              <span className={"badge text-capitalize " + stateBadge[c.state]}>{c.state}</span>
              <span className={"badge " + (c.lever ? "text-bg-success" : "text-bg-secondary")}>{c.lever ? "crypto lever on" : "crypto lever off"}</span>
              <StateSince state={c.state} since={c.stateSince} />
            </div>
            {realMoney && (
              <div className="alert alert-danger py-2 small mb-2 real-crypto-banner" role="alert">
                <i className="bi bi-exclamation-octagon-fill me-1" aria-hidden="true" /><strong>REAL MONEY.</strong> On this account the
                crypto agent buys coins with real money (the coin itself, long, leverage 1, a stop on every entry), within the crypto
                cap. It trades only while real trading is armed and after a person starts it in this run of cactusTrade.
              </div>
            )}
            {killed && (
              <div className="alert alert-danger py-2 small mb-2" role="alert">
                <strong>Crypto agent killed.</strong> Its crypto positions were closed; the share agent was left alone. An admin must
                reset it (typing the phrase) before it can start.
              </div>
            )}
            {ctl.startBlockedReason && (
              <div className="alert alert-warning py-2 small mb-2" role="status">
                <i className="bi bi-exclamation-triangle me-1" />The crypto agent cannot be started: {ctl.startBlockedReason}.
              </div>
            )}
            {c.missing.length > 0 && (
              <div className="small mb-2" aria-label="Before the crypto agent can start">
                <span className="fw-semibold">Before the crypto agent can start:</span>
                <ul className="mb-0 ps-3">
                  {c.missing.map((m) => {
                    const sh = shared[m.what];
                    const fx = cryptoFix[m.what];
                    return (
                      <li key={m.what} className="d-flex flex-wrap align-items-center gap-2">
                        <span className="text-secondary">{m.text}</span>
                        {m.canFix && sh && fixes[sh] && <FixButton what={sh} accountId={accountId} onFix={sharedFix[sh]} disabled={off} />}
                        {m.canFix && fx && (
                          <Link className="btn btn-sm btn-outline-primary py-0 text-nowrap fix-button" to={fx.to} title={fx.title} aria-label={`${fx.label}: ${fx.title}`}>
                            <i className={`bi ${fx.icon} me-1`} aria-hidden="true" />{fx.label}
                          </Link>
                        )}
                        {m.canFix && m.what === "crypto_killed" && ctl.reset && (
                          <button type="button" className="btn btn-sm btn-outline-primary py-0 text-nowrap fix-button" disabled={off}
                            onClick={() => setDialog("reset")}>Reset</button>
                        )}
                      </li>
                    );
                  })}
                </ul>
              </div>
            )}
            <ProblemAlert error={error} accountId={accountId} className="py-2 small mb-2" />
            {note && <div className="alert alert-success py-2 small mb-2" role="status">{note}</div>}
            <div className="row g-2 small">
              <div className="col-sm-6 col-xl-4">
                <div className="text-secondary">Crypto cap</div>
                <div aria-label="Crypto cap use">
                  {c.capBp > 0 ? (
                    <>
                      {c.capBp / 100} % of the trading budget ({amount(capCents, currency)})
                      {cryptoOpenCents !== undefined && <div className="text-secondary">in crypto now: {amount(cryptoOpenCents, currency)}</div>}
                    </>
                  ) : <span className="text-secondary">0 %: no crypto</span>}
                </div>
              </div>
              <div className="col-sm-6 col-xl-4">
                <div className="text-secondary">Coins / open / pending</div>
                <div>{c.coins < 0 ? "?" : c.coins} / {c.openPositions} / {c.pendingOrders}</div>
              </div>
              <div className="col-sm-6 col-xl-4">
                <div className="text-secondary">Learning</div>
                <div>{c.learning}</div>
              </div>
            </div>
            {c.lastRound?.skipped && <p className="small text-secondary mt-2 mb-0">Latest crypto round: {c.lastRound.skipped}</p>}
            <p className="small text-secondary mt-2 mb-0">
              Long only, the coin itself at leverage 1, a stop on every entry (at least eToro's minimum below the entry); entries
              01:00–22:00 UTC every day, and the share rules before 22:00 UTC (a coin at no loss is closed; one at a loss is kept
              with its stop unless the long-exit lever says otherwise). On a real-money account it needs everything a real
              entry needs as well (the owner's consent, real trading armed, a crypto cap of at most 20 %).
            </p>
          </div>
        </div>
      </div>
      {dialog === "start" && <CryptoRealStartDialog busy={busy === "start"} onCancel={() => setDialog("")}
        onConfirm={() => act("start", () => api.startCryptoAgent(accountId), "The crypto agent is running on real money.")} />}
      {dialog === "kill" && <CryptoKillDialog busy={busy === "kill"} onCancel={() => setDialog("")}
        onConfirm={(reason) => act("kill", () => api.killCryptoAgent(reason, accountId), "Crypto agent killed: crypto entries stopped; cactusTrade's crypto positions are being closed.")} />}
      {dialog === "reset" && <CryptoResetDialog phrase={c.resetPhrase} busy={busy === "reset"} onCancel={() => setDialog("")}
        onConfirm={(phrase) => act("reset", () => api.resetCryptoKill(phrase, accountId), "Crypto kill reset: the crypto agent is stopped.")} />}
    </div>
  );
}

function CryptoRealStartDialog({ busy, onCancel, onConfirm }: { busy: boolean; onCancel: () => void; onConfirm: () => Promise<unknown> }) {
  return (
    <ConfirmDialog title="Start the crypto agent with real money?" confirmLabel="Start with real money" busyLabel="Starting…"
      icon="currency-bitcoin" busy={busy} onCancel={onCancel} onConfirm={onConfirm}>
      <p><strong>REAL MONEY.</strong> The crypto agent will buy coins on this real-money account: the coin itself, long only,
        leverage 1, each entry with a stop, all crypto together within the crypto cap.</p>
      <p className="mb-0">Crypto prices move a lot; a stop can fill well below its price. The crypto kill stops it and closes only
        cactusTrade's crypto positions.</p>
    </ConfirmDialog>
  );
}

function CryptoKillDialog({ busy, onCancel, onConfirm }: { busy: boolean; onCancel: () => void; onConfirm: (reason: string) => Promise<unknown> }) {
  const [reason, setReason] = useState("");
  return (
    <ConfirmDialog title="Kill the crypto agent?" confirmLabel="Kill crypto now" busyLabel="Killing…" icon="x-octagon-fill" busy={busy}
      onCancel={onCancel} onConfirm={() => onConfirm(reason)}>
      <p>New crypto entries stop at once. cactusTrade cancels its pending crypto orders and closes every crypto position
        <strong> it</strong> opened. The share agent, its positions and the account's kill switch are left alone.</p>
      <p className="mb-3">Only an admin can reset the crypto agent afterwards.</p>
      <label className="form-label" htmlFor="crypto-kill-reason">Reason (optional)</label>
      <input id="crypto-kill-reason" className="form-control" maxLength={500} value={reason} onChange={(e) => setReason(e.target.value)} />
    </ConfirmDialog>
  );
}

function CryptoResetDialog({ phrase, busy, onCancel, onConfirm }: { phrase: string; busy: boolean; onCancel: () => void; onConfirm: (phrase: string) => Promise<unknown> }) {
  const [typed, setTyped] = useState("");
  return (
    <ConfirmDialog title="Reset the crypto agent?" confirmLabel="Reset" busyLabel="Resetting…" busy={busy}
      confirmDisabled={typed.trim() !== phrase} onCancel={onCancel} onConfirm={() => onConfirm(typed)}>
      <p>The crypto agent comes back <strong>stopped</strong>. The account's kill switch and the share agent are not touched.</p>
      <label className="form-label" htmlFor="crypto-reset-phrase">Type <code>{phrase}</code> to confirm</label>
      <input id="crypto-reset-phrase" className="form-control" autoComplete="off" value={typed} onChange={(e) => setTyped(e.target.value)} />
    </ConfirmDialog>
  );
}
