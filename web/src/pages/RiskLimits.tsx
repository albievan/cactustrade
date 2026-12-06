import { useCallback, useEffect, useState, type FormEvent } from "react";
import { amount, api, currencyDecimals, type AgentCard, type RiskLimits as Limits, type RiskLimitsView } from "../lib/api";
import { useMode, useRefreshMode } from "../lib/mode";
import { NeedAccount } from "../components/NeedAccount";
import { InfoCard } from "../components/InfoCard";
import { ProblemAlert } from "../components/ProblemAlert";
import { AgentCardView, type AgentAction } from "../components/AgentCards";
import { ForceCloseDialog, forceCloseNote } from "../components/ForceCloseDialog";
import { RiskPresets } from "../components/RiskPresets";
import { AgentStylePanel } from "../components/AgentStylePanel";
import { LongExitLever } from "../components/LongExitLever";
import { CryptoLever } from "../components/CryptoLever";
import { TradeMinimums } from "../components/TradeMinimums";

// The owner's limits. The risk engine enforces them on every entry; they can be changed only
// while the agent is stopped, and every change is audited. Whether the caller may change them
// now comes from the server (canEdit, editBlockedReason); this page only shows it.
//
// Above the form, one card per eToro account (R23) stops, pauses and starts its agent without
// leaving the page; which buttons work is the server's decision (card.controls). The page
// remembers, in its own state only, which agents it stopped while they were running, and
// offers to start the current one again after its limits were saved.
//
// R28: the presets above the form set every limit but the budget in one click, and the
// agent's aggressiveness and autonomy have their own card; the server applies every rule.
export function RiskLimits() {
  const status = useMode();
  const refreshMode = useRefreshMode();
  const [l, setL] = useState<Limits | null>(null);
  const [edit, setEdit] = useState<{ canEdit: boolean; reason?: string }>({ canEdit: false });
  const [budget, setBudget] = useState("");
  const [minOrder, setMinOrder] = useState(""); // Trading 212: the minimum order value, in the account's currency
  // The account's platform and currency, and whether the fractional switch may be turned on (R45.11).
  const [meta, setMeta] = useState<{ platform?: string; currency: string; fractionsVerified: boolean }>({ currency: "USD", fractionsVerified: false });
  const [error, setError] = useState<unknown>(null);
  const [saved, setSaved] = useState(false);
  const [edited, setEdited] = useState(false); // the form was changed by hand since it was loaded or saved
  const [preset, setPreset] = useState<RiskLimitsView["preset"] | undefined>(undefined); // the server's match
  const [cards, setCards] = useState<AgentCard[] | null>(null);
  const [cardError, setCardError] = useState<unknown>(null);
  const [cardNote, setCardNote] = useState("");
  const [busy, setBusy] = useState("");
  const [stoppedHere, setStoppedHere] = useState<string[]>([]); // accounts whose running agent this page stopped
  const [forceClose, setForceClose] = useState<{ accountId?: string; all?: boolean } | null>(null);
  const accountId = status?.account?.id;
  const agentState = status?.agentState; // a change of state may change canEdit: fetch again
  const loadLimits = useCallback(() => {
    api.riskLimits().then((v) => {
      const x = limitsOf(v);
      setL(x); setEdit({ canEdit: v.canEdit, reason: v.editBlockedReason }); setEdited(false); setPreset(v.preset);
      const m = { platform: v.platform, currency: v.currency || "USD", fractionsVerified: v.fractionsVerified === true };
      setMeta(m);
      setBudget(toUnits(x.tradingBudgetCents, m.currency));
      setMinOrder(toUnits(x.minOrderValueCents ?? 0, m.currency));
    }).catch(setError);
  }, []);
  useEffect(() => {
    if (accountId) loadLimits();
  }, [accountId, agentState, loadLimits]);
  const loadCards = useCallback(async () => {
    try {
      setCards(await api.agents());
    } catch (e) {
      setCardError(e);
    }
  }, []);
  useEffect(() => { if (accountId) void loadCards(); }, [loadCards, accountId, agentState]);

  async function act(card: AgentCard, action: AgentAction) {
    const id = card.account.id;
    if (action === "forceClose") {
      setForceClose({ accountId: id });
      return;
    }
    setBusy(id); setCardError(null); setCardNote("");
    try {
      const run = { start: api.startAgent, pause: api.pauseAgent, stop: api.stopAgent }[action];
      const st = await run(id);
      if (action === "stop" && card.state === "running") setStoppedHere((s) => (s.includes(id) ? s : [...s, id]));
      if (action === "start") setStoppedHere((s) => s.filter((x) => x !== id));
      setCardNote(`${card.account.name}: the agent is ${st.state}.`);
    } catch (e) {
      setCardError(e);
    } finally {
      setBusy("");
      await loadCards();
      await refreshMode();
    }
  }
  async function switchTo(id: string) {
    setBusy(id); setCardError(null); setCardNote(""); setSaved(false);
    try {
      await api.setCurrentAccount(id);
      await refreshMode(); // the limits below follow the new current account
    } catch (e) {
      setCardError(e);
    } finally {
      setBusy("");
    }
  }

  if (status && !status.account) return <><h1 className="h3">Risk limits</h1><NeedAccount /></>;
  const current = cards?.find((c) => c.current);
  const canForceCloseAll = (cards ?? []).filter((c) => c.controls.forceClose).length > 1;
  const agents = (
    <section className="mb-4" aria-labelledby="agents-heading">
      <div className="d-flex align-items-center gap-2 mb-2">
        <h2 className="h5 mb-0" id="agents-heading">Agents</h2>
        {canForceCloseAll && (
          <button type="button" className="btn btn-sm btn-outline-danger ms-auto" disabled={!!busy}
            title="Force close every demo account you can trade (admin, password)" onClick={() => setForceClose({ all: true })}>
            <i className="bi bi-door-closed me-1" />Force close all
          </button>
        )}
      </div>
      <p className="small text-secondary">Stop an agent to change its limits, then start it again. Click an account's name to edit its limits.</p>
      <ProblemAlert error={cardError} className="py-2 small" />
      {cardNote && <div className="alert alert-success py-2 small" role="status">{cardNote}</div>}
      {cards && (
        <div className="row row-cols-1 row-cols-md-2 row-cols-xxl-3 g-3">
          {cards.map((c) => (
            <AgentCardView key={c.account.id} card={c} busy={busy === c.account.id}
              onAction={(a) => void act(c, a)} onSwitch={() => void switchTo(c.account.id)} />
          ))}
        </div>
      )}
      {forceClose && (
        <ForceCloseDialog accountId={forceClose.accountId} all={forceClose.all} onCancel={() => setForceClose(null)}
          onDone={async (reports) => {
            setForceClose(null); setCardError(null); setCardNote("Force close: " + forceCloseNote(reports));
            await loadCards();
            await refreshMode();
          }} />
      )}
    </section>
  );
  if (!l) return <><h1 className="h3">Risk limits</h1>{agents}<ProblemAlert error={error} /></>;
  const editable = edit.canEdit;
  const num = (k: keyof Limits) => (e: React.ChangeEvent<HTMLInputElement>) => { setL({ ...l, [k]: Number(e.target.value) }); setEdited(true); };
  async function save(e: FormEvent) {
    e.preventDefault();
    if (!l) return;
    setError(""); setSaved(false);
    try {
      const t212 = meta.platform === "trading212";
      const v = await api.setRiskLimits({
        ...l, tradingBudgetCents: toMinor(budget, meta.currency),
        // Trading 212: long only (no short fields), a required minimum order value, the fractional switch
        maxShortBp: t212 ? 0 : l.maxShortBp,
        maxCryptoBp: t212 ? undefined : l.maxCryptoBp, // R96: no crypto on Trading 212 (absent = 0)
        minOrderValueCents: t212 ? toMinor(minOrder, meta.currency) : undefined,
        t212Fractional: t212 ? l.t212Fractional === true : undefined,
      });
      const next = limitsOf(v);
      setL(next); setPreset(v.preset); setSaved(true); setEdited(false);
    } catch (err) {
      setError(err);
    }
  }
  const startAgain = saved && current && accountId && stoppedHere.includes(accountId);
  const t212 = meta.platform === "trading212";
  const cur = meta.currency;
  const step = (1 / 10 ** currencyDecimals(cur)).toString();
  const field = (k: NumKey, label: string, help: string, unit: string) => (
    <div className="col-md-6 col-xl-4">
      <label className="form-label fw-semibold" htmlFor={k}>{label}</label>
      <div className="input-group">
        <input id={k} type="number" className="form-control" value={l[k] ?? 0} onChange={num(k)} disabled={!editable} required />
        <span className="input-group-text">{unit}</span>
      </div>
      <div className="form-text">{help}</div>
    </div>
  );
  return (
    <>
      <h1 className="h3">Risk limits</h1>
      {t212 ? (
        <p className="text-secondary">
          Enforced by the risk engine on every order, in {cur} (the Trading 212 account's currency). Long only: the real share at
          leverage 1, protected by a sell stop at Trading 212 — fixed in the code. A buy at no loss is sold before the close; one at a
          loss is kept with its sell stop until it is back to no loss, or sold anyway — your choice below (D84, D85). Practice accounts only.
        </p>
      ) : (
        <p className="text-secondary">
          Enforced by the risk engine on every order, in US dollars (the eToro account currency). Leverage is always 1;
          longs buy the real share, shorts are CFDs with a mandatory stop, and no short is held overnight — fixed in the code.
          A long at no loss is closed before the close; one at a loss is kept with its stop until it is back to no loss, or
          closed anyway — your choice below (D84, D85).
        </p>
      )}
      {agents}
      <AgentStylePanel reloadKey={`${accountId}-${agentState}`} longOnly={t212} />
      <LongExitLever reloadKey={accountId ?? ""} />
      {/* R96 (D92): crypto is eToro only; on Trading 212 there is no lever */}
      {!t212 && <CryptoLever reloadKey={`${accountId}-${agentState}`} />}
      <h2 className="h5">Limits</h2>
      {status?.account && <p className="small">Account: <strong>{status.account.name}</strong> ({status.account.mode}).</p>}
      <InfoCard id="risk-states" title="When the limits can change">
        <p>The limits are locked while the agent could act on them. They can be changed only while it is <strong>stopped</strong>.</p>
        <ul className="mb-0">
          <li><strong>Running</strong>: the agent looks for entries at every 5-minute bar close.</li>
          <li><strong>Paused</strong>: no new entries, but the agent is not stopped: the limits stay locked and it can be started
            again as it was. Positions due are still closed before the close.</li>
          <li><strong>Stopped</strong>: no new entries; positions due are still closed. The limits can be changed.</li>
          <li><strong>Killed</strong>: the kill switch is on (by hand, or because equity fell by the drawdown limit). No entries;
            cactusTrade closed its own positions. An admin must reset it on the dashboard — the agent then comes back stopped,
            and the limits can be changed.</li>
        </ul>
      </InfoCard>
      {!editable && edit.reason && <div className="alert alert-info" role="status"><i className="bi bi-lock-fill me-1" />{edit.reason}.</div>}
      <ProblemAlert error={error} />
      {saved && (
        <div className="alert alert-success d-flex flex-wrap align-items-center gap-2" role="status">
          <span className="flex-grow-1">Saved and audited.</span>
          {startAgain && current && (
            <button type="button" className="btn btn-sm btn-success" disabled={!!busy || !current.controls.start}
              title={current.controls.startBlockedReason ? "Cannot start: " + current.controls.startBlockedReason : "Start the agent with the new limits"}
              onClick={() => void act(current, "start")}>
              <i className="bi bi-play-fill me-1" />Start the agent again
            </button>
          )}
        </div>
      )}
      {!t212 && <TradeMinimums reloadKey={`${accountId}-${agentState}`} onApproved={() => { loadLimits(); setSaved(true); }} />}
      {/* D97: the presets serve Trading 212 too (no shorts, no crypto there) */}
      <RiskPresets canEdit={editable} edited={edited} current={preset} longOnly={t212} reloadKey={`${accountId}-${agentState}`} onApplied={(v) => {
        const next = limitsOf(v);
        setL(next); setPreset(v.preset); setBudget(toUnits(next.tradingBudgetCents, cur)); setEdited(false); setSaved(true); setError(null);
      }} />
      <form onSubmit={save} className="card"><div className="card-body row g-4">
        <div className="col-md-6 col-xl-4">
          <label className="form-label fw-semibold" htmlFor="budget">Trading budget</label>
          <div className="input-group">
            <span className="input-group-text">{cur}</span>
            <input id="budget" type="number" step={step} min="0" className="form-control" value={budget} onChange={(e) => setBudget(e.target.value)} disabled={!editable} required />
          </div>
          <div className="form-text">The most the agent may have invested at once ({amount(l.tradingBudgetCents, cur)} now). Never more than the account equity. 0 = no trading.</div>
        </div>
        {t212 && (
          <div className="col-md-6 col-xl-4">
            <label className="form-label fw-semibold" htmlFor="minOrder">Minimum order value</label>
            <div className="input-group">
              <span className="input-group-text">{cur}</span>
              <input id="minOrder" type="number" step={step} min="0" className="form-control" value={minOrder}
                onChange={(e) => { setMinOrder(e.target.value); setEdited(true); }} disabled={!editable} required />
            </div>
            <div className="form-text">Required on Trading 212 (it documents no minimum): no buy below this value, and at most the budget.</div>
          </div>
        )}
        {t212 && (
          <div className="col-md-6 col-xl-4">
            <div className="form-check form-switch mt-4">
              <input id="t212Fractional" className="form-check-input" type="checkbox" role="switch" checked={l.t212Fractional === true}
                disabled={!editable || !meta.fractionsVerified} onChange={(e) => { setL({ ...l, t212Fractional: e.target.checked }); setEdited(true); }} />
              <label className="form-check-label fw-semibold" htmlFor="t212Fractional">Fractional shares</label>
            </div>
            <div className="form-text">
              {meta.fractionsVerified
                ? "Buy parts of a share. Off: whole shares only."
                : <><i className="bi bi-lock-fill me-1" />Locked: whole shares only until fractions and stops on fractions are verified on a practice account.</>}
            </div>
          </div>
        )}
        {field("dailyLossBp", "Daily loss limit", "No new entries once equity is this far below the start of the day (100 bp = 1 %).", "bp")}
        {field("drawdownBp", "Drawdown kill switch", "Close everything and stop at this fall from the high-water mark; an admin must reset it.", "bp")}
        {field("maxPositionBp", "Largest position", "As a share of equity; 0 = no cap.", "bp")}
        {field("maxOpenPositions", "Open positions", "Positions plus pending orders (at most 15, so the kill switch can close them all within eToro's limit).", "max")}
        {field("noEntryBeforeCloseMinutes", "No entries before the close", "Minutes before the session ends.", "min")}
        {field("flattenBeforeCloseMinutes", "Close before the close", "Minutes before the session ends: every short, and every long at no loss (a long at a loss is kept with its stop unless set below, D84).", "min")}
        {field("maxPortfolioAgeSeconds", "Freshest cash figure", "The available cash must be at most this old when an order is sized.", "s")}
        {field("maxQuoteAgeSeconds", "Freshest price", "The entry price must be at most this old.", "s")}
        {!t212 && (
          <div className="col-md-6 col-xl-4">
            <label className="form-label fw-semibold" htmlFor="maxCryptoPct">Crypto cap</label>
            <div className="input-group">
              <input id="maxCryptoPct" type="number" step="0.01" min="0" className="form-control" value={(l.maxCryptoBp ?? 0) / 100}
                onChange={(e) => { setL({ ...l, maxCryptoBp: Math.round(Number(e.target.value) * 100) }); setEdited(true); }} disabled={!editable} required />
              <span className="input-group-text">%</span>
            </div>
            <div className="form-text">All crypto together (open and pending, the coin itself at leverage 1, long only) as a share of the
              trading budget. 0 = no crypto. Crypto also needs the crypto lever on and a coin on the crypto watchlist (D92, D93).</div>
          </div>
        )}
        {!t212 && field("maxShortBp", "Short selling", "All shorts together (CFDs at leverage 1, each with a stop above the entry) as a share of the trading budget. 0 = no shorts; at most 2500 bp = 25 %.", "bp")}
        {editable && <div className="col-12"><button className="btn btn-success">Save limits</button></div>}
      </div></form>
    </>
  );
}

// limitsOf is the limits alone, as the PUT takes them (the server's view adds canEdit,
// editBlockedReason and the matching preset, which the PUT refuses).
function limitsOf(v: Limits): Limits {
  return {
    tradingBudgetCents: v.tradingBudgetCents, dailyLossBp: v.dailyLossBp, drawdownBp: v.drawdownBp, maxPositionBp: v.maxPositionBp,
    maxOpenPositions: v.maxOpenPositions, noEntryBeforeCloseMinutes: v.noEntryBeforeCloseMinutes,
    flattenBeforeCloseMinutes: v.flattenBeforeCloseMinutes, maxPortfolioAgeSeconds: v.maxPortfolioAgeSeconds,
    maxQuoteAgeSeconds: v.maxQuoteAgeSeconds, maxShortBp: v.maxShortBp, maxCryptoBp: v.maxCryptoBp,
    minOrderValueCents: v.minOrderValueCents, t212Fractional: v.t212Fractional,
  };
}

// toUnits shows minor units in the currency's units, e.g. (123456, "GBP") → "1234.56".
function toUnits(minor: number, currency: string): string {
  const d = currencyDecimals(currency);
  return (minor / 10 ** d).toFixed(d);
}

// toMinor reads a typed amount back into minor units.
function toMinor(units: string, currency: string): number {
  return Math.round(Number(units) * 10 ** currencyDecimals(currency));
}

// NumKey is a numeric limit (every limit but the Trading 212 fractional switch).
type NumKey = Exclude<keyof Limits, "t212Fractional" | "maxCryptoBp">;
