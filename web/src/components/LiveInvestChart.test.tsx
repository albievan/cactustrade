import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LiveInvestChart, addPoint, pointOf, thin } from "./LiveInvestChart";
import type { LiveSnapshot } from "../lib/live";
import { PrefsProvider } from "../lib/prefs";

const pos = (long: boolean, amountCents: number, unrealisedPnlCents: number, market = "NYSE") => ({ long, amountCents, unrealisedPnlCents, market });
const snap = (at: string, positions: ReturnType<typeof pos>[], equityCents = 10_000_000) =>
  ({ figures: { asOf: at, equityCents }, positions } as unknown as LiveSnapshot);

afterEach(() => { vi.restoreAllMocks(); sessionStorage.clear(); });

describe("LiveInvestChart", () => {
  it("adds up long and short worth and open P&L from a snapshot", () => {
    expect(pointOf(snap("2026-11-27T16:00:00Z", [pos(true, 40000, 120), pos(true, 80000, -500, "CRYPTO"), pos(false, 20000, 300), pos(true, 100, 0, "XETRA")])))
      .toEqual({ at: "2026-11-27T16:00:00Z", long: 119720, short: 20300, pnl: -80, equity: 10_000_000, markets: { NYSE: 60420, CRYPTO: 79500, OTHER: 100 } });
    expect(pointOf(null)).toBeNull();
  });

  it("keeps one point per time, oldest first, capped", () => {
    const p = (at: string) => ({ at, long: 1, short: 0, pnl: 0, equity: 1 });
    let l = addPoint([], p("2026-11-27T16:00:10Z"));
    l = addPoint(l, p("2026-11-27T16:00:05Z"));
    l = addPoint(l, p("2026-11-27T16:00:10Z"));
    expect(l.map((x) => x.at)).toEqual(["2026-11-27T16:00:05Z", "2026-11-27T16:00:10Z"]);
    expect(addPoint(l, p("2026-11-27T16:00:15Z"), 2).map((x) => x.at)).toEqual(["2026-11-27T16:00:10Z", "2026-11-27T16:00:15Z"]);
  });

  it("draws the graph as snapshots arrive", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("[]", { status: 200 }));
    const { rerender } = render(<LiveInvestChart accountId="a1" snapshot={snap("2026-11-27T16:00:00Z", [pos(true, 40000, 0)])} />);
    expect(screen.getByText("The graph fills in as the live figures arrive.")).toBeInTheDocument();
    rerender(<LiveInvestChart accountId="a1" snapshot={snap("2026-11-27T16:00:05Z", [pos(true, 40000, 250), pos(false, 10000, 0)])} />);
    expect(await screen.findByRole("img", { name: "Live graph: New York, Total" })).toBeInTheDocument();
    expect(screen.getByText(/Long \$402\.50/)).toBeInTheDocument();
  });

  it("thins a long series evenly, keeping the first and the last point", () => {
    const pts = Array.from({ length: 1001 }, (_, i) => i);
    const t = thin(pts, 11);
    expect(t).toEqual([0, 100, 200, 300, 400, 500, 600, 700, 800, 900, 1000]);
    expect(thin([1, 2, 3], 11)).toEqual([1, 2, 3]);
  });

  it("shows a week, month, year or max from the stored snapshots (R43)", async () => {
    const urls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const url = String(input);
      urls.push(url);
      const days = Number(new URL(url, "https://x").searchParams.get("days"));
      const points = days === 1 ? [] : [
        { at: "2026-11-20T16:00:00Z", cash: 9_000_000, equity: 10_000_000 },
        { at: "2026-11-26T16:00:00Z", cash: 9_500_000, equity: 10_050_000 },
      ];
      return new Response(JSON.stringify([{ accountId: "a1", name: "A", platform: "etoro", mode: "demo", currency: "USD", points }]), { status: 200 });
    });
    render(<LiveInvestChart accountId="a1" snapshot={null} />);
    for (const label of ["Day", "Week", "Month", "Year", "Max"]) expect(screen.getByRole("button", { name: label })).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Week" }));
    expect(await screen.findByRole("img", { name: "Graph: Total" })).toBeInTheDocument(); // no per-exchange figures before R115
    expect(urls.some((u) => u.endsWith("/api/v1/overview/history?days=7"))).toBe(true);
    expect(screen.getByRole("button", { name: "Open P&L" })).toBeDisabled();
    expect(screen.getByText("20/11/2026 " + new Date("2026-11-20T16:00:00Z").toTimeString().slice(0, 5))).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Max" }));
    fireEvent.click(screen.getByRole("button", { name: "Equity" }));
    expect(await screen.findByRole("img", { name: "Graph: Equity" })).toBeInTheDocument();
    expect(urls.some((u) => u.endsWith("days=400"))).toBe(true);
  });

  it("keeps Max (and the view) at the next sign-in, in any browser (R50)", async () => {
    const server: Record<string, unknown> = {};
    const urls: string[] = [];
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
      const url = String(input);
      urls.push(url);
      if (url.endsWith("/api/v1/me/preferences")) {
        if (init?.method === "PUT") Object.assign(server, JSON.parse(String(init.body)));
        return new Response(JSON.stringify(server), { status: 200 });
      }
      const points = [
        { at: "2026-11-20T16:00:00Z", cash: 9_000_000, equity: 10_000_000 },
        { at: "2026-11-26T16:00:00Z", cash: 9_500_000, equity: 10_050_000 },
      ];
      return new Response(JSON.stringify([{ accountId: "a1", name: "A", platform: "etoro", mode: "demo", currency: "USD", points }]), { status: 200 });
    });
    const page = () => <PrefsProvider userId="u1"><LiveInvestChart accountId="a1" snapshot={null} /></PrefsProvider>;
    const first = render(page());
    fireEvent.click(await screen.findByRole("button", { name: "Max" }));
    fireEvent.click(screen.getByRole("button", { name: "Equity" }));
    await waitFor(() => expect(server).toEqual({ "dashboard.liveInvest.range": "max", "dashboard.liveInvest.view": "equity" }));
    first.unmount();

    localStorage.clear(); // another browser: only the server knows
    urls.length = 0;
    render(page());
    expect(await screen.findByRole("button", { name: "Max" })).toHaveAttribute("aria-pressed", "true");
    expect(screen.getByRole("button", { name: "Day" })).toHaveAttribute("aria-pressed", "false");
    expect(screen.getByRole("button", { name: "Equity" })).toHaveAttribute("aria-pressed", "true");
    expect(await screen.findByRole("img", { name: "Graph: Equity" })).toBeInTheDocument();
    expect(urls.some((u) => u.endsWith("/api/v1/overview/history?days=400"))).toBe(true);
    expect(urls.some((u) => u.endsWith("/api/v1/overview/history?days=7"))).toBe(false);
  });

  it("draws every exchange and filters each one, all shown by default (R115)", async () => {
    vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
      const days = Number(new URL(String(input), "https://x").searchParams.get("days"));
      const points = days === 1 ? [] : [
        { at: "2026-12-08T16:00:00Z", cash: 9_000_000, equity: 10_000_000, markets: { NYSE: 600_000, LSE: 300_000, CRYPTO: 100_000 } },
        { at: "2026-12-09T16:00:00Z", cash: 9_500_000, equity: 10_050_000, markets: { NYSE: 400_000, CRYPTO: 150_000 } },
      ];
      return new Response(JSON.stringify([{ accountId: "a1", name: "A", platform: "etoro", mode: "demo", currency: "USD", points }]), { status: 200 });
    });
    render(<LiveInvestChart accountId="a1" snapshot={null} />);
    fireEvent.click(screen.getByRole("button", { name: "Week" }));
    expect(await screen.findByRole("img", { name: "Graph: New York, London, Crypto, Total" })).toBeInTheDocument();
    const group = screen.getByRole("group", { name: "Exchanges on the graph" });
    expect(within(group).getByRole("button", { name: "All exchanges" })).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(within(group).getByRole("button", { name: /^London/ }));
    fireEvent.click(within(group).getByRole("button", { name: /^Sydney/ }));
    fireEvent.click(within(group).getByRole("button", { name: /^Other/ }));
    expect(screen.getByRole("img", { name: "Graph: New York, Crypto" })).toBeInTheDocument(); // no total while filtered
    expect(within(group).getByRole("button", { name: "All exchanges" })).toHaveAttribute("aria-pressed", "false");
    fireEvent.click(within(group).getByRole("button", { name: "All exchanges" }));
    expect(screen.getByRole("img", { name: "Graph: New York, London, Crypto, Total" })).toBeInTheDocument();
  });
});
