import { describe, expect, it } from "vitest";
import type { Theme } from "./api";
import { indent, parentChoices, themeDescendants, themeTree } from "./themeTree";

const th = (id: string, name: string, parentId = ""): Theme =>
  ({ id, name, parentId, keywords: [], industryId: 0, enabled: true, instruments: [], shares: [], createdAt: "", updatedAt: "" }) as Theme;

describe("themeTree (R68)", () => {
  const themes = [th("c", "Chips", "b"), th("a", "Tech"), th("b", "AI", "a"), th("z", "Banks"), th("d", "Memory", "c"), th("e", "HBM", "d"), th("o", "Orphan", "gone")];
  it("orders parents first, children by name, with depth", () => {
    expect(themeTree(themes).map((n) => `${n.depth}:${n.theme.name}`)).toEqual(["0:Banks", "0:Orphan", "0:Tech", "1:AI", "2:Chips", "3:Memory", "4:HBM"]);
    expect([...themeDescendants(themes, "b")].sort()).toEqual(["c", "d", "e"]);
    expect(indent("AI", 2)).toBe("    ↳ AI");
  });
  it("offers only parents that keep 5 levels and make no loop", () => {
    // a new theme may go under anything but HBM (level 5)
    expect(parentChoices(themes, "").map((n) => n.theme.name)).toEqual(["Banks", "Orphan", "Tech", "AI", "Chips", "Memory"]);
    // AI (with Chips, Memory, HBM: 4 levels) may only go under a top-level theme other than Tech's own branch
    expect(parentChoices(themes, "b").map((n) => n.theme.name)).toEqual(["Banks", "Orphan", "Tech"]);
  });
});
