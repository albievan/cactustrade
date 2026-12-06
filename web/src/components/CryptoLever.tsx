import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, type CryptoLever as Lever } from "../lib/api";
import { ProblemAlert } from "./ProblemAlert";

// The crypto lever (R96, owner's decision D92): crypto trading on this eToro account on or
// off. The server decides who may switch it (the account's owner, in a web session) and
// applies it (off stops a running crypto agent); this only shows it and sends the choice.
// Crypto is traded only when the lever is on AND the crypto watchlist has at least one coin.
export function CryptoLever({ reloadKey }: { reloadKey: string }) {
  const [v, setV] = useState<Lever | null>(null);
  const [coins, setCoins] = useState<number | null>(null);
  const [error, setError] = useState<unknown>(null);
  const [busy, setBusy] = useState(false);
  useEffect(() => {
    api.cryptoLever().then(setV).catch(() => setV(null));
    api.cryptoWatchlist().then((ws) => setCoins(ws.length)).catch(() => setCoins(null));
  }, [reloadKey]);
  if (!v) return null;
  const choose = async (on: boolean) => {
    if (on === v.on) return;
    setBusy(true);
    setError(null);
    try {
      setV(await api.setCryptoLever(on));
    } catch (e) {
      setError(e);
    } finally {
      setBusy(false);
    }
  };
  const disabled = busy || !v.canEdit;
  return (
    <div className="card mb-4" aria-labelledby="crypto-lever-heading"><div className="card-body">
      <h2 className="h5" id="crypto-lever-heading">Crypto trading</h2>
      <p className="small text-secondary">
        Crypto is traded on this account only when <strong>both</strong> hold: this lever is on, and the{" "}
        <Link to="/crypto-watchlist">crypto watchlist</Link> has at least one coin
        {coins !== null && <> (it has <strong>{coins}</strong> now)</>}. The crypto cap below limits how much of the trading budget
        crypto may use; the crypto agent is started on the dashboard. On a real-money account crypto also needs every real-money
        condition: the owner's consent, the armed real-money gate, real trading switched on, and the crypto agent started by a person.
      </p>
      <div className="d-flex flex-wrap gap-3" role="radiogroup" aria-label="Crypto trading">
        <label className="form-check">
          <input className="form-check-input" type="radio" name="crypto-lever" checked={v.on} disabled={disabled}
            onChange={() => void choose(true)} />
          <span className="form-check-label"><strong>On</strong>: the crypto agent may be started.</span>
        </label>
        <label className="form-check">
          <input className="form-check-input" type="radio" name="crypto-lever" checked={!v.on} disabled={disabled}
            onChange={() => void choose(false)} />
          <span className="form-check-label"><strong>Off</strong>: no crypto entries; a running crypto agent is stopped (default).</span>
        </label>
      </div>
      {!v.canEdit && v.editBlockedReason && <p className="small text-secondary mt-2 mb-0">{v.editBlockedReason}</p>}
      <p className="small text-secondary mt-2 mb-0">
        Can be switched at any time. Off never closes a crypto position by itself: open ones are still closed by the usual exit
        rules, and the crypto agent's kill closes them at once.
      </p>
      <ProblemAlert error={error} />
    </div></div>
  );
}
