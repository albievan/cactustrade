import { useEffect, useRef, useState, type FormEvent } from "react";
import { api, ApiError, errorText, type LlmProfile, type LlmPullStatus, type OllamaModel, type LlmProfileInput, type LlmSetup, type LlmTestResult, type LlmUsage, type LlmUsageRow, type ReviewerPrompt } from "../lib/api";
import { useSession } from "../lib/session";
import { InfoCard } from "../components/InfoCard";
import { ProblemAlert } from "../components/ProblemAlert";
import { ResearchSettings } from "../components/ResearchSettings";
import { oneOf, usePref } from "../lib/prefs";

const blank: LlmProfileInput = { name: "", provider: "anthropic", model: "", baseUrl: "", timeoutSeconds: 0, inputPricePerMTok: "", outputPricePerMTok: "" };

// prices says what a profile costs per million tokens, or that it is unknown (OD13).
export function prices(p: { inputPricePerMTok: string; outputPricePerMTok: string }): string {
  if (!p.inputPricePerMTok || !p.outputPricePerMTok) return "prices unknown";
  return `$${p.inputPricePerMTok} in / $${p.outputPricePerMTok} out per M tokens`;
}

// The LLM reviewer: what it is, several provider/model profiles (each with its own key), the
// default one, and a test per profile. Themes can pick their own profile.
export function LlmReviewer() {
  const { can, me } = useSession();
  const admin = can("settings.write") && me?.via === "session";
  const seesUsage = can("settings.write");
  const [setup, setSetup] = useState<LlmSetup | null>(null);
  const [editing, setEditing] = useState<LlmProfile | "new" | null>(null);
  const [tests, setTests] = useState<Record<string, LlmTestResult>>({});
  const [busy, setBusy] = useState("");
  const [msg, setMsg] = useState("");
  const [error, setError] = useState<unknown>(null);
  // subject: the profile the last action was about, so "no API key yet" can open its editor
  const [subject, setSubject] = useState<LlmProfile | null>(null);
  const load = () => api.llmSetup().then(setSetup).catch(setError);
  useEffect(() => { void load(); }, []);
  async function run(label: string, f: () => Promise<void>) {
    setBusy(label); setError(null); setMsg("");
    try { await f(); } catch (e) { setError(e); } finally { setBusy(""); }
  }
  if (!setup) return <><h1 className="h3">LLM reviewer</h1><ProblemAlert error={error} /></>;
  const s = setup.settings;
  const label = (id: string) => setup.providers.find((p) => p.id === id)?.label ?? id;
  const setSettings = (enabled: boolean, activeProfileId: string) => {
    setSubject(setup.profiles.find((p) => p.id === activeProfileId) ?? null);
    return run("settings", async () => { setSetup(await api.setLlmSettings({ enabled, activeProfileId })); setMsg("Saved and audited."); });
  };
  return (
    <>
      <h1 className="h3">LLM reviewer</h1>
      <InfoCard id="llm" title="What it does">
        <p className="mb-2">
          Before a share is added to the watchlist by the scanner, and before an order is sent, the idea — instrument, reason,
          entry, stop, target, size, the market regime and the recent prices — is shown to a large language model acting as a
          second pair of eyes. It answers <strong>approve</strong>, <strong>reduce</strong> (a smaller size) or
          <strong> reject</strong>, with a short reason you see on the Dashboard and in the decision log.
        </p>
        <ul className="mb-0 small">
          <li>Set up as many <strong>profiles</strong> (provider + model + key) as you like. The <strong>default</strong> one reviews everything; a theme can pick its own profile instead (Themes page).</li>
          <li>It can never enlarge a trade, propose another one, or place an order: it has no tools, no eToro access and no keys but its own.</li>
          <li>It fails closed: no answer, a timeout, a quota error, an unreadable answer or a refusal all count as <strong>reject</strong>.</li>
          <li>The deterministic risk engine still has the final say (budget, cash, loss limits, kill switch).</li>
          <li>Each review is one request to the provider, paid with that profile's key. A <em>429 / quota</em> error comes from the provider: check your plan there. A <em>503 / high demand</em> answer means the provider is busy for a moment (not your key or credit): cactusTrade asks once more after 2 s, otherwise try again later or pick another model.</li>
        </ul>
      </InfoCard>
      {msg && <div className="alert alert-success" role="status">{msg}</div>}
      <ProblemAlert error={error} fixes={subject && admin ? { llm_profile: () => { setError(null); setEditing(subject); } } : undefined} />

      <div className="card mb-4"><div className="card-body row g-3 align-items-end">
        <div className="col-md-6">
          <div className="form-check form-switch">
            <input className="form-check-input" type="checkbox" role="switch" id="enabled" checked={s.enabled}
              disabled={!admin || !!busy} onChange={(e) => void setSettings(e.target.checked, s.activeProfileId)} />
            <label className="form-check-label fw-semibold" htmlFor="enabled">Review with an LLM</label>
          </div>
          <div className="form-text">Off: ideas go from the model straight to the risk engine.</div>
        </div>
        <div className="col-md-6">
          <label className="form-label fw-semibold" htmlFor="default">Default profile</label>
          <select id="default" className="form-select" value={s.activeProfileId} disabled={!admin || !!busy}
            onChange={(e) => void setSettings(s.enabled && e.target.value !== "", e.target.value)}>
            <option value="">— none —</option>
            {setup.profiles.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
          </select>
        </div>
      </div></div>

      <div className="d-flex align-items-center mb-2">
        <h2 className="h5 mb-0 flex-grow-1">Profiles</h2>
        {admin && editing === null && <button className="btn btn-success btn-sm" onClick={() => setEditing("new")}><i className="bi bi-plus-lg me-1" />Add profile</button>}
      </div>
      {editing === "new" && (
        <ProfileForm setup={setup} initial={blank} onCancel={() => setEditing(null)}
          onSaved={async (p) => { setEditing(null); setMsg(`Profile ${p.name} added.`); await load(); }} />
      )}
      {setup.profiles.length === 0 && editing === null && (
        <p className="text-secondary">No profiles yet. Add one: choose a provider, paste its API key, load and pick a model.</p>
      )}
      <div className="row row-cols-1 row-cols-md-2 row-cols-xxl-3 g-3">
        {setup.profiles.map((p) => editing !== "new" && editing?.id === p.id ? (
          <div key={p.id} className="col-12 w-100">
            <ProfileForm setup={setup} initial={p} id={p.id} keySet={p.keySet} onCancel={() => setEditing(null)}
              onSaved={async (x) => { setEditing(null); setMsg(`Profile ${x.name} saved.`); await load(); }} />
          </div>
        ) : (
          <div key={p.id} className="col">
            <div className={`card h-100 profile-card${p.id === s.activeProfileId ? " border-success" : ""}`}><div className="card-body d-flex gap-3">
              {admin && (
                <div className="btn-group-vertical btn-group-sm align-self-start" role="group" aria-label={`Actions for ${p.name}`}>
                  <button className="btn btn-outline-success" disabled={!!busy} title="Test" aria-label={`Test ${p.name}`}
                    onClick={() => { setSubject(p); void run("test" + p.id, async () => setTests({ ...tests, [p.id]: await api.testLlmProfile(p.id) })); }}>
                    {busy === "test" + p.id ? <span className="spinner-border spinner-border-sm" /> : <i className="bi bi-chat-square-text" />}</button>
                  <button className="btn btn-outline-secondary" disabled={!!busy || p.id === s.activeProfileId}
                    title={p.id === s.activeProfileId ? "This is the default" : "Make default"} aria-label={`Make ${p.name} the default`}
                    onClick={() => void setSettings(s.enabled, p.id)}>
                    <i className={p.id === s.activeProfileId ? "bi bi-star-fill" : "bi bi-star"} /></button>
                  <button className="btn btn-outline-secondary" title="Edit" aria-label={`Edit ${p.name}`} onClick={() => setEditing(p)}>
                    <i className="bi bi-pencil" /></button>
                  <button className="btn btn-outline-danger" disabled={!!busy} title="Delete" aria-label={`Delete ${p.name}`}
                    onClick={() => void run("del", async () => { await api.deleteLlmProfile(p.id); setMsg(`Profile ${p.name} deleted.`); await load(); })}>
                    <i className="bi bi-trash" /></button>
                </div>
              )}
              <ProviderLogo provider={p.provider} label={label(p.provider)} />
              <div className="flex-grow-1 min-w-0">
                <div className="d-flex align-items-start gap-2 mb-2">
                  <strong className="text-break">{p.name}</strong>
                  {p.id === s.activeProfileId && <span className="badge text-bg-success">default</span>}
                </div>
                <div className="d-flex flex-wrap align-items-center gap-2 small">
                  <span className="badge text-bg-light border">{label(p.provider)}</span>
                  {setup.providers.find((x) => x.id === p.provider)?.webSearch && (
                    <span className="badge text-bg-light border" title="Can be the web research profile"><i className="bi bi-globe2 me-1" />web search</span>
                  )}
                  {p.keySet ? <span className="badge text-bg-light border"><i className="bi bi-key me-1" />key set</span>
                    : <span className="badge text-bg-warning">no key</span>}
                  <span className="badge text-bg-light border"><i className="bi bi-currency-dollar me-1" />{prices(p)}</span>
                </div>
                <code className="small d-block text-break mt-2">{p.model || (p.provider === "anthropic" ? setup.defaultAnthropicModel : "")}</code>
                {tests[p.id] && <TestResult r={tests[p.id]} />}
              </div>
            </div></div>
          </div>
        ))}
      </div>
      <div className="mt-4"><PromptCard admin={admin} /></div>
      <div className="mt-4"><ResearchSettings setup={setup} admin={admin} /></div>
      {seesUsage && <UsageCard setup={setup} />}
    </>
  );
}

const periods = [7, 30, 90, 400];
const isPeriod = oneOf(periods);

// usageCost shows a usage row's cost: exact when every call had a price, else what is known
// and how many calls are unpriced (OD13: unknown is shown as unknown, never as 0).
export function usageCost(r: LlmUsageRow): string {
  if (r.costUsd !== undefined) return "$" + r.costUsd;
  if (r.costUnknownCalls === r.calls) return "unknown";
  return `at least $${r.knownCostUsd} (${r.costUnknownCalls} unpriced)`;
}

// UsageCard: the LLM calls of the last days per profile and purpose (admin).
function UsageCard({ setup }: { setup: LlmSetup }) {
  const [days, setDays] = usePref<number>("llm.usage.days", 30, isPeriod); // R50
  const [usage, setUsage] = useState<LlmUsage | null>(null);
  const [error, setError] = useState("");
  useEffect(() => {
    api.llmUsage(days).then((u) => { setUsage(u); setError(""); }).catch((e) => setError(errorText(e)));
  }, [days]);
  const name = (r: LlmUsageRow) => r.profileName || (r.profileId === "" ? "tested before saving"
    : setup.profiles.find((p) => p.id === r.profileId)?.name ?? "deleted profile");
  return (
    <div className="card mt-4">
      <div className="card-header d-flex align-items-center gap-2">
        <h2 className="h5 mb-0 flex-grow-1">Usage</h2>
        <label className="visually-hidden" htmlFor="usageDays">Period</label>
        <select id="usageDays" className="form-select form-select-sm w-auto" value={days} onChange={(e) => setDays(Number(e.target.value))}>
          {periods.map((d) => <option key={d} value={d}>last {d} days</option>)}
        </select>
      </div>
      <div className="card-body">
        {error && <div className="alert alert-danger" role="alert">{error}</div>}
        {usage && usage.rows.length === 0 && <p className="text-secondary mb-0">No LLM calls in the last {usage.days} days.</p>}
        {usage && usage.rows.length > 0 && (
          <div className="table-responsive">
            <table className="table table-sm align-middle mb-2">
              <thead>
                <tr>
                  <th>Profile</th><th>Purpose</th><th className="text-end">Calls</th><th className="text-end">Failed</th>
                  <th className="text-end">Input tokens</th><th className="text-end">Output tokens</th><th className="text-end">Cost</th>
                </tr>
              </thead>
              <tbody>
                {usage.rows.map((r) => (
                  <tr key={r.profileId + "/" + r.purpose}>
                    <td>{name(r)}</td><td>{r.purpose}</td><td className="text-end">{r.calls}</td><td className="text-end">{r.failed}</td>
                    <td className="text-end">{r.inputTokens.toLocaleString()}</td><td className="text-end">{r.outputTokens.toLocaleString()}</td>
                    <td className="text-end">{usageCost(r)}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr className="fw-semibold">
                  <td colSpan={2}>Total</td><td className="text-end">{usage.total.calls}</td><td className="text-end">{usage.total.failed}</td>
                  <td className="text-end">{usage.total.inputTokens.toLocaleString()}</td><td className="text-end">{usage.total.outputTokens.toLocaleString()}</td>
                  <td className="text-end" data-testid="usage-total-cost">{usageCost(usage.total)}</td>
                </tr>
              </tfoot>
            </table>
          </div>
        )}
        <div className="form-text">Agent reviews, scanner checks and tests from this page. A cost is known only for profiles with prices.</div>
      </div>
    </div>
  );
}

// The provider's mark: the brand glyph where Bootstrap Icons has one, otherwise a coloured
// monogram (we draw no logos of our own).
const logos: Record<string, { icon?: string; text?: string; bg: string; fg?: string }> = {
  anthropic: { icon: "bi-claude", bg: "#d97757" },
  openai: { icon: "bi-openai", bg: "#0d0d0d" },
  gemini: { icon: "bi-google", bg: "#1a73e8" },
  deepseek: { text: "DS", bg: "#4d6bfe" },
  openrouter: { text: "OR", bg: "#6467f2" },
  kimi: { text: "K", bg: "#16191e" },
  grok: { text: "xAI", bg: "#000000" },
  ollama: { text: "Ol", bg: "#5a5a5a" },
  ollama_local: { icon: "bi-pc-display", bg: "#5a5a5a" },
};

export function ProviderLogo({ provider, label }: { provider: string; label: string }) {
  const l = logos[provider] ?? { icon: "bi-robot", bg: "#6c757d" };
  return (
    <div className="provider-logo flex-shrink-0" style={{ background: l.bg, color: l.fg ?? "#fff" }} role="img" aria-label={`${label} logo`} title={label}>
      {l.icon ? <i className={`bi ${l.icon}`} /> : <span>{l.text}</span>}
    </div>
  );
}

// TestResult: the outcome of a test. The full exchange is open on a failure (and for the
// form's Test connection), so the whole message shows without another click.
export function TestResult({ r, open }: { r: LlmTestResult; open?: boolean }) {
  return (
    <div className="mt-3" data-testid="test-result">
      {r.ok ? (
        <div className="alert alert-success small py-2 mb-0" role="status">
          Answered <strong>{r.verdict}</strong>{r.verdict === "reduce" && <> to {Math.round((r.sizeMultiplier ?? 0) * 100)} %</>} in {r.latencyMs} ms: “{r.reason}”
          <TestUsage r={r} />
        </div>
      ) : (
        <div className="alert alert-warning small py-2 mb-0 text-break test-error" role="alert">
          No usable answer ({r.latencyMs} ms). A real idea would be rejected. The error:
          <pre className="mb-0 mt-1" data-testid="test-error-text">{r.error}</pre>
          <TestUsage r={r} />
        </div>
      )}
      {(r.request || r.response) && <Exchange r={r} open={open || !r.ok} />}
    </div>
  );
}

// pretty shows JSON indented (other text as it came).
function pretty(s?: string): string {
  if (!s) return "(nothing)";
  try { return JSON.stringify(JSON.parse(s), null, 2); } catch { return s; }
}

// Exchange: exactly what was sent to the provider (never the key) and its raw answer.
function Exchange({ r, open }: { r: LlmTestResult; open: boolean }) {
  return (
    <details className="small mt-2" data-testid="test-exchange" open={open}>
      <summary>Full request and answer</summary>
      <div className="fw-semibold mt-2">The provider&apos;s answer, as received</div>
      <pre className="llm-text border rounded p-2 mb-2" data-testid="test-response">{pretty(r.response)}</pre>
      <div className="fw-semibold">Sent to the provider (the key is never shown)</div>
      <pre className="llm-text border rounded p-2 mb-0" data-testid="test-request">{pretty(r.request)}</pre>
    </details>
  );
}

// PromptCard: how the reviewer is asked (D47). The instructions (the "pre prompt") can be
// changed by an admin; the answer rules after them are fixed, and the code still only lets
// a verdict approve, shrink or reject.
function PromptCard({ admin }: { admin: boolean }) {
  const [p, setP] = useState<ReviewerPrompt | null>(null);
  const [text, setText] = useState("");
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const [msg, setMsg] = useState("");
  const show = (v: ReviewerPrompt) => { setP(v); setText(v.instructions); };
  useEffect(() => { api.reviewerPrompt().then(show).catch((e) => setError(errorText(e))); }, []);
  async function save(instructions: string, done: string) {
    setBusy(true); setError(""); setMsg("");
    try { show(await api.setReviewerPrompt(instructions)); setMsg(done); } catch (e) { setError(errorText(e)); } finally { setBusy(false); }
  }
  const chars = [...text].length;
  return (
    <div className="card" data-testid="prompt-card">
      <div className="card-header d-flex align-items-center gap-2">
        <h2 className="h5 mb-0 flex-grow-1">Review prompt</h2>
        {p && (p.custom ? <span className="badge text-bg-warning">your instructions</span> : <span className="badge text-bg-light border">built-in</span>)}
      </div>
      <div className="card-body">
        <p className="small text-secondary">
          Every review sends one <strong>system prompt</strong> (the instructions below, then the fixed answer rules) and one
          <strong> message</strong> describing the trade. Whatever the prompt says, the reviewer can only approve, shrink or reject:
          cactusTrade ignores any larger size and never lets it trade. Tests from this page use the instructions in force.
        </p>
        {error && <div className="alert alert-danger small" role="alert">{error}</div>}
        {msg && <div className="alert alert-success small" role="status">{msg}</div>}
        {p && (
          <>
            <label className="form-label fw-semibold" htmlFor="instructions">1. Instructions (the pre-prompt)</label>
            {admin ? (
              <>
                <textarea id="instructions" className="form-control font-monospace small" rows={8} value={text}
                  onChange={(e) => setText(e.target.value)} />
                <div className="form-text">{chars.toLocaleString()} / 8,000 characters. Saved and audited; empty = the built-in instructions.</div>
                <div className="d-flex flex-wrap gap-2 mt-2">
                  <button className="btn btn-success btn-sm" disabled={busy || text === p.instructions}
                    onClick={() => void save(text, "Instructions saved and audited. The next review uses them.")}>Save instructions</button>
                  <button className="btn btn-outline-secondary btn-sm" disabled={busy || text === p.instructions} onClick={() => setText(p.instructions)}>Undo changes</button>
                  <button className="btn btn-outline-secondary btn-sm" disabled={busy || !p.custom}
                    onClick={() => void save("", "Built-in instructions restored.")}>Restore built-in</button>
                </div>
              </>
            ) : <pre id="instructions" className="llm-text border rounded p-2">{p.instructions}</pre>}
            <div className="fw-semibold mt-3">2. Answer rules (fixed, always added)</div>
            <pre className="llm-text border rounded p-2" data-testid="prompt-rules">{p.rules}</pre>
            <details className="small">
              <summary>What a review sends, using the test trade</summary>
              <div className="fw-semibold mt-2">System prompt</div>
              <pre className="llm-text border rounded p-2" data-testid="prompt-system">{p.sampleSystem}</pre>
              <div className="fw-semibold">Message (a real review describes the real trade the same way)</div>
              <pre className="llm-text border rounded p-2 mb-0" data-testid="prompt-user">{p.sampleUser}</pre>
            </details>
          </>
        )}
      </div>
    </div>
  );
}

// TestUsage: the model that answered (a fallback may serve) and what the call used.
function TestUsage({ r }: { r: LlmTestResult }) {
  if (!r.model && r.inputTokens === undefined) return null;
  return (
    <div className="mt-1 text-secondary">
      {r.model && <>Model <code>{r.model}</code> · </>}
      {(r.inputTokens ?? 0).toLocaleString()} in / {(r.outputTokens ?? 0).toLocaleString()} out tokens · cost {r.costUsd !== undefined ? "$" + r.costUsd : "unknown"}
    </div>
  );
}

function ProfileForm({ setup, initial, id, keySet, onCancel, onSaved }: {
  setup: LlmSetup; initial: LlmProfileInput; id?: string; keySet?: boolean;
  onCancel: () => void; onSaved: (p: LlmProfile) => Promise<void>;
}) {
  // The prices travel with every save, so a save never resets them (they are required).
  const [p, setP] = useState<LlmProfileInput>({
    name: initial.name, provider: initial.provider, model: initial.model, baseUrl: initial.baseUrl, timeoutSeconds: initial.timeoutSeconds,
    inputPricePerMTok: initial.inputPricePerMTok ?? "", outputPricePerMTok: initial.outputPricePerMTok ?? "",
  });
  const [key, setKey] = useState("");
  const [models, setModels] = useState<string[]>([]);
  const [busy, setBusy] = useState("");
  const [error, setError] = useState("");
  const [note, setNote] = useState("");
  const [test, setTest] = useState<LlmTestResult | null>(null);
  const provider = setup.providers.find((x) => x.id === p.provider);
  // a test result belongs to what was tested: any change clears it
  const set = (patch: Partial<LlmProfileInput>) => { setP((cur) => ({ ...cur, ...patch })); setTest(null); };
  const providerChanged = !!id && (p.provider !== initial.provider || p.baseUrl !== initial.baseUrl);
  // loadModels lists the provider's models; pick (a model just downloaded) is chosen when listed.
  async function loadModels(pick?: string) {
    setBusy("models"); setError(""); setNote("");
    try {
      const m = await api.llmModels({ provider: p.provider, baseUrl: p.baseUrl, ...(key ? { apiKey: key } : id && !providerChanged ? { profileId: id } : {}) });
      setModels(m);
      setNote(`${m.length} models: pick one from the list or type it.`);
      const listed = pick && m.find((x) => x === pick || x === pick + ":latest");
      if (listed) setP((cur) => ({ ...cur, model: listed })); // keeps what was typed meanwhile, and the test result
      else if (!p.model && m.length > 0) set({ model: m[0] });
    } catch (e) { setError(errorText(e)); } finally { setBusy(""); }
  }
  // testConnection reviews the made-up trade with what is typed, before anything is saved
  // (the typed key, or the saved one while provider and address are unchanged).
  async function testConnection() {
    setBusy("test"); setError(""); setTest(null);
    try {
      setTest(await api.testLlmForm({ profile: { ...p, ...(key ? { apiKey: key } : {}) }, ...(id ? { profileId: id } : {}) }));
    } catch (e) { setError(errorText(e)); } finally { setBusy(""); }
  }
  async function save(e: FormEvent) {
    e.preventDefault();
    setBusy("save"); setError("");
    try {
      const body: LlmProfileInput = { ...p, ...(key ? { apiKey: key } : {}) };
      await onSaved(id ? await api.updateLlmProfile(id, body) : await api.createLlmProfile(body));
    } catch (e) { setError(errorText(e)); } finally { setBusy(""); }
  }
  return (
    <form className="card border-success mb-3" onSubmit={save}><div className="card-body row g-3">
      <div className="col-md-4">
        <label className="form-label fw-semibold" htmlFor="pname">Name</label>
        <input id="pname" className="form-control" maxLength={80} value={p.name} onChange={(e) => set({ name: e.target.value })} placeholder="e.g. Claude for space stocks (empty = provider · model)" />
      </div>
      <div className="col-md-4">
        <label className="form-label fw-semibold" htmlFor="provider">Provider</label>
        <select id="provider" className="form-select" value={p.provider}
          onChange={(e) => { set({ provider: e.target.value, model: "", baseUrl: "" }); setModels([]); setNote(""); }}>
          {setup.providers.map((x) => <option key={x.id} value={x.id}>{x.label}</option>)}
        </select>
        {provider?.note && <div className="form-text">{provider.note}</div>}
      </div>
      <div className="col-md-4">
        <label className="form-label fw-semibold" htmlFor="key">API key</label>
        <input id="key" type="password" autoComplete="off" className="form-control" value={key} onChange={(e) => { setKey(e.target.value.trim()); setTest(null); }}
          placeholder={keySet && !providerChanged ? "set — type to replace" : provider?.keyRequired ? "required" : "optional"} />
        <div className="form-text">Encrypted, write-only.{providerChanged && keySet ? " Changing provider or address needs the key again." : ""}</div>
      </div>
      <div className="col-md-6">
        <label className="form-label fw-semibold" htmlFor="model">Model</label>
        <div className="input-group">
          {models.length > 0 ? (
            <select id="model" className="form-select" value={p.model} onChange={(e) => set({ model: e.target.value })}>
              {!models.includes(p.model) && <option value={p.model}>{p.model || "— choose —"}</option>}
              {models.map((m) => <option key={m} value={m}>{m}</option>)}
            </select>
          ) : (
            <input id="model" className="form-control" value={p.model} onChange={(e) => set({ model: e.target.value.trim() })}
              placeholder={p.provider === "anthropic" ? setup.defaultAnthropicModel + " (default)" : "type a model id or load the list"} />
          )}
          <button type="button" className="btn btn-outline-secondary" disabled={!!busy} onClick={() => void loadModels()}>
            {busy === "models" ? "Loading…" : "Load models"}</button>
        </div>
        <div className="form-text">{note || "Uses the key typed here, or the saved one."}</div>
      </div>
      {(p.provider === "ollama" || p.provider === "ollama_local") && (
        <OllamaDownload provider={p.provider} baseUrl={p.baseUrl} placeholder={provider?.defaultBaseUrl ?? ""}
          catalogue={setup.ollamaModels ?? []} installed={models}
          onDone={(name, endpoint) => {
            // only when the download was on the server this form points at now
            const here = (p.baseUrl || provider?.defaultBaseUrl || "").replace(/\/+$/, "");
            if (endpoint === here) void loadModels(name);
          }} />
      )}
      <div className="col-md-4">
        <label className="form-label fw-semibold" htmlFor="baseUrl">Address</label>
        <input id="baseUrl" className="form-control" value={p.baseUrl} onChange={(e) => set({ baseUrl: e.target.value.trim() })}
          placeholder={provider?.defaultBaseUrl || (p.provider === "anthropic" ? "https://api.anthropic.com (default)" : "required, e.g. http://gpu-box:11434/v1")} />
      </div>
      <div className="col-md-2">
        <label className="form-label fw-semibold" htmlFor="timeout">Time limit</label>
        <div className="input-group">
          <input id="timeout" type="number" min={0} max={600} className="form-control" value={p.timeoutSeconds} onChange={(e) => set({ timeoutSeconds: Number(e.target.value) })} />
          <span className="input-group-text">s</span>
        </div>
      </div>
      <div className="col-md-3">
        <label className="form-label fw-semibold" htmlFor="inPrice">Input price</label>
        <div className="input-group">
          <span className="input-group-text">$</span>
          <input id="inPrice" inputMode="decimal" className="form-control" value={p.inputPricePerMTok} placeholder="unknown"
            onChange={(e) => set({ inputPricePerMTok: e.target.value.trim() })} />
          <span className="input-group-text">/ M tokens</span>
        </div>
      </div>
      <div className="col-md-3">
        <label className="form-label fw-semibold" htmlFor="outPrice">Output price</label>
        <div className="input-group">
          <span className="input-group-text">$</span>
          <input id="outPrice" inputMode="decimal" className="form-control" value={p.outputPricePerMTok} placeholder="unknown"
            onChange={(e) => set({ outputPricePerMTok: e.target.value.trim() })} />
          <span className="input-group-text">/ M tokens</span>
        </div>
      </div>
      <div className="col-md-6 align-self-center">
        <div className="form-text">What the provider charges, from its price list (up to 6 decimals). Empty = unknown: every call&apos;s
          cost is then shown as unknown. Used only to show what the reviews cost.</div>
      </div>
      {error && <div className="col-12"><div className="alert alert-danger mb-0 text-break" role="alert">{error}</div></div>}
      {test && <div className="col-12" data-testid="form-test">
        <div className="fw-semibold small">Test connection: {test.ok ? "it works" : "it failed"} (nothing was saved)</div>
        <TestResult r={test} open />
      </div>}
      <div className="col-12 d-flex flex-wrap gap-2">
        <button className="btn btn-success" disabled={!!busy}>{busy === "save" ? "Saving…" : id ? "Save profile" : "Add profile"}</button>
        <button type="button" className="btn btn-outline-success" disabled={!!busy} onClick={() => void testConnection()}
          title="Ask the provider about a made-up trade with these settings; nothing is saved or traded">
          {busy === "test" ? <><span className="spinner-border spinner-border-sm me-1" />Testing…</> : <><i className="bi bi-plug me-1" />Test connection</>}</button>
        <button type="button" className="btn btn-outline-secondary" onClick={onCancel}>Cancel</button>
      </div>
    </div></form>
  );
}

function bytes(n: number): string {
  if (n >= 1e9) return (n / 1e9).toFixed(1) + " GB";
  if (n >= 1e6) return Math.round(n / 1e6) + " MB";
  return Math.round(n / 1e3) + " kB";
}

// OllamaDownload asks the Ollama server at the form's address to download a model (R57). The
// download runs on that server; this only starts, follows (every 1.5 s) and cancels it.
export function OllamaDownload({ provider, baseUrl, placeholder, catalogue = [], installed = [], onDone }: {
  provider: string; baseUrl: string; placeholder: string; catalogue?: OllamaModel[]; installed?: string[];
  onDone: (model: string, endpoint: string) => void;
}) {
  const [name, setName] = useState("");
  const [st, setSt] = useState<LlmPullStatus | null>(null);
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);
  const running = st?.state === "running";
  const done = useRef(onDone);
  done.current = onDone;
  useEffect(() => { api.llmPull().then(setSt).catch(() => undefined); }, []);
  useEffect(() => {
    if (!running) return;
    const t = window.setInterval(() => {
      if (document.hidden) return; // the download goes on; the page catches up when shown
      api.llmPull().then((x) => {
        setSt(x);
        if (x.state === "done" && x.model) done.current(x.model, x.endpoint ?? "");
      }).catch((e) => {
        setError(errorText(e));
        if (e instanceof ApiError && (e.status === 401 || e.status === 403)) window.clearInterval(t);
      });
    }, 1500);
    return () => window.clearInterval(t);
  }, [running]);
  async function start(model = name.trim()) {
    setBusy(true); setError(""); setName(model);
    try { setSt(await api.startLlmPull({ provider, baseUrl, model })); } catch (e) { setError(errorText(e)); } finally { setBusy(false); }
  }
  // a model counts as on the server when the loaded list has it (with or without ":latest")
  const has = (m: string) => installed.includes(m) || installed.includes(m + ":latest");
  async function cancel() {
    setBusy(true); setError("");
    try { setSt(await api.cancelLlmPull()); } catch (e) { setError(errorText(e)); } finally { setBusy(false); }
  }
  const pct = st?.total ? Math.min(100, Math.round(((st.completed ?? 0) / st.total) * 100)) : null;
  return (
    <div className="col-12" data-testid="ollama-download">
      <label className="form-label fw-semibold" htmlFor="pullName">Download a model to this Ollama server</label>
      <div className="input-group">
        <input id="pullName" className="form-control" value={name} onChange={(e) => setName(e.target.value.trim())}
          placeholder="e.g. llama3.2, qwen2.5:7b, mistral" disabled={running} />
        {running
          ? <button type="button" className="btn btn-outline-danger" disabled={busy} onClick={() => void cancel()}><i className="bi bi-x-circle me-1" />Cancel download</button>
          : <button type="button" className="btn btn-outline-success" disabled={busy || !name.trim()} onClick={() => void start()}><i className="bi bi-download me-1" />Download model</button>}
      </div>
      <div className="form-text">
        Names as on <a href="https://ollama.com/library" target="_blank" rel="noreferrer">ollama.com/library</a>. The Ollama server at{" "}
        <span className="mono">{baseUrl || placeholder || "the address below"}</span> downloads it (from 1–2 GB for small models to tens of GB);
        it can take many minutes and you may leave this page. Bigger models review better but answer slower, especially without a graphics card.
      </div>
      {catalogue.length > 0 && (
        <details className="mt-2" open>
          <summary className="small fw-semibold">Models you can download ({catalogue.length}, smallest first)</summary>
          <div className="table-responsive">
            <table className="table table-sm align-middle small mb-1" aria-label="Ollama models">
              <thead><tr><th>Model</th><th>Maker</th><th className="text-end">Download</th><th>Good to know</th><th /></tr></thead>
              <tbody>
                {catalogue.map((m) => (
                  <tr key={m.name}>
                    <td className="mono">{m.name}</td>
                    <td>{m.maker}</td>
                    <td className="text-end text-nowrap">{m.size}</td>
                    <td>{m.note}</td>
                    <td className="text-end">
                      {has(m.name)
                        ? <span className="badge text-bg-success">on the server</span>
                        : <button type="button" className="btn btn-sm btn-outline-success text-nowrap" disabled={busy || running}
                            onClick={() => void start(m.name)} aria-label={`Download ${m.name}`}><i className="bi bi-download me-1" />Download</button>}
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          <div className="form-text mt-0">Sizes are Ollama&apos;s, approximate; the server needs about that much memory plus 1–2 GB to run a model.
            {installed.length === 0 && " Press Load models to mark the ones already on the server."}</div>
        </details>
      )}
      {error && <div className="alert alert-danger mt-2 mb-0 text-break" role="alert">{error}</div>}
      {st && st.state !== "idle" && (
        <div className="mt-2 small" role="status">
          {running && (
            <>
              <div className="d-flex justify-content-between"><span><strong>{st.model}</strong>: {st.status || "starting"}</span>
                {pct !== null && <span>{bytes(st.completed ?? 0)} of {bytes(st.total ?? 0)} ({pct} %)</span>}</div>
              <div className="progress mt-1" style={{ height: 8 }} aria-label="Download progress">
                <div className={"progress-bar bg-success" + (pct === null ? " progress-bar-striped progress-bar-animated w-100" : "")} style={pct === null ? undefined : { width: pct + "%" }} />
              </div>
            </>
          )}
          {st.state === "done" && <div className="text-success"><i className="bi bi-check-circle me-1" /><strong>{st.model}</strong> is downloaded. It is now in the model list; choose it, then Test connection.</div>}
          {st.state === "failed" && <div className="text-danger text-break"><i className="bi bi-x-circle me-1" />Downloading <strong>{st.model}</strong> failed: {st.error}</div>}
          {st.state === "cancelled" && <div className="text-secondary"><i className="bi bi-slash-circle me-1" />The download of <strong>{st.model}</strong> was cancelled.</div>}
        </div>
      )}
    </div>
  );
}
