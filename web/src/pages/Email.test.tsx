import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { SessionProvider } from "../lib/session";
import { Email } from "./Email";

const me = {
  user: { id: "u1", username: "albie", role: "admin", disabled: false, mustChangePassword: false, createdAt: "", updatedAt: "",
    email: "albie@example.com", firstName: "", lastName: "", pendingActivation: false },
  permissions: ["view", "users.manage", "settings.write"], via: "session", csrfToken: "c",
};
const setup = {
  enabled: true, host: "smtp.example.com", port: 587, username: "u", from: "", tls: "starttls", passwordSet: true,
  warnings: [], fallback: "", presets: [{ id: "custom", label: "Other", host: "", port: 587, tls: "starttls" }],
};

const profile = { email: "albie@example.com", notify: { trades: true, watchlist: false, alerts: true }, notifyIntervalMinutes: 5, alertsAtOnce: true };

function serve(accountMail: { status: number; body: unknown }, extra: { outbox?: unknown[]; summaries?: unknown[] } = {}) {
  const puts: unknown[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });
    if (url.endsWith("/api/v1/auth/me")) return json(me);
    if (url.endsWith("/api/v1/users/account-mail")) return json(accountMail.body, accountMail.status);
    if (url.endsWith("/api/v1/email")) return json(setup);
    if (url.endsWith("/api/v1/email/outbox")) return json(extra.outbox ?? []);
    if (url.endsWith("/api/v1/email/summaries")) return json(extra.summaries ?? []);
    if (url.endsWith("/api/v1/me/profile")) {
      if (init?.method === "PUT") { const b = JSON.parse(String(init.body)); puts.push(b); return json({ ...profile, ...b }); }
      return json(profile);
    }
    return json({}, 404);
  });
  render(<MemoryRouter><SessionProvider><Email /></SessionProvider></MemoryRouter>);
  return puts;
}

afterEach(() => vi.restoreAllMocks());

describe("E-mail page: account e-mails card (R54.8)", () => {
  it("says on when account e-mails work", async () => {
    serve({ status: 200, body: { available: true, reason: "", publicUrl: "https://trader.example" } });
    const card = await screen.findByTestId("account-mail");
    expect(card).toHaveTextContent("Password reset, username reminders and invitations: on");
    expect(card).toHaveTextContent("https://trader.example");
  });

  it("says off with the server's reason", async () => {
    serve({ status: 200, body: { available: false, missing: "email_server", publicUrl: "https://trader.example",
      reason: "Account e-mails (password reset, username reminders, invitations) are not set up: an admin must set up a mail server" } });
    const card = await screen.findByTestId("account-mail");
    expect(card).toHaveTextContent("Password reset, username reminders and invitations: off — Account e-mails (password reset, username reminders, invitations) are not set up: an admin must set up a mail server");
  });

  it("shows no card when the status is refused", async () => {
    serve({ status: 403, body: { title: "Forbidden", status: 403 } });
    await screen.findByLabelText("Host");
    expect(screen.queryByTestId("account-mail")).not.toBeInTheDocument();
  });
});

describe("E-mail page: waiting mail, summaries and your interval (R73)", () => {
  const ok = { status: 200, body: { available: true, reason: "", publicUrl: "" } };

  it("lists only mail waiting to be sent, with when it goes", async () => {
    const later = new Date(Date.now() + 3600_000).toISOString();
    serve(ok, { outbox: [
      { id: "m1", to: "a@example.com", subject: "Daily loss limit reached", createdAt: later, nextAt: new Date(Date.now() - 1000).toISOString(), attempts: 0, lastError: "" },
      { id: "m2", to: "b@example.com", subject: "3 updates", createdAt: later, nextAt: later, attempts: 2, lastError: "timeout" },
    ] });
    const table = await screen.findByTestId("waiting");
    expect(screen.getByRole("heading", { name: "Waiting to be sent" })).toBeInTheDocument();
    expect(within(table).getAllByRole("row")).toHaveLength(3);
    expect(table).toHaveTextContent("Daily loss limit reached");
    expect(table).toHaveTextContent("now");
    expect(table).toHaveTextContent("retrying (2)");
    expect(screen.queryByText("sent")).not.toBeInTheDocument();
  });

  it("says nothing is waiting when the queue is empty", async () => {
    serve(ok);
    expect(await screen.findByText("Nothing is waiting: every e-mail has been sent.")).toBeInTheDocument();
  });

  it("shows the summaries being gathered", async () => {
    serve(ok, { summaries: [
      { username: "albie", email: "albie@example.com", intervalMinutes: 20, queued: 3, nextAt: new Date(Date.now() + 600_000).toISOString() },
      { username: "vera", email: "vera@example.com", intervalMinutes: 60, queued: 0, nextAt: new Date(Date.now() + 600_000).toISOString() },
    ] });
    const table = await screen.findByTestId("summaries");
    expect(table).toHaveTextContent("20 minutes");
    expect(table).toHaveTextContent("1 hour");
    expect(table).toHaveTextContent("only if an update comes");
  });

  it("sets your own interval, e.g. 20 minutes, and alerts at once", async () => {
    const puts = serve(ok);
    const card = await screen.findByTestId("my-updates");
    const box = within(card).getByLabelText("Gather trade updates into one e-mail every") as HTMLInputElement;
    expect(box.value).toBe("5");
    expect((within(card).getByLabelText(/Send alerts at once/) as HTMLInputElement).checked).toBe(true);
    fireEvent.change(box, { target: { value: "20" } });
    fireEvent.click(within(card).getByRole("button", { name: "Save" }));
    await waitFor(() => expect(puts).toHaveLength(1));
    expect(puts[0]).toMatchObject({ notifyIntervalMinutes: 20, alertsAtOnce: true });
    expect(await within(card).findByRole("status")).toHaveTextContent("Saved.");
  });
});
