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
