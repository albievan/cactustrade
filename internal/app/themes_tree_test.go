package app

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// R68: sub-themes, at most 5 levels, in one account; an update without a parent keeps it;
// deleting a theme moves its sub-themes up.
func TestSubThemes(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	sp := func(s string) *string { return &s }
	save := func(name string, parent *string) ThemeView {
		t.Helper()
		v, err := e.svc.SaveTheme(ctx, e.admin, domain.Theme{Name: name, Keywords: []string{name}, Enabled: true}, parent)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		return v
	}
	l1 := save("Tech", nil)
	l2 := save("AI", sp(l1.ID))
	l3 := save("Chips", sp(l2.ID))
	l4 := save("Memory", sp(l3.ID))
	l5 := save("HBM", sp(l4.ID))
	if l5.ParentID != l4.ID {
		t.Fatalf("level 5 = %+v", l5.Theme)
	}
	if _, err := e.svc.SaveTheme(ctx, e.admin, domain.Theme{Name: "Too deep", Keywords: []string{"x"}}, sp(l5.ID)); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a sixth level = %v", err)
	}
	// an update without a parent keeps it (pausing a theme does not flatten the tree)
	l3.Enabled = false
	if v, err := e.svc.SaveTheme(ctx, e.admin, l3.Theme, nil); err != nil || v.ParentID != l2.ID || v.Enabled {
		t.Fatalf("paused = %+v %v", v.Theme, err)
	}
	// no loop: AI cannot go under its own sub-theme
	if _, err := e.svc.SaveTheme(ctx, e.admin, l2.Theme, sp(l4.ID)); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("a loop = %v", err)
	}
	// moving a whole branch must still fit: Chips (3 levels with its sub-themes) under HBM is too deep
	solo := save("Solo", nil)
	if _, err := e.svc.SaveTheme(ctx, e.admin, l3.Theme, sp(solo.ID)); err != nil {
		t.Fatalf("Chips under Solo: %v", err) // Solo(1) Chips(2) Memory(3) HBM(4)
	}
	if _, err := e.svc.SaveTheme(ctx, e.admin, solo.Theme, sp(l5.ID)); !errors.Is(err, domain.ErrInvalid) {
		t.Fatal("Solo with its branch under HBM was accepted")
	}
	// a theme of another account is no parent
	other, err := e.svc.CreateAccount(ctx, e.admin, "Other", domain.ModeDemo)
	if err != nil {
		t.Fatal(err)
	}
	if err := e.store.Themes().Create(ctx, domain.Theme{ID: "foreign", AccountID: other.ID, Name: "Foreign", Keywords: []string{"f"}}); err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SaveTheme(ctx, e.admin, domain.Theme{Name: "Stray", Keywords: []string{"s"}}, sp("foreign")); !errors.Is(err, domain.ErrInvalid) {
		t.Fatalf("another account's parent = %v", err)
	}
	// to the top with ""
	if v, err := e.svc.SaveTheme(ctx, e.admin, l3.Theme, sp("")); err != nil || v.ParentID != "" {
		t.Fatalf("to the top = %+v %v", v.Theme, err)
	}
	// deleting Chips moves Memory up to the top (Chips' parent); HBM stays under Memory
	if err := e.svc.DeleteTheme(ctx, e.admin, l3.ID); err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	vs, _ := e.svc.Themes(ctx, e.admin)
	for _, v := range vs {
		got[v.Name] = v.ParentID
	}
	if _, ok := got["Chips"]; ok || got["Memory"] != "" || got["HBM"] != l4.ID || got["AI"] != l1.ID {
		t.Fatalf("after deleting Chips: %v", got)
	}
}

// R68: the JSON file carries each theme's parent by name, and an import puts the themes back
// under it; a missing parent is a note.
func TestSubThemesFile(t *testing.T) {
	ctx := context.Background()
	e, _ := withBroker(t)
	sp := func(s string) *string { return &s }
	tech, err := e.svc.SaveTheme(ctx, e.admin, domain.Theme{Name: "Tech", Keywords: []string{"tech"}, Enabled: true}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.svc.SaveTheme(ctx, e.admin, domain.Theme{Name: "AI", Keywords: []string{"ai"}, Enabled: true}, sp(tech.ID)); err != nil {
		t.Fatal(err)
	}
	f, err := e.svc.ExportWatchlist(ctx, e.admin)
	if err != nil {
		t.Fatal(err)
	}
	parents := map[string]string{}
	for _, ft := range f.Themes {
		parents[ft.Name] = ft.Parent
	}
	if parents["AI"] != "Tech" || parents["Tech"] != "" {
		t.Fatalf("exported parents %v", parents)
	}
	vs, _ := e.svc.Themes(ctx, e.admin)
	for _, v := range vs {
		if err := e.svc.DeleteTheme(ctx, e.admin, v.ID); err != nil {
			t.Fatal(err)
		}
	}
	f.Themes = append(f.Themes, domain.FileTheme{Name: "Robots", Keywords: []string{"robot"}, Parent: "Nowhere"})
	res, err := e.svc.ImportWatchlist(ctx, e.admin, f)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	ids := map[string]string{}
	vs, _ = e.svc.Themes(ctx, e.admin)
	for _, v := range vs {
		got[v.Name], ids[v.Name] = v.ParentID, v.ID
	}
	if got["AI"] != ids["Tech"] || got["Tech"] != "" || got["Robots"] != "" {
		t.Fatalf("imported tree %v (ids %v)", got, ids)
	}
	if !slices.ContainsFunc(res.Notes, func(n string) bool {
		return strings.Contains(n, "Robots stays where it was") && strings.Contains(n, "Nowhere")
	}) {
		t.Fatalf("notes %v", res.Notes)
	}
}
