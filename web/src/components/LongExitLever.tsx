import { useEffect, useState } from "react";
import { api, type LongExitPolicy } from "../lib/api";
import { ProblemAlert } from "./ProblemAlert";

// The long-exit lever (D85): what happens to an eToro long that is at a loss at the flatten
// time. The server decides who may change it and applies it; this only shows it and sends
// the choice. A long at no loss is always closed before the close.
export function LongExitLever({ reloadKey }: { reloadKey: string }) {
  const [v, setV] = useState<LongExitPolicy | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api.longExits().then(setV).catch(() => setV(null));
  }, [reloadKey]);
  if (!v) return null;
  const choose = async (closeAtLoss: boolean) => {
    if (closeAtLoss === v.closeAtLoss) return;
    setBusy(true);
    setError(null);
    try {
      setV(await api.setLongExits(closeAtLoss));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const disabled = busy || !v.canEdit;
  return (
    <div className="card mb-4"><div className="card-body">
      <h2 className="h5">Longs at a loss at the close</h2>
      <p className="small text-secondary">
        A long at no loss (break-even or better) is always closed before its market closes. For a long that is at a loss then:
      </p>
      <div className="d-flex flex-column gap-2" role="radiogroup" aria-label="Longs at a loss at the close">
        <label className="form-check">
          <input className="form-check-input" type="radio" name="long-exit" checked={!v.closeAtLoss} disabled={disabled}
            onChange={() => void choose(false)} />
          <span className="form-check-label"><strong>Keep it open</strong> with its stop-loss past the close, and close it as soon
            as it is back to no loss while its market trades (default).</span>
        </label>
        <label className="form-check">
          <input className="form-check-input" type="radio" name="long-exit" checked={v.closeAtLoss} disabled={disabled}
            onChange={() => void choose(true)} />
          <span className="form-check-label"><strong>Close it anyway</strong> before the close, even at a loss (nothing is held
            overnight).</span>
        </label>
      </div>
      {!v.canEdit && v.editBlockedReason && <p className="small text-secondary mt-2 mb-0">{v.editBlockedReason}</p>}
      <p className="small text-secondary mt-2 mb-0">
        Can be changed at any time, also while the agent runs. A held long keeps its stop, a position slot and part of the
        trading budget; a price gap at the next open can fill its stop below its level. The kill switch closes every position.
      </p>
      <ProblemAlert error={error} />
    </div></div>
  );
}
