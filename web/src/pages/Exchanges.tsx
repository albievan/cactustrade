import { useEffect, useState } from "react";
import { Link } from "react-router-dom";
import { api, type Account, type ExchangesGuide, type ExchangeUse, type MarketSession } from "../lib/api";
import { ProblemAlert } from "../components/ProblemAlert";

// The Exchanges page (R53): every exchange, what cactusTrade does there through each platform,
// the broker account each needs, and the brokers researched for exchanges not traded yet. The
// facts come from the server (domain.ExchangeGuide, pinned to the account rules); this page
// only lays them out next to today's sessions and the accounts the user can see.

const useLabel: Record<ExchangeUse, { text: string; cls: string; title: string }> = {
  trades: { text: "Trades", cls: "text-bg-success", title: "The agent trades it (demo accounts; real money only on an account behind the real-trading gate)" },
  practice: { text: "Practice only", cls: "text-bg-info", title: "The agent trades it on practice (demo) accounts only" },
  view: { text: "Holdings only", cls: "text-bg-light border", title: "Holdings are shown; cactusTrade never trades through this platform" },
};

function UseBadge({ use }: { use: ExchangeUse }) {
  const u = useLabel[use];
  return <span className={`badge ${u.cls}`} title={u.title}>{u.text}</span>;
}

function hm(iso?: string): string {
  return iso ? new Date(iso).toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }) : "";
}

function Today({ s }: { s?: MarketSession }) {
  if (!s) return <span className="text-secondary">no calendar</span>;
  if (!s.trading) return <span className="text-secondary">closed today{s.note ? ` (${s.note})` : ""}</span>;
  return (
    <span>
      {s.open ? <span className="badge text-bg-success me-1">open until {hm(s.closes)}</span> : <span className="badge text-bg-secondary me-1">closed</span>}
      <span className="small text-secondary">{hm(s.opens)}–{hm(s.closes)} your time</span>
    </span>
  );
}

export function Exchanges() {
  const [g, setG] = useState<ExchangesGuide | null>(null);
  const [sessions, setSessions] = useState<MarketSession[]>([]);
  const [accounts, setAccounts] = useState<Account[]>([]);
  const [error, setError] = useState<unknown>(null);

  useEffect(() => {
    api.exchanges().then(setG).catch(setError);
    api.marketStatus().then(setSessions).catch(() => setSessions([]));
    api.accounts().then(setAccounts).catch(() => setAccounts([]));
  }, []);

  if (!g) return <><h1 className="h3">Exchanges</h1><ProblemAlert error={error} /></>;

  const label = new Map(g.platforms.map((p) => [p.platform, p.label]));
  const mine = (platform: string) => accounts.filter((a) => a.platform === platform);

  return (
    <>
      <h1 className="h3">Exchanges</h1>
      <p className="text-secondary">
        Where cactusTrade can trade, and which broker account you need for each exchange. cactusTrade trades only through a broker&apos;s
        official API, so an exchange is traded only when a connected broker offers it.
      </p>

      <div className="card mb-4"><div className="card-body">
        <div className="fw-semibold mb-2">Exchanges</div>
        <div className="table-responsive">
          <table className="table table-sm align-middle mb-0" data-testid="exchanges-table">
            <thead><tr><th>Exchange</th><th>Currency</th><th>Today</th><th>Through which platform</th><th>You need an account with</th></tr></thead>
            <tbody>
              {g.exchanges.map((e) => {
                const trading = e.platforms.filter((p) => p.use !== "view");
                return (
                  <tr key={e.code} data-testid={`exchange-${e.code}`}>
                    <td>
                      <div className="fw-semibold">{e.code}</div>
                      <div className="small text-secondary">{e.name}, {e.country}</div>
                    </td>
                    <td className="small">{e.currency}</td>
                    <td><Today s={e.market ? sessions.find((s) => s.market === e.market) : undefined} /></td>
                    <td>
                      {e.platforms.map((p) => (
                        <div key={p.platform} className="small mb-1">
                          <span className="me-1">{label.get(p.platform) ?? p.platform}</span><UseBadge use={p.use} />
                          {p.note && <div className="text-secondary">{p.note}</div>}
                        </div>
                      ))}
                    </td>
                    <td className="small">
                      {trading.length === 0 ? (
                        <span className="text-danger" data-testid={`exchange-${e.code}-none`}>Not traded yet. {e.note}</span>
                      ) : trading.map((p) => {
                        const have = mine(p.platform);
                        return (
                          <div key={p.platform} className="mb-1">
                            <span className="fw-semibold">{label.get(p.platform)}</span>{" "}
                            {have.length > 0
                              ? <span className="text-success"><i className="bi bi-check-circle me-1" />you have {have.map((a) => `${a.name} (${a.mode})`).join(", ")}</span>
                              : <span className="text-secondary">none yet</span>}
                          </div>
                        );
                      })}
                    </td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        </div>
      </div></div>

      <h2 className="h5">Platforms</h2>
      <div className="row g-3 mb-4">
        {g.platforms.map((p) => {
          const have = mine(p.platform);
          return (
            <div key={p.platform} className="col-lg-6">
              <div className="card h-100" data-testid={`platform-${p.platform}`}><div className="card-body">
                <div className="d-flex align-items-center gap-2 mb-2">
                  <div className="fw-semibold me-auto">{p.label}</div><UseBadge use={p.use} />
                </div>
                <div className="small mb-1"><b>Account to open:</b> {p.account}</div>
                <div className="small mb-1"><b>Key cactusTrade needs:</b> {p.key}</div>
                <div className="small mb-2"><a href={p.docs} target="_blank" rel="noreferrer">API documentation <i className="bi bi-box-arrow-up-right" /></a></div>
                <div className="small">
                  {have.length > 0
                    ? <span className="text-success"><i className="bi bi-check-circle me-1" />Your accounts: {have.map((a) => `${a.name} (${a.mode})`).join(", ")}</span>
                    : <span className="text-secondary">You have none. Add one under <Link to="/accounts">Platform accounts</Link>.</span>}
                </div>
              </div></div>
            </div>
          );
        })}
      </div>

      <h2 className="h5">Brokers for the JSE (research)</h2>
      <p className="small text-secondary">
        None of these is connected to cactusTrade. They are brokers found to offer Johannesburg shares, with what is known about their APIs;
        check each with the broker before you open an account. Connecting one needs a new adapter, a JSE calendar and your written
        consent to extend the money rules.
      </p>
      <div className="card"><div className="card-body">
        <div className="table-responsive">
          <table className="table table-sm align-middle mb-0" data-testid="brokers-table">
            <thead><tr><th>Broker</th><th>JSE shares</th><th>Trading API</th><th>Demo</th><th>Who can open</th><th>Fit for cactusTrade</th></tr></thead>
            <tbody>
              {g.brokers.map((b) => (
                <tr key={b.name}>
                  <td><a href={b.url} target="_blank" rel="noreferrer" className="fw-semibold">{b.name}</a><div className="small text-secondary">checked {b.checked}</div></td>
                  <td className="small">{b.shares}</td>
                  <td className="small">{b.api}</td>
                  <td className="small">{b.demo}</td>
                  <td className="small">{b.who}</td>
                  <td className="small">{b.fit}</td>
                </tr>
              ))}
            </tbody>
          </table>
        </div>
      </div></div>
    </>
  );
}
