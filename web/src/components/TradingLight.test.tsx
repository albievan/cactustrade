import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import type { AgentCard } from "../lib/api";
import { agentLight, overallLight, TradingLight } from "./TradingLight";

const NOW = Date.parse("2026-11-30T15:00:00Z");
const minsAgo = (m: number) => new Date(NOW - m * 60_000).toISOString();
const round = (m: number, checked: number, inSession: number, entries: number, more: { skipped?: string; errors?: number } = {}) =>
  ({ at: minsAgo(m), ageSeconds: m * 60, checked, inSession, entries, errors: 0, ...more });

function card(over: Partial<AgentCard> & { name?: string } = {}): AgentCard {
  const { name = "Demo", ...rest } = over;
  return {
    account: { id: name, name, mode: "demo", platform: "etoro", access: "owner", ownerName: "admin" } as AgentCard["account"],
    current: true, state: "running", killed: false, reconciliation: { ok: true } as AgentCard["reconciliation"], limitsEditable: false,
    controls: { start: false, pause: true, stop: true, kill: true, reset: false, gated: false, forceClose: true },
    openPositions: 0, pendingOrders: 0,
    lastRound: round(2, 5, 3, 0),
    ...rest,
  };
}

describe("agentLight", () => {
  it("says trading only when a recent round looked at shares in session", () => {
    expect(agentLight(card(), NOW)).toEqual({ light: "trading", why: "checking 3 shares in session every 5 minutes" });
    expect(agentLight(card({ lastRound: round(2, 5, 0, 0) }), NOW))
      .toEqual({ light: "waiting", why: "running; the markets of its shares are closed" });
    expect(agentLight(card({ lastRound: round(2, 0, 0, 0, { skipped: "the watchlist is empty" }) }), NOW).why)
      .toBe("running, but the latest round was skipped: the watchlist is empty");
    expect(agentLight(card({ lastRound: round(30, 5, 3, 0) }), NOW).why).toBe("running, but no round for 30 min");
    // the age is the server's plus the time since the fetch, whatever the browser's clock says
    expect(agentLight(card({ lastRound: { ...round(2, 5, 3, 0), at: minsAgo(-60) } }), NOW).light).toBe("trading");
    expect(agentLight(card(), NOW + 11 * 60_000, NOW).why).toBe("running, but no round for 13 min");
    expect(agentLight(card({ lastRound: round(2, 5, 3, 0, { errors: 2 }) }), NOW).why)
      .toBe("running, but the latest round had 2 errors: see the Dashboard's agent activity");
    expect(agentLight(card({ lastRound: undefined }), NOW).light).toBe("waiting");
    expect(agentLight(card({ state: "paused" }), NOW)).toEqual({ light: "stopped", why: "paused" });
    expect(agentLight(card({ state: "killed", killed: true }), NOW).light).toBe("kill");
  });

  it("puts a kill switch first, then trading, and counts the accounts in that state", () => {
    const trading = card({ name: "A" });
    const stopped = card({ name: "B", state: "stopped" });
    expect(overallLight([trading, stopped, card({ name: "C" })], NOW)).toEqual({ light: "trading", count: 2 });
    expect(overallLight([stopped], NOW)).toEqual({ light: "stopped", count: 0 });
    expect(overallLight([trading, card({ name: "K", killed: true })], NOW)).toEqual({ light: "kill", count: 1 });
  });
});

describe("TradingLight", () => {
  it("shows the light and each account's latest round and order", async () => {
    vi.spyOn(Date, "now").mockReturnValue(NOW);
    const cards = [
      card({ name: "Practice", openPositions: 1, pendingOrders: 2, lastOrderAt: minsAgo(7), lastRound: round(1, 4, 4, 1) }),
      card({ name: "Other", state: "stopped", lastRound: undefined }),
    ];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      if (String(input).endsWith("/api/v1/agents")) return new Response(JSON.stringify(cards), { status: 200 });
      return new Response("{}", { status: 404 });
    });
    render(<MemoryRouter><TradingLight /></MemoryRouter>);
    const btn = await screen.findByRole("button", { name: /Trading/ });
    expect(btn).toHaveClass("trading");
    fireEvent.click(btn);
    expect(await screen.findByRole("complementary", { name: "Trading now" })).toBeInTheDocument();
    expect(screen.getByText("1 min ago: looked at 4 shares, 4 in session, 1 order placed")).toBeInTheDocument();
    expect(screen.getByText("7 min ago")).toBeInTheDocument();
    expect(screen.getByText("1 open position, 2 orders waiting")).toBeInTheDocument();
    expect(screen.getByText("none since the server started")).toBeInTheDocument();
    vi.restoreAllMocks();
  });

  it("says when the state cannot be read", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{}", { status: 500 }));
    render(<MemoryRouter><TradingLight /></MemoryRouter>);
    expect(await screen.findByRole("button", { name: /Status unknown/ })).toHaveClass("unknown");
    vi.restoreAllMocks();
  });
});
