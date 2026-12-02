import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionProvider } from "../lib/session";
import { ModeProvider } from "../lib/mode";
import { Watchlist } from "./Watchlist";

const me = {
  user: { id: "1", username: "admin", role: "admin", disabled: false, mustChangePassword: false, createdAt: "", updatedAt: "" },
  permissions: ["view", "agent.control", "settings.write"], via: "session", csrfToken: "c",
};

describe("Watchlist", () => {
  it("lists items with live quotes and eligibility", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      if (url.endsWith("/api/v1/auth/me")) return json(me);
      if (url.endsWith("/api/v1/system/status")) return json({ version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "2026-11-23T09:00:00Z", now: "2026-11-23T09:00:00Z",
        account: { id: "a1", name: "Main", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access: "owner", createdAt: "2026-11-23T09:00:00Z" } });
      if (url.endsWith("/api/v1/watchlist")) return json([{
        instrument: { instrumentId: 1001, symbol: "EXMP", name: "Example Corp", type: "Stocks", market: "NYSE" },
        eligibility: { realLong: true, checkedAt: "2026-11-23T09:00:00Z" }, addedBy: "admin", addedAt: "2026-11-23T09:00:00Z",
      }]);
      if (url.endsWith("/api/v1/watchlist/quotes")) return json([{ instrumentId: 1001, bid: "189.1", ask: "189.2", at: "2026-11-23T09:00:00Z", delayed: true }]);
      return new Response("{}", { status: 404 });
    });
    render(<SessionProvider><ModeProvider><Watchlist /></ModeProvider></SessionProvider>);
    expect(await screen.findByText("EXMP")).toBeInTheDocument();
    expect(await screen.findByText("189.1")).toBeInTheDocument();
    expect(screen.getByText("delayed")).toBeInTheDocument();
    expect(screen.getByText(/real share x1/)).toBeInTheDocument();
    expect(await screen.findByLabelText("Search instruments")).toBeInTheDocument();
  });
});

describe("Watchlist empty (R25)", () => {
  const acct = (id: string, name: string, ownerName = "admin") =>
    ({ id, name, ownerId: "1", ownerName, mode: "demo", platform: "etoro", envKeys: false, access: "owner", createdAt: "2026-11-23T09:00:00Z" });
  // serve has two accounts: a1 (current, empty) and a2; switching changes the current one and
  // its watchlist.
  function serve(counts: { account: ReturnType<typeof acct>; count: number }[]) {
    let current = "a1";
    const puts: unknown[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      if (url.endsWith("/api/v1/auth/me")) return json(me);
      if (url.endsWith("/api/v1/system/status")) {
        return json({ version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "",
          account: counts.find((c) => c.account.id === current)?.account });
      }
      if (url.endsWith("/api/v1/watchlist/counts")) return json(counts.map((c) => ({ ...c, current: c.account.id === current })));
      if (url.endsWith("/api/v1/watchlist")) {
        return json(current === "a1" ? [] : [{
          instrument: { instrumentId: 1001, symbol: "EXMP", name: "Example Corp", type: "Stocks", market: "NYSE" },
          eligibility: { realLong: true }, addedBy: "albie", addedAt: "2026-11-23T09:00:00Z",
        }]);
      }
      if (url.endsWith("/api/v1/accounts/current") && init?.method === "PUT") {
        const body = JSON.parse(String(init.body));
        puts.push(body);
        current = body.accountId;
        return json(counts.find((c) => c.account.id === current)?.account);
      }
      if (url.endsWith("/api/v1/watchlist/quotes")) return json([]);
      return new Response("{}", { status: 404 });
    });
    render(<SessionProvider><ModeProvider><Watchlist /></ModeProvider></SessionProvider>);
    return puts;
  }

  afterEach(() => vi.restoreAllMocks());

  it("says whose watchlist is empty and links the accounts that have shares", async () => {
    const puts = serve([{ account: acct("a1", "Admin demo"), count: 0 }, { account: acct("a2", "Albie demo", "albie"), count: 3 }]);
    const empty = await screen.findByLabelText("Empty watchlist");
    expect(empty).toHaveTextContent("Admin demo has no shares on its watchlist.");
    expect(await screen.findByText(/Shares are on the watchlist of/)).toHaveTextContent("Albie demo (3 shares)");
    expect(empty).toHaveTextContent("Each eToro account has its own watchlist");
    fireEvent.click(screen.getByRole("button", { name: "Albie demo" }));
    expect(await screen.findByText("EXMP")).toBeInTheDocument();
    expect(puts).toEqual([{ accountId: "a2" }]);
  });

  it("names no other account when none has shares", async () => {
    serve([{ account: acct("a1", "Admin demo"), count: 0 }, { account: acct("a2", "Other"), count: 0 }]);
    expect(await screen.findByLabelText("Empty watchlist")).toHaveTextContent("Admin demo has no shares on its watchlist.");
    await waitFor(() => expect(screen.queryByText(/Shares are on the watchlist of/)).not.toBeInTheDocument());
  });
});

describe("Watchlist themes, file and holdings (R27)", () => {
  const status = (access: string) => ({ version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "",
    account: { id: "a1", name: "Main", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access, createdAt: "2026-11-23T09:00:00Z" } });
  const items = [
    {
      instrument: { instrumentId: 1001, symbol: "EXMP", name: "Example Corp", type: "Stocks", market: "NYSE" },
      eligibility: { realLong: true }, addedBy: "admin", addedAt: "2026-11-23T09:00:00Z", themeId: "t1",
      holding: { instrumentId: 1001, symbol: "EXMP", name: "Example Corp", market: "NYSE", positions: 1, units: "2", valueCents: 40000, costCents: 39000, pnlCents: 1000, ours: 1, shorts: 0 },
    },
    {
      instrument: { instrumentId: 1002, symbol: "BARC.L", name: "Barclays", type: "Stocks", market: "LSE" },
      eligibility: { realLong: true }, addedBy: "admin", addedAt: "2026-11-23T09:00:00Z",
    },
  ];
  const themes = [{ id: "t1", name: "Tech", keywords: ["tech"], industryId: 0, enabled: true, instruments: [1001], shares: [], createdAt: "", updatedAt: "" },
    { id: "t2", name: "Banks", keywords: ["bank"], industryId: 0, enabled: true, instruments: [], shares: [], createdAt: "", updatedAt: "" }];
  const copyJob = (state: string, checked: number) => ({
    id: "c1", fromAccountId: "a2", fromName: "T212 Test", intoName: "Main", by: "admin", state, shares: 2, checked, startedAt: new Date().toISOString(),
    ...(state === "done" ? { finishedAt: new Date().toISOString(), result: {
      added: ["BARC.L"], already: ["EXMP"], skipped: [], themesCreated: ["UK", "Banks"], themesUpdated: [], themesUnchanged: [], themesSkipped: [], notes: [] } } : {}),
  });
  let copied = false;
  let copyReads = 0;
  function serve(canEdit: boolean) {
    copied = false;
    copyReads = 0;
    const posts: { url: string; body: unknown }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      if (init?.method === "POST") posts.push({ url, body: init.body ? JSON.parse(String(init.body)) : null });
      if (url.endsWith("/api/v1/auth/me")) return json(me);
      if (url.endsWith("/api/v1/system/status")) return json(status(canEdit ? "owner" : "view"));
      if (url.endsWith("/api/v1/watchlist/platform")) return json([
        { id: "w1", name: "Tech", type: "Static", isDefault: false, shares: 3, others: 0 },
        { id: "w2", name: "My Watchlist", type: "Default", isDefault: true, shares: 2, others: 1 },
      ]);
      if (url.endsWith("/api/v1/watchlist/platform/w2/import")) return json({
        added: ["AAPL"], already: ["EXMP"], skipped: [], themesCreated: [], themesUpdated: [], themesUnchanged: [], themesSkipped: [],
        notes: ["1 entries that are not shares (people) were left out"] });
      if (url.endsWith("/api/v1/watchlist")) return json(items);
      if (url.endsWith("/api/v1/themes")) return json(themes);
      if (url.endsWith("/api/v1/watchlist/overview")) return json({ canEdit, holdings: {
        known: true, stale: false, currency: "USD", asOf: "2026-11-23T09:00:00Z", watchlistValueCents: 40000, watchlistPnlCents: 1000, watchlistPositions: 1,
        notOnWatchlist: [{ instrumentId: 7, symbol: "MSFT", name: "Microsoft", market: "NYSE", positions: 1, units: "1.5", valueCents: 60000, costCents: 60000, pnlCents: 0, ours: 0, shorts: 0 }],
      } });
      if (url.endsWith("/api/v1/watchlist/quotes")) return json([]);
      if (url.endsWith("/api/v1/watchlist/theme-proposals")) return json({
        proposals: [{ instrumentId: 1002, symbol: "BARC.L", themeId: "t2", themeName: "Banks", score: 3, reasons: ["name contains “bank”"] }], unmatched: [], notes: [] });
      if (url.endsWith("/api/v1/watchlist/theme-assignments")) return json({ changedThemes: 1 });
      if (url.endsWith("/api/v1/accounts")) return json([
        { id: "a1", name: "Main", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access: "owner", createdAt: "", platform: "etoro" },
        { id: "a2", name: "T212 Test", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access: "owner", createdAt: "", platform: "trading212" },
        { id: "a3", name: "Old", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access: "view", createdAt: "", platform: "etoro" },
      ]);
      if (url.endsWith("/api/v1/watchlist/copy")) { copied = true; return new Response(JSON.stringify(copyJob("running", 0)), { status: 202 }); }
      if (url.endsWith("/api/v1/watchlist/copy-jobs")) return json(copied ? [copyJob(++copyReads > 1 ? "done" : "running", copyReads > 1 ? 2 : 1)] : []);
      if (url.endsWith("/api/v1/watchlist/import")) return json({
        added: ["AAPL"], already: ["EXMP"], skipped: [{ instrumentId: 3, name: "SAP.DE", reason: "only shares listed in London (LSE), New York (NYSE/NASDAQ) or Sydney (ASX) can be traded" }],
        themesCreated: ["Space"], themesUpdated: [], themesUnchanged: ["Tech"], themesSkipped: [], notes: [] });
      return new Response("{}", { status: 404 });
    });
    render(<SessionProvider><ModeProvider><Watchlist /></ModeProvider></SessionProvider>);
    return posts;
  }
  afterEach(() => vi.restoreAllMocks());

  it("puts the theme dropdown right after Eligibility and assigns through the server", async () => {
    const posts = serve(true);
    const select = await screen.findByLabelText("Theme for BARC.L");
    const heads = screen.getAllByRole("columnheader").map((h) => h.textContent);
    expect(heads.indexOf("Theme")).toBe(heads.indexOf("Eligibility") + 1);
    expect(heads).toContain("Exchange");
    expect(heads).toContain("Holding");
    expect((screen.getByLabelText("Theme for EXMP") as HTMLSelectElement).value).toBe("t1");
    expect(Array.from((select as HTMLSelectElement).options).map((o) => o.text)).toEqual(["— none —", "Banks", "Tech", "+ New theme…"]);
    fireEvent.change(select, { target: { value: "t2" } });
    await waitFor(() => expect(posts).toContainEqual({ url: "/api/v1/watchlist/theme-assignments", body: { assignments: [{ instrumentId: 1002, themeId: "t2" }] } }));
  });

  it("filters by theme with chips", async () => {
    serve(true);
    const group = await screen.findByRole("group", { name: "Filter by theme" });
    await screen.findByText("BARC.L");
    expect(Array.from(group.querySelectorAll("button")).map((b) => b.textContent)).toEqual(["All", "Banks", "Tech", "No theme"]);
    fireEvent.click(screen.getByRole("button", { name: "Tech" }));
    expect(screen.getByRole("button", { name: "Tech" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.queryByText("BARC.L")).not.toBeInTheDocument();
    expect(screen.getAllByText("EXMP").length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: "No theme" }));
    expect(screen.getByText("BARC.L")).toBeInTheDocument();
    expect(screen.queryByText("Example Corp")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Banks" }));
    expect(screen.getByText("No share matches this filter.")).toBeInTheDocument();
  });

  it("shows sub-themes under their parent, and a theme's filter includes them (R68)", async () => {
    const banks = themes[1] as { parentId?: string };
    const barc = items[1] as { themeId?: string };
    banks.parentId = "t1"; barc.themeId = "t2"; // Banks under Tech; BARC.L in Banks
    try {
      serve(true);
      const group = await screen.findByRole("group", { name: "Filter by theme" });
      await screen.findByText("BARC.L");
      expect(Array.from(group.querySelectorAll("button")).map((b) => b.textContent)).toEqual(["All", "Tech", "Banks", "No theme"]);
      expect(screen.getByRole("button", { name: "Banks" }).querySelector(".bi-arrow-return-right")).not.toBeNull();
      const picker = screen.getByLabelText("Theme for EXMP") as HTMLSelectElement;
      expect(Array.from(picker.options).map((o) => o.text)).toEqual(["— none —", "Tech", "\u00a0\u00a0↳ Banks", "+ New theme…"]);
      fireEvent.click(screen.getByRole("button", { name: "Tech" }));
      expect(screen.getByText("BARC.L")).toBeInTheDocument(); // in a sub-theme of Tech
      expect(screen.getAllByText("EXMP").length).toBeGreaterThan(0);
      fireEvent.click(screen.getByRole("button", { name: "Banks" }));
      expect(screen.getByText("BARC.L")).toBeInTheDocument();
      expect(screen.queryByText("Example Corp")).not.toBeInTheDocument();
    } finally {
      delete banks.parentId; delete barc.themeId;
    }
  });

  it("links the export and shows the import result", async () => {
    const posts = serve(true);
    const link = await screen.findByRole("link", { name: "Download the watchlist and themes (one JSON file)" });
    expect(link).toHaveAttribute("href", "/api/v1/watchlist/export");
    expect(link).toHaveAttribute("download");
    const file = new File([JSON.stringify({ version: 1, watchlist: [], themes: [] })], "w.json", { type: "application/json" });
    fireEvent.change(screen.getByLabelText("Watchlist file"), { target: { files: [file] } });
    const res = await screen.findByRole("status", { name: "Import result" });
    expect(res).toHaveTextContent("1 share added, 1 already there, 1 refused; themes 1 created, 0 updated, 1 unchanged.");
    expect(res).toHaveTextContent("Not added: SAP.DE — only shares listed in London");
    expect(res.className).toContain("alert-warning");
    expect(posts).toContainEqual({ url: "/api/v1/watchlist/import", body: { version: 1, watchlist: [], themes: [] } });
  });

  it("imports one of the account's eToro watchlists (R46)", async () => {
    const posts = serve(true);
    fireEvent.click(await screen.findByRole("button", { name: "Import a watchlist from eToro" }));
    const pick = await screen.findByLabelText("eToro watchlist");
    expect((pick as HTMLSelectElement).value).toBe("w2"); // the default list first
    expect(Array.from((pick as HTMLSelectElement).options).map((o) => o.text)).toEqual(["Tech (3 shares)", "My Watchlist (2 shares)"]);
    expect(screen.getByText(/1 people on this list are left out/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Import" }));
    const res = await screen.findByRole("status", { name: "Import result" });
    expect(res).toHaveTextContent("1 share added, 1 already there");
    expect(posts).toContainEqual({ url: "/api/v1/watchlist/platform/w2/import", body: null });
    expect(screen.queryByLabelText("eToro watchlist")).not.toBeInTheDocument();
  });

  it("copies the watchlist and themes from another account (R78)", async () => {
    const posts = serve(true);
    fireEvent.click(await screen.findByRole("button", { name: "Copy the watchlist and themes from another account" }));
    const pick = await screen.findByLabelText("From") as HTMLSelectElement;
    // every other account, on any platform; not the current one
    expect(Array.from(pick.options).map((o) => o.text)).toEqual(["demo · Trading 212 · T212 Test", "demo · eToro · Old"]);
    fireEvent.click(screen.getByRole("button", { name: "Copy into Main" }));
    // R80: it runs on the server; the page shows how far it got, then the result
    const progress = await screen.findByRole("status", { name: "Copy in progress" });
    expect(progress).toHaveTextContent("Copying the watchlist and themes from T212 Test into Main");
    expect(progress).toHaveTextContent("You can leave this page");
    expect(posts).toContainEqual({ url: "/api/v1/watchlist/copy", body: { fromAccountId: "a2" } });
    expect(screen.queryByLabelText("From")).not.toBeInTheDocument();
    const res = await screen.findByRole("status", { name: "Import result" }, { timeout: 6000 });
    expect(res).toHaveTextContent("1 share added, 1 already there");
    expect(screen.queryByRole("status", { name: "Copy in progress" })).not.toBeInTheDocument();
  }, 10_000); // the page reads the job every 2 s

  it("refuses a file that is not JSON before sending it", async () => {
    const posts = serve(true);
    await screen.findByRole("link", { name: "Download the watchlist and themes (one JSON file)" });
    fireEvent.change(screen.getByLabelText("Watchlist file"), { target: { files: [new File(["not json"], "w.json")] } });
    expect(await screen.findByText("The file is not JSON.")).toBeInTheDocument();
    expect(posts.filter((p) => p.url.endsWith("/import"))).toEqual([]);
  });

  it("proposes themes and changes nothing until accepted", async () => {
    const posts = serve(true);
    fireEvent.click(await screen.findByRole("button", { name: "Auto-assign themes" }));
    const card = await screen.findByLabelText("Proposed themes");
    expect(card).toHaveTextContent("BARC.L");
    expect(card).toHaveTextContent("score 3: name contains “bank”");
    expect(posts.filter((p) => p.url.endsWith("/theme-assignments"))).toEqual([]);
    fireEvent.click(screen.getByRole("button", { name: "Accept every proposal" }));
    await waitFor(() => expect(posts).toContainEqual({ url: "/api/v1/watchlist/theme-assignments", body: { assignments: [{ instrumentId: 1002, themeId: "t2" }] } }));
  });

  it("shows holdings, the exchange and who opened them", async () => {
    serve(true);
    const cell = await screen.findByLabelText("Holding of EXMP");
    expect(cell).toHaveTextContent("2 sh · $400.00");
    expect(cell).toHaveTextContent("P&L $10.00");
    expect(cell).toHaveTextContent("cactusTrade");
    expect(screen.getByText("NYSE / NASDAQ")).toBeInTheDocument();
    expect(screen.getByText("LSE")).toBeInTheDocument();
    const sum = screen.getByLabelText("Holdings");
    expect(sum).toHaveTextContent("$400.00 on watchlist shares (1 position, P&L $10.00)");
    expect(screen.getByLabelText("Held but not on the watchlist")).toHaveTextContent("MSFT 1.5 sh · $600.00");
  });

  it("shows the theme as text and no tools when the server says the caller cannot edit", async () => {
    serve(false);
    expect(await screen.findByText("Tech", { selector: "td span" })).toBeInTheDocument();
    expect(screen.queryByLabelText("Theme for EXMP")).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Auto-assign themes" })).not.toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "Download the watchlist and themes (one JSON file)" })).not.toBeInTheDocument();
  });
});

describe("Watchlist on a Trading 212 practice account (R45.11)", () => {
  it("shows each share's match and lets the owner confirm it after seeing both names and the ISIN", async () => {
    let confirmed = false;
    const posts: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      if (url.endsWith("/api/v1/auth/me")) return json(me);
      if (url.endsWith("/api/v1/system/status")) return json({ version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "",
        account: { id: "t1", name: "Practice", ownerId: "1", ownerName: "admin", mode: "demo", platform: "trading212", envKeys: false, access: "owner", createdAt: "", currency: "GBP" } });
      if (url.endsWith("/match/confirm") && init?.method === "POST") {
        posts.push(url);
        confirmed = true;
        return json({ instrumentId: 1, ticker: "BARCl_EQ", isin: "GB0031348658", status: "confirmed" });
      }
      if (url.endsWith("/api/v1/watchlist")) return json([{
        instrument: { instrumentId: 1, symbol: "BARC.L", name: "Barclays", type: "Stocks", market: "LSE" },
        eligibility: { realLong: false, reason: "(unchecked)" }, addedBy: "admin", addedAt: "2026-11-23T09:00:00Z",
        brokerMatch: { instrumentId: 1, ticker: "BARCl_EQ", isin: "GB0031348658", name: "Barclays PLC", currency: "GBX", status: confirmed ? "confirmed" : "unconfirmed" },
      }]);
      return new Response("{}", { status: 404 });
    });
    render(<SessionProvider><ModeProvider><Watchlist /></ModeProvider></SessionProvider>);
    expect(await screen.findByText("BARCl_EQ")).toBeInTheDocument();
    expect(screen.getByText("not confirmed")).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "Confirm the Trading 212 match of BARC.L" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent("Barclays PLC");
    expect(dialog).toHaveTextContent("GB0031348658");
    fireEvent.click(screen.getByRole("button", { name: /Confirm the match/ }));
    await waitFor(() => expect(posts).toEqual(["/api/v1/watchlist/1/match/confirm"]));
    expect(await screen.findByText("confirmed")).toBeInTheDocument();
  });
});

describe("Watchlist search and new themes (R60)", () => {
  const status = { version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "",
    account: { id: "a1", name: "Main", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access: "owner", createdAt: "2026-11-23T09:00:00Z" } };
  const share = (instrumentId: number, symbol: string, market?: string) => ({ instrumentId, symbol, name: "BHP Group", type: "Stocks", market });
  const answered = (question: string) => ({ id: "q1", question, by: "admin", state: "done", startedAt: "2026-12-01T14:00:00Z", finishedAt: "2026-12-01T14:01:00Z",
    answer: { question, model: "claude-test", costUsd: "0.0123", inputTokens: 1, outputTokens: 1,
      shares: [
        { instrument: share(5, "TSLA", "NYSE"), reason: "<b>Largest</b> EV maker by value", sources: ["https://news.example/tsla"] },
        { instrument: share(1, "BHP", "NYSE"), reason: "already watched", sources: [] },
      ],
      refused: [{ symbol: "BYD", reason: "exchange: must be LSE, NYSE, NASDAQ or ASX" }] } });
  function serve(opts: { earlier?: string } = {}) {
    let asked = "";
    const items: unknown[] = [{ instrument: share(1, "BHP", "NYSE"), eligibility: { realLong: true }, addedBy: "admin", addedAt: "2026-11-23T09:00:00Z" }];
    const themes = [{ id: "t1", name: "Mining", keywords: ["mining"], industryId: 0, enabled: true, instruments: [], shares: [], createdAt: "", updatedAt: "" }];
    const posts: { url: string; body: unknown }[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200 });
      const body = init?.body ? JSON.parse(String(init.body)) : null;
      if (init?.method === "POST") posts.push({ url, body });
      if (url.endsWith("/api/v1/auth/me")) return json(me);
      if (url.endsWith("/api/v1/system/status")) return json(status);
      if (url.includes("/api/v1/instruments/search?q=bhp")) {
        return json([share(1, "BHP", "NYSE"), share(2, "BHP.L", "LSE"), share(3, "BHP.ASX", "ASX"), share(4, "BHP.DE")]);
      }
      if (url.endsWith("/api/v1/instruments/ask") && init?.method === "POST") {
        asked = body.question;
        return new Response(JSON.stringify({ id: "q1", question: asked, by: "admin", state: "running", startedAt: "2026-12-01T14:00:00Z" }), { status: 202 });
      }
      if (url.endsWith("/api/v1/instruments/ask")) {
        if (!asked) return json(opts.earlier ? [answered(opts.earlier)] : []);
        return json([answered(asked)]);
      }
      if (url.endsWith("/api/v1/watchlist") && init?.method === "POST") {
        const added = { instrument: share(body.instrumentId, body.instrumentId === 2 ? "BHP.L" : "BHP.ASX", body.instrumentId === 2 ? "LSE" : "ASX"), eligibility: { realLong: true }, addedBy: "admin", addedAt: "" };
        items.push(added);
        return json(added);
      }
      if (url.endsWith("/api/v1/watchlist")) return json(items);
      if (url.endsWith("/api/v1/themes") && init?.method === "POST") {
        const t = { ...body, id: "t2", shares: [], createdAt: "", updatedAt: "" };
        themes.push(t);
        return json(t);
      }
      if (url.endsWith("/api/v1/themes")) return json(themes);
      if (url.endsWith("/api/v1/watchlist/overview")) return json({ canEdit: true, holdings: { known: false, stale: false, currency: "USD", watchlistValueCents: 0, watchlistPnlCents: 0, watchlistPositions: 0, notOnWatchlist: [] } });
      if (url.endsWith("/api/v1/watchlist/quotes")) return json([]);
      if (url.endsWith("/api/v1/watchlist/theme-assignments")) return json({ changedThemes: 1 });
      return new Response("{}", { status: 404 });
    });
    render(<SessionProvider><ModeProvider><Watchlist /></ModeProvider></SessionProvider>);
    return posts;
  }
  afterEach(() => vi.restoreAllMocks());

  async function search() {
    fireEvent.change(await screen.findByLabelText("Search instruments"), { target: { value: "bhp" } });
    fireEvent.click(screen.getByRole("button", { name: /Search/ }));
    return screen.findByRole("list", { name: "Search results" });
  }

  it("labels shares already on the watchlist and keeps the results after an add", async () => {
    const posts = serve();
    const list = await search();
    expect(list.querySelectorAll("li")).toHaveLength(4);
    expect(screen.getByLabelText("BHP is on the watchlist")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Add BHP" })).not.toBeInTheDocument();
    expect(screen.getByText("not tradable here")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add BHP.L" }));
    expect(await screen.findByLabelText("BHP.L is on the watchlist")).toBeInTheDocument();
    expect(posts).toContainEqual({ url: "/api/v1/watchlist", body: { instrumentId: 2 } });
    // the list is still there, with the other listing still to add
    expect(screen.getByRole("list", { name: "Search results" }).querySelectorAll("li")).toHaveLength(4);
    expect(screen.getByRole("button", { name: "Add BHP.ASX" })).toBeEnabled();
    expect((screen.getByLabelText("Search instruments") as HTMLInputElement).value).toBe("bhp");
    fireEvent.click(screen.getByRole("button", { name: "Clear the results" }));
    expect(screen.queryByRole("list", { name: "Search results" })).not.toBeInTheDocument();
  });

  it("creates a theme that does not exist and puts the share in it", async () => {
    const posts = serve();
    await search();
    const results = screen.getByRole("list", { name: "Search results" });
    const picker = results.querySelector("select[aria-label='Theme for BHP']") as HTMLSelectElement;
    fireEvent.change(picker, { target: { value: "__new_theme__" } });
    const name = within(results).getByLabelText("New theme for BHP");
    fireEvent.change(name, { target: { value: " Australia " } });
    fireEvent.click(within(results).getByRole("button", { name: "Put BHP into this theme" }));
    await waitFor(() => expect(posts).toContainEqual({ url: "/api/v1/watchlist/theme-assignments", body: { assignments: [{ instrumentId: 1, themeId: "t2" }] } }));
    expect(posts).toContainEqual({ url: "/api/v1/themes", body: { name: "Australia", keywords: [], industryId: 0, enabled: true, instruments: [1] } });
  });

  it("uses a theme of that name when it exists (any case)", async () => {
    const posts = serve();
    const select = await screen.findByRole("combobox", { name: "Theme for BHP" });
    fireEvent.change(select, { target: { value: "__new_theme__" } });
    fireEvent.change(screen.getByLabelText("New theme for BHP"), { target: { value: "mining" } });
    fireEvent.click(screen.getByRole("button", { name: "Put BHP into this theme" }));
    await waitFor(() => expect(posts).toContainEqual({ url: "/api/v1/watchlist/theme-assignments", body: { assignments: [{ instrumentId: 1, themeId: "t1" }] } }));
    expect(posts.some((p) => p.url === "/api/v1/themes")).toBe(false);
  });

  it("answers a question in plain words with shares to add, and adds nothing by itself", async () => {
    const posts = serve();
    fireEvent.change(await screen.findByLabelText("Search instruments"), { target: { value: "the top 10 electric automotive companies" } });
    fireEvent.click(screen.getByRole("button", { name: /Ask/ }));
    // it runs in the background; the page says so and that the user may leave
    expect(await screen.findByRole("status")).toHaveTextContent("You can leave this page");
    const list = await screen.findByRole("list", { name: "Search results" }, { timeout: 5000 });
    expect(posts).toContainEqual({ url: "/api/v1/instruments/ask", body: { question: "the top 10 electric automotive companies" } });
    expect(posts.some((p) => p.url === "/api/v1/watchlist")).toBe(false);
    expect(list.querySelectorAll("li")).toHaveLength(2);
    // the model's text is plain text: no markup, sources are not links
    expect(within(list).getByText("<b>Largest</b> EV maker by value")).toBeInTheDocument();
    expect(within(list).getByText("https://news.example/tsla").tagName).toBe("SPAN");
    expect(list.querySelector("a")).toBeNull();
    expect(screen.getByLabelText("BHP is on the watchlist")).toBeInTheDocument();
    expect(screen.getByLabelText("About the answer")).toHaveTextContent("2 shares for “the top 10 electric automotive companies” · answered by claude-test · cost $0.0123");
    expect(screen.getByText("1 named but not shown")).toBeInTheDocument();
    fireEvent.click(within(list).getByRole("button", { name: "Add TSLA" }));
    await waitFor(() => expect(posts).toContainEqual({ url: "/api/v1/watchlist", body: { instrumentId: 5 } }));
  });

  it("shows the answer to a question asked before leaving the page", async () => {
    serve({ earlier: "the top 10 electric automotive companies" });
    const list = await screen.findByRole("list", { name: "Search results" });
    expect(within(list).getByText("TSLA")).toBeInTheDocument();
    expect(screen.getByLabelText("About the answer")).toHaveTextContent("2 shares for “the top 10 electric automotive companies”");
    expect((screen.getByLabelText("Search instruments") as HTMLInputElement).value).toBe("the top 10 electric automotive companies");
  });
});

describe("Watchlist removal (R69)", () => {
  afterEach(() => vi.restoreAllMocks());
  const status = { version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "",
    account: { id: "a1", name: "Main", ownerId: "1", ownerName: "admin", mode: "demo", envKeys: false, access: "owner", createdAt: "2026-11-23T09:00:00Z" } };
  function serve(refuse = false) {
    const deletes: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      const json = (v: unknown, code = 200) => new Response(JSON.stringify(v), { status: code });
      if (init?.method === "DELETE") {
        deletes.push(url);
        if (refuse) return json({ title: "Conflict", status: 409, detail: "BARC.L is in use and was not removed: cactusTrade holds 1 open position in it" }, 409);
        return new Response(null, { status: 204 });
      }
      if (url.endsWith("/api/v1/auth/me")) return json(me);
      if (url.endsWith("/api/v1/system/status")) return json(status);
      if (url.endsWith("/api/v1/watchlist")) return json([
        { instrument: { instrumentId: 1001, symbol: "EXMP", name: "Example Corp", type: "Stocks", market: "NYSE" }, eligibility: { realLong: true }, addedBy: "admin", addedAt: "", origin: "user",
          inUse: "cactusTrade holds 1 open position in it" },
        { instrument: { instrumentId: 1002, symbol: "BARC.L", name: "Barclays", type: "Stocks", market: "LSE" }, eligibility: { realLong: true }, addedBy: "admin", addedAt: "", origin: "user" },
      ]);
      if (url.endsWith("/api/v1/watchlist/overview")) return json({ canEdit: true, holdings: { known: false, stale: false, currency: "USD", watchlistValueCents: 0, watchlistPnlCents: 0, watchlistPositions: 0, notOnWatchlist: [] } });
      if (url.endsWith("/api/v1/themes") || url.endsWith("/api/v1/watchlist/quotes") || url.endsWith("/api/v1/instruments/ask")) return json([]);
      return new Response("{}", { status: 404 });
    });
    render(<SessionProvider><ModeProvider><Watchlist /></ModeProvider></SessionProvider>);
    return deletes;
  }

  it("asks before removing, and only removes on confirm", async () => {
    const deletes = serve();
    fireEvent.click(await screen.findByRole("button", { name: "Remove BARC.L" }));
    expect(await screen.findByText("Remove BARC.L from the watchlist?")).toBeInTheDocument();
    expect(deletes).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Cancel" }));
    expect(deletes).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Remove BARC.L" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    await waitFor(() => expect(deletes).toEqual(["/api/v1/watchlist/1002"]));
  });

  it("does not offer to remove a share in use, and says why", async () => {
    serve();
    const btn = await screen.findByRole("button", { name: "Remove EXMP" });
    expect(btn).toBeDisabled();
    expect(btn.parentElement).toHaveAttribute("title", "Cannot be removed now: cactusTrade holds 1 open position in it");
  });

  it("shows the server's refusal", async () => {
    serve(true);
    fireEvent.click(await screen.findByRole("button", { name: "Remove BARC.L" }));
    fireEvent.click(await screen.findByRole("button", { name: "Remove" }));
    expect(await screen.findByText(/is in use and was not removed/)).toBeInTheDocument();
  });
});
