import { describe, expect, it } from "vitest";
import { sessionDay } from "./Dashboard";

describe("sessionDay", () => {
  const opens = new Date(2026, 11, 4, 14, 30).toISOString();
  const closes = new Date(2026, 11, 4, 21, 0).toISOString();
  it("says Today for a session today, ended once it closed", () => {
    expect(sessionDay(opens, closes, new Date(2026, 11, 4, 15, 0))).toBe("Today");
    expect(sessionDay(opens, closes, new Date(2026, 11, 4, 22, 0))).toBe("Today (ended)");
  });
  it("names the day of a session that is not today here (New York's Friday seen on Saturday)", () => {
    const got = sessionDay(opens, closes, new Date(2026, 11, 5, 0, 7));
    expect(got).not.toMatch(/Today/);
    expect(got).toMatch(/4/);
    expect(got).toMatch(/\(ended\)$/);
  });
});
