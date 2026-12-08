import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { StrategyCard } from "./StrategyCard";

const legend = [
  { regime: "trending", label: "Trending", description: "moving steadily one way", agentMayDo: "breakouts" },
  { regime: "choppy", label: "Choppy", description: "back and forth", agentMayDo: "dips" },
  { regime: "high_volatility", label: "Volatile", description: "big swings", agentMayDo: "stays out" },
];
const plan = (name: string, title: string, direction: "long" | "short", active: boolean, why?: string) => ({
  name, title, direction, regime: name.includes("trend") ? "trending" : "choppy", active, why, rule: `${title} rule`,
});

afterEach(() => vi.restoreAllMocks());

describe("StrategyCard (R108)", () => {
  it("shows each share's mood, chances, what the agent may do and its playbooks", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async () => new Response(JSON.stringify({
      accountId: "a1", entryProbability: 0.6, highVolatilityStop: 0.4, legend,
      sizing: "Size: the loss at the stop is at most 0.5 % of the account value.",
      shares: [
        {
          instrumentId: 1, symbol: "AAPL", known: true, regime: "trending", mood: legend[0],
          probabilities: { trending: 0.65, choppy: 0.25, high_volatility: 0.1 }, at: "2026-12-08T14:00:00Z",
          stance: "trend", mayDo: "May buy a breakout", check: "no breakout above the recent high", checkAt: "2026-12-08T14:00:00Z",
          playbooks: [plan("trend_breakout", "Trend breakout", "long", true), plan("mean_reversion", "Dip buy", "long", false, "P(choppy) 25 %, below the 60 % it needs")],
        },
        { instrumentId: 2, symbol: "BARC.L", known: false, stance: "unknown", mayDo: "Not reviewed yet", playbooks: [plan("trend_breakout", "Trend breakout", "long", false, "not reviewed yet")] },
      ],
    }), { status: 200 }));
    render(<StrategyCard />);
    const list = await screen.findByRole("list", { name: "Trading strategy per share" });
    const aapl = within(list).getByRole("listitem", { name: "AAPL" });
    expect(aapl).toHaveTextContent("Trending");
    expect(aapl).toHaveTextContent("trending 65 %, choppy 25 %, volatile 10 %");
    expect(within(aapl).getByTestId("may-do")).toHaveTextContent("May buy a breakout.");
    expect(aapl).toHaveTextContent("no breakout above the recent high");
    expect(aapl).toHaveTextContent("Trend breakout may act now");
    fireEvent.click(within(aapl).getByText(/Playbooks/));
    expect(within(aapl).getByTestId("plan-trend_breakout")).toHaveTextContent("Trend breakout rule");
    expect(within(aapl).getByTestId("plan-mean_reversion")).toHaveTextContent("Not now: P(choppy) 25 %, below the 60 % it needs.");
    const barc = within(list).getByRole("listitem", { name: "BARC.L" });
    expect(barc).toHaveTextContent("not reviewed yet");
    expect(barc).toHaveTextContent("none may act now");
    expect(screen.getByText(/at least 60 %/)).toHaveTextContent("below 40 %");
    expect(screen.getByText(/at least 60 %/)).toHaveTextContent("0.5 % of the account value");
  });
});
