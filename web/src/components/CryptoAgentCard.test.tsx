import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { AgentPanel } from "./AgentPanel";
import type { AgentPanel as Panel, CryptoAgent } from "../lib/api";
import source from "./CryptoAgentCard.tsx?raw";

// The crypto agent card (R96, D94) as the dashboard shows it, inside the agent panel: its own
// Start, Pause, Stop, Kill and Reset; the kill and the reset ask in the page (never
// window.confirm); what keeps it from starting, the crypto cap and the learning note.

const all = { start: true, pause: true, stop: true, kill: true, reset: true, gated: false, forceClose: false };
const cryptoAll = { start: true, pause: true, stop: true, kill: true, reset: true };

function crypto(over: Partial<CryptoAgent> = {}): CryptoAgent {
  return {
    available: true, state: "stopped", killed: false, lever: true, capBp: 1000, coins: 2, openPositions: 1, pendingOrders: 0,
    controls: cryptoAll, resetPhrase: "RESET CRYPTO Main demo", missing: [],
    learning: "Learning is off for crypto: crypto trades are not added to the track records, and the crypto agent uses none.",
    ...over,
  };
}

function panel(c?: CryptoAgent, mode: "demo" | "real" = "demo"): Panel {
  return {
    account: { id: "a1", name: "Main demo", ownerId: "1", ownerName: "admin", mode, platform: "etoro", envKeys: false, access: "owner", createdAt: "" },
    state: "running", reconciliation: { accountId: "a1", ok: true, reason: "", at: "2026-12-05T15:00:00Z" },
    limits: { tradingBudgetCents: 500000, dailyLossBp: 200, drawdownBp: 1000, maxPositionBp: 2000, maxOpenPositions: 5,
      noEntryBeforeCloseMinutes: 30, flattenBeforeCloseMinutes: 10, maxPortfolioAgeSeconds: 5, maxQuoteAgeSeconds: 5, maxShortBp: 2500, maxCryptoBp: 1000 },
    killed: false, dayStopped: false, riskDay: "2026-12-05", today: "2026-12-05", startOfDayEquityCents: 1000000, highWaterMarkCents: 1000000,
    equityKnown: true, equityCents: 990000, blocked: [], flatten: [], lease: { mine: true, other: false }, controls: all,
    resetPhrase: "RESET Main demo", openPositions: 1, pendingOrders: 0, missing: [], currency: "USD", crypto: c,
  };
}

interface Call { method: string; url: string; body?: unknown }

// serve answers GET /agent with the current panel; the crypto actions change the state as the
// server would and answer with it.
function serve(c?: CryptoAgent, mode: "demo" | "real" = "demo") {
  let cur = c;
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
    if (url.endsWith("/api/v1/agent") && method === "GET") return json(panel(cur, mode));
    const to = (state: CryptoAgent["state"], killed = false) => {
      if (cur) cur = { ...cur, state, killed };
      return json({ accountId: "a1", state, kind: "crypto" });
    };
    if (url.startsWith("/api/v1/agent/crypto/start")) return to("running");
    if (url.startsWith("/api/v1/agent/crypto/pause")) return to("paused");
    if (url.startsWith("/api/v1/agent/crypto/stop")) return to("stopped");
    if (url.startsWith("/api/v1/agent/crypto/kill")) { to("killed", true); return json({ accountId: "a1", already: false, cancelled: 0, closing: 1, errors: [] }); }
    if (url.startsWith("/api/v1/agent/crypto/reset")) return to("stopped");
    return new Response("{}", { status: 404 });
  });
  render(<MemoryRouter><AgentPanel /></MemoryRouter>);
  return calls;
}

const posts = (calls: Call[]) => calls.filter((c) => c.method === "POST").map((c) => ({ url: c.url, body: c.body }));

afterEach(() => vi.restoreAllMocks());

describe("CryptoAgentCard (R96, D94)", () => {
  it("shows the crypto agent's state, cap use, coins and the learning note", async () => {
    serve(crypto());
    const card = await screen.findByLabelText("Crypto agent");
    expect(within(card).getByText("stopped")).toBeInTheDocument();
    expect(within(card).getByText("crypto lever on")).toBeInTheDocument();
    expect(within(card).getByLabelText("Crypto cap use")).toHaveTextContent("10 % of the trading budget ($500.00)");
    expect(within(card).getByText("2 / 1 / 0")).toBeInTheDocument();
    expect(within(card).getByText(/Learning is off for crypto/)).toBeInTheDocument();
    expect(within(card).getByText(/On a real-money account it needs everything a real entry needs/)).toBeInTheDocument();
    expect(within(card).queryByText(/REAL MONEY/)).toBeNull(); // a demo account
  });

  it("on a real-money account (D98): shows the REAL MONEY banner and starts only after an in-page confirmation", async () => {
    const confirm = vi.spyOn(window, "confirm");
    const calls = serve(crypto(), "real");
    const card = await screen.findByLabelText("Crypto agent");
    expect(within(card).getByText(/REAL MONEY\./)).toBeInTheDocument();
    fireEvent.click(within(card).getByLabelText("Start the crypto agent"));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/buy coins on this real-money account/)).toBeInTheDocument();
    expect(posts(calls)).toEqual([]); // nothing sent before the confirmation
    fireEvent.click(within(dialog).getByRole("button", { name: /Cancel/ }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(posts(calls)).toEqual([]);
    fireEvent.click(within(card).getByLabelText("Start the crypto agent"));
    fireEvent.click(within(await screen.findByRole("dialog")).getByRole("button", { name: /Start with real money/ }));
    await waitFor(() => expect(posts(calls)).toEqual([{ url: "/api/v1/agent/crypto/start?accountId=a1", body: undefined }]));
    expect(confirm).not.toHaveBeenCalled();
  });

  it("starts, pauses and stops the crypto agent with its own routes", async () => {
    const calls = serve(crypto());
    fireEvent.click(await screen.findByLabelText("Start the crypto agent"));
    await waitFor(() => expect(screen.getByLabelText("Pause the crypto agent")).toBeEnabled());
    fireEvent.click(screen.getByLabelText("Pause the crypto agent"));
    await waitFor(() => expect(screen.getByLabelText("Stop the crypto agent")).toBeEnabled());
    fireEvent.click(screen.getByLabelText("Stop the crypto agent"));
    await waitFor(() => expect(posts(calls)).toHaveLength(3));
    expect(posts(calls).map((c) => c.url)).toEqual([
      "/api/v1/agent/crypto/start?accountId=a1", "/api/v1/agent/crypto/pause?accountId=a1", "/api/v1/agent/crypto/stop?accountId=a1",
    ]);
    // the share agent was never touched
    expect(calls.some((c) => c.method === "POST" && !c.url.includes("/crypto/"))).toBe(false);
  });

  it("kills after an in-page confirmation, and resets only with the typed phrase", async () => {
    const confirm = vi.spyOn(window, "confirm");
    const calls = serve(crypto({ state: "running" }));
    fireEvent.click(await screen.findByLabelText("Kill the crypto agent"));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/The share agent, its positions and the account's kill switch are left alone/)).toBeInTheDocument();
    expect(posts(calls)).toEqual([]); // nothing sent before the confirmation
    fireEvent.change(within(dialog).getByLabelText("Reason (optional)"), { target: { value: "too volatile" } });
    fireEvent.click(within(dialog).getByRole("button", { name: /Kill crypto now/ }));
    await waitFor(() => expect(posts(calls)).toEqual([{ url: "/api/v1/agent/crypto/kill?accountId=a1", body: { reason: "too volatile" } }]));
    const reset = await screen.findByLabelText("Reset the crypto agent");
    expect(screen.getByText(/Crypto agent killed\./)).toBeInTheDocument();
    fireEvent.click(reset);
    const rd = await screen.findByRole("dialog");
    const ok = within(rd).getByRole("button", { name: /^Reset/ });
    expect(ok).toBeDisabled();
    fireEvent.change(within(rd).getByLabelText(/to confirm/), { target: { value: "RESET Main demo" } }); // the account's phrase: not this one
    expect(ok).toBeDisabled();
    fireEvent.change(within(rd).getByLabelText(/to confirm/), { target: { value: "RESET CRYPTO Main demo" } });
    expect(ok).toBeEnabled();
    fireEvent.click(ok);
    await waitFor(() => expect(posts(calls)[1]).toEqual({ url: "/api/v1/agent/crypto/reset?accountId=a1", body: { confirm: "RESET CRYPTO Main demo" } }));
    expect(confirm).not.toHaveBeenCalled();
    expect(source).not.toMatch(/window\.(confirm|alert|prompt)/);
  });

  it("lists what keeps it from starting, with the fixes the server allows", async () => {
    serve(crypto({
      lever: false, coins: 0, capBp: 0, controls: { ...cryptoAll, start: true },
      missing: [
        { what: "crypto_lever", text: "Switch crypto trading on for this account first (the crypto lever)", canFix: true },
        { what: "crypto_coin", text: "Add at least one coin to the crypto watchlist first", canFix: true },
        { what: "crypto_cap", text: "Set a crypto cap above 0 % in the risk limits first", canFix: false },
      ],
    }));
    const list = await screen.findByLabelText("Before the crypto agent can start");
    expect(within(list).getByText(/Switch crypto trading on/)).toBeInTheDocument();
    expect(within(list).getByRole("link", { name: /^Switch on/ })).toHaveAttribute("href", "/risk");
    expect(within(list).getByRole("link", { name: /^Add coins/ })).toHaveAttribute("href", "/crypto-watchlist");
    expect(within(list).queryByRole("link", { name: /^Set cap/ })).toBeNull(); // canFix false
    expect(screen.getByLabelText("Crypto cap use")).toHaveTextContent("0 %: no crypto");
  });

  it("follows the server's controls: a viewer sees the card but can act on nothing; real money says why start is blocked", async () => {
    serve(crypto({
      controls: { start: false, pause: false, stop: false, kill: false, reset: false, startBlockedReason: "real trading is not armed on Main demo" },
      missing: [{ what: "crypto_real", text: "Real money: real trading is not armed on Main demo", canFix: false }],
    }), "real");
    const card = await screen.findByLabelText("Crypto agent");
    for (const name of ["Start the crypto agent", "Pause the crypto agent", "Stop the crypto agent", "Kill the crypto agent"]) {
      expect(within(card).getByLabelText(name)).toBeDisabled();
    }
    expect(within(card).getByText(/The crypto agent cannot be started: real trading is not armed/)).toBeInTheDocument();
    expect(within(card).getByText(/REAL MONEY\./)).toBeInTheDocument();
  });

  it("is not shown on Trading 212, nor by a server without crypto", async () => {
    serve(crypto({ available: false, missing: [{ what: "crypto_platform", text: "crypto is traded on eToro only", canFix: false }] }));
    expect(await screen.findByText("running")).toBeInTheDocument();
    expect(screen.queryByLabelText("Crypto agent")).toBeNull();
    vi.restoreAllMocks();
  });

  it("has no role, access or state check of its own", () => {
    for (const banned of [".role", ".access", ".via", "permissions", "mode ==="]) expect(source).not.toContain(banned);
  });
});
