import type { Theme } from "./api";

// Sub-themes (R68): a theme may sit under another (parentId), at most 5 levels deep. The
// server checks every rule; these helpers only order and indent for display.
export const MAX_THEME_DEPTH = 5;

export interface ThemeNode { theme: Theme; depth: number } // depth 0 = top level

// themeTree lists the themes parents first, each followed by its sub-themes, by name. A
// theme whose parent is not in the list is shown at the top.
export function themeTree(themes: Theme[]): ThemeNode[] {
  const ids = new Set(themes.map((t) => t.id));
  const kids = new Map<string, Theme[]>();
  for (const t of themes) {
    const p = t.parentId && ids.has(t.parentId) ? t.parentId : "";
    kids.set(p, [...(kids.get(p) ?? []), t]);
  }
  const out: ThemeNode[] = [];
  const seen = new Set<string>();
  const walk = (parent: string, depth: number) => {
    for (const t of [...(kids.get(parent) ?? [])].sort((a, b) => a.name.localeCompare(b.name))) {
      if (seen.has(t.id)) continue;
      seen.add(t.id);
      out.push({ theme: t, depth });
      walk(t.id, depth + 1);
    }
  };
  walk("", 0);
  return out;
}

// themeDescendants is the ids of every theme under id.
export function themeDescendants(themes: Theme[], id: string): Set<string> {
  const out = new Set<string>();
  const queue = [id];
  while (queue.length > 0) {
    const cur = queue.shift();
    for (const t of themes) {
      if (t.parentId === cur && !out.has(t.id) && t.id !== id) { out.add(t.id); queue.push(t.id); }
    }
  }
  return out;
}

// themeHeight is how many levels a theme and its sub-themes take (1 = none).
export function themeHeight(themes: Theme[], id: string): number {
  let h = 1;
  for (const t of themes) if (t.parentId === id && t.id !== id) h = Math.max(h, 1 + themeHeight(themes.filter((x) => x.id !== id), t.id));
  return h;
}

// indent prefixes a name for a select option by its depth.
export function indent(name: string, depth: number): string {
  return depth === 0 ? name : "  ".repeat(depth) + "↳ " + name;
}

// parentChoices are the themes a theme (id; "" = new) may go under: not itself or its
// sub-themes, and deep enough room for it and its sub-themes.
export function parentChoices(themes: Theme[], id: string): ThemeNode[] {
  const below = id ? themeDescendants(themes, id) : new Set<string>();
  const height = id ? themeHeight(themes, id) : 1;
  return themeTree(themes).filter((n) => n.theme.id !== id && !below.has(n.theme.id) && n.depth + 1 + height <= MAX_THEME_DEPTH);
}
