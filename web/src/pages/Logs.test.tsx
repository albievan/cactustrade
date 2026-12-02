import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { ApiError, api } from "../lib/api";
import { Logs } from "./Logs";

const line = (seq: number, level: string, message: string, attrs: Record<string, string> = {}) => ({
  seq, at: "2026-12-02T19:38:47Z", level, message, attrs: Object.entries(attrs).map(([key, value]) => ({ key, value })),
});

function serve(pages: (url: URL) => unknown) {
  const urls: URL[] = [];
  vi.spyOn(globalThis, "fetch").mockImplementation(async (input) => {
    const url = new URL(String(input), "https://x");
    urls.push(url);
    return new Response(JSON.stringify(pages(url)), { status: 200 });
  });
  return urls;
}

afterEach(() => vi.restoreAllMocks());

describe("Logs (R82)", () => {
  it("shows warnings and errors first, the error before the other attributes", async () => {
    const urls = serve(() => ({
      entries: [line(8, "ERROR", "request failed", { path: "/api/v1/llm/profiles", err: "dial tcp: connection refused", error_id: "068be1511090" })],
      more: false, capacity: 5000,
    }));
    render(<MemoryRouter><Logs /></MemoryRouter>);
    expect(await screen.findByText("request failed")).toBeInTheDocument();
    expect(urls[0].pathname).toBe("/api/v1/system/logs");
    expect(urls[0].searchParams.get("level")).toBe("WARN");
    const keys = [...document.querySelectorAll(".log-attrs dt")].map((d) => d.textContent);
    expect(keys).toEqual(["err", "error_id", "path"]);
    expect(screen.getByText("dial tcp: connection refused")).toBeInTheDocument();
    expect(screen.getByText(/newest 5,000 log lines/)).toBeInTheDocument();
  });

  it("searches for a reference from the address at every level, and pages back", async () => {
    const urls = serve((url) => url.searchParams.get("before")
      ? { entries: [line(3, "INFO", "older line")], more: false, capacity: 5000 }
      : { entries: [line(9, "INFO", "http", { error_id: "abc" })], more: true, capacity: 5000 });
    render(<MemoryRouter initialEntries={["/logs?q=abc"]}><Logs /></MemoryRouter>);
    expect(await screen.findByText("http")).toBeInTheDocument();
    expect(urls[0].searchParams.get("q")).toBe("abc");
    expect(urls[0].searchParams.get("level")).toBe("DEBUG");
    expect(screen.getByLabelText("Search")).toHaveValue("abc");
    fireEvent.click(screen.getByRole("button", { name: "Older lines" }));
    expect(await screen.findByText("older line")).toBeInTheDocument();
    expect(urls.at(-1)!.searchParams.get("before")).toBe("9");
    expect(screen.getByText("http")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "Older lines" })).not.toBeInTheDocument();
  });

  it("searches what is typed, and clicking a reference searches for it", async () => {
    const urls = serve(() => ({ entries: [line(5, "WARN", "unavailable", { error_id: "ffee00112233" })], more: false, capacity: 5000 }));
    render(<MemoryRouter><Logs /></MemoryRouter>);
    await screen.findByText("unavailable");
    fireEvent.change(screen.getByLabelText("Search"), { target: { value: " llm " } });
    fireEvent.click(screen.getByRole("button", { name: "Search" }));
    await waitFor(() => expect(urls.at(-1)!.searchParams.get("q")).toBe("llm"));
    fireEvent.click(screen.getByRole("button", { name: "ffee00112233" }));
    await waitFor(() => expect(urls.at(-1)!.searchParams.get("q")).toBe("ffee00112233"));
    expect(screen.getByLabelText("Search")).toHaveValue("ffee00112233");
  });

  it("says so when there is nothing, and shows a refusal", async () => {
    serve(() => ({ entries: [], more: false, capacity: 5000 }));
    render(<MemoryRouter><Logs /></MemoryRouter>);
    expect(await screen.findByText(/No log lines/)).toBeInTheDocument();
    vi.restoreAllMocks();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response(JSON.stringify({ status: 403, title: "Forbidden", detail: "admins only" }), { status: 403 }));
    fireEvent.change(screen.getByLabelText("Show"), { target: { value: "ERROR" } });
    expect(await screen.findByText("admins only")).toBeInTheDocument();
  });
});

describe("error references (R82)", () => {
  it("an unexpected failure names its reference and where to look", () => {
    const e = new ApiError(500, { status: 500, title: "Internal error", errorId: "068be1511090" });
    expect(e.message).toBe("Internal error (reference 068be1511090: the full error is under Admin → Logs)");
    expect(new ApiError(400, { status: 400, title: "Invalid input", detail: "name: required" }).message).toBe("name: required");
  });

  it("an answer that is not JSON is a readable failure, not a parse error", async () => {
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("<html>Bad gateway</html>", { status: 502 }));
    await expect(api.logs({})).rejects.toMatchObject({ status: 502, message: "HTTP 502" });
    vi.restoreAllMocks();
    vi.spyOn(globalThis, "fetch").mockResolvedValue(new Response("{cut", { status: 200 }));
    await expect(api.logs({})).rejects.toMatchObject({ message: "The server's answer could not be read" });
  });
});
