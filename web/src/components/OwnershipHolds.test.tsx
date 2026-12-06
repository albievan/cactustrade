import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { OwnershipHolds } from "./OwnershipHolds";
import type { OwnershipHold, OwnershipHolds as Holds } from "../lib/api";

// The ownership holds card (R97 97.11, D96, D99): open holds with the person's two answers and
// what each does (asked in the page), the reason a viewer cannot answer, and on Trading 212 how
// many shares the holder keeps per ticker. Nothing is shown when there is nothing to show.

const etoroShort: OwnershipHold = {
  accountId: "a1", platform: "etoro", positionId: 3101, ticker: "", instrumentId: 1001, symbol: "AAPL", direction: "short",
  amountCents: 2500, reason: "order r1 (abandoned) may have opened it; no lookup lists it", createdAt: "2026-12-06T10:00:00Z", resolution: "open",
};
const t212Hold: OwnershipHold = {
  accountId: "a1", platform: "trading212", positionId: 0, ticker: "BARCl_EQ", reason: "Trading 212 lists no BARCl_EQ", createdAt: "2026-12-06T11:00:00Z",
  resolution: "open",
};

interface Call { method: string; url: string; body?: unknown }

function serve(v: Holds) {
  let cur = v;
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const json = (x: unknown) => new Response(JSON.stringify(x), { status: 200 });
    if (url.startsWith("/api/v1/ownership/holds/resolve") && method === "POST") {
      const b = body as { positionId?: number; ticker?: string; resolution: "ours" | "holder" };
      cur = { ...cur, open: cur.open - 1, holds: cur.holds.map((h) =>
        (b.ticker ? h.ticker === b.ticker : h.positionId === b.positionId) ? { ...h, resolution: b.resolution, resolvedBy: "albie", resolvedAt: "2026-12-06T12:00:00Z" } : h) };
      return json(cur.holds[0]);
    }
    if (url.startsWith("/api/v1/ownership/holds")) return json(cur);
    return new Response("{}", { status: 404 });
  });
  return calls;
}

afterEach(() => vi.restoreAllMocks());

describe("OwnershipHolds", () => {
  it("shows nothing without holds or shared tickers", async () => {
    const calls = serve({ accountId: "a1", holds: [], open: 0, canResolve: true });
    const { container } = render(<OwnershipHolds />);
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(container).toBeEmptyDOMElement();
  });

  it("explains D99 and resolves an eToro short as the holder's after asking, saying it stays open overnight", async () => {
    const calls = serve({ accountId: "a1", holds: [etoroShort], open: 1, canResolve: true });
    render(<OwnershipHolds />);
    expect(await screen.findByText(/Position 3101: AAPL, short/)).toBeInTheDocument();
    expect(screen.getByRole("status")).toHaveTextContent(/a short under it is still closed before its session ends and by the kill switch/);
    fireEvent.click(screen.getByRole("button", { name: "The holder's" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent(/A short resolved as the holder's stays open with the holder, also overnight/);
    fireEvent.click(within(dialog).getByRole("button", { name: /It is the holder's/ }));
    await waitFor(() => expect(screen.queryByRole("dialog")).not.toBeInTheDocument());
    expect(calls.find((c) => c.method === "POST")).toEqual({ method: "POST", url: "/api/v1/ownership/holds/resolve", body: { positionId: 3101, resolution: "holder" } });
    expect(await screen.findByText(/The holder's, never touched \(albie/)).toBeInTheDocument();
  });

  it("warns that cactusTrade's on a non-conforming or crypto position closes it at once", async () => {
    serve({ accountId: "a1", holds: [etoroShort], open: 1, canResolve: true });
    render(<OwnershipHolds />);
    fireEvent.click(await screen.findByRole("button", { name: "cactusTrade's" }));
    expect(await screen.findByRole("dialog")).toHaveTextContent(/or a crypto position while the crypto agent is killed, is closed at once/);
  });

  it("resolves a Trading 212 ticker by its ticker and shows how many shares the holder keeps", async () => {
    const calls = serve({
      accountId: "a1", holds: [t212Hold], open: 1, canResolve: true,
      ledgers: [{ ticker: "BARCl_EQ", symbol: "BARC.L", holderShares: "5", oursShares: "1", quantity: "6", updatedAt: "2026-12-06T11:00:00Z" }],
    });
    render(<OwnershipHolds />);
    expect(await screen.findByLabelText("holder keeps 5")).toHaveTextContent("5");
    expect(screen.getByText("BARC.L (BARCl_EQ)")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "The holder's" }));
    const dialog = await screen.findByRole("dialog");
    expect(dialog).toHaveTextContent(/The whole of BARCl_EQ is the holder's from now on: cactusTrade cancels its own stops there, sells nothing/);
    fireEvent.click(within(dialog).getByRole("button", { name: /It is the holder's/ }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ ticker: "BARCl_EQ", resolution: "holder" });
  });

  it("shows why a viewer cannot resolve, with no buttons", async () => {
    serve({ accountId: "a1", holds: [etoroShort], open: 1, canResolve: false, resolveBlockedReason: "only the account's owner resolves holds" });
    render(<OwnershipHolds />);
    expect(await screen.findByText("only the account's owner resolves holds")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "The holder's" })).not.toBeInTheDocument();
  });
});
