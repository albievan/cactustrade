import { useCallback, useEffect, useState } from "react";
import { amount, api, errorText, type OwnershipHold, type OwnershipHolds as Holds } from "../lib/api";
import { dateTime } from "../lib/format";
import { ConfirmDialog } from "./ConfirmDialog";
import { ProblemAlert } from "./ProblemAlert";

// The ownership holds card (PLAN R97 97.11, owner's decisions D96, D99). cactusTrade never
// touches a position it did not open: what it cannot prove is held here for a person, and on
// Trading 212 (shares pooled per ticker) it shows how many shares the holder keeps. The server
// decides who may resolve a hold and what follows; this only shows it and sends the choice.
// Nothing is shown while there is nothing to show.
export function OwnershipHolds({ reloadKey }: { reloadKey?: string }) {
  const [v, setV] = useState<Holds | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [asking, setAsking] = useState<{ hold: OwnershipHold; resolution: "ours" | "holder" } | null>(null);
  const load = useCallback(() => {
    api.ownershipHolds().then(setV).catch(setError);
  }, []);
  useEffect(() => { load(); }, [load, reloadKey]);
  if (!v) return <ProblemAlert error={error} />;
  const ledgers = v.ledgers ?? [];
  if (v.holds.length === 0 && ledgers.length === 0) return null;
  const open = v.holds.filter((h) => h.resolution === "open");
  return (
    <div className="card mb-4" aria-labelledby="ownership-holds-heading"><div className="card-body">
      <h2 className="h5" id="ownership-holds-heading">Ownership holds</h2>
      <p className="small text-secondary">
        cactusTrade never touches a position it did not open (D96). One that an order of cactusTrade's may have opened, but that
        it cannot prove, is held here: never adopted, closed or changed, and new entries wait (on eToro on the whole account,
        on Trading 212 in that ticker) until a person says whose it is. Exits of cactusTrade's proven positions go on.
      </p>
      {open.length > 0 && (
        <div className="alert alert-warning py-2 small" role="status">
          <i className="bi bi-exclamation-triangle me-1" />{open.length === 1 ? "One hold is open" : `${open.length} holds are open`}: check the
          account at the broker, then say whose it is. While a hold is open, a short under it is still closed before its session
          ends and by the kill switch (owner's decision D99: no short overnight); a long under it is never touched.
        </div>
      )}
      {v.holds.length > 0 && (
        <div className="table-responsive">
          <table className="table table-sm align-middle small">
            <thead>
              <tr><th>Held</th><th>Why</th><th>Since</th><th>Whose</th>{v.canResolve && open.length > 0 && <th />}</tr>
            </thead>
            <tbody>
              {v.holds.map((h) => (
                <tr key={`${h.positionId}-${h.ticker}`}>
                  <td>{subject(h)}</td>
                  <td>{h.reason}</td>
                  <td className="text-nowrap">{dateTime(h.createdAt)}</td>
                  <td>{whose(h)}</td>
                  {v.canResolve && open.length > 0 && (
                    <td className="text-nowrap text-end">
                      {h.resolution === "open" && (
                        <>
                          <button type="button" className="btn btn-sm btn-outline-primary me-1" onClick={() => setAsking({ hold: h, resolution: "ours" })}>
                            cactusTrade's
                          </button>
                          <button type="button" className="btn btn-sm btn-outline-secondary" onClick={() => setAsking({ hold: h, resolution: "holder" })}>
                            The holder's
                          </button>
                        </>
                      )}
                    </td>
                  )}
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      )}
      {!v.canResolve && open.length > 0 && v.resolveBlockedReason && <p className="small text-secondary">{v.resolveBlockedReason}</p>}
      {ledgers.length > 0 && (
        <>
          <h3 className="h6 mt-3">Shared tickers on Trading 212</h3>
          <p className="small text-secondary">
            Trading 212 keeps one position per ticker, so cactusTrade counts the holder's shares: a hand buy is the holder's, a hand
            sale counts against cactusTrade's shares first. cactusTrade sells and stops only what is left of its own.
          </p>
          <div className="table-responsive">
            <table className="table table-sm align-middle small">
              <thead><tr><th>Ticker</th><th className="text-end">Holder keeps</th><th className="text-end">cactusTrade's</th><th className="text-end">Trading 212 holds</th><th>Counted</th></tr></thead>
              <tbody>
                {ledgers.map((l) => (
                  <tr key={l.ticker}>
                    <td>{l.symbol ? `${l.symbol} (${l.ticker})` : l.ticker}</td>
                    <td className="text-end" aria-label={`holder keeps ${l.holderShares}`}>{l.holderShares}</td>
                    <td className="text-end">{l.oursShares}</td>
                    <td className="text-end">{l.quantity}</td>
                    <td className="text-nowrap">{dateTime(l.updatedAt)}</td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
        </>
      )}
      <ProblemAlert error={error} />
      {asking && (
        <ResolveHold hold={asking.hold} resolution={asking.resolution} onCancel={() => setAsking(null)}
          onDone={() => { setAsking(null); load(); }} />
      )}
    </div></div>
  );
}

// subject names a held position or ticker for people.
function subject(h: OwnershipHold): string {
  if (h.platform === "trading212") return `${h.ticker} (Trading 212)`;
  const what = [h.symbol ?? `instrument ${h.instrumentId ?? "?"}`, h.direction, h.amountCents !== undefined ? amount(h.amountCents, "USD") : ""];
  return `Position ${h.positionId}: ${what.filter(Boolean).join(", ")}`;
}

function whose(h: OwnershipHold): string {
  switch (h.resolution) {
    case "ours":
      return `cactusTrade's (${h.resolvedBy ?? "?"}${h.resolvedAt ? ", " + dateTime(h.resolvedAt) : ""})`;
    case "holder":
      return `The holder's, never touched (${h.resolvedBy ?? "?"}${h.resolvedAt ? ", " + dateTime(h.resolvedAt) : ""})`;
  }
  return "Open: entries wait";
}

// ResolveHold asks before a person says whose a held position or ticker is, and says what follows.
function ResolveHold({ hold: h, resolution, onCancel, onDone }: {
  hold: OwnershipHold; resolution: "ours" | "holder"; onCancel: () => void; onDone: () => void;
}) {
  const [error, setError] = useState("");
  const t212 = h.platform === "trading212";
  const confirm = async () => {
    setError("");
    try {
      await api.resolveOwnershipHold(t212 ? { ticker: h.ticker, resolution } : { positionId: h.positionId, resolution });
      onDone();
    } catch (e) {
      setError(errorText(e));
    }
  };
  const ours = resolution === "ours";
  return (
    <ConfirmDialog title={`${subject(h)}: ${ours ? "cactusTrade's" : "the holder's"}?`} confirmLabel={ours ? "It is cactusTrade's" : "It is the holder's"}
      busyLabel="Saving…" variant="warning" icon="person-check" onCancel={onCancel} onConfirm={confirm}>
      <p className="small">Check the account at the broker first. This is decided once: it cannot be changed afterwards.</p>
      {ours && !t212 && (
        <p className="small mb-0">From now on cactusTrade manages and closes it like any position of its own. A position that is not a real share
          long or a CFD short at leverage 1, or a crypto position while the crypto agent is killed, <strong>is closed at once</strong>.</p>
      )}
      {!ours && !t212 && (
        <p className="small mb-0">cactusTrade never touches it again. <strong>A short resolved as the holder's stays open with the holder, also
          overnight</strong>: cactusTrade no longer closes it before the session ends.</p>
      )}
      {ours && t212 && (
        <p className="small mb-0">cactusTrade goes on trading {h.ticker}. Its next reading counts a hand sale against cactusTrade's shares first; if
          that leaves none of them, its position there is released (nothing is sold).</p>
      )}
      {!ours && t212 && (
        <p className="small mb-0">The whole of {h.ticker} is the holder's from now on: cactusTrade cancels its own stops there, sells nothing,
          records its position there as released and never trades {h.ticker} again.</p>
      )}
      {error && <div className="alert alert-danger py-1 small mt-2 mb-0" role="alert">{error}</div>}
    </ConfirmDialog>
  );
}
