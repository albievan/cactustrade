import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { UpgradeCard } from "./UpgradeCard";

// R84: the System page's upgrade card shows what the server says (versions, what holds an
// upgrade back), asks before starting, follows the job, and sends the three release files in
// the order the server checks them.

const ready = {
  current: "0.7.0", build: "156", asset: "cactustrade-windows-amd64.exe", latest: "0.8.0", newer: true,
  canInstall: true, trading: [], backupReady: true,
};

type Call = { url: string; method: string; body?: BodyInit | null };

function serve(status: unknown, onPost?: (url: string) => Response) {
  const calls: Call[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input, init) => {
    const url = String(input);
    const method = init?.method ?? "GET";
    calls.push({ url, method, body: init?.body });
    if (method === "POST") return onPost ? onPost(url) : new Response("{}", { status: 500 });
    return new Response(JSON.stringify(status), { status: 200 });
  });
  return calls;
}

afterEach(() => vi.restoreAllMocks());

describe("UpgradeCard", () => {
  it("shows a newer release and upgrades after asking", async () => {
    const calls = serve(ready, () => new Response(JSON.stringify({ state: "downloading", from: "0.7.0", to: "0.8.0", by: "admin", startedAt: "2026-12-03T10:00:00Z" }), { status: 202 }));
    render(<UpgradeCard />);
    expect(await screen.findByText("0.7.0 (build 156)")).toBeInTheDocument();
    expect(screen.getByText("newer")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /Upgrade to 0.8.0/ }));
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByText(/backs the database up/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: /Upgrade/ }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/api/v1/system/upgrade"))).toBe(true));
    const post = calls.find((c) => c.method === "POST")!;
    expect(JSON.parse(String(post.body))).toEqual({ version: "0.8.0" });
    expect(await screen.findByText(/Downloading — 0.7.0 → 0.8.0/)).toBeInTheDocument();
  });

  it("says what holds the upgrade back and keeps the button off", async () => {
    serve({ ...ready, trading: ["Demo: the agent is running and NYSE is open until 21:00 UTC"], backupReady: false });
    render(<UpgradeCard />);
    const list = await screen.findByRole("list", { name: "What holds the upgrade back" });
    expect(list).toHaveTextContent("Not while trading: Demo: the agent is running");
    expect(list).toHaveTextContent("set up backups");
    expect(screen.getByRole("button", { name: /Upgrade to 0.8.0/ })).toBeDisabled();
  });

  it("explains why it cannot install here, and shows a failed job", async () => {
    serve({
      ...ready, canInstall: false, reason: "cactusTrade runs in a container here: … ./deploy.sh --upgrade",
      job: { state: "failed", from: "0.7.0", to: "0.8.0", by: "admin", startedAt: "2026-12-03T10:00:00Z", error: "the program's checksum is not the one in the signed SHA256SUMS: not installing" },
    });
    render(<UpgradeCard />);
    expect(await screen.findByText(/runs in a container here/)).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "Upgrade progress" })).toHaveTextContent("checksum is not the one");
    expect(screen.queryByText(/No internet on this server/)).not.toBeInTheDocument();
  });

  it("shows that no release is published yet", async () => {
    serve({ ...ready, latest: undefined, newer: false, latestError: "no release is published yet" });
    render(<UpgradeCard />);
    expect(await screen.findByText("no release is published yet")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /Upgrade to/ })).not.toBeInTheDocument();
  });

  it("checks GitHub again on request", async () => {
    const calls = serve(ready);
    render(<UpgradeCard />);
    await screen.findByText("0.7.0 (build 156)");
    fireEvent.click(screen.getByRole("button", { name: /Check for updates/ }));
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("?refresh=true"))).toBe(true));
  });

  it("sends the release files, the signature first", async () => {
    const calls = serve(ready, () => new Response(JSON.stringify({ status: 400, title: "Invalid input", detail: "SHA256SUMS is not signed by the cactusTrade release key" }), { status: 400 }));
    render(<UpgradeCard />);
    fireEvent.click(await screen.findByText(/No internet on this server/));
    const button = screen.getByRole("button", { name: /Check and install/ });
    expect(button).toBeDisabled();
    const pick = (label: string, name: string) =>
      fireEvent.change(screen.getByLabelText(label), { target: { files: [new File(["x"], name)] } });
    pick("Program", "cactustrade-windows-amd64.exe");
    pick("SHA256SUMS", "SHA256SUMS");
    pick("SHA256SUMS.sig", "SHA256SUMS.sig");
    fireEvent.click(button);
    expect(await screen.findByRole("alert")).toHaveTextContent("not signed by the cactusTrade release key");
    const post = calls.find((c) => c.method === "POST")!;
    expect(post.url).toMatch(/\/api\/v1\/system\/upgrade\/upload$/);
    expect([...(post.body as FormData).keys()]).toEqual(["sums", "sig", "program"]);
  });
});
