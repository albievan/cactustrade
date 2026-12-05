import { render, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { LiveSnapshot } from "../lib/live";
import { LiveStats, tradeDay } from "./LiveCards";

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
    expect(tradeDay("2026-12-04", "2026-12-04T23:58:00Z")).toMatch(/^on .*4.*Dec/);
    expect(tradeDay(undefined, undefined)).toBe("today");
  });
});
