package httpapi

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/albievan/cactustrade/internal/domain"
)

// TestFailInvalidMapping (R96 review minor 5): a bare ErrInvalid is no longer mapped to 400 for
// every route: an error wrapping it keeps the status of the other sentinel it wraps, a bare one
// is an internal invariant (500), and a refusal of the account's platform (crypto on Trading
// 212) is 400 on the plain and the agent routes alike.
func TestFailInvalidMapping(t *testing.T) {
	s := &Server{log: slog.New(slog.DiscardHandler)}
	t212 := &domain.PlatformError{Msg: "Practice: crypto is traded on eToro only, never on Trading 212"}
	tests := []struct {
		name  string
		err   error
		agent bool
		want  int
	}{
		{"invalid and unavailable", fmt.Errorf("x: %w: %w", domain.ErrInvalid, domain.ErrUnavailable), false, http.StatusServiceUnavailable},
		{"invalid and conflict", fmt.Errorf("x: %w: %w", domain.ErrInvalid, domain.ErrConflict), false, http.StatusConflict},
		{"invalid and forbidden", fmt.Errorf("x: %w: %w", domain.ErrInvalid, domain.ErrForbidden), false, http.StatusForbidden},
		{"invalid and busy", fmt.Errorf("x: %w: %w", domain.ErrInvalid, domain.ErrBusy), false, http.StatusTooManyRequests},
		{"a bare invalid is an internal error", fmt.Errorf("executor.placeEntry: no request id: %w", domain.ErrInvalid), false, http.StatusInternalServerError},
		{"a validation error", domain.Invalid("amount", "too small"), false, http.StatusBadRequest},
		{"crypto on Trading 212", fmt.Errorf("app.X: %w", t212), false, http.StatusBadRequest},
		{"crypto on Trading 212 (agent route)", fmt.Errorf("app.KillCrypto: %w", t212), true, http.StatusBadRequest},
		{"platform refusal and unavailable", errors.Join(t212, domain.ErrUnavailable), false, http.StatusServiceUnavailable},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			w := httptest.NewRecorder()
			r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/x", nil)
			if tt.agent {
				s.failAgent(w, r, tt.err)
			} else {
				s.fail(w, r, tt.err)
			}
			if w.Code != tt.want {
				t.Fatalf("status %d, want %d (%s)", w.Code, tt.want, w.Body)
			}
		})
	}
}
