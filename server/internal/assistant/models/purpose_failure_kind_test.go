package models

import (
	"context"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The kind of a purpose's last failure (#20353) comes from the error itself, not from its text.
func TestPurposeFailureKindFor(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		status int
		want   assistantwire.PurposeFailureKind
	}{
		{"deadline", fmt.Errorf("post: %w", context.DeadlineExceeded), 0, assistantwire.PurposeFailureTimeout},
		{"gateway timeout", errors.New("ai: HTTP 504"), 504, assistantwire.PurposeFailureTimeout},
		{"request timeout", errors.New("ai: HTTP 408"), 408, assistantwire.PurposeFailureTimeout},
		{"cut off at max_tokens", fmt.Errorf("%w (max_tokens 4096)", ai.ErrTruncated), 0, assistantwire.PurposeFailureTruncated},
		{"no answer in the reply", ai.ErrNoObject, 0, assistantwire.PurposeFailureTruncated},
		{"unterminated answer", ai.ErrUnterminated, 0, assistantwire.PurposeFailureTruncated},
		{"rate limited", errors.New("ai: HTTP 429 rate_limit_error"), 429, assistantwire.PurposeFailureRateLimit},
		{"overloaded", errors.New("ai: HTTP 529 overloaded_error"), 529, assistantwire.PurposeFailureRateLimit},
		{"key refused", errors.New("ai: HTTP 401 authentication_error"), 401, assistantwire.PurposeFailureAuth},
		{"permission refused", errors.New("ai: HTTP 403"), 403, assistantwire.PurposeFailureAuth},
		{"server error", errors.New("ai: HTTP 502"), 502, assistantwire.PurposeFailureUpstream},
		{"stream cut", fmt.Errorf("ai: stream ended without a reply: %w", io.ErrUnexpectedEOF), 0, assistantwire.PurposeFailureUpstream},
		{"rejected request", errors.New("ai: HTTP 400 invalid_request_error"), 400, assistantwire.PurposeFailureOther},
		{"text alone says nothing", errors.New("upstream timeout"), 0, assistantwire.PurposeFailureOther},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := purposeFailureKindFor(tc.err, tc.status); got != tc.want {
				t.Fatalf("kind = %q, want %q", got, tc.want)
			}
			if !tc.want.Valid() {
				t.Fatalf("kind %q is not valid", tc.want)
			}
		})
	}
}

func TestPurposeSnapshotCarriesLastFailureKind(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	book := PurposeHealthBook{Now: func() time.Time { return now }}
	key := PurposeHealthKey{Purpose: "inbox.triage", Provider: "launcher.primary", Model: "synthetic-k"}

	book.Record(key, nil, false, 0, false, nil)
	if snap := book.PurposeSnapshot(key.Purpose, key.Provider, key.Model); snap == nil || snap.LastFailureKind != "" || snap.LastFailure != "" {
		t.Fatalf("a clean purpose has a last failure: %+v", snap)
	}
	book.Record(key, fmt.Errorf("post: %w", context.DeadlineExceeded), false, 0, false, nil)
	snap := book.PurposeSnapshot(key.Purpose, key.Provider, key.Model)
	if snap == nil || snap.LastFailureKind != assistantwire.PurposeFailureTimeout || snap.LastFailure == "" {
		t.Fatalf("snapshot after a deadline = %+v", snap)
	}
	// a success keeps the last failure and its kind: they describe the last call that failed, not the last call
	book.Record(key, nil, false, 0, false, nil)
	if snap := book.PurposeSnapshot(key.Purpose, key.Provider, key.Model); snap.LastFailureKind != assistantwire.PurposeFailureTimeout {
		t.Fatalf("a success cleared the kind: %+v", snap)
	}
	book.Record(key, fmt.Errorf("%w (max_tokens 512)", ai.ErrTruncated), false, 0, false, nil)
	if snap := book.PurposeSnapshot(key.Purpose, key.Provider, key.Model); snap.LastFailureKind != assistantwire.PurposeFailureTruncated {
		t.Fatalf("the kind did not follow the newest failure: %+v", snap)
	}
}
