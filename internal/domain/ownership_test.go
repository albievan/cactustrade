package domain

import (
	"errors"
	"strings"
	"testing"
	"time"
)

// TestOwnershipHoldValidate (R97 97.1): an eToro hold names a position and its instrument, a
// Trading 212 hold a ticker; an open hold names no resolver, a resolved one does.
func TestOwnershipHoldValidate(t *testing.T) {
	at := time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)
	etoro := func() OwnershipHold {
		return OwnershipHold{AccountID: "a1", PositionID: 11, Instrument: 1001, Direction: Long, Amount: 100_00, Reason: "order r1 may have opened it", CreatedAt: at}
	}
	t212 := func() OwnershipHold {
		return OwnershipHold{AccountID: "a1", Platform: PlatformTrading212, Ticker: "AAPL_US_EQ", Reason: "a hand sale", CreatedAt: at}
	}
	tests := []struct {
		name  string
		hold  func() OwnershipHold
		field string // "" = valid
	}{
		{"eToro open", etoro, ""},
		{"eToro platform spelt out", func() OwnershipHold { h := etoro(); h.Platform = PlatformEtoro; return h }, ""},
		{"Trading 212 open", t212, ""},
		{"resolved holder", func() OwnershipHold {
			h := etoro()
			h.Resolution, h.ResolvedBy, h.ResolvedAt = HoldHolder, "albie", at
			return h
		}, ""},
		{"no account", func() OwnershipHold { h := etoro(); h.AccountID = ""; return h }, "accountId"},
		{"no created time", func() OwnershipHold { h := etoro(); h.CreatedAt = time.Time{}; return h }, "createdAt"},
		{"no reason", func() OwnershipHold { h := etoro(); h.Reason = ""; return h }, "reason"},
		{"reason too long", func() OwnershipHold { h := etoro(); h.Reason = strings.Repeat("é", MaxHoldReason+1); return h }, "reason"},
		{"reason at the limit", func() OwnershipHold { h := etoro(); h.Reason = strings.Repeat("é", MaxHoldReason); return h }, ""},
		{"unknown resolution", func() OwnershipHold {
			h := etoro()
			h.Resolution, h.ResolvedBy, h.ResolvedAt = "maybe", "albie", at
			return h
		}, "resolution"},
		{"open with a resolver", func() OwnershipHold { h := etoro(); h.ResolvedBy = "albie"; return h }, "resolvedBy"},
		{"open with a resolved time", func() OwnershipHold { h := etoro(); h.ResolvedAt = at; return h }, "resolvedBy"},
		{"resolved without a resolver", func() OwnershipHold { h := etoro(); h.Resolution, h.ResolvedAt = HoldOurs, at; return h }, "resolvedBy"},
		{"resolved without a time", func() OwnershipHold { h := etoro(); h.Resolution, h.ResolvedBy = HoldOurs, "albie"; return h }, "resolvedBy"},
		{"eToro without a position", func() OwnershipHold { h := etoro(); h.PositionID = 0; return h }, "positionId"},
		{"eToro without an instrument", func() OwnershipHold { h := etoro(); h.Instrument = 0; return h }, "positionId"},
		{"eToro with a ticker", func() OwnershipHold { h := etoro(); h.Ticker = "AAPL"; return h }, "ticker"},
		{"eToro without a direction", func() OwnershipHold { h := etoro(); h.Direction = ""; return h }, "direction"},
		{"Trading 212 without a ticker", func() OwnershipHold { h := t212(); h.Ticker = ""; return h }, "ticker"},
		{"Trading 212 ticker too long", func() OwnershipHold { h := t212(); h.Ticker = strings.Repeat("A", 65); return h }, "ticker"},
		{"Trading 212 with a position", func() OwnershipHold { h := t212(); h.PositionID = 5; return h }, "positionId"},
		{"Trading 212 with an instrument", func() OwnershipHold { h := t212(); h.Instrument = 5; return h }, "positionId"},
		{"unknown platform", func() OwnershipHold { h := etoro(); h.Platform = "saxo"; return h }, "platform"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := tc.hold().Validate()
			if tc.field == "" {
				if err != nil {
					t.Fatalf("valid hold refused: %v", err)
				}
				return
			}
			var ve *ValidationError
			if !errors.As(err, &ve) || ve.Field != tc.field || !errors.Is(err, ErrInvalid) {
				t.Fatalf("err = %v, want field %s", err, tc.field)
			}
		})
	}
}

// TestOwnershipHoldResolve: only an open hold is resolved, as ours or the holder's, by a
// person at a time; "holder" (and "ours") is final.
func TestOwnershipHoldResolve(t *testing.T) {
	at := time.Date(2026, 12, 6, 14, 0, 0, 0, time.UTC)
	open := OwnershipHold{AccountID: "a1", PositionID: 11, Instrument: 1001, Direction: Short, Reason: "r", CreatedAt: at}
	tests := []struct {
		name string
		from OwnershipHold
		res  HoldResolution
		by   string
		at   time.Time
		want error
	}{
		{"holder", open, HoldHolder, "albie", at, nil},
		{"ours", open, HoldOurs, "albie", at, nil},
		{"back to open", open, HoldOpen, "albie", at, ErrInvalid},
		{"unknown", open, "later", "albie", at, ErrInvalid},
		{"nobody", open, HoldHolder, "", at, ErrInvalid},
		{"no time", open, HoldHolder, "albie", time.Time{}, ErrInvalid},
		{"holder is permanent", func() OwnershipHold {
			h := open
			h.Resolution, h.ResolvedBy, h.ResolvedAt = HoldHolder, "x", at
			return h
		}(), HoldOurs, "albie", at, ErrConflict},
		{"ours is final", func() OwnershipHold {
			h := open
			h.Resolution, h.ResolvedBy, h.ResolvedAt = HoldOurs, "x", at
			return h
		}(), HoldHolder, "albie", at, ErrConflict},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := tc.from.Resolve(tc.res, tc.by, tc.at)
			if tc.want != nil {
				if !errors.Is(err, tc.want) || got != tc.from {
					t.Fatalf("= %+v %v, want %v and no change", got, err, tc.want)
				}
				return
			}
			if err != nil || got.Open() || got.Resolution != tc.res || got.ResolvedBy != tc.by || !got.ResolvedAt.Equal(tc.at) || got.Validate() != nil {
				t.Fatalf("= %+v %v", got, err)
			}
		})
	}
}

func TestOwnershipHoldHelpers(t *testing.T) {
	e := OwnershipHold{PositionID: 42}
	tt := OwnershipHold{Platform: PlatformTrading212, Ticker: "VOD_GB_EQ"}
	if e.OnPlatform() != PlatformEtoro || e.Subject() != "position 42" || tt.Subject() != "ticker VOD_GB_EQ" {
		t.Fatalf("subjects %q %q", e.Subject(), tt.Subject())
	}
	held := OwnershipHold{Resolution: HoldHolder}
	if n := OpenHolds([]OwnershipHold{e, tt, held}); n != 2 {
		t.Fatalf("open = %d", n)
	}
	if !HoldOpen.Valid() || !HoldOurs.Valid() || !HoldHolder.Valid() || HoldResolution("x").Valid() {
		t.Fatal("resolutions")
	}
}
