package domain

import (
	"math"
	"math/rand/v2"
	"testing"
)

// TestCapEnlargement (review of 85.1–85.8): an enlargement never passes the playbooks' own
// position cap; a shrink is untouched; the result is never below the size for an
// enlargement and never above the factored size.
func TestCapEnlargement(t *testing.T) {
	tests := []struct {
		name                  string
		size, factored, capAt Cents
		want                  Cents
	}{
		{"enlargement inside the cap", 1_000_00, 1_500_00, 2_000_00, 1_500_00},
		{"enlargement capped", 1_500_00, 2_250_00, 2_000_00, 2_000_00},
		{"size already at the cap", 2_000_00, 3_000_00, 2_000_00, 2_000_00},
		{"size above the cap: no enlargement, no cut", 2_500_00, 3_750_00, 2_000_00, 2_500_00},
		{"shrink untouched", 2_000_00, 1_000_00, 500_00, 1_000_00},
		{"unchanged", 2_000_00, 2_000_00, 0, 2_000_00},
		{"no cap: no enlargement", 1_000_00, 1_500_00, 0, 1_000_00},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := CapEnlargement(tt.size, tt.factored, tt.capAt); got != tt.want {
				t.Fatalf("CapEnlargement(%s, %s, %s) = %s, want %s", tt.size, tt.factored, tt.capAt, got, tt.want)
			}
		})
	}
	r := rand.New(rand.NewPCG(7, 85))
	for range 10_000 {
		size, capAt := Cents(r.Int64N(1_000_000_00)), Cents(r.Int64N(1_000_000_00))
		f := BasisPoints(r.Int64N(int64(LearnMaxFactorBp-LearnMinFactorBp+1))) + LearnMinFactorBp
		factored := ApplyFactor(size, f)
		got := CapEnlargement(size, factored, capAt)
		switch {
		case got > factored:
			t.Fatalf("%s × %d bp capped at %s = %s: above the factored %s", size, f, capAt, got, factored)
		case factored > size && got > max(size, capAt):
			t.Fatalf("%s × %d bp capped at %s = %s: an enlargement past the cap", size, f, capAt, got)
		case factored > size && got < size:
			t.Fatalf("%s × %d bp capped at %s = %s: an enlargement below the size", size, f, capAt, got)
		}
	}
}

func TestPlaybookCap(t *testing.T) {
	tests := []struct {
		sizing Cents
		bp     BasisPoints
		want   Cents
	}{
		{10_000_00, 2_000, 2_000_00},
		{10_000_01, 3_000, 3_000_00},
		{0, 2_000, 0},
		{10_000_00, 0, 0},
		{-5, 2_000, 0},
		{math.MaxInt64, 10_000, math.MaxInt64},
	}
	for _, tt := range tests {
		if got := PlaybookCap(tt.sizing, tt.bp); got != tt.want {
			t.Errorf("PlaybookCap(%s, %d) = %s, want %s", tt.sizing, tt.bp, got, tt.want)
		}
	}
}
