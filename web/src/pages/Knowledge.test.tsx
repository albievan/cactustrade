import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ModeProvider } from "../lib/mode";
import { Knowledge, actionText, r } from "./Knowledge";
import source from "./Knowledge.tsx?raw";

const demo = { id: "d1", name: "Practice", ownerId: "1", ownerName: "admin", mode: "demo", platform: "etoro", envKeys: false, access: "owner", createdAt: "", agentTradable: true };
const live = { ...demo, id: "r1", name: "Live", mode: "real" };
const saxo = { ...demo, id: "s1", name: "Saxo", platform: "saxo", agentTradable: false };
const status = { version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "", account: demo, realArmed: [] };

const constants = {
  priorK: 20, minSample: 10, minSampleEnlarge: 30, skipBelowBp: -2500, enlargeFromBp: 2500, enlargeFullBp: 10000,
  minFactorBp: 5000, maxFactorBp: 15000, eventReleaseFactorBp: 7500, eventFilingFactorBp: 5000, learnAfterCloseMinutes: 30,
  scopes: ["instrument", "playbook_regime", "direction_market"],
};

function know(over: Record<string, unknown> = {}) {
  return {
    accountId: "d1", accountName: "Practice", accountMode: "demo", mode: "observe",
    version: { id: "v2", seq: 2, createdAt: "2026-11-23T21:30:00Z", outcomes: 12, reset: false, by: "", note: "positions 1, 2" },
    lastLearnedAt: "2026-11-23T21:30:00Z",
    records: [
      { scope: "instrument", key: "1001", label: "AAPL", trades: 12, wins: 1, meanRBp: -10000, scoreBp: -3750, action: "skip", factorBp: 5000 },
      { scope: "playbook_regime", key: "trend_breakout/trending", label: "trend_breakout/trending", trades: 40, wins: 25, meanRBp: 6000, scoreBp: 4000, action: "enlarge", factorBp: 11000 },
    ],
    constants, canLearnNow: true, canSetMode: true, canApply: true, canReset: true, resetPhrase: "RESET KNOWLEDGE Practice",
    fomcDatesUntil: "2028-01-26", fomcDatesNeedUpdate: false,
    ...over,
  };
}

const version = { id: "v2", seq: 2, createdAt: "2026-11-23T21:30:00Z", outcomes: 12, reset: false, by: "", note: "positions 1, 2" };
const outcome = {
  positionId: 7, instrumentId: 1001, symbol: "AAPL", market: "NYSE", direction: "long", playbook: "trend_breakout", regime: "trending",
  verdict: "approve", entry: "100", stopLoss: "97", openRate: "100.1", closeRate: "101", openedAt: "2026-11-23T15:00:00Z",
  closedAt: "2026-11-23T16:00:00Z", holdSeconds: 3600, netCents: 900, investedCents: 100000, riskCents: 3000, rBp: 3000, slippageBp: 10,
  learnedAt: "2026-11-23T21:30:00Z",
};

function whatIf(over: Record<string, unknown> = {}) {
  return {
    mode: "observe", trades: 14, actualCents: -32_000, whatIfCents: -29_000, kept: 12, skipped: 1, shrunk: 1, enlarged: 0, applied: 0, changed: 2,
    from: "2026-11-20T16:00:00Z", to: "2026-11-24T17:00:00Z", capped: false,
    rows: [
      { positionId: 21, symbol: "AAPL", direction: "long", closedAt: "2026-11-24T17:00:00Z", action: "skip", factorBp: 0, actualCents: -3_000, whatIfCents: 0 },
      { positionId: 20, symbol: "MSFT", direction: "short", closedAt: "2026-11-24T16:00:00Z", action: "shrink", factorBp: 8_000, actualCents: 0, whatIfCents: 0 },
    ],
    ...over,
  };
}

interface Call { method: string; url: string; body?: unknown }

function serve(k: ReturnType<typeof know>, answers: Record<string, { status: number; body: unknown }> = {}, accounts: unknown[] = [demo, live, saxo]) {
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const json = (v: unknown, s = 200) => new Response(JSON.stringify(v), { status: s });
    for (const [part, a] of Object.entries(answers)) if (url.includes(part)) return json(a.body, a.status);
    if (url.endsWith("/api/v1/system/status")) return json(status);
    if (url.endsWith("/api/v1/accounts")) return json(accounts);
    if (url.includes("/knowledge/notes")) return json([]);
    if (url.includes("/api/v1/knowledge/sources")) return json({ title: "Forbidden" }, 403);
    if (url.includes("/api/v1/knowledge/feeds")) return json([]);
    if (url.endsWith("/api/v1/knowledge/hub")) return json({ setup: { available: false, repo: "", branch: "main", system: "", tokenSet: false }, uploads: [], imported: [], systems: 0, combined: [] });
    if (url.includes("/knowledge/versions")) return json([version]);
    if (url.includes("/knowledge/outcomes")) return json([outcome]);
    if (url.includes("/knowledge/whatif")) return json(whatIf({ trades: 0, actualCents: 0, whatIfCents: 0, kept: 0, skipped: 0, shrunk: 0, changed: 0, rows: [], from: undefined, to: undefined }));
    if (url.includes("/knowledge/settings")) return json({ ...k, mode: body.mode });
    if (url.includes("/knowledge/learn")) return json({ version: { ...version, seq: 3 }, positions: [8, 9], skipped: {} });
    if (url.includes("/knowledge/reset")) return json({ ...k, records: [], version: { ...version, seq: 3, reset: true } });
    if (url.includes("/knowledge")) return json(k);
    return new Response("{}", { status: 404 });
  });
  render(<ModeProvider><Knowledge /></ModeProvider>);
  return calls;
}

afterEach(() => vi.restoreAllMocks());

describe("Knowledge", () => {
  it("says when the FOMC dates need updating, and not before", async () => {
    serve(know({ fomcDatesNeedUpdate: true, fomcDatesUntil: "2028-01-26" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("FOMC dates need updating: the program's FOMC table ends on 2028-01-26");
    cleanup();
    vi.restoreAllMocks();
    serve(know());
    await screen.findByRole("table", { name: "Track records" });
    expect(screen.queryByText(/FOMC dates need updating/)).toBeNull();
  });

  it("shows the notes panel; the sources panel only for an admin the server accepts", async () => {
    serve(know());
    expect(await screen.findByText("No notes yet.")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Notes from public sources/ })).toBeInTheDocument();
    await waitFor(() => expect(screen.queryByText("Public sources (admin)")).toBeNull());
  });

  it("shows the records with their actions, the versions, the outcomes and the read-only parameters", async () => {
    serve(know());
    const table = await screen.findByRole("table", { name: "Track records" });
    const rows = within(table).getAllByRole("row");
    expect(rows[1]).toHaveTextContent("Share");
    expect(rows[1]).toHaveTextContent("AAPL");
    expect(rows[1]).toHaveTextContent("−1.00 R");
    expect(rows[1]).toHaveTextContent("−0.38 R");
    expect(rows[1]).toHaveTextContent("would skip"); // observe: only would
    expect(rows[2]).toHaveTextContent("would enlarge to 110 %");
    expect(await screen.findByRole("table", { name: "Versions" })).toHaveTextContent("after the close");
    const outs = await screen.findByRole("table", { name: "Outcomes" });
    expect(outs).toHaveTextContent("AAPL");
    expect(outs).toHaveTextContent("0.30 R");
    expect(outs).toHaveTextContent("$9.00");
    const params = screen.getByLabelText("Learning parameters");
    expect(params).toHaveTextContent("50 % to 150 %");
    expect(params).toHaveTextContent("−0.25 R");
    expect(screen.getByText(/it is not a forecast/)).toBeInTheDocument();
    // only accounts the agent trades are offered
    const sel = screen.getByLabelText("Account");
    expect(within(sel).queryByText(/Saxo/)).not.toBeInTheDocument();
    expect(sel).toHaveValue("d1");
  });

  it("switches the mode and explains each one", async () => {
    const calls = serve(know());
    const apply = await screen.findByLabelText(/Apply/);
    expect(screen.getByLabelText(/Observe/)).toBeChecked();
    expect(screen.getByText(/larger loss if the stop is hit/)).toBeInTheDocument();
    fireEvent.click(apply);
    await waitFor(() => expect(calls.some((c) => c.method === "PUT" && c.url.endsWith("/accounts/d1/knowledge/settings"))).toBe(true));
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ mode: "apply" });
    expect(await screen.findByText(/Learning is now apply/)).toBeInTheDocument();
  });

  it("keeps apply locked where the server says only an admin may, and everything for a viewer", async () => {
    serve(know({ canApply: false, canReset: false }));
    expect(await screen.findByLabelText(/Apply/)).toBeDisabled();
    expect(screen.getByLabelText(/Off/)).toBeEnabled();
    expect(screen.getByText(/only an admin can switch apply on/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Reset the track records/ })).not.toBeInTheDocument();
  });

  it("shows why learn now is not available, and learns when it is", async () => {
    const calls = serve(know({ canLearnNow: false, learnNowReason: "NYSE has not closed for the day" }));
    expect(await screen.findByLabelText("Learn now")).toHaveTextContent("NYSE has not closed");
    expect(screen.queryByRole("button", { name: /Learn now/ })).not.toBeInTheDocument();
    vi.restoreAllMocks();
    cleanup();
    const calls2 = serve(know());
    fireEvent.click(await screen.findByRole("button", { name: /Learn now/ }));
    expect(await screen.findByText(/Knowledge version 3: 2 closed trade/)).toBeInTheDocument();
    expect(calls2.some((c) => c.method === "POST" && c.url.endsWith("/accounts/d1/knowledge/learn"))).toBe(true);
    expect(calls.every((c) => c.method === "GET")).toBe(true);
  });

  it("resets only with the typed phrase, and shows the server's refusal", async () => {
    const calls = serve(know(), {});
    fireEvent.click(await screen.findByRole("button", { name: /Reset the track records/ }));
    const confirm = screen.getByRole("button", { name: "Reset" });
    expect(confirm).toBeDisabled();
    fireEvent.change(screen.getByLabelText(/Type/), { target: { value: "RESET KNOWLEDGE Practice" } });
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm);
    expect(await screen.findByText(/track records were reset/)).toBeInTheDocument();
    expect(calls.find((c) => c.url.endsWith("/knowledge/reset"))?.body).toEqual({ confirm: "RESET KNOWLEDGE Practice" });
  });

  it("shows a refused reset in the dialog", async () => {
    serve(know(), { "/knowledge/reset": { status: 403, body: { title: "Forbidden", status: 403, detail: "on a real-money account only an admin can reset the track records" } } });
    fireEvent.click(await screen.findByRole("button", { name: /Reset the track records/ }));
    fireEvent.change(screen.getByLabelText(/Type/), { target: { value: "RESET KNOWLEDGE Practice" } });
    fireEvent.click(screen.getByRole("button", { name: "Reset" }));
    expect(await screen.findByText(/only an admin can reset/)).toBeInTheDocument();
  });

  it("shows a Trading 212 practice account's outcomes in its own currency (85.15)", async () => {
    const t212 = { ...demo, platform: "trading212", currency: "GBP" };
    serve(know(), {}, [t212]);
    const outs = await screen.findByRole("table", { name: "Outcomes" });
    expect(outs).toHaveTextContent("£9.00");
    expect(outs).toHaveTextContent("£30.00");
    expect(outs).not.toHaveTextContent("$");
  });

  it("pages the outcomes after the last row's close time and position", async () => {
    const page = Array.from({ length: 50 }, (_, i) => ({ ...outcome, positionId: 100 - i }));
    const calls = serve(know(), { "/knowledge/outcomes": { status: 200, body: page } });
    fireEvent.click(await screen.findByRole("button", { name: "Older outcomes" }));
    await waitFor(() => expect(calls.filter((c) => c.url.includes("/knowledge/outcomes")).length).toBe(2));
    const next = calls.filter((c) => c.url.includes("/knowledge/outcomes"))[1].url;
    expect(next).toContain("beforePositionId=51");
    expect(next).toContain("before=" + encodeURIComponent(outcome.closedAt));
  });

  it("formats R and actions", () => {
    expect(r(-2500)).toBe("−0.25 R");
    expect(r(10000)).toBe("1.00 R");
    const rec = know().records[0];
    expect(actionText({ ...rec, action: "shrink", factorBp: 8000 } as never, "apply")).toBe("shrink to 80 %");
    expect(actionText({ ...rec, action: "none" } as never, "observe")).toBe("none");
  });

  it("says record and past results, never a claim about future results", () => {
    expect(source).toMatch(/past results/);
    expect(source).toMatch(/not a\s+forecast/);
    expect(source).not.toMatch(/profit/i);
  });
});

describe("Knowledge: what if the mode was apply", () => {
  it("shows the P&L as made, with apply and the difference, and lists the changed trades on demand", async () => {
    const calls = serve(know(), { "/knowledge/whatif": { status: 200, body: whatIf() } });
    expect(await screen.findByText("What if the mode was apply")).toBeInTheDocument();
    expect(await screen.findByTestId("whatif-actual")).toHaveTextContent("−$320.00");
    expect(screen.getByTestId("whatif-apply")).toHaveTextContent("−$290.00");
    expect(screen.getByTestId("whatif-diff")).toHaveTextContent("+$30.00");
    expect(screen.getByTestId("whatif-diff")).toHaveClass("text-success");
    expect(screen.getByText(/Over 14 closed trades/)).toHaveTextContent("apply would have skipped 1, shrunk 1, enlarged 0 and kept 12");
    expect(screen.getByText(/the trades apply might have opened instead are not known/)).toHaveTextContent("not a forecast");
    expect(screen.queryByRole("table", { name: "Trades apply would have changed" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Show the 2 trades apply would have changed" }));
    const rows = within(screen.getByRole("table", { name: "Trades apply would have changed" })).getAllByRole("row");
    expect(rows).toHaveLength(3);
    expect(rows[1]).toHaveTextContent("AAPL");
    expect(rows[1]).toHaveTextContent("skip");
    expect(rows[2]).toHaveTextContent("shrink to 80 %");
    expect(calls.some((c) => c.url.endsWith("/api/v1/accounts/d1/knowledge/whatif"))).toBe(true);
  });

  it("says when there is nothing to compare yet", async () => {
    serve(know());
    expect(await screen.findByText(/No learnt trades yet/)).toBeInTheDocument();
  });

  it("notes trades apply sized already", async () => {
    serve(know({ mode: "apply" }), { "/knowledge/whatif": { status: 200, body: whatIf({ mode: "apply", applied: 3, rows: [], changed: 0 }) } });
    expect(await screen.findByText(/3 were sized by apply already/)).toBeInTheDocument();
    expect(screen.getByText("P&L as made")).toBeInTheDocument();
  });
});
