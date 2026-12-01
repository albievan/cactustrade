import { describe, expect, it } from "vitest";
import { isKeyList, MAX_COLLAPSED, tileCards, tileName, toggled } from "./tiles";

const el = (html: string) => { const d = document.createElement("div"); d.innerHTML = html; return d.firstElementChild as HTMLElement; };

describe("tiles (R72)", () => {
  it("names a card by its label, heading, first label or text", () => {
    expect(tileName(el('<div class="card" aria-label="Holdings"><h2>x</h2></div>'))).toBe("Holdings");
    expect(tileName(el('<div class="card"><div class="card-body"><h2 class="h5">Agent  activity</h2></div></div>'))).toBe("Agent activity");
    expect(tileName(el('<div class="card"><div class="text-secondary small">Equity</div><div>$ 1,000</div></div>'))).toBe("Equity");
    expect(tileName(el('<div class="card">Just some text</div>'))).toBe("Just some text");
    expect(tileName(el('<div class="card"><h2>How it works<button>Hide</button></h2></div>'))).toBe("How it works");
    expect(tileName(el('<div class="card"></div>'))).toBe("tile");
  });
  it("flips a key and keeps at most the newest 100", () => {
    expect(toggled(["a"], "b")).toEqual(["a", "b"]);
    expect(toggled(["a", "b"], "a")).toEqual(["b"]);
    const full = Array.from({ length: MAX_COLLAPSED }, (_, i) => `k${i}`);
    expect(toggled(full, "new")).toHaveLength(MAX_COLLAPSED);
    expect(toggled(full, "new").at(-1)).toBe("new");
    expect(isKeyList(["a"])).toBe(true);
    expect(isKeyList([1])).toBe(false);
    expect(isKeyList("a")).toBe(false);
  });
  it("leaves out nested cards, dialogs and cards with their own show/hide", () => {
    const root = el(`<main>
      <div class="card" id="a"><div class="card" id="nested"></div></div>
      <div class="card" data-tile="own" id="info"></div>
      <div class="modal"><div class="card" id="dialog"></div></div>
      <div class="card" id="b"></div></main>`);
    expect(tileCards(root).map((c) => c.id)).toEqual(["a", "b"]);
  });
});
