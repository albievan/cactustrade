import { act, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { Login } from "../pages/Login";
import { api } from "./api";
import { SessionProvider, useSession } from "./session";

const me = { user: { id: "u1", username: "admin", role: "admin", mustChangePassword: false }, permissions: [], csrfToken: "t" };

// Shell is the App's gate in miniature: the sign-in page when signed out, else a page.
function Shell() {
  const { me: m, loading } = useSession();
  if (loading) return null;
  if (!m) return <Login />;
  return <p>signed in as {m.user.username}</p>;
}

// serve answers /auth/me with the given status in turn (200 = signed in), /agents with 401 and
// the public status with a version.
function serve(meStatuses: number[]) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = String(input);
    if (url.endsWith("/api/v1/public/status")) return new Response(JSON.stringify({ version: "0.1.0", passwordResetAvailable: false }), { status: 200 });
    if (url.endsWith("/api/v1/auth/me")) {
      const st = meStatuses.shift() ?? 401;
      return st === 200 ? new Response(JSON.stringify(me), { status: 200 }) : new Response(JSON.stringify({ title: "Unauthorized", status: 401 }), { status: 401 });
    }
    if (url.endsWith("/api/v1/auth/login")) return new Response(JSON.stringify({ title: "Unauthorized", status: 401, detail: "wrong username or password" }), { status: 401 });
    return new Response(JSON.stringify({ title: "Unauthorized", status: 401 }), { status: 401 });
  });
  render(<MemoryRouter><SessionProvider><Shell /></SessionProvider></MemoryRouter>);
}

afterEach(() => vi.restoreAllMocks());

describe("session ends while signed in", () => {
  it("a 401 from any call shows the sign-in page and says the session ended", async () => {
    serve([200]);
    expect(await screen.findByText("signed in as admin")).toBeInTheDocument();
    await act(async () => { await api.agents().catch(() => undefined); });
    expect(await screen.findByText("Sign in", { selector: "h2" })).toBeInTheDocument();
    expect(screen.getByText(/Your session ended/)).toBeInTheDocument();
  });

  it("never signed in: the sign-in page without the session-ended note", async () => {
    serve([401]);
    expect(await screen.findByText("Sign in", { selector: "h2" })).toBeInTheDocument();
    expect(screen.queryByText(/Your session ended/)).not.toBeInTheDocument();
  });

  it("a wrong password on sign-in is not a session that ended", async () => {
    serve([401]);
    await screen.findByText("Sign in", { selector: "h2" });
    await act(async () => { await api.login("admin", "wrong").catch(() => undefined); });
    expect(screen.queryByText(/Your session ended/)).not.toBeInTheDocument();
  });
});
