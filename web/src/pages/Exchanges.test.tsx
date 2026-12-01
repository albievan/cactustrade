import { render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { MemoryRouter } from "react-router-dom";
import { Exchanges } from "./Exchanges";

const guide = {
  exchanges: [
    { code: "LSE", name: "London Stock Exchange", country: "United Kingdom", currency: "GBX (pence)", market: "LSE", tradable: true, note: "",
      platforms: [{ platform: "etoro", use: "trades", note: "Symbols end in .L" }, { platform: "trading212", use: "practice", note: "" }, { platform: "saxo", use: "view", note: "" }] },
    { code: "JSE", name: "Johannesburg Stock Exchange", country: "South Africa", currency: "ZAc (cents)", market: "", tradable: false,
      note: "Not traded by cactusTrade.", platforms: [{ platform: "saxo", use: "view", note: "holdings only" }] },
  ],
  platforms: [
    { platform: "etoro", label: "eToro", use: "trades", account: "An eToro account.", key: "eToro keys", docs: "https://api-portal.etoro.com/" },
    { platform: "trading212", label: "Trading 212", use: "practice", account: "A T212 account.", key: "practice key", docs: "https://docs.trading212.com/" },
    { platform: "saxo", label: "Saxo", use: "view", account: "A Saxo account.", key: "sign-in", docs: "https://www.developer.saxo/openapi/learn" },
  ],
  brokers: [{ exchange: "JSE", name: "IG", shares: "CFDs only", api: "REST", demo: "Yes", who: "IG International", fit: "Best API fit", url: "https://www.ig.com/za", checked: "2026-11-28" }],
};
const sessions = [{ market: "LSE", trading: true, open: true, opens: "2026-11-30T08:00:00Z", closes: "2026-11-30T16:30:00Z" }];
const accounts = [{ id: "a1", name: "Money Maker", ownerId: "u1", ownerName: "albie", mode: "demo", platform: "etoro", envKeys: false, access: "owner", createdAt: "" }];

function show() {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = String(input);
    const json = (v: unknown) => new Response(JSON.stringify(v), { status: 200, headers: { "Content-Type": "application/json" } });
    if (url.endsWith("/api/v1/exchanges")) return json(guide);
    if (url.endsWith("/api/v1/market/status")) return json(sessions);
    if (url.endsWith("/api/v1/accounts")) return json(accounts);
    return new Response("{}", { status: 404 });
  });
  render(<MemoryRouter><Exchanges /></MemoryRouter>);
}

afterEach(() => vi.restoreAllMocks());

describe("Exchanges", () => {
  it("lists each exchange, how it is traded, today's session and the accounts you have or need", async () => {
    show();
    const lse = await screen.findByTestId("exchange-LSE");
    expect(within(lse).getByText("Trades")).toBeInTheDocument();
    expect(within(lse).getByText("Practice only")).toBeInTheDocument();
    const until = new Date("2026-11-30T16:30:00Z").toLocaleTimeString([], { hour: "2-digit", minute: "2-digit" });
    expect(within(lse).getByText(`open until ${until}`)).toBeInTheDocument(); // R70: the close in the browser's time
    expect(within(lse).getByText(/you have Money Maker \(demo\)/)).toBeInTheDocument();
    expect(within(lse).getByText("none yet")).toBeInTheDocument(); // no Trading 212 account
    const jse = screen.getByTestId("exchange-JSE");
    expect(within(jse).getByText("no calendar")).toBeInTheDocument();
    expect(within(jse).getByTestId("exchange-JSE-none")).toHaveTextContent("Not traded yet. Not traded by cactusTrade.");
  });

  it("explains each platform and lists the researched JSE brokers", async () => {
    show();
    const etoro = await screen.findByTestId("platform-etoro");
    expect(etoro).toHaveTextContent("Your accounts: Money Maker (demo)");
    expect(screen.getByTestId("platform-saxo")).toHaveTextContent("You have none.");
    expect(within(screen.getByTestId("platform-saxo")).getByText("Holdings only")).toBeInTheDocument();
    const brokers = screen.getByTestId("brokers-table");
    expect(within(brokers).getByRole("link", { name: "IG" })).toHaveAttribute("href", "https://www.ig.com/za");
    expect(brokers).toHaveTextContent("CFDs only");
  });
});
