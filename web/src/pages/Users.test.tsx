import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionProvider } from "../lib/session";
import { Users } from "./Users";

const me = {
  user: { id: "u1", username: "albie", role: "admin", disabled: false, mustChangePassword: false, createdAt: "", updatedAt: "",
    email: "albie@example.com", firstName: "Albie", lastName: "Admin", pendingActivation: false },
  permissions: ["view", "users.manage", "settings.write"], via: "session", csrfToken: "c",
};
const user = (id: string, username: string, extra: Record<string, unknown> = {}) => ({
  id, username, role: "viewer", disabled: false, mustChangePassword: false, createdAt: "", updatedAt: "",
  email: "", firstName: "", lastName: "", pendingActivation: false, ...extra,
});
const people = [
  me.user,
  user("u2", "vera", { email: "vera@example.com", firstName: "Vera", lastName: "Viewer" }),
  user("u3", "ivan", { email: "ivan@example.com", firstName: "Ivan", lastName: "Invited", pendingActivation: true }),
  user("u4", "dora", { disabled: true }),
];
const mailOn = { available: true, reason: "", publicUrl: "https://trader.example" };
const mailOff = {
  available: false, missing: "public_url", publicUrl: "",
  reason: "Account e-mails (password reset, username reminders, invitations) are not set up: the server's public address (CACTUSTRADE_PUBLIC_URL) is not set",
};

interface Call { method: string; url: string; body?: Record<string, unknown> }

function serve(mail: unknown) {
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    const body = init?.body ? JSON.parse(String(init.body)) as Record<string, unknown> : undefined;
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });
    if (url.endsWith("/api/v1/auth/me")) return json(me);
    if (url.endsWith("/api/v1/users/account-mail")) return json(mail);
    if (method === "GET" && url.endsWith("/api/v1/users")) return json(people);
    calls.push({ method, url, body });
    if (method === "POST" && url.endsWith("/api/v1/users")) {
      const invited = !body?.password;
      return json(user("u9", String(body?.username), { ...body, password: undefined, pendingActivation: invited }), 201);
    }
    if (url.endsWith("/invitation")) return new Response(null, { status: 202 });
    if (method === "PATCH") return json(people.find((p) => url.endsWith(p.id)));
    return json({}, 404);
  });
  render(<MemoryRouter><SessionProvider><Users /></SessionProvider></MemoryRouter>);
  return calls;
}

async function fillNew(email: string) {
  fireEvent.change(await screen.findByLabelText("Username"), { target: { value: "nina" } });
  fireEvent.change(screen.getByLabelText("First name"), { target: { value: "Nina" } });
  fireEvent.change(screen.getByLabelText("Last name"), { target: { value: "New" } });
  fireEvent.change(screen.getByLabelText("E-mail address"), { target: { value: email } });
}

const row = (username: string) => screen.getByRole("group", { name: `Actions for ${username}` }).closest("tr") as HTMLElement;

afterEach(() => vi.restoreAllMocks());

describe("Users (R54.8)", () => {
  it("lists username, name, e-mail, role and status (active, disabled, invited, waiting)", async () => {
    serve(mailOn);
    await screen.findByText("vera");
    for (const h of ["Username", "Name", "E-mail", "Role", "Status"]) expect(screen.getByRole("columnheader", { name: h })).toBeInTheDocument();
    expect(within(row("vera")).getByText("Vera Viewer")).toBeInTheDocument();
    expect(within(row("vera")).getByText("vera@example.com")).toBeInTheDocument();
    expect(within(row("vera")).getByText("active")).toBeInTheDocument();
    expect(within(row("ivan")).getByText("invited, waiting")).toBeInTheDocument();
    expect(within(row("dora")).getByText("disabled")).toBeInTheDocument();
  });

  it("creates a user with an e-mail without a password and says they are invited", async () => {
    const calls = serve(mailOn);
    await screen.findByText("vera");
    await fillNew("nina@example.com");
    expect(screen.queryByLabelText("Password (12+)")).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add and invite" }));
    expect(await screen.findByRole("status")).toHaveTextContent("nina is invited: a link to choose a password is on its way to nina@example.com");
    expect(calls).toEqual([{ method: "POST", url: "/api/v1/users",
      body: { username: "nina", firstName: "Nina", lastName: "New", email: "nina@example.com", role: "viewer" } }]);
  });

  it("asks for a password when e-mail is off, with the server's reason and a link to set it up", async () => {
    const calls = serve(mailOff);
    await screen.findByText("vera");
    await fillNew("nina@example.com");
    const note = await screen.findByText(/Invitations by e-mail are off\./);
    expect(note).toHaveTextContent("CACTUSTRADE_PUBLIC_URL");
    expect(note).toHaveTextContent("Set a password and give it to the user yourself.");
    expect(screen.getByRole("link", { name: "Set up e-mail" })).toHaveAttribute("href", "/email");
    fireEvent.change(screen.getByLabelText("Password (12+)"), { target: { value: "a long password!" } });
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].body).toEqual({ username: "nina", firstName: "Nina", lastName: "New", email: "nina@example.com", password: "a long password!", role: "viewer" });
    expect(await screen.findByRole("status")).toHaveTextContent("nina is added.");
  });

  it("asks for a password when there is no e-mail, even with e-mail on", async () => {
    const calls = serve(mailOn);
    await screen.findByText("vera");
    await fillNew("");
    fireEvent.change(screen.getByLabelText("Password (12+)"), { target: { value: "a long password!" } });
    expect(screen.queryByText(/Invitations by e-mail are off/)).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Add" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].body).toEqual({ username: "nina", firstName: "Nina", lastName: "New", password: "a long password!", role: "viewer" });
  });

  it("warns when the e-mail is already another user's (allowed)", async () => {
    serve(mailOn);
    await screen.findByText("vera");
    await fillNew("VERA@example.com ");
    expect(screen.getByRole("note")).toHaveTextContent("Already the e-mail address of vera.");
  });

  it("edits names and e-mail and explains what an e-mail change does", async () => {
    const calls = serve(mailOn);
    await screen.findByText("vera");
    fireEvent.click(screen.getByRole("button", { name: "Edit vera" }));
    const dialog = screen.getByRole("dialog");
    expect(dialog).toHaveTextContent("the old address is told and open links stop working");
    fireEvent.change(within(dialog).getByLabelText("First name"), { target: { value: "Verity" } });
    fireEvent.change(within(dialog).getByLabelText("Last name"), { target: { value: "Vane" } });
    fireEvent.change(within(dialog).getByLabelText("E-mail address"), { target: { value: "verity@example.com" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0]).toEqual({ method: "PATCH", url: "/api/v1/users/u2", body: { firstName: "Verity", lastName: "Vane", email: "verity@example.com" } });
  });

  it("keeps your own e-mail read-only with a link to Your account and never sends it", async () => {
    const calls = serve(mailOn);
    await screen.findByText("vera");
    fireEvent.click(screen.getByRole("button", { name: "Edit albie" }));
    const dialog = screen.getByRole("dialog");
    expect(within(dialog).getByLabelText("E-mail address")).toHaveAttribute("readonly");
    expect(within(dialog).getByRole("link", { name: "Your account" })).toHaveAttribute("href", "/account");
    fireEvent.change(within(dialog).getByLabelText("First name"), { target: { value: "Al" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(calls).toHaveLength(1));
    expect(calls[0].body).toEqual({ firstName: "Al" });
  });

  it("offers Resend invitation only for invited users while e-mail is on", async () => {
    const calls = serve(mailOn);
    await screen.findByText("vera");
    expect(screen.queryByRole("button", { name: "Resend the invitation to vera" })).not.toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Resend the invitation to dora" })).not.toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "Resend the invitation to ivan" }));
    expect(await screen.findByRole("status")).toHaveTextContent("A new invitation is on its way to ivan@example.com");
    expect(calls).toEqual([{ method: "POST", url: "/api/v1/users/u3/invitation", body: undefined }]);
  });

  it("hides Resend invitation while e-mail is off", async () => {
    serve(mailOff);
    await screen.findByText("ivan");
    expect(screen.queryByRole("button", { name: "Resend the invitation to ivan" })).not.toBeInTheDocument();
  });
});
