package writers

import (
	"errors"
	"fmt"
	"testing"

	ai "github.com/nwverse/persona/server/internal/aiwire"
)

func TestErrTruncatedClassification(t *testing.T) {
	if got := minutesFailReasonFor(fmt.Errorf("wrapped: %w", ai.ErrTruncated)); got != MinutesFailTruncated {
		t.Fatalf("got %q, want %q", got, MinutesFailTruncated)
	}
	if got := minutesFailReasonFor(errors.New("plain")); got != MinutesFailUnusable {
		t.Fatalf("got %q, want %q", got, MinutesFailUnusable)
	}
}
