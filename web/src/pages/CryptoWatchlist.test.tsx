import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionProvider } from "../lib/session";
import { ModeProvider } from "../lib/mode";
import { CryptoWatchlist } from "./CryptoWatchlist";
import source from "./CryptoWatchlist.tsx?raw";

// The crypto watchlist page (R96, D91): coins only, the share watchlist's search and Ask, add
// and remove (asked in the page), eToro's stop minimum per coin; explained on Trading 212.

const me = {
  user: { id: "1", username: "admin", role: "admin", disabled: false, mustChangePassword: false, createdAt: "", updatedAt: "" },
  permissions: ["view", "agent.control", "agent.kill", "settings.write"], via: "session", csrfToken: "c",
};
const account = { id: "a1", name: "Main demo", ownerId: "1", ownerName: "admin", mode: "demo", platform: "etoro", envKeys: false, access: "owner", createdAt: "" };
const btc = { instrumentId: 100000, symbol: "BTC", name: "Bitcoin", type: "Crypto", exchangeId: 8, market: "CRYPTO" };
const eth = { instrumentId: 100001, symbol: "ETH", name: "Ethereum", type: "Crypto", exchangeId: 8, market: "CRYPTO" };
const item = (in_: typeof btc, minBp?: number) => ({
  instrument: in_, eligibility: { realLong: true, checkedAt: "2026-12-05T10:00:00Z", longStopMinBp: minBp, longStopMaxBp: minBp ? 10000 : undefined },
  addedBy: "admin", addedAt: "2026-12-05T10:00:00Z", origin: "user",
});

interface Call { method: string; url: string; body?: unknown }

// serve is a small stateful server: the crypto watchlist holds BTC; search finds BTC and ETH;
// a question runs once and then ends with ETH; adding and removing change the list.
function serve(opts: { acct?: typeof account; access?: string; perms?: string[] } = {}) {
  const acct = { ...(opts.acct ?? account), access: opts.access ?? (opts.acct ?? account).access };
  let list = [item(btc, 1000)];
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });
    if (url.endsWith("/api/v1/auth/me")) return json({ ...me, permissions: opts.perms ?? me.permissions });
    if (url.endsWith("/api/v1/system/status")) return json({ version: "0.1.0", build: "1", mode: "demo", agentState: "stopped", database: "sqlite", startedAt: "", now: "", account: acct });
    if (url.endsWith("/api/v1/crypto/watchlist") && method === "GET") return json(list);
    if (url.endsWith("/api/v1/crypto/watchlist") && method === "POST") {
      list = [...list, item(eth, 1000)];
      return json(item(eth, 1000), 201);
    }
    if (url.startsWith("/api/v1/crypto/watchlist/") && method === "DELETE") {
      const id = Number(url.split("/").pop());
      list = list.filter((w) => w.instrument.instrumentId !== id);
      return new Response(null, { status: 204 });
    }
    if (url.startsWith("/api/v1/crypto/search")) return json([btc, eth]);
    if (url.endsWith("/api/v1/crypto/ask") && method === "POST") {
      return json({ id: "j1", question: body.question, by: "admin", state: "running", startedAt: "2026-12-05T10:00:00Z" }, 202);
    }
    if (url.endsWith("/api/v1/crypto/ask")) {
      if (!calls.some((c) => c.method === "POST" && c.url.endsWith("/crypto/ask"))) return json([]);
      return json([{
        id: "j1", question: "the five largest coins", by: "admin", state: "done", startedAt: "2026-12-05T10:00:00Z", finishedAt: "2026-12-05T10:01:00Z",
        answer: { question: "the five largest coins", shares: [{ instrument: eth, reason: "the second largest coin", sources: ["https://news.example/eth"] }], refused: [], model: "m", costUsd: "0.01" },
      }]);
    }
    return new Response("{}", { status: 404 });
  });
  render(<MemoryRouter><SessionProvider><ModeProvider><CryptoWatchlist /></ModeProvider></SessionProvider></MemoryRouter>);
  return { calls };
}

afterEach(() => vi.restoreAllMocks());

describe("CryptoWatchlist (R96, D91)", () => {
  it("lists the coins with eToro's stop minimum", async () => {
    serve();
    const table = await screen.findByRole("table", { name: "Coins" });
    expect(within(table).getByText("BTC")).toBeInTheDocument();
    expect(within(table).getByText("Bitcoin")).toBeInTheDocument();
    expect(within(table).getByLabelText("Stop minimum of BTC")).toHaveTextContent("10 % below the entry");
    expect(within(table).getByText(/the coin itself x1/)).toBeInTheDocument();
  });

  it("searches coins and adds one", async () => {
    const { calls } = serve();
    await screen.findByRole("table", { name: "Coins" });
    fireEvent.change(screen.getByLabelText("Search coins"), { target: { value: "bit" } });
    fireEvent.click(screen.getByRole("button", { name: /Search/ }));
    const found = await screen.findByRole("list", { name: "Coins found" });
    expect(within(found).getByLabelText("BTC is on the crypto watchlist")).toBeInTheDocument();
    fireEvent.click(within(found).getByRole("button", { name: "Add ETH" }));
    await waitFor(() => expect(within(found).getByLabelText("ETH is on the crypto watchlist")).toBeInTheDocument());
    expect(calls.filter((c) => c.method === "POST")).toEqual([{ method: "POST", url: "/api/v1/crypto/watchlist", body: { instrumentId: 100001 } }]);
    expect(calls.some((c) => c.url.startsWith("/api/v1/crypto/search?q=bit"))).toBe(true);
    expect(await within(screen.getByRole("table", { name: "Coins" })).findByText("ETH")).toBeInTheDocument();
    // never the share watchlist's routes
    expect(calls.some((c) => c.url.startsWith("/api/v1/watchlist") || c.url.startsWith("/api/v1/instruments"))).toBe(false);
  });

  it("asks for coins and shows the answer; nothing is added", async () => {
    const { calls } = serve();
    await screen.findByRole("table", { name: "Coins" });
    fireEvent.change(screen.getByLabelText("Search coins"), { target: { value: "the five largest coins" } });
    fireEvent.click(screen.getByRole("button", { name: /Ask/ }));
    expect(await screen.findByRole("status")).toHaveTextContent(/Searching the web for “the five largest coins”/);
    const found = await screen.findByRole("list", { name: "Coins found" }, { timeout: 5000 });
    expect(within(found).getByText("the second largest coin")).toBeInTheDocument();
    expect(screen.getByLabelText("About the answer")).toHaveTextContent("1 coin for “the five largest coins”");
    expect(calls.filter((c) => c.method === "POST")).toEqual([{ method: "POST", url: "/api/v1/crypto/ask", body: { question: "the five largest coins" } }]);
  });

  it("removes a coin after asking in the page", async () => {
    const confirm = vi.spyOn(window, "confirm");
    const { calls } = serve();
    fireEvent.click(await screen.findByRole("button", { name: "Remove BTC" }));
    const dialog = await screen.findByRole("dialog");
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    fireEvent.click(within(dialog).getByRole("button", { name: /Remove/ }));
    await waitFor(() => expect(calls.some((c) => c.method === "DELETE" && c.url === "/api/v1/crypto/watchlist/100000")).toBe(true));
    expect(await screen.findByText("No coins yet")).toBeInTheDocument();
    expect(confirm).not.toHaveBeenCalled();
  });

  it("is read-only for view access", async () => {
    serve({ access: "view" });
    await screen.findByRole("table", { name: "Coins" });
    expect(screen.queryByLabelText("Search coins")).toBeNull();
    expect(screen.queryByRole("button", { name: "Remove BTC" })).toBeNull();
  });

  it("explains that Trading 212 has no crypto and asks nothing", async () => {
    const { calls } = serve({ acct: { ...account, platform: "trading212" } });
    expect(await screen.findByText(/Crypto is traded on eToro accounts only/)).toBeInTheDocument();
    expect(calls.some((c) => c.url.includes("/api/v1/crypto/"))).toBe(false);
  });

  it("never uses window dialogs", () => {
    expect(source).not.toMatch(/window\.(confirm|alert|prompt)/);
  });
});
