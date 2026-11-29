import { fireEvent, render, screen } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ResetPassword } from "./ResetPassword";

type Call = { url: string; body: unknown };

// serve answers the public status and the confirm call (204, or the refusal when given).
function serve(refusal?: { status: number; body: unknown }) {
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    if (url.endsWith("/api/v1/public/status")) return new Response(JSON.stringify({ version: "0.1.0", passwordResetAvailable: true }), { status: 200 });
    calls.push({ url, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (refusal) return new Response(JSON.stringify(refusal.body), { status: refusal.status });
    return new Response(null, { status: 204 });
  });
  return calls;
}

function choose(password: string) {
  fireEvent.change(screen.getByLabelText("Password (12 or more characters)"), { target: { value: password } });
  fireEvent.change(screen.getByLabelText("The same again"), { target: { value: password } });
}

afterEach(() => {
  vi.restoreAllMocks();
  window.history.replaceState(null, "", "/");
});

describe("ResetPassword (R54.7)", () => {
  it("activate mode: welcome wording, the token leaves the address bar, the same confirm call", async () => {
    window.history.replaceState(null, "", "/activate#token=tok-123");
    const calls = serve();
    render(<ResetPassword mode="activate" />);
    expect(screen.getByRole("heading", { name: "Welcome — choose your password" })).toBeInTheDocument();
    expect(window.location.pathname).toBe("/activate");
    expect(window.location.hash).toBe("");
    choose("a long new password");
    fireEvent.click(screen.getByRole("button", { name: "Activate my account" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Your account is active; sign in");
    expect(calls).toEqual([{ url: "/api/v1/public/password-reset/confirm", body: { token: "tok-123", password: "a long new password" } }]);
  });

  it("activate mode: shows the server's refusal of a used link", async () => {
    window.history.replaceState(null, "", "/activate#token=used");
    serve({ status: 400, body: { title: "Invalid input", status: 400, field: "token", detail: "token: this link was already used" } });
    render(<ResetPassword mode="activate" />);
    choose("a long new password");
    fireEvent.click(screen.getByRole("button", { name: "Activate my account" }));
    expect(await screen.findByRole("alert")).toHaveTextContent("this link was already used");
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });

  it("reset mode keeps its wording and clears the fragment", async () => {
    window.history.replaceState(null, "", "/reset-password#token=tok-9");
    const calls = serve();
    render(<ResetPassword />);
    expect(screen.getByRole("heading", { name: "Choose a new password" })).toBeInTheDocument();
    expect(window.location.hash).toBe("");
    choose("a long new password");
    fireEvent.click(screen.getByRole("button", { name: "Set password" }));
    expect(await screen.findByRole("status")).toHaveTextContent("Your password is changed.");
    expect(calls[0]).toEqual({ url: "/api/v1/public/password-reset/confirm", body: { token: "tok-9", password: "a long new password" } });
  });

  it("refuses two different passwords without a request", () => {
    window.history.replaceState(null, "", "/activate#token=t");
    const calls = serve();
    render(<ResetPassword mode="activate" />);
    fireEvent.change(screen.getByLabelText("Password (12 or more characters)"), { target: { value: "a long new password" } });
    fireEvent.change(screen.getByLabelText("The same again"), { target: { value: "another long password" } });
    fireEvent.click(screen.getByRole("button", { name: "Activate my account" }));
    expect(screen.getByRole("alert")).toHaveTextContent("The two passwords differ.");
    expect(calls).toHaveLength(0);
  });

  it("an incomplete invitation link says to ask an administrator", () => {
    window.history.replaceState(null, "", "/activate");
    serve();
    render(<ResetPassword mode="activate" />);
    expect(screen.getByText("This link is incomplete. Ask an administrator to send the invitation again.")).toBeInTheDocument();
  });
});
