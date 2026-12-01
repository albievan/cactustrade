package domain

import (
	"errors"
	"slices"
	"testing"
)

func TestThemeTree(t *testing.T) {
	// a > b > c > d > e (5 levels); x on its own; y > z
	themes := []Theme{
		{ID: "a"},
		{ID: "b", ParentID: "a"},
		{ID: "c", ParentID: "b"},
		{ID: "d", ParentID: "c"},
		{ID: "e", ParentID: "d"},
		{ID: "x"},
		{ID: "y"},
		{ID: "z", ParentID: "y"},
		{ID: "orphan", ParentID: "gone"},
	}
	for id, want := range map[string]int{"a": 1, "c": 3, "e": 5, "x": 1, "z": 2, "orphan": 1} {
		if got := ThemeDepth(themes, id); got != want {
			t.Errorf("depth %s = %d, want %d", id, got, want)
		}
	}
	if got := ThemeDescendants(themes, "b"); !slices.Equal(got, []string{"c", "d", "e"}) {
		t.Errorf("descendants of b = %v", got)
	}
	ok := []struct{ id, parent string }{{"", ""}, {"", "d"}, {"x", "d"}, {"y", "c"}, {"z", "a"}, {"c", "a"}}
	for _, c := range ok {
		if err := CheckThemeParent(themes, c.id, c.parent); err != nil {
			t.Errorf("%q under %q: %v", c.id, c.parent, err)
		}
	}
	bad := []struct{ id, parent, why string }{
		{"", "e", "a sixth level"},
		{"x", "e", "a sixth level"},
		{"y", "d", "y and z would reach level 6"},
		{"a", "a", "itself"},
		{"a", "c", "its own sub-theme"},
		{"", "nope", "no such theme"},
	}
	for _, c := range bad {
		if err := CheckThemeParent(themes, c.id, c.parent); !errors.Is(err, ErrInvalid) {
			t.Errorf("%q under %q (%s) accepted", c.id, c.parent, c.why)
		}
	}
	// a loop (never stored) does not hang
	loop := []Theme{{ID: "p", ParentID: "q"}, {ID: "q", ParentID: "p"}}
	if d := ThemeDepth(loop, "p"); d < 1 || d > 2 {
		t.Errorf("loop depth %d", d)
	}
}
