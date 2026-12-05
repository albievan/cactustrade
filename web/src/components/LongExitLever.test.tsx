import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { LongExitLever } from "./LongExitLever";

afterEach(() => vi.restoreAllMocks());

function serve(initial: { closeAtLoss: boolean; canEdit: boolean; editBlockedReason?: string }) {
  let state = { ...initial };
  const calls: { method: string; body?: string }[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (_input, init) => {
    const method = init?.method ?? "GET";
    calls.push({ method, body: init?.body as string | undefined });
    if (method === "PUT") state = { ...state, ...JSON.parse(String(init?.body)) };
    return new Response(JSON.stringify(state), { status: 200, headers: { "Content-Type": "application/json" } });
  });
  return calls;
}

describe("LongExitLever (D85)", () => {
  it("shows keep open by default and sends close anyway when chosen", async () => {
    const calls = serve({ closeAtLoss: false, canEdit: true });
    render(<LongExitLever reloadKey="a" />);
    const keep = await screen.findByRole("radio", { name: /Keep it open/ });
    const close = screen.getByRole("radio", { name: /Close it anyway/ });
    expect(keep).toBeChecked();
    fireEvent.click(close);
    await waitFor(() => expect(close).toBeChecked());
    expect(calls.find((c) => c.method === "PUT")?.body).toBe(JSON.stringify({ closeAtLoss: true }));
  });

  it("is read-only with the server's reason when the caller may not change it", async () => {
    serve({ closeAtLoss: true, canEdit: false, editBlockedReason: "Only the account's owner can change this" });
    render(<LongExitLever reloadKey="a" />);
    expect(await screen.findByRole("radio", { name: /Close it anyway/ })).toBeChecked();
    expect(screen.getByRole("radio", { name: /Keep it open/ })).toBeDisabled();
    expect(screen.getByText("Only the account's owner can change this")).toBeInTheDocument();
  });
});
