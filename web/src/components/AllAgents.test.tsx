import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AgentCard } from "../lib/api";
import { AllAgents } from "./AllAgents";

function card(name: string, mode: "demo" | "real"): AgentCard {
  return {
    account: { id: name, name, mode, platform: "etoro", access: "owner", ownerName: "admin" } as AgentCard["account"],
    current: false, state: "stopped", killed: false, reconciliation: { ok: true } as AgentCard["reconciliation"], limitsEditable: true,
    controls: { start: true, pause: false, stop: false, kill: true, reset: false, gated: false, forceClose: true },
    openPositions: 0, pendingOrders: 0,
  };
}

interface Call { url: string; method: string; body?: unknown }

function serve(rows: unknown[]) {
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    calls.push({ url: String(input), method: init?.method ?? "GET", body: init?.body ? JSON.parse(String(init.body)) : undefined });
    return new Response(JSON.stringify(rows), { status: 200 });
  });
  return calls;
}

afterEach(() => vi.restoreAllMocks());

describe("AllAgents", () => {
  it("starts all without real money unless ticked, and lists each agent's outcome", async () => {
    const calls = serve([
      { accountId: "Practice", accountName: "Practice", mode: "demo", kind: "shares", outcome: "done", state: "running", why: "" },
      { accountId: "Practice", accountName: "Practice", mode: "demo", kind: "crypto", outcome: "skipped", why: "the crypto lever is off for this account" },
      { accountId: "Live", accountName: "Live", mode: "real", kind: "shares", outcome: "skipped", why: "a real-money account" },
    ]);
    const onDone = vi.fn();
    render(<AllAgents cards={[card("Practice", "demo"), card("Live", "real")]} onDone={onDone} />);
    fireEvent.click(screen.getByRole("button", { name: /Start all/ }));
    expect(screen.getByLabelText("Also real-money accounts (Live)")).not.toBeChecked();
    expect(screen.queryByText(/REAL MONEY/)).not.toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Start all" }));
    const res = await screen.findByRole("status", { name: "Start all results" });
    expect(calls[0]).toEqual({ url: "/api/v1/agents/start-all", method: "POST", body: { includeReal: false } });
    expect(res).toHaveTextContent("Practice agent: done");
    expect(res).toHaveTextContent("Practice crypto agent: left alone (the crypto lever is off for this account)");
    expect(res).toHaveTextContent("Live agentreal: left alone");
    expect(onDone).toHaveBeenCalled();
  });

  it("asks again in red before including real-money accounts", async () => {
    const calls = serve([]);
    render(<AllAgents cards={[card("Practice", "demo"), card("Live", "real")]} onDone={() => undefined} />);
    fireEvent.click(screen.getByRole("button", { name: /Start all/ }));
    fireEvent.click(screen.getByLabelText("Also real-money accounts (Live)"));
    expect(screen.getByRole("alert")).toHaveTextContent("REAL MONEY");
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Start all, real money included" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].body).toEqual({ includeReal: true });
    expect(await screen.findByText("No agent to start.")).toBeInTheDocument();
  });

  it("stops all after asking; no real-money choice there; cancel sends nothing", async () => {
    const calls = serve([{ accountId: "Practice", accountName: "Practice", mode: "demo", kind: "shares", outcome: "done", state: "stopped", why: "" }]);
    render(<AllAgents cards={[card("Practice", "demo")]} onDone={() => undefined} />);
    fireEvent.click(screen.getByRole("button", { name: /Stop all/ }));
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Cancel" }));
    expect(calls).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: /Stop all/ }));
    expect(screen.queryByLabelText(/real-money/)).not.toBeInTheDocument();
    fireEvent.click(within(screen.getByRole("dialog")).getByRole("button", { name: "Stop all" }));
    expect(await screen.findByRole("status", { name: "Stop all results" })).toHaveTextContent("Practice agent: done");
    expect(calls[0]).toEqual({ url: "/api/v1/agents/stop-all", method: "POST", body: undefined });
  });
});
