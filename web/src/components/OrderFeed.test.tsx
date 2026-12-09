import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import type { Order } from "../lib/api";
import type { LiveFigures } from "../lib/live";
import { OrderFeed } from "./LiveCards";
import { PrefsStore, PrefsStoreProvider } from "../lib/prefs";

function order(over: Partial<Order>): Order {
  return {
    requestId: "r", mode: "demo", platform: "etoro", resolvable: false, kind: "open", kindLabel: "Buy AAPL", direction: "long", instrumentId: 1001, symbol: "AAPL", market: "NYSE", exchange: "New York (NYSE/NASDAQ)", amountCents: 50000,
    state: "filled", stateLabel: "filled", reason: "", sends: 1, createdAt: "2026-11-24T15:00:00Z", updatedAt: "2026-11-24T15:00:00Z", ...over,
  };
}

const cancel = (id: string, at: string) => order({
  requestId: id, kind: "cancel", kindLabel: "Cancel request for GOOG (buy order 396359836)", symbol: "GOOG",
  stateLabel: "accepted by eToro", amountCents: 0, updatedAt: at, createdAt: at,
});

describe("OrderFeed", () => {
  const orders = [
    order({ requestId: "s1", kindLabel: "Short TSLA", direction: "short", symbol: "TSLA" }),
    cancel("c3", "2026-11-24T14:52:00Z"), cancel("c2", "2026-11-24T14:51:00Z"), cancel("c1", "2026-11-24T14:50:00Z"),
    order({ requestId: "l1", kindLabel: "Buy AAPL" }),
  ];

  it("shows each order's direction and folds identical requests in a row", () => {
    render(<OrderFeed orders={orders} />);
    const feed = screen.getByRole("table", { name: "Orders feed" });
    const lines = within(feed).getAllByRole("row").slice(1);
    expect(lines).toHaveLength(3); // the 3 cancels are one line
    expect(within(lines[0]).getByText("Short")).toBeInTheDocument();
    expect(within(lines[1]).getByText("×3")).toBeInTheDocument();
    expect(within(lines[1]).getByText("accepted by eToro")).toBeInTheDocument();
    expect(within(lines[2]).getByText("Long")).toBeInTheDocument();
  });

  it("shows long or short orders only", () => {
    render(<OrderFeed orders={orders} />);
    const pick = screen.getByRole("group", { name: "Show orders by direction" });
    expect(within(pick).getByRole("button", { name: /All/ })).toHaveTextContent("5");
    fireEvent.click(within(pick).getByRole("button", { name: /Short/ }));
    const feed = screen.getByRole("table", { name: "Orders feed" });
    expect(within(feed).getAllByRole("row").slice(1)).toHaveLength(1);
    expect(within(feed).getByText("Short TSLA")).toBeInTheDocument();
    fireEvent.click(within(pick).getByRole("button", { name: /Long/ }));
    expect(within(screen.getByRole("table", { name: "Orders feed" })).queryByText("Short TSLA")).not.toBeInTheDocument();
  });

  it("keeps the chosen direction as the user's preference (R50)", () => {
    const store = new PrefsStore("u1", {});
    const first = render(<PrefsStoreProvider store={store}><OrderFeed orders={orders} /></PrefsStoreProvider>);
    fireEvent.click(within(screen.getByRole("group", { name: "Show orders by direction" })).getByRole("button", { name: /Short/ }));
    expect(store.get("dashboard.orders.side")).toBe("short");
    first.unmount();
    render(<PrefsStoreProvider store={new PrefsStore("u1", { "dashboard.orders.side": "short" })}><OrderFeed orders={orders} /></PrefsStoreProvider>);
    expect(within(screen.getByRole("group", { name: "Show orders by direction" })).getByRole("button", { name: /Short/ })).toHaveAttribute("aria-pressed", "true");
    expect(within(screen.getByRole("table", { name: "Orders feed" })).getAllByRole("row").slice(1)).toHaveLength(1);
    store.dispose();
  });

  it("says when there are none", () => {
    render(<OrderFeed orders={[]} />);
    expect(screen.getByText("No orders yet.")).toBeInTheDocument();
  });

  it("shows the full date and time and the exchange of each order", () => {
    const at = new Date(2026, 10, 26, 20, 50).toISOString();
    render(<OrderFeed orders={[order({ requestId: "x", kindLabel: "Buy CBA", symbol: "CBA.ASX", market: "ASX", exchange: "Sydney (ASX)", updatedAt: at, createdAt: at })]} />);
    const line = within(screen.getByRole("table", { name: "Orders feed" })).getAllByRole("row")[1];
    expect(within(line).getByText("26/11/2026 20:50")).toBeInTheDocument();
    expect(within(line).getByText("Sydney (ASX)")).toBeInTheDocument();
  });

  it("names the trading platform and the account of the orders (R47)", () => {
    const account = { id: "r1", name: "Real Money Maker", ownerId: "1", ownerName: "admin", mode: "real", platform: "etoro", envKeys: false, access: "owner", createdAt: "" } as never;
    render(<OrderFeed orders={[order({ requestId: "x" })]} account={account} />);
    expect(screen.getAllByLabelText("eToro account Real Money Maker")).toHaveLength(2); // the header and the line
    const line = within(screen.getByRole("table", { name: "Orders feed" })).getAllByRole("row")[1];
    expect(within(line).getByText("eToro")).toBeInTheDocument();
    expect(within(line).getByText("Real Money Maker")).toBeInTheDocument();
    expect(within(line).getByText("REAL")).toBeInTheDocument();
  });

  it("shows a Trading 212 order's badge, its sell stop and share quantities, money in the account's currency (R45.11)", () => {
    const t212 = [
      order({ requestId: "b", platform: "trading212", kindLabel: "Buy BARC.L (BARCl_EQ)", ticker: "BARCl_EQ", quantity: "3", amountCents: 61200 }),
      order({ requestId: "s", platform: "trading212", kind: "stop", kindLabel: "Sell stop for BARC.L (BARCl_EQ)", ticker: "BARCl_EQ", quantity: "1",
        state: "pending", stateLabel: "resting at Trading 212", amountCents: 0 }),
    ];
    render(<OrderFeed orders={t212} currency="GBP" />);
    const lines = within(screen.getByRole("table", { name: "Orders feed" })).getAllByRole("row").slice(1);
    expect(within(lines[0]).getByText("Trading 212")).toBeInTheDocument();
    expect(within(lines[0]).getByText("3 shares")).toBeInTheDocument();
    expect(within(lines[0]).getByText("£612.00")).toBeInTheDocument();
    expect(within(lines[1]).getByText("Sell stop for BARC.L (BARCl_EQ)")).toBeInTheDocument();
    expect(within(lines[1]).getByText("1 share")).toBeInTheDocument();
    expect(within(lines[1]).getByText("resting at Trading 212")).toBeInTheDocument();
  });

  it("shows how much is invested and how much waits in orders", () => {
    const figures = {
      investedCents: 300000, investedPnlCents: -5000, positions: 2, inOrdersCents: 80000, budgetCents: 500000, budgetUsedCents: 380000,
    } as LiveFigures;
    render(<OrderFeed orders={[]} figures={figures} />);
    const box = screen.getByRole("group", { name: "Invested" });
    expect(box).toHaveTextContent("Invested $3,000.00 in 2 open positions (-$50.00)");
    expect(box).toHaveTextContent("In orders $800.00");
    expect(box).toHaveTextContent("budget used $3,800.00 of $5,000.00");
  });

  it("shows nothing invested before the first portfolio read, and 1 position in the singular", () => {
    const { unmount } = render(<OrderFeed orders={[]} />);
    expect(screen.queryByRole("group", { name: "Invested" })).not.toBeInTheDocument();
    unmount();
    render(<OrderFeed orders={[]} figures={{ investedCents: 1000, investedPnlCents: 0, positions: 1, inOrdersCents: 0, budgetCents: 0, budgetUsedCents: 1000 } as LiveFigures} />);
    const box = screen.getByRole("group", { name: "Invested" });
    expect(box).toHaveTextContent("in 1 open position (+$0.00)");
    expect(box).not.toHaveTextContent("budget used");
  });

  it("shows what each order invested, or the amount ordered when nothing was (R88)", () => {
    render(<OrderFeed orders={[
      order({ requestId: "x1", kind: "close", kindLabel: "Close request for VST (position 1)", stateLabel: "done", amountCents: 0, investedCents: 1609 }),
      order({ requestId: "x2", kindLabel: "Buy VOD.L", investedCents: 2641 }),
      order({ requestId: "x3", kindLabel: "Buy DDT", state: "rejected", stateLabel: "rejected", amountCents: 1914 }),
      order({ requestId: "x4", kind: "cancel", kindLabel: "Cancel request for GOOG (buy order 1)", amountCents: 0 }),
    ]} />);
    const lines = within(screen.getByRole("table", { name: "Orders feed" })).getAllByRole("row").slice(1);
    expect(lines[0]).toHaveTextContent("Invested $16.09");
    expect(lines[1]).toHaveTextContent("Invested $26.41");
    expect(lines[2]).toHaveTextContent("Ordered $19.14 · not invested");
    expect(lines[2]).not.toHaveTextContent("Invested");
    expect(lines[3]).not.toHaveTextContent("$");
  });

  it("shows crypto orders only (R113)", () => {
    render(<OrderFeed orders={[
      order({ requestId: "btc", kindLabel: "Buy BTC", symbol: "BTC", asset: "crypto", exchange: "Crypto" }),
      order({ requestId: "aapl", kindLabel: "Buy AAPL" }),
      order({ requestId: "tsla", kindLabel: "Short TSLA", direction: "short" }),
    ]} />);
    const pick = screen.getByRole("group", { name: "Show orders by direction" });
    expect(within(pick).getByRole("button", { name: /Crypto/ })).toHaveTextContent("1");
    expect(within(pick).getByRole("button", { name: /Long/ })).toHaveTextContent("2");
    fireEvent.click(within(pick).getByRole("button", { name: /Crypto/ }));
    const rows = within(screen.getByRole("table", { name: "Orders feed" })).getAllByRole("row").slice(1);
    expect(rows).toHaveLength(1);
    expect(rows[0]).toHaveTextContent("Buy BTC");
    expect(within(rows[0]).getByText("crypto")).toBeInTheDocument();
  });

  it("exports the rows shown in the chosen format (R113)", async () => {
    const calls: { url: string; body: { title: string; format: string; columns: string[]; rows: string[][] } }[] = [];
    const fetchMock = vi.fn(async (url: string, init: RequestInit) => {
      calls.push({ url, body: JSON.parse(String(init.body)) });
      return new Response(new Blob(["x"]), { status: 200, headers: { "Content-Disposition": 'attachment; filename="cactustrade-orders.csv"' } });
    });
    vi.stubGlobal("fetch", fetchMock);
    URL.createObjectURL = vi.fn(() => "blob:x");
    URL.revokeObjectURL = vi.fn();
    const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(() => {});
    render(<OrderFeed orders={[
      order({ requestId: "btc", kindLabel: "Buy BTC", symbol: "BTC", asset: "crypto", exchange: "Crypto", investedCents: 12345 }),
      order({ requestId: "aapl", kindLabel: "=Buy AAPL" }),
    ]} />);
    fireEvent.click(within(screen.getByRole("group", { name: "Show orders by direction" })).getByRole("button", { name: /Crypto/ }));
    fireEvent.click(screen.getByRole("button", { name: /Export/ }));
    const menu = screen.getByRole("menu", { name: "Export Orders and fills" });
    expect(within(menu).getAllByRole("menuitem").map((b) => b.textContent)).toEqual(["Excel (.xlsx)", "CSV", "JSON", "XML", "HTML", "SQLite database"]);
    fireEvent.click(within(menu).getByRole("menuitem", { name: "CSV" }));
    await waitFor(() => expect(click).toHaveBeenCalled());
    expect(calls).toHaveLength(1);
    expect(calls[0].url).toBe("/api/v1/tables/export");
    expect(calls[0].body.format).toBe("csv");
    expect(calls[0].body.rows).toHaveLength(1); // only what is shown
    const row = calls[0].body.rows[0];
    expect(row[calls[0].body.columns.indexOf("Asset")]).toBe("crypto");
    expect(row[calls[0].body.columns.indexOf("Invested")]).toBe("$123.45");
    expect(row).toHaveLength(calls[0].body.columns.length);
    click.mockRestore();
    vi.unstubAllGlobals();
  });
});
