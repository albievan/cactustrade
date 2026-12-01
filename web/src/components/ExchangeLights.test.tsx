import { render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import type { MarketSession } from "../lib/api";
import { ExchangeLights, isOpen } from "./ExchangeLights";

const NOW = Date.parse("2026-12-01T12:00:00Z");
const s = (market: MarketSession["market"], open: boolean, opens: string, closes: string): MarketSession => ({ market, trading: true, open, opens, closes });

function serve(body: unknown, status = 200) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    if (String(input).endsWith("/api/v1/market/status")) return new Response(JSON.stringify(body), { status });
    return new Response("{}", { status: 404 });
  });
  render(<MemoryRouter><ExchangeLights /></MemoryRouter>);
}

describe("ExchangeLights (D54)", () => {
  afterEach(() => vi.restoreAllMocks());

  it("shows a green label for each exchange open now", async () => {
    vi.spyOn(Date, "now").mockReturnValue(NOW);
    serve([
      s("LSE", true, "2026-12-01T08:00:00Z", "2026-12-01T16:30:00Z"),
      s("NYSE", false, "2026-12-01T14:30:00Z", "2026-12-01T21:00:00Z"),
      s("ASX", false, "2026-12-01T23:00:00Z", "2026-12-02T05:00:00Z"),
    ]);
    const group = await screen.findByRole("group", { name: "Open exchanges" });
    const labels = group.querySelectorAll("a.exchange-label.open");
    const until = new Date("2026-12-01T16:30:00Z").toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" }); // the browser's own time
    expect(Array.from(labels).map((a) => a.textContent)).toEqual([`LSE open\u00a0· until\u00a0${until}`]);
    expect(labels[0]).toHaveAttribute("href", "/exchanges");
    expect(labels[0]).toHaveAccessibleName(`LSE open until ${until}`);
    expect(labels[0].getAttribute("title")).toMatch(new RegExp(`^London \\(LSE\\) is open for trade until ${until} your time.* — closes in 4 h 30 min$`));
    expect(screen.queryByText("Markets closed")).not.toBeInTheDocument();
  });

  it("says markets closed, with the next openings, when none is open", async () => {
    vi.spyOn(Date, "now").mockReturnValue(NOW);
    serve([s("LSE", false, "2026-12-01T08:00:00Z", "2026-12-01T16:30:00Z"), s("ASX", false, "2026-12-01T23:00:00Z", "2026-12-02T05:00:00Z")]);
    const closed = await screen.findByRole("link", { name: "Markets closed" });
    expect(closed).toHaveClass("closed");
    expect(closed.getAttribute("title")).toContain("Sydney (ASX) opens at");
    expect(closed.getAttribute("title")).not.toContain("London");
  });

  it("shows nothing when the state cannot be read", async () => {
    serve({}, 500);
    await new Promise((r) => setTimeout(r, 20));
    expect(screen.queryByRole("group", { name: "Open exchanges" })).not.toBeInTheDocument();
    expect(screen.queryByText("Markets closed")).not.toBeInTheDocument();
  });

  it("stops calling a session open after its close time between polls", () => {
    const lse = s("LSE", true, "2026-12-01T08:00:00Z", "2026-12-01T16:30:00Z");
    expect(isOpen(lse, Date.parse("2026-12-01T16:29:00Z"))).toBe(true);
    expect(isOpen(lse, Date.parse("2026-12-01T16:30:00Z"))).toBe(false);
    expect(isOpen({ ...lse, open: false }, NOW)).toBe(false);
  });
});
