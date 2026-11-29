import { render, screen } from "@testing-library/react";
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

function serve(accountMail: { status: number; body: unknown }) {
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = String(input);
    const json = (v: unknown, status = 200) => new Response(JSON.stringify(v), { status });
    if (url.endsWith("/api/v1/auth/me")) return json(me);
    if (url.endsWith("/api/v1/users/account-mail")) return json(accountMail.body, accountMail.status);
    if (url.endsWith("/api/v1/email")) return json(setup);
    if (url.endsWith("/api/v1/email/outbox")) return json([]);
    if (url.endsWith("/api/v1/me/profile")) return json({ email: "albie@example.com", notify: { trades: false, watchlist: false, alerts: false } });
    return json({}, 404);
  });
  render(<MemoryRouter><SessionProvider><Email /></SessionProvider></MemoryRouter>);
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
