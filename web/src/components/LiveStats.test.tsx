import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { LiveSnapshot } from "../lib/live";
import { heldFor, LiveStats, tradeDay } from "./LiveCards";

const snap = (over: Partial<LiveSnapshot>) => ({ currency: "USD", ...over }) as LiveSnapshot;

describe("LiveStats: invested by exchange (R88)", () => {
  it("lists each exchange's trades today and open positions", () => {
    render(<LiveStats snapshot={snap({ exchanges: [
      { market: "LSE", exchange: "London (LSE)", trades: 1, tradedCents: 2641, positions: 0, openCents: 0 },
      { market: "NYSE", exchange: "New York (NYSE/NASDAQ)", trades: 3, tradedCents: 5457, positions: 1, openCents: 1609 },
      { market: "", exchange: "", trades: 0, tradedCents: 0, positions: 1, openCents: 50 },
    ] })} />);
    const rows = within(screen.getByRole("list", { name: "Invested by exchange" })).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    expect(rows[0]).toHaveTextContent("London (LSE)$26.41 in 1 trade todayopen now $0.00 in 0 positions");
    expect(rows[1]).toHaveTextContent("New York (NYSE/NASDAQ)$54.57 in 3 trades todayopen now $16.09 in 1 position");
    expect(rows[2]).toHaveTextContent("Exchange not known");
  });

  it("says when there is nothing, and waits for the live view", () => {
    const { unmount } = render(<LiveStats snapshot={snap({})} />);
    expect(screen.getByText("No trades today and no open positions.")).toBeInTheDocument();
    unmount();
    render(<LiveStats snapshot={null} />);
    expect(screen.getAllByText("waiting for the live view").length).toBeGreaterThan(0);
  });

  it("names the day the trades were on when it is not today", () => {
    expect(tradeDay("2026-12-04", "2026-12-04T21:00:00Z")).toBe("today");
    expect(tradeDay("2026-12-04", "2026-12-04T23:58:00Z")).toMatch(/^on .*(4.*Dec|Dec.*4)/); // day/month order follows the locale
    expect(tradeDay(undefined, undefined)).toBe("today");
  });

});

describe("LiveStats: held past the close (D84)", () => {
  const pos = (over: Record<string, unknown>) => ({
    positionId: 1, instrumentId: 1, symbol: "VOD.L", market: "LSE", openedAt: "2026-12-04T15:16:00Z", openRate: "1", units: "1",
    amountCents: 2641, unrealisedPnlCents: -312, realAsset: true, long: true, leverage: 1, ours: true, held: true, ...over,
  });
  it("lists each held trade with invested, current value, loss and how long it is held, and the totals", () => {
    render(<LiveStats snapshot={snap({ portfolioKnown: true, at: "2026-12-06T19:30:00Z", positions: [
      pos({}),
      pos({ positionId: 2, symbol: "VST", market: "NYSE", amountCents: 1609, unrealisedPnlCents: 45, openedAt: "2026-12-06T14:18:00Z" }),
      pos({ positionId: 3, symbol: "AAPL", held: undefined }),
    ] } as Partial<LiveSnapshot>)} />);
    const rows = within(screen.getByRole("list", { name: "Trades held" })).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    expect(rows[0]).toHaveTextContent("VOD.LLondoninvested $26.41now $23.29loss -$3.12held for 2 d 4 h");
    expect(rows[1]).toHaveTextContent("gain $0.45held for 5 h 12 min");
    expect(screen.getByLabelText("Held totals")).toHaveTextContent("Invested $42.50Now worth $39.83Loss -$2.67");
  });

  it("says when nothing is held", () => {
    render(<LiveStats snapshot={snap({ portfolioKnown: true, positions: [] } as Partial<LiveSnapshot>)} />);
    expect(screen.getByText("No trades are held: nothing was kept open past a close.")).toBeInTheDocument();
  });

  it("words durations", () => {
    expect(heldFor("2026-12-06T19:00:00Z", "2026-12-06T19:35:00Z")).toBe("35 min");
  });
});

describe("LiveStats: shares vs crypto (R98)", () => {
  it("shows a column per asset class with its agent, open positions, value, gain or loss and today's trades", () => {
    render(<LiveStats snapshot={snap({ byAsset: [
      { asset: "share", agentState: "running", positions: 2, investedCents: 300000, valueCents: 310000, unrealisedCents: 10000, pnlUnknown: 0, trades: 3, tradedCents: 150000, refused: 0 },
      { asset: "crypto", agentState: "paused", positions: 1, investedCents: 100000, valueCents: 90000, unrealisedCents: -10000, pnlUnknown: 1, trades: 1, tradedCents: 100000, refused: 0 },
    ] })} />);
    const cols = within(screen.getByRole("list", { name: "Shares vs crypto" })).getAllByRole("listitem");
    expect(cols).toHaveLength(2);
    expect(cols[0]).toHaveTextContent("Shares");
    expect(cols[0]).toHaveTextContent("agent running");
    expect(cols[0]).toHaveTextContent("open now 2 positions");
    expect(cols[0]).toHaveTextContent("invested $3,000.00");
    expect(cols[0]).toHaveTextContent("worth now $3,100.00");
    expect(cols[0]).toHaveTextContent("gain $100.00");
    expect(cols[0]).toHaveTextContent("$1,500.00 in 3 trades");
    expect(cols[1]).toHaveTextContent("Crypto");
    expect(cols[1]).toHaveTextContent("agent paused");
    expect(cols[1]).toHaveTextContent("loss");
    expect(cols[1]).toHaveTextContent("(1 not reported yet)");
    expect(cols[1]).toHaveTextContent("$1,000.00 in 1 trade");
    expect(screen.getByText(/your own positions are not counted/)).toBeInTheDocument();
  });

  it("says when the broker refused every crypto order, and why (owner, 2026-12-06)", () => {
    render(<LiveStats snapshot={snap({ byAsset: [
      { asset: "share", agentState: "running", positions: 0, investedCents: 0, valueCents: 0, unrealisedCents: 0, pnlUnknown: 0, trades: 19, tradedCents: 40924, refused: 0, day: "2026-12-04" },
      { asset: "crypto", agentState: "running", positions: 0, investedCents: 0, valueCents: 0, unrealisedCents: 0, pnlUnknown: 0, trades: 0, tradedCents: 0, refused: 18,
        refusedReason: "manual Trading is disallowed for this instrument type(10:CRYPTO)", day: "2026-12-06" },
    ] })} />);
    const cols = within(screen.getByRole("list", { name: "Shares vs crypto" })).getAllByRole("listitem");
    expect(cols[0]).toHaveTextContent("19 trades");
    expect(within(cols[0]).queryByTestId("asset-refused")).toBeNull();
    const refused = within(cols[1]).getByTestId("asset-refused");
    expect(refused).toHaveTextContent("All 18 orders were refused by the broker");
    expect(refused).toHaveTextContent("so nothing was bought");
    expect(refused).toHaveTextContent("disallowed for this instrument type(10:CRYPTO)");
    expect(refused).toHaveTextContent("eToro support can enable it");
  });

  it("has only a shares column on Trading 212 (no crypto row)", () => {
    render(<LiveStats snapshot={snap({ currency: "GBP", byAsset: [
      { asset: "share", agentState: "stopped", positions: 0, investedCents: 0, valueCents: 0, unrealisedCents: 0, pnlUnknown: 0, trades: 0, tradedCents: 0, refused: 0 },
    ] })} />);
    const cols = within(screen.getByRole("list", { name: "Shares vs crypto" })).getAllByRole("listitem");
    expect(cols).toHaveLength(1);
    expect(cols[0]).toHaveTextContent("Shares");
    expect(screen.queryByText("Crypto")).not.toBeInTheDocument();
  });
});
