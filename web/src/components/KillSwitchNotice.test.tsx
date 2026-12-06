import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentCard } from "../lib/api";
import { KillExplanation, KillSwitchNotice } from "./KillSwitchNotice";
import { agentLight } from "./TradingLight";

function card(name: string, killed: boolean, extra: Partial<AgentCard> = {}): AgentCard {
  return {
    account: { id: name, name, mode: "demo", platform: "etoro", access: "owner", ownerName: "admin" } as AgentCard["account"],
    current: false, state: killed ? "killed" : "running", killed, reconciliation: { ok: true } as AgentCard["reconciliation"], limitsEditable: true,
    controls: { start: false, pause: false, stop: false, kill: true, reset: true, gated: false, forceClose: true },
    openPositions: 0, pendingOrders: 0, ...extra,
  };
}

const reason = "Drawdown limit: the account value fell $11,967.32 (10.5 %) below its highest value; the limit is a fall of 10.0 %, so the kill switch was turned on.";
const detail = "Highest value, at 16:49 UTC on 6 Dec 2026: cash $101,711.80, pending orders $11,967.32, open positions $0.00.";

afterEach(() => vi.restoreAllMocks());

describe("KillSwitchNotice", () => {
  it("lists only the accounts whose kill switch is on, each with its reason and facts", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify([
      card("eToro Test", true, { killReason: reason, killDetail: detail, killedAt: "2026-12-06T16:50:39Z" }),
      card("Live", false),
    ]), { status: 200 }));
    render(<KillSwitchNotice />);
    const box = await screen.findByRole("region", { name: "Kill switches on" });
    const alerts = within(box).getAllByRole("alert");
    expect(alerts).toHaveLength(1);
    expect(alerts[0]).toHaveTextContent("eToro Test");
    expect(alerts[0]).toHaveTextContent(reason);
    expect(within(alerts[0]).getByTestId("kill-detail")).toHaveTextContent(detail);
    expect(alerts[0]).toHaveTextContent("Reset kill switch");
    expect(box).not.toHaveTextContent("Live");
  });

  it("shows nothing when no kill switch is on", async () => {
    const f = vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify([card("Live", false)]), { status: 200 }));
    const { container } = render(<KillSwitchNotice />);
    await vi.waitFor(() => expect(f).toHaveBeenCalled());
    expect(container).toBeEmptyDOMElement();
  });

  it("says when no reason was recorded, and the header light gives the reason", () => {
    render(<KillExplanation />);
    expect(screen.getByText(/No reason was recorded/)).toBeInTheDocument();
    expect(screen.queryByTestId("kill-detail")).not.toBeInTheDocument();
    expect(agentLight(card("x", true, { killReason: reason }), 0).why).toBe("the kill switch is on: no new orders. " + reason);
  });
});
