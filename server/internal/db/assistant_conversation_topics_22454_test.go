package db

import (
	"context"
	"testing"
	"time"
)

// TestAssistantConversationTopicStaleTransitionClearsLastError covers the #22454 Fix C1 selection and field
// clearing without Postgres: the stale write must run whenever freshness is not stale or last_error is set, and the
// written board must carry freshness="stale" with last_error="" while preserving coverage and goal.
func TestAssistantConversationTopicStaleTransitionClearsLastError(t *testing.T) {
	at := conversationTopicDBAt.Add(time.Second)
	cases := []struct {
		name      string
		current   AssistantConversationTopicBoardRow
		wantWrite bool
	}{
		{
			name:      "error board with model_error",
			current:   AssistantConversationTopicBoardRow{Freshness: "error", LastError: "model_error"},
			wantWrite: true,
		},
		{
			name:      "already stale board with a leftover last_error",
			current:   AssistantConversationTopicBoardRow{Freshness: "stale", LastError: "model_error"},
			wantWrite: true,
		},
		{
			name:      "already stale board without an error",
			current:   AssistantConversationTopicBoardRow{Freshness: "stale"},
			wantWrite: false,
		},
		{
			name:      "fresh board",
			current:   AssistantConversationTopicBoardRow{Freshness: "fresh", CoveredThroughItemID: "item-1"},
			wantWrite: true,
		},
		{
			name:      "error board without a last_error",
			current:   AssistantConversationTopicBoardRow{Freshness: "error"},
			wantWrite: true,
		},
		{
			name:      "incomplete board",
			current:   AssistantConversationTopicBoardRow{Freshness: "incomplete"},
			wantWrite: true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := assistantConversationTopicStaleNeedsWrite(&tc.current); got != tc.wantWrite {
				t.Fatalf("assistantConversationTopicStaleNeedsWrite = %v, want %v", got, tc.wantWrite)
			}
			if !tc.wantWrite {
				return
			}
			board := assistantConversationTopicStaleBoard(tc.current, at)
			if board.Freshness != "stale" {
				t.Fatalf("stale board freshness = %q, want stale", board.Freshness)
			}
			if board.LastError != "" {
				t.Fatalf("stale board last_error = %q, want empty", board.LastError)
			}
			if !board.UpdatedAt.Equal(at) {
				t.Fatalf("stale board updated_at = %v, want %v", board.UpdatedAt, at)
			}
			if board.Goal != tc.current.Goal || board.CoveredThroughSeq != tc.current.CoveredThroughSeq ||
				board.CoveredThroughItemID != tc.current.CoveredThroughItemID {
				t.Fatalf("stale transition dropped coverage/goal: got %+v want preserve %+v", board, tc.current)
			}
		})
	}
}

// TestAssistantConversationTopicsRealPostgresMarkStaleClearsLastError verifies against Postgres that marking an
// error board stale persists the cleared last_error column (the SQL update writes the empty string). It skips
// without PERSONA_TEST_DATABASE_URL like the other RealPostgres tests in this package.
func TestAssistantConversationTopicsRealPostgresMarkStaleClearsLastError(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	failed := conversationTopicTestBoard(1, "", "error")
	failed.LastError = "model_error"
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0, failed, nil); err != nil {
		t.Fatal(err)
	}

	got, err := d.MarkAssistantConversationTopicsStale(ctx, key, 1, conversationTopicDBAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got.Board.Freshness != "stale" || got.Board.LastError != "" || got.Board.Version != 2 {
		t.Fatalf("mark stale did not clear last_error: %+v", got.Board)
	}

	reread, err := d.AssistantConversationTopics(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if reread == nil {
		t.Fatal("board disappeared after mark stale")
	}
	if reread.Board.Freshness != "stale" || reread.Board.LastError != "" {
		t.Fatalf("persisted board after mark stale = %+v, want stale with empty last_error", reread.Board)
	}
}
