package fault_test

import (
	"errors"
	"fmt"
	"testing"

	"github.com/luminyra/mast/internal/domain/fault"
)

func TestRefused(t *testing.T) {
	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"not found", fault.NotFound("missing"), true},
		{"invalid", fault.Invalid("bad", nil), true},
		{"invalid wrapped", fmt.Errorf("outer: %w", fault.Invalid("bad", errors.New("inner"))), true},
		{"conflict", fault.Conflict("stale"), true},
		{"rate limited", fault.RateLimited("slow down"), true},
		{"precondition", fault.Precondition("not ready"), true},
		{"unavailable", fault.Unavailable("down"), false},
		{"generic", errors.New("boom"), false},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := fault.Refused(tc.err); got != tc.want {
				t.Errorf("Refused(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}
