import { useCallback, useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, type MarketSession } from "../lib/api";

const POLL_MS = 60_000;

// Short names for the header; the title says which exchanges a market covers.
const SHORT: Record<string, string> = { LSE: "LSE", NYSE: "NYSE", ASX: "ASX" };
const LONG: Record<string, string> = { LSE: "London (LSE)", NYSE: "New York (NYSE and NASDAQ)", ASX: "Sydney (ASX)" };

const hm = (iso?: string) => (iso ? new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "");

// isOpen says whether a session is open at now (browser ms): the server's answer, kept true
// between polls only until the session's own close time.
export function isOpen(s: MarketSession, now: number): boolean {
  if (!s.open) return false;
  return !s.closes || now < new Date(s.closes).getTime();
}

// ExchangeLights is the header's green label per exchange open for trade now (D54), from the
// server's market calendar (GET /api/v1/market/status). Display only: whether the agent may
// trade is decided by the server. Nothing open: one grey "Markets closed" label.
export function ExchangeLights() {
  const [sessions, setSessions] = useState<MarketSession[] | null>(null);
  const [now, setNow] = useState(() => Date.now());
  const load = useCallback(() => {
    api.marketStatus().then(setSessions).catch(() => setSessions(null)).finally(() => setNow(Date.now()));
  }, []);
  useEffect(() => {
    load();
    const t = window.setInterval(() => { if (!document.hidden) load(); }, POLL_MS);
    const back = () => { if (!document.hidden) load(); };
    document.addEventListener("visibilitychange", back);
    return () => { window.clearInterval(t); document.removeEventListener("visibilitychange", back); };
  }, [load]);
  if (!sessions) return null;
  const open = sessions.filter((s) => isOpen(s, now));
  if (open.length === 0) {
    const next = sessions.filter((s) => s.trading && s.opens && new Date(s.opens).getTime() > now)
      .map((s) => `${LONG[s.market] ?? s.market} opens at ${hm(s.opens)}`);
    return (
      <Link to="/exchanges" className="exchange-label closed" aria-label="Markets closed"
        title={["No exchange is open for trade now.", ...next].join("\n")}>
        <i className="bi bi-moon me-1" aria-hidden="true" />Markets closed
      </Link>
    );
  }
  return (
    <span className="exchange-labels" role="group" aria-label="Open exchanges">
      {open.map((s) => (
        <Link key={s.market} to="/exchanges" className="exchange-label open" aria-label={`${SHORT[s.market] ?? s.market} open`}
          title={`${LONG[s.market] ?? s.market} is open for trade${s.closes ? ` until ${hm(s.closes)}` : ""}`}>
          <span className="dot" aria-hidden="true" />{SHORT[s.market] ?? s.market} open
        </Link>
      ))}
    </span>
  );
}
