import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionProvider } from "../lib/session";
import { Login } from "./Login";

type Call = { url: string; method: string; body: unknown };

// serve answers the public status (with passwordResetAvailable as given) and records every
// other request; the two e-mail help requests answer 202.
function serve(available: boolean) {
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    if (url.endsWith("/api/v1/public/status")) return new Response(JSON.stringify({ version: "0.1.0", passwordResetAvailable: available }), { status: 200 });
    calls.push({ url, method, body: init?.body ? JSON.parse(String(init.body)) : undefined });
    if (url.includes("/api/v1/public/")) return new Response(null, { status: 202 });
    return new Response(JSON.stringify({ title: "Unauthorized", status: 401 }), { status: 401 });
  });
  render(<MemoryRouter><SessionProvider><Login /></SessionProvider></MemoryRouter>);
  return calls;
}

const helpCalls = (calls: Call[]) => calls.filter((c) => c.url.includes("/api/v1/public/"));

afterEach(() => vi.restoreAllMocks());

describe("Login", () => {
  it("shows the sign-in form, the default-admin hint and the version", async () => {
    serve(false);
    expect(await screen.findByText("v0.1.0")).toBeInTheDocument();
    expect(screen.getByText("Sign in", { selector: "h2" })).toBeInTheDocument();
    expect(screen.getByLabelText("Username")).toBeInTheDocument();
    expect(screen.getByText(/you will be asked to choose a new password/)).toBeInTheDocument();
  });
});

describe("Login: forgot password or username (R54.7)", () => {
  it.each([true, false])("always shows the help link (e-mail available: %s)", async (available) => {
    serve(available);
    await screen.findByText("v0.1.0");
    expect(screen.getByRole("button", { name: "Forgot password or username?" })).toBeInTheDocument();
  });

  it("without e-mail says to ask an administrator, offers no form and sends nothing", async () => {
    const calls = serve(false);
    await screen.findByText("v0.1.0");
    fireEvent.click(screen.getByRole("button", { name: "Forgot password or username?" }));
    expect(screen.getByText("E-mail help is not set up on this server. Ask an administrator to reset your password or tell you your username.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "I forgot my password" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "I forgot my username" })).not.toBeInTheDocument();
    expect(screen.queryByRole("textbox")).not.toBeInTheDocument();
    expect(helpCalls(calls)).toHaveLength(0);
    fireEvent.click(screen.getByRole("button", { name: "Back to sign in" }));
    expect(screen.getByText("Sign in", { selector: "h2" })).toBeInTheDocument();
  });

  it("asks for a reset link by username and answers neutrally", async () => {
    const calls = serve(true);
    await screen.findByText("v0.1.0");
    fireEvent.click(screen.getByRole("button", { name: "Forgot password or username?" }));
    fireEvent.click(screen.getByRole("button", { name: "I forgot my password" }));
    fireEvent.change(screen.getByLabelText("Username"), { target: { value: "vera" } });
    fireEvent.click(screen.getByRole("button", { name: "E-mail me a link" }));
    expect(await screen.findByRole("status")).toHaveTextContent("If vera has an e-mail address in cactusTrade, a mail with a link to choose a new password is on its way.");
    expect(helpCalls(calls)).toEqual([{ url: "/api/v1/public/password-reset", method: "POST", body: { username: "vera" } }]);
  });

  it("asks for a username reminder by e-mail and answers neutrally", async () => {
    const calls = serve(true);
    await screen.findByText("v0.1.0");
    fireEvent.click(screen.getByRole("button", { name: "Forgot password or username?" }));
    fireEvent.click(screen.getByRole("button", { name: "I forgot my username" }));
    fireEvent.change(screen.getByLabelText("E-mail address"), { target: { value: "vera@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "E-mail me my username" }));
    expect(await screen.findByRole("status")).toHaveTextContent("If vera@example.com is the e-mail address of a user in cactusTrade, a mail with the username is on its way.");
    expect(helpCalls(calls)).toEqual([{ url: "/api/v1/public/username-reminder", method: "POST", body: { email: "vera@example.com" } }]);
  });

  it("shows the server's refusal (e.g. too many requests)", async () => {
    serve(true);
    await screen.findByText("v0.1.0");
    vi.mocked(globalThis.fetch).mockImplementation(async () =>
      new Response(JSON.stringify({ title: "Too many requests", status: 429, detail: "too many requests: try again in 5 minutes" }), { status: 429 }));
    fireEvent.click(screen.getByRole("button", { name: "Forgot password or username?" }));
    fireEvent.click(screen.getByRole("button", { name: "I forgot my username" }));
    fireEvent.change(screen.getByLabelText("E-mail address"), { target: { value: "vera@example.com" } });
    fireEvent.click(screen.getByRole("button", { name: "E-mail me my username" }));
    await waitFor(() => expect(screen.getByRole("alert")).toHaveTextContent("too many requests: try again in 5 minutes"));
    expect(screen.queryByRole("status")).not.toBeInTheDocument();
  });
});
