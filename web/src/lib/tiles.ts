// Collapsible tiles (R72, owner 2026-12-01: "make all tiles collapsible/expandable"). Every
// card on a page gets a small toggle on its top edge; a collapsed card shows only its first
// line (its title). Cards are found in the page as rendered, so every card — also a new one —
// gets the toggle without each page wiring it. Which cards are collapsed is a view preference
// (page and card name), kept like the other view choices.

export const MAX_COLLAPSED = 100; // the server keeps at most 100 items per preference

// tileName names a card for people and for its key: its aria-label, else its first heading
// or header, else its first label, else the start of its text.
export function tileName(card: HTMLElement): string {
  const aria = card.getAttribute("aria-label")?.trim();
  if (aria) return aria;
  // the text of the first match, without the text of buttons in it (a heading's "Hide")
  const pick = (sel: string) => {
    const el = card.querySelector(sel);
    if (!el) return "";
    const copy = el.cloneNode(true) as HTMLElement;
    copy.querySelectorAll("button, .btn").forEach((b) => b.remove());
    return (copy.textContent ?? "").replace(/\s+/g, " ").trim();
  };
  return (pick("h1, h2, h3, h4, h5, h6, .card-header, .card-title, legend") || pick(".text-secondary.small, label, .fw-semibold") ||
    (card.textContent ?? "").replace(/\s+/g, " ").trim()).slice(0, 60) || "tile";
}

// tileKey is the preference key of a card on a page.
export function tileKey(path: string, card: HTMLElement): string {
  return `${path}|${tileName(card)}`;
}

// tileCards are the cards a toggle goes on: not a card inside another card or inside a dialog,
// and not one with its own show/hide (data-tile="own", e.g. InfoCard).
export function tileCards(root: ParentNode): HTMLElement[] {
  return Array.from(root.querySelectorAll<HTMLElement>(".card"))
    .filter((c) => c.dataset.tile !== "own" && !c.parentElement?.closest(".card, .modal, [data-tiles='off']"));
}

// applyTiles puts a toggle on every card under root and shows each as collapsed or not.
// onToggle gets the card's key when its toggle is pressed.
export function applyTiles(root: ParentNode, path: string, collapsed: ReadonlySet<string>, onToggle: (key: string) => void) {
  for (const card of tileCards(root)) {
    const key = tileKey(path, card);
    let btn = card.querySelector<HTMLButtonElement>(":scope > button.tile-toggle");
    if (!btn) {
      btn = document.createElement("button");
      btn.type = "button";
      btn.className = "tile-toggle";
      btn.innerHTML = '<i class="bi bi-chevron-up" aria-hidden="true"></i>';
      btn.addEventListener("click", (e) => { e.preventDefault(); e.stopPropagation(); onToggle(btn?.dataset.key ?? ""); });
      card.appendChild(btn);
    }
    const shut = collapsed.has(key);
    const name = tileName(card);
    btn.dataset.key = key;
    btn.setAttribute("aria-expanded", String(!shut));
    btn.setAttribute("aria-label", `${shut ? "Expand" : "Collapse"} ${name}`);
    btn.title = shut ? `Show ${name}` : `Hide ${name} (shows its title only)`;
    btn.querySelector("i")?.setAttribute("class", "bi " + (shut ? "bi-chevron-down" : "bi-chevron-up"));
    if (shut) card.setAttribute("data-collapsed", ""); else card.removeAttribute("data-collapsed");
  }
}

// toggled is the collapsed list with key flipped (newest last, at most MAX_COLLAPSED).
export function toggled(list: string[], key: string): string[] {
  return list.includes(key) ? list.filter((k) => k !== key) : [...list, key].slice(-MAX_COLLAPSED);
}

export function isKeyList(v: unknown): boolean {
  return Array.isArray(v) && v.length <= MAX_COLLAPSED && v.every((k) => typeof k === "string" && k.length <= 200);
}
