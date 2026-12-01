import { afterEach, describe, expect, it, vi } from "vitest";
import type { SystemStatus } from "./api";
import { appVersion, loadedBundle } from "./mode";

const st = (build: string, webBundle?: string) =>
  ({ version: "0.1.0", build, webBundle, mode: "demo", agentState: "stopped", database: "mariadb", startedAt: "", now: "" }) as SystemStatus;

describe("appVersion (R71)", () => {
  afterEach(() => { document.head.querySelectorAll("script[data-test]").forEach((e) => e.remove()); vi.restoreAllMocks(); });

  it("reads the main script this page loaded", () => {
    expect(loadedBundle()).toBe("");
    const s = document.createElement("script");
    s.type = "module"; s.src = "/assets/main-Bkz9BxZQ.js"; s.dataset.test = "1";
    document.head.appendChild(s);
    expect(loadedBundle()).toBe("main-Bkz9BxZQ.js");
  });

  it("is the server's build while the page runs the server's code, and the kept one after an upgrade", () => {
    expect(appVersion(null, "main-a.js", null)).toBeNull();
    expect(appVersion({ ...st("131"), version: "" }, "main-a.js", null)).toBeNull(); // before the password change
    expect(appVersion(st("131", "main-a.js"), "main-a.js", null)).toEqual({ version: "0.1.0", build: "131", outdated: false, server: { version: "0.1.0", build: "131" } });
    // the server was upgraded under the page: the page keeps its own build and says so
    expect(appVersion(st("140", "main-b.js"), "main-a.js", { version: "0.1.0", build: "131" }))
      .toEqual({ version: "0.1.0", build: "131", outdated: true, server: { version: "0.1.0", build: "140" } });
    // never matched: the page's build is unknown, not the server's
    expect(appVersion(st("140", "main-b.js"), "main-a.js", null)?.build).toBe("");
    // no bundle known (tests, an older server): the server's
    expect(appVersion(st("131"), "main-a.js", null)?.outdated).toBe(false);
    expect(appVersion(st("131", "main-b.js"), "", null)?.outdated).toBe(false);
  });
});
