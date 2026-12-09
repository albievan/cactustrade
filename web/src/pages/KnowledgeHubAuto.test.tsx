import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LearningHubCard } from "./KnowledgeHub";

// An admin session: the switch may be set.
vi.mock("../lib/session", () => ({ useCan: () => () => true }));

afterEach(() => { cleanup(); vi.restoreAllMocks(); });

const base = { available: true, repo: "owner/hub", branch: "main", system: "abcd1234abcd1234", tokenSet: true, auto: false };
const view = (setup: Record<string, unknown>) => ({ setup: { ...base, ...setup }, systems: 0, uploads: [], imported: [], combined: [] });

function mock(start: Record<string, unknown>) {
  let setup: Record<string, unknown> = { ...start };
  const calls: { method: string; url: string; body?: unknown }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) : undefined;
    calls.push({ method, url, body });
    const json = (v: unknown, s = 200) => new Response(JSON.stringify(v), { status: s });
    if (url.endsWith("/knowledge/hub/auto")) {
      setup = { ...setup, auto: body.enabled, autoAccountId: body.enabled ? "d1" : setup.autoAccountId };
      return json({ ...base, ...setup });
    }
    if (url.endsWith("/api/v1/knowledge/hub")) return json(view(setup));
    return new Response("{}", { status: 404 });
  });
  return calls;
}

describe("LearningHubCard automatic sync and upload (R110)", () => {
  it("switches it on and off for this account", async () => {
    const calls = mock({});
    render(<LearningHubCard accountId="d1" accountName="Practice" />);
    const sw = await screen.findByRole("switch", { name: /Auto sync & upload every hour for Practice/ });
    expect(sw).not.toBeChecked();
    fireEvent.click(sw);
    expect(await screen.findByText(/Automatic sync and upload is on for Practice/)).toBeInTheDocument();
    expect(calls.some((c) => c.method === "PUT" && c.url.endsWith("/api/v1/accounts/d1/knowledge/hub/auto") && (c.body as { enabled: boolean }).enabled)).toBe(true);
    await waitFor(() => expect(screen.getByRole("switch")).toBeChecked());
    fireEvent.click(screen.getByRole("switch"));
    expect(await screen.findByText("Automatic sync and upload is off.")).toBeInTheDocument();
    await waitFor(() => expect(screen.getByRole("switch")).not.toBeChecked());
  });

  it("shows the last run and when it runs for another account", async () => {
    mock({ auto: true, autoAccountId: "other", autoAt: "2026-12-09T10:00:00Z", autoSummary: "nothing new to upload; sync: 0 new files", autoFailed: false });
    render(<LearningHubCard accountId="d1" accountName="Practice" />);
    expect(await screen.findByRole("switch")).not.toBeChecked();
    expect(screen.getByText(/On for another account/)).toBeInTheDocument();
    expect(screen.getByText(/Last automatic run .*nothing new to upload/)).toBeInTheDocument();
  });
});
