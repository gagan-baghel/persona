package leaderdown

import (
	"context"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func blockedInfo() Info {
	return NewInfo(true, "main-chat", i18n.En, "Growth", "", false)
}

func switchedBatch(outcome string, reset time.Time) (convswitch.ConversationSwitchBatch, convswitch.ConversationSwitchItem) {
	item := convswitch.ConversationSwitchItem{
		Machine: "server", ConversationID: "lead-chat", Outcome: outcome,
		Before: models.ConversationExecution{Launcher: "sub"}, Target: models.ConversationExecution{Launcher: "backup"}, Reason: "backup health usage_limit",
	}
	batch := convswitch.ConversationSwitchBatch{
		ID: "b1", Items: []convswitch.ConversationSwitchItem{item},
		Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: reset, FailedTurnAt: reset.Add(-2 * time.Hour)},
	}
	return batch, batch.Items[0]
}

// M3: reset-less gateway failures of one outage share a stable category key across turns; a different category differs.
func TestCategoryKeyStableAcrossTurns(t *testing.T) {
	k1 := CategoryKey("lead-chat", Category(proto.Session{TurnErrorKind: proto.TurnErrorTransient}))
	k2 := CategoryKey("lead-chat", Category(proto.Session{TurnErrorKind: proto.TurnErrorTransient}))
	if k1 != k2 {
		t.Fatalf("same outage must share a key: %q vs %q", k1, k2)
	}
	if k1 == CategoryKey("lead-chat", SkipUsageLimit) {
		t.Fatal("different failure categories must differ")
	}
	// A reset-bearing failure keeps the timestamp key and changes with the reset.
	at := time.Date(2026, 12, 17, 6, 0, 0, 0, time.UTC)
	if Key("lead-chat", at) == Key("lead-chat", at.Add(time.Hour)) {
		t.Fatal("a new reset must be a new key")
	}
}

// E: repeated reset-less 503 turns carry different row timestamps but StretchKey must return one stable category key,
// so the outage notifies once. A per-turn timestamp key (the category-key-per-turn mutant) would split them into five.
func TestCategoryKeyStableAcrossDifferentTurnTimestamps(t *testing.T) {
	base := time.Date(2026, 12, 17, 9, 0, 0, 0, time.UTC)
	first := StretchKey("lead-chat", proto.Session{TurnErrorKind: proto.TurnErrorTransient, UpdatedAt: base}, time.Time{})
	for i := 1; i <= 5; i++ {
		row := proto.Session{TurnErrorKind: proto.TurnErrorTransient, UpdatedAt: base.Add(time.Duration(i) * time.Minute)}
		if got := StretchKey("lead-chat", row, time.Time{}); got != first {
			t.Fatalf("turn %d must share the stable stretch key %q, got %q", i, first, got)
		}
	}
	// A known reset still keys on the reset, independent of the row timestamp.
	reset := base.Add(time.Hour)
	if got := StretchKey("lead-chat", proto.Session{UpdatedAt: base}, reset); got != Key("lead-chat", reset) {
		t.Fatalf("reset-bearing stretch must key on reset: %q", got)
	}
}

// M1-D: a queued switch the backup refused is reported.
func TestBlockedRefusedNotifies(t *testing.T) {
	h := &fakeHost{info: blockedInfo()}
	n := New(h)
	reset := time.Now().Add(2 * time.Hour)
	batch, item := switchedBatch(convswitch.Refused, reset)
	row := proto.Session{SessionID: "lead-chat", Launcher: "sub", TurnErrorKind: proto.TurnErrorUsageLimit}
	n.Blocked(context.Background(), "server", "lead-chat", row, *batch.Fallback, batch, item)
	if len(h.events) != 1 {
		t.Fatalf("refused backup must notify once, got %d", len(h.events))
	}
	if h.events[0].Report() != ReportDown || h.events[0].Detail() == "" {
		t.Fatalf("bad refused event: %+v", h.events[0])
	}
}

// Backup-also-down is paused: a completed switch onto a backup that later fails must stay silent, because without a
// reliable failed-turn identity a new backup failure cannot be told apart from a repeated settlement of the old one.
func TestBlockedSwitchedBackupFailureIsSilent(t *testing.T) {
	h := &fakeHost{info: blockedInfo()}
	n := New(h)
	oldReset := time.Now().Add(2 * time.Hour)
	newReset := time.Now().Add(3 * time.Hour)
	batch, item := switchedBatch(convswitch.Switched, oldReset)
	row := proto.Session{SessionID: "lead-chat", Launcher: "backup", TurnErrorKind: proto.TurnErrorUsageLimit}
	fb := convswitch.ConversationSwitchFallback{ResetsAt: newReset}
	n.Blocked(context.Background(), "server", "lead-chat", row, fb, batch, item)
	if len(h.events) != 0 {
		t.Fatalf("backup-also-down notice is paused; want silence, got %+v", h.events)
	}
}

// While the switch is still queued/running, or the post-switch row is still the same stretch on the primary, stay silent.
func TestBlockedInFlightAndSameStretchSilent(t *testing.T) {
	for _, outcome := range []string{convswitch.Queued, convswitch.Switching} {
		h := &fakeHost{info: blockedInfo()}
		n := New(h)
		reset := time.Now().Add(2 * time.Hour)
		batch, item := switchedBatch(outcome, reset)
		row := proto.Session{SessionID: "lead-chat", Launcher: "sub", TurnErrorKind: proto.TurnErrorUsageLimit}
		n.Blocked(context.Background(), "server", "lead-chat", row, *batch.Fallback, batch, item)
		if len(h.events) != 0 {
			t.Fatalf("%s must stay silent, got %+v", outcome, h.events)
		}
	}
	// Switched but the row still reports the original launcher and the same reset: the switch is handling that stretch.
	h := &fakeHost{info: blockedInfo()}
	n := New(h)
	reset := time.Now().Add(2 * time.Hour)
	batch, item := switchedBatch(convswitch.Switched, reset)
	row := proto.Session{SessionID: "lead-chat", Launcher: "sub", TurnErrorKind: proto.TurnErrorUsageLimit}
	n.Blocked(context.Background(), "server", "lead-chat", row, *batch.Fallback, batch, item)
	if len(h.events) != 0 {
		t.Fatalf("same stretch after switch must stay silent, got %+v", h.events)
	}
}

// Switched outcomes stay silent for every timing shape: a repeated settlement of the old failed turn, a backup turn
// whose reset is earlier, equal or later, a turn anchored exactly at batch creation, a gateway turn with an equal
// FailedTurnAt, and a stale primary row. These used to separate "same failed turn" from "backup's own new failure";
// that split is paused until the failure record identity is carried on the Session.
func TestBlockedSwitchedOutcomeAlwaysSilent(t *testing.T) {
	base := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	batchCreated := base.Add(time.Minute)
	item := convswitch.ConversationSwitchItem{
		Outcome: convswitch.Switched,
		Before:  models.ConversationExecution{Launcher: "sub"}, Target: models.ConversationExecution{Launcher: "backup"},
	}
	primaryReset := base.Add(6 * time.Hour)
	cases := []struct {
		name    string
		row     proto.Session
		current convswitch.ConversationSwitchFallback
		batch   convswitch.ConversationSwitchBatch
	}{
		{
			name:    "earlier backup reset on a new turn",
			row:     proto.Session{Launcher: "backup", UpdatedAt: base.Add(10 * time.Minute)},
			current: convswitch.ConversationSwitchFallback{ResetsAt: base.Add(time.Hour)},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: primaryReset}},
		},
		{
			name:    "equal reset on a new backup turn",
			row:     proto.Session{Launcher: "backup", UpdatedAt: base.Add(10 * time.Minute)},
			current: convswitch.ConversationSwitchFallback{ResetsAt: primaryReset},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: primaryReset}},
		},
		{
			name:    "new turn anchored exactly at batch creation",
			row:     proto.Session{Launcher: "backup", UpdatedAt: batchCreated},
			current: convswitch.ConversationSwitchFallback{ResetsAt: primaryReset},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: primaryReset}},
		},
		{
			name:    "same failure turn repeated settlement",
			row:     proto.Session{Launcher: "backup", UpdatedAt: base.Add(2 * time.Minute)},
			current: convswitch.ConversationSwitchFallback{FailedTurnAt: base.Add(2 * time.Minute)},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: primaryReset, FailedTurnAt: base.Add(2 * time.Minute)}},
		},
		{
			name:    "gateway turn with equal FailedTurnAt",
			row:     proto.Session{Launcher: "backup", UpdatedAt: base.Add(2 * time.Minute)},
			current: convswitch.ConversationSwitchFallback{FailedTurnAt: base.Add(2 * time.Minute)},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{FailedTurnAt: base.Add(2 * time.Minute)}},
		},
		{
			name:    "later reset control",
			row:     proto.Session{Launcher: "backup"},
			current: convswitch.ConversationSwitchFallback{ResetsAt: base.Add(3 * time.Hour)},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: base.Add(2 * time.Hour)}},
		},
		{
			name:    "stale primary turn at or before batch creation",
			row:     proto.Session{Launcher: "backup", UpdatedAt: base},
			current: convswitch.ConversationSwitchFallback{ResetsAt: base.Add(time.Hour)},
			batch: convswitch.ConversationSwitchBatch{CreatedAt: batchCreated, Items: []convswitch.ConversationSwitchItem{item},
				Fallback: &convswitch.ConversationSwitchFallback{ResetsAt: primaryReset}},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{info: blockedInfo()}
			n := New(h)
			row := tc.row
			row.SessionID, row.TurnErrorKind = "lead-chat", proto.TurnErrorUsageLimit
			n.Blocked(context.Background(), "server", "lead-chat", row, tc.current, tc.batch, item)
			if len(h.events) != 0 {
				t.Fatalf("%s: Switched must stay silent, got %+v", tc.name, h.events)
			}
		})
	}
}

// M5-O: a private entry carries no machine/session location at all.
func TestPrivateEntryHasNoLocation(t *testing.T) {
	ev := NewEvent(ReportDown, "main-chat", "space-lead", "secret-space", "server", "space-lead", "x", "k", "detail", time.Now())
	info := NewInfo(true, "main-chat", i18n.En, "Secret direction", "secret-space", true)
	e := Entry(ev, info, "Private space")
	if e.Machine != "" || e.Session != "" {
		t.Fatalf("private entry must clear machine/session, got %q/%q", e.Machine, e.Session)
	}
}
