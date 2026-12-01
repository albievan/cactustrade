package domain

import "slices"

// Sub-themes (R68, owner 2026-12-01: "allow user to add up to 5 sub levels of theme"): a theme
// may sit under another theme of the same account, at most MaxThemeDepth levels deep (a
// top-level theme is level 1).
const MaxThemeDepth = 5

// themeParents maps each theme's id to its parent's id.
func themeParents(themes []Theme) map[string]string {
	m := make(map[string]string, len(themes))
	for _, t := range themes {
		m[t.ID] = t.ParentID
	}
	return m
}

// ThemeDepth is the level of the theme with id among themes: 1 at the top. A parent that is
// not among them counts as the top; a loop (never stored) stops the count.
func ThemeDepth(themes []Theme, id string) int {
	parents := themeParents(themes)
	depth, seen := 1, map[string]bool{id: true}
	for p := parents[id]; p != "" && !seen[p]; p = parents[p] {
		if _, ok := parents[p]; !ok {
			break
		}
		seen[p] = true
		depth++
	}
	return depth
}

// ThemeDescendants lists the ids of every theme under the theme with id (its sub-themes, theirs, …).
func ThemeDescendants(themes []Theme, id string) []string {
	var out []string
	queue := []string{id}
	seen := map[string]bool{id: true}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		for _, t := range themes {
			if t.ParentID == cur && !seen[t.ID] {
				seen[t.ID] = true
				out = append(out, t.ID)
				queue = append(queue, t.ID)
			}
		}
	}
	return out
}

// themeHeight is how many levels the theme with id and its sub-themes take (1 = none).
func themeHeight(themes []Theme, id string) int {
	h := 1
	for _, t := range themes {
		if t.ParentID == id && t.ID != id {
			h = max(h, 1+themeHeight(slices.DeleteFunc(slices.Clone(themes), func(x Theme) bool { return x.ID == id }), t.ID))
		}
	}
	return h
}

// CheckThemeParent checks that the theme with id ("" = a new one) may sit under parentID
// among the account's themes: the parent exists, is not the theme itself or one of its
// sub-themes, and the theme with all its sub-themes stays within MaxThemeDepth levels.
func CheckThemeParent(themes []Theme, id, parentID string) error {
	if parentID == "" {
		return nil
	}
	if !slices.ContainsFunc(themes, func(t Theme) bool { return t.ID == parentID }) {
		return Invalid("parentId", "no such theme")
	}
	if id != "" && (parentID == id || slices.Contains(ThemeDescendants(themes, id), parentID)) {
		return Invalid("parentId", "a theme cannot go under itself or one of its sub-themes")
	}
	height := 1
	if id != "" {
		height = themeHeight(themes, id)
	}
	if ThemeDepth(themes, parentID)+height > MaxThemeDepth {
		return Invalid("parentId", "themes go at most 5 levels deep")
	}
	return nil
}
