import { cleanup, fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LearningHubCard } from "./KnowledgeHub";

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

const setup = { available: true, repo: "owner/hub", branch: "main", system: "abcd1234abcd1234", tokenSet: true };
const view = {
  setup, systems: 1,
  uploads: [{ path: "learnings/abcd1234abcd1234/20261208T220000Z-0123456789ab.json", system: "abcd1234abcd1234", own: true, uploadedAt: "2026-12-08T22:00:00Z", importedAt: "2026-12-08T22:00:00Z", records: 4, shares: 2 }],
  imported: [{ path: "learnings/ffff0000aaaa1111/20261207T220000Z-ba9876543210.json", system: "ffff0000aaaa1111", own: false, uploadedAt: "2026-12-07T22:00:00Z", importedAt: "2026-12-08T22:05:00Z", records: 2, shares: 3 }],
  combined: [{ scope: "playbook_regime", key: "mean_reversion/choppy", trades: 30, wins: 18, sumR: 1.2, scoreR: 0.24, systems: 1 }],
  lastSyncAt: "2026-12-08T22:05:00Z", lastSync: "1 new files from 1 systems (2 records)",
};

function mock(over: Record<string, unknown> = {}) {
  const calls: { method: string; url: string; body?: unknown }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    calls.push({ method, url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    const json = (v: unknown, s = 200) => new Response(JSON.stringify(v), { status: s });
    if (url.endsWith("/knowledge/hub/upload")) return json({ path: "learnings/abcd1234abcd1234/20261209T220000Z-aaaaaaaaaaaa.json", records: 4, shares: 2, already: false });
    if (url.endsWith("/knowledge/hub/sync")) {
      return json({
        files: 1, systems: 1, records: 2, more: false, upstream: 3, summary: "1 new files from 1 systems (2 records); watchlist: 1 added",
        skipped: [{ name: "learnings/x/bad.json", reason: "bundle: not a learning file" }],
        shares: { added: ["BARC.L"], already: [], skipped: [{ name: "CFDONLY", reason: "not offered as a real share" }], themesCreated: [], themesUpdated: [], themesUnchanged: [], themesSkipped: [], notes: [] },
      });
    }
    if (url.endsWith("/api/v1/knowledge/hub")) return json({ ...view, ...over });
    return new Response("{}", { status: 404 });
  });
  return calls;
}

describe("LearningHubCard (R109)", () => {
  it("uploads as a new file and syncs other systems' learnings", async () => {
    const calls = mock();
    render(<LearningHubCard accountId="d1" accountName="Practice" />);
    expect((await screen.findAllByRole("link", { name: "owner/hub" }))[0]).toHaveAttribute("href", "https://github.com/owner/hub");
    expect(screen.getByText(/never replaces a file/)).toBeInTheDocument();
    const table = screen.getByRole("table", { name: "Learnings from other systems" });
    expect(within(table).getByText("mean reversion/choppy")).toBeInTheDocument();
    expect(within(table).getByText("0.24 R")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: /Upload learnings of Practice/ }));
    expect(await screen.findByText(/Uploaded 4 track records and 2 watchlist shares as a new file/)).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/api/v1/accounts/d1/knowledge/hub/upload"))).toBe(true);

    fireEvent.click(screen.getByRole("button", { name: /Sync learnings/ }));
    const result = await screen.findByRole("status", { name: "Sync result" });
    expect(result).toHaveTextContent("Added to the watchlist: BARC.L.");
    expect(result).toHaveTextContent("CFDONLY (not offered as a real share)");
    expect(result).toHaveTextContent("Files skipped: learnings/x/bad.json");
    expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/api/v1/accounts/d1/knowledge/hub/sync"))).toBe(true);
    // Not an admin (no session here): no settings form.
    expect(screen.queryByRole("form", { name: "Learning hub settings" })).toBeNull();
  });

  it("without a token only sync is offered", async () => {
    mock({ setup: { ...setup, tokenSet: false } });
    render(<LearningHubCard accountId="d1" accountName="Practice" />);
    await screen.findByText(/no token: sync only/);
    expect(screen.getByRole("button", { name: /Upload learnings/ })).toBeDisabled();
    await waitFor(() => expect(screen.getByRole("button", { name: /Sync learnings/ })).toBeEnabled());
  });

  it("says when no repository is set", async () => {
    mock({ setup: { ...setup, repo: "" }, uploads: [], imported: [], combined: [] });
    render(<LearningHubCard accountId="d1" accountName="Practice" />);
    expect(await screen.findByText(/No repository is set yet/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Sync learnings/ })).toBeNull();
  });
});

describe("LearningHubCard sharing instructions (D103)", () => {
  it("explains how to share, with the default hub", async () => {
    mock({ setup: { ...setup, repo: "albievan/cactustrade-learnings", tokenSet: false } });
    render(<LearningHubCard accountId="d1" accountName="Practice" />);
    await screen.findByText(/Syncing works without a token/);
    const howto = screen.getByRole("group", { name: "How to share your knowledge" });
    expect(howto).toHaveTextContent("public_repo");
    expect(howto).toHaveTextContent("albievan/cactustrade-learnings");
    expect(within(howto).getByRole("link", { name: "open an issue" })).toHaveAttribute(
      "href", expect.stringContaining("https://github.com/albievan/cactustrade-learnings/issues/new"),
    );
    expect(within(howto).getByRole("link", { name: /github.com\/settings\/tokens\/new/ })).toHaveAttribute(
      "href", expect.stringContaining("scopes=public_repo"),
    );
  });
});
