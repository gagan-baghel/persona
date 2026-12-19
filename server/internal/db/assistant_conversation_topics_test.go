package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

var conversationTopicDBAt = time.Date(2026, 11, 30, 12, 0, 0, 0, time.UTC)

func conversationTopicTestKey() AssistantConversationTopicKey {
	return AssistantConversationTopicKey{MachineID: "root-machine", Space: "space-a", LogicalConversationID: "root-chat"}
}

func conversationTopicTestBoard(version int64, covered, freshness string) AssistantConversationTopicBoardRow {
	return AssistantConversationTopicBoardRow{LogicalConversationID: "root-chat", MachineID: "root-machine", Space: "space-a",
		Goal: "Decide the release plan", Version: version, CoveredThroughItemID: covered, Freshness: freshness, UpdatedAt: conversationTopicDBAt}
}

func conversationTopicTestTopic(id string) AssistantConversationTopicRow {
	return AssistantConversationTopicRow{LogicalConversationID: "root-chat", ID: id, Title: "Choose a release date", Status: "needs_action",
		SourceItemID: "item-1", UpdatedAt: conversationTopicDBAt}
}

func openConversationTopicDB(t *testing.T) *DB {
	t.Helper()
	d, _ := historyDB(t)
	if err := d.AdoptConversation(context.Background(), "root-machine", "root-chat", "segment-one", "claude", "history-one"); err != nil {
		t.Fatal(err)
	}
	return d
}

func TestAssistantConversationTopicsRealPostgresMigrationAndIncrementalLifecycle(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	created, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{conversationTopicTestTopic("topic-a")})
	if err != nil {
		t.Fatal(err)
	}
	if created.Board.Version != 1 || created.Board.CoveredThroughItemID != "item-1" || len(created.Topics) != 1 {
		t.Fatalf("first organization = %+v", created)
	}
	missed := conversationTopicTestTopic("topic-b")
	missed.Title = "Confirm the release owner"
	missed.SourceItemID = "item-2"
	board := conversationTopicTestBoard(2, "item-2", "fresh")
	board.UpdatedAt = conversationTopicDBAt.Add(time.Second)
	incremented, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 1, board, []AssistantConversationTopicRow{missed})
	if err != nil {
		t.Fatal(err)
	}
	if incremented.Board.Version != 2 || incremented.Board.CoveredThroughItemID != "item-2" || len(incremented.Topics) != 2 {
		t.Fatalf("incremental organization = %+v", incremented)
	}
	for _, table := range []string{"assistant_conversation_topic_boards", "assistant_conversation_topics"} {
		var name string
		if err := d.pool.QueryRow(ctx, `SELECT to_regclass($1)`, table).Scan(&name); err != nil || name == "" {
			t.Fatalf("migration did not create %s: %q %v", table, name, err)
		}
	}
}

func TestAssistantConversationTopicsRealPostgresMultibyteLimits(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	key.Space = strings.Repeat("界", 512)
	board := conversationTopicTestBoard(1, "item-1", "error")
	board.Space = key.Space
	board.Goal = strings.Repeat("界", 500)
	board.CoveredThroughItemID = strings.Repeat("é", 512)
	board.LastError = strings.Repeat("é", 2000)
	topic := conversationTopicTestTopic(strings.Repeat("界", 64))
	topic.Title = strings.Repeat("界", 160)
	topic.Resolution = strings.Repeat("é", 1000)
	topic.TodoID = strings.Repeat("界", 512)
	topic.TargetConversationID = strings.Repeat("é", 512)
	topic.SourceItemID = strings.Repeat("界", 512)
	created, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0, board, []AssistantConversationTopicRow{topic})
	if err != nil {
		t.Fatal(err)
	}
	if created.Board.Goal != board.Goal || created.Board.Space != key.Space || created.Board.CoveredThroughItemID != board.CoveredThroughItemID || created.Board.LastError != board.LastError ||
		len(created.Topics) != 1 || created.Topics[0].ID != topic.ID || created.Topics[0].Title != topic.Title || created.Topics[0].Resolution != topic.Resolution ||
		created.Topics[0].TodoID != topic.TodoID || created.Topics[0].TargetConversationID != topic.TargetConversationID || created.Topics[0].SourceItemID != topic.SourceItemID {
		t.Fatal("valid multibyte metadata did not survive the rune-limited columns")
	}
}

func TestAssistantConversationTopicsRealPostgresLateWritesAndTombstones(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	created, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{conversationTopicTestTopic("topic-a"), conversationTopicTestTopic("topic-b")})
	if err != nil {
		t.Fatal(err)
	}
	resolved := created.Topics[0]
	resolved.Title = "Owner wording"
	resolved.Status = "resolved"
	resolved.Resolution = "The owner decided not to proceed."
	resolved.UpdatedAt = conversationTopicDBAt.Add(time.Second)
	afterUser, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, 1, resolved)
	if err != nil {
		t.Fatal(err)
	}
	late := conversationTopicTestTopic("topic-a")
	late.Title = "Late model wording"
	late.Status = "needs_action"
	board := afterUser.Board
	board.CoveredThroughItemID = "item-2"
	board.UpdatedAt = conversationTopicDBAt.Add(2 * time.Second)
	afterLate, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 2, board, []AssistantConversationTopicRow{late})
	if err != nil {
		t.Fatal(err)
	}
	if got := afterLate.Topics[0]; got.Title != "Owner wording" || got.Status != "resolved" || got.Resolution != resolved.Resolution || !got.UserOverride {
		t.Fatalf("late automatic write replaced the owner correction: %+v", got)
	}
	deleted := afterLate.Topics[1]
	deleted.DeletedAt = &conversationTopicDBAt
	afterDelete, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, 3, deleted)
	if err != nil {
		t.Fatal(err)
	}
	resurrect := conversationTopicTestTopic("topic-b")
	board = afterDelete.Board
	board.CoveredThroughItemID = "item-3"
	afterResurrect, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 4, board, []AssistantConversationTopicRow{resurrect})
	if err != nil {
		t.Fatal(err)
	}
	if got := afterResurrect.Topics[1]; got.DeletedAt == nil || got.Title != deleted.Title {
		t.Fatalf("late automatic write resurrected a tombstone: %+v", got)
	}
}

func TestAssistantConversationTopicsRealPostgresConcurrentExpectedVersion(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{conversationTopicTestTopic("topic-a")}); err != nil {
		t.Fatal(err)
	}
	var won atomic.Int32
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			board := conversationTopicTestBoard(2, fmt.Sprintf("item-%d", i+2), "fresh")
			topic := conversationTopicTestTopic(fmt.Sprintf("topic-%d", i))
			_, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 1, board, []AssistantConversationTopicRow{topic})
			if err == nil {
				won.Add(1)
			} else if !errors.Is(err, ErrAssistantConversationTopicVersion) {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if won.Load() != 1 {
		t.Fatalf("%d writers won the same expected_version", won.Load())
	}
	got, err := d.AssistantConversationTopics(ctx, key)
	if err != nil || got.Board.Version != 2 || len(got.Topics) != 2 {
		t.Fatalf("final snapshot = %+v, %v", got, err)
	}
}

func TestAssistantConversationTopicsRealPostgresLimitAndOwnership(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	topics := make([]AssistantConversationTopicRow, AssistantConversationTopicsMost)
	for i := range topics {
		topics[i] = conversationTopicTestTopic(fmt.Sprintf("topic-%02d", i))
	}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), topics); err != nil {
		t.Fatal(err)
	}
	if _, err := d.ApplyAssistantConversationTopicUserAdd(ctx, key, 1, conversationTopicTestTopic("topic-overflow")); !errors.Is(err, ErrAssistantConversationTopicLimit) {
		t.Fatalf("31st topic: %v", err)
	}
	for _, wrong := range []AssistantConversationTopicKey{
		{MachineID: "other-machine", Space: key.Space, LogicalConversationID: key.LogicalConversationID},
		{MachineID: key.MachineID, Space: "other-space", LogicalConversationID: key.LogicalConversationID},
		{MachineID: key.MachineID, Space: key.Space, LogicalConversationID: "other-chat"},
	} {
		if got, err := d.AssistantConversationTopics(ctx, wrong); err != nil || got != nil {
			t.Fatalf("cross-owner read %+v = %+v, %v", wrong, got, err)
		}
		if _, err := d.MarkAssistantConversationTopicsStale(ctx, wrong, 1, conversationTopicDBAt); !errors.Is(err, ErrAssistantConversationTopicNotFound) {
			t.Fatalf("cross-owner stale write %+v: %v", wrong, err)
		}
	}
}

func TestAssistantConversationTopicsRealPostgresDeleteCascades(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{conversationTopicTestTopic("topic-a")}); err != nil {
		t.Fatal(err)
	}
	if err := d.PutConversationDeletion(ctx, key.MachineID, key.LogicalConversationID,
		[]byte(`{"machine_id":"root-machine","session_id":"root-chat","at":"2026-11-30T12:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	for _, table := range []string{"assistant_conversation_topic_boards", "assistant_conversation_topics"} {
		var count int
		if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM `+table).Scan(&count); err != nil || count != 0 {
			t.Fatalf("conversation deletion left %s rows: %d, %v", table, count, err)
		}
	}
}

func TestAssistantConversationTopicsRealPostgresNewMessageMarksStale(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{conversationTopicTestTopic("topic-a")}); err != nil {
		t.Fatal(err)
	}
	got, err := d.MarkAssistantConversationTopicsStale(ctx, key, 1, conversationTopicDBAt.Add(time.Second))
	if err != nil {
		t.Fatal(err)
	}
	if got.Board.Freshness != "stale" || got.Board.Version != 2 || got.Board.CoveredThroughItemID != "item-1" {
		t.Fatalf("new message snapshot = %+v", got)
	}
	if _, err := d.MarkAssistantConversationTopicsStale(ctx, key, 1, conversationTopicDBAt.Add(2*time.Second)); !errors.Is(err, ErrAssistantConversationTopicVersion) {
		t.Fatalf("stale freshness writer: %v", err)
	}
}

func TestAssistantConversationTopicsRealPostgresTombstonesAndAutomaticPrune(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()

	// Seed 30 live automatic topics.
	topics := make([]AssistantConversationTopicRow, AssistantConversationTopicsMost)
	for i := range topics {
		topics[i] = conversationTopicTestTopic(fmt.Sprintf("topic-%02d", i))
		topics[i].UpdatedAt = conversationTopicDBAt.Add(time.Duration(i) * time.Second)
	}
	snap, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), topics)
	if err != nil {
		t.Fatal(err)
	}

	// Owner overrides topic-00 and deletes topic-01 and topic-02 (28 live + 2 tombstones).
	override := snap.Topics[0]
	override.Title = "Owner pinned"
	override.Status = "resolved"
	override.Resolution = "Decided by owner."
	override.UpdatedAt = conversationTopicDBAt.Add(time.Minute)
	snap, err = d.ApplyAssistantConversationTopicUserPatch(ctx, key, snap.Board.Version, override)
	if err != nil {
		t.Fatal(err)
	}
	for _, idx := range []int{1, 2} {
		del := snap.Topics[idx]
		delAt := conversationTopicDBAt.Add(2 * time.Minute)
		del.DeletedAt = &delAt
		del.UpdatedAt = delAt
		snap, err = d.ApplyAssistantConversationTopicUserPatch(ctx, key, snap.Board.Version, del)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Tombstones must not consume live capacity: automatic write can add 2 new topics (30 live + 2 tombstones).
	board := snap.Board
	board.CoveredThroughItemID = "item-2"
	board.CoveredThroughSeq = 2
	board.UpdatedAt = conversationTopicDBAt.Add(3 * time.Minute)
	snap, err = d.ApplyAssistantConversationTopicsAutomatic(ctx, key, snap.Board.Version, board, []AssistantConversationTopicRow{
		conversationTopicTestTopic("topic-new-1"),
		conversationTopicTestTopic("topic-new-2"),
	})
	if err != nil {
		t.Fatalf("tombstones blocked automatic write: %v", err)
	}
	liveCount := 0
	for _, row := range snap.Topics {
		if row.DeletedAt == nil {
			liveCount++
		}
	}
	if liveCount != AssistantConversationTopicsMost || len(snap.Topics) != AssistantConversationTopicsMost+2 {
		t.Fatalf("after filling freed tombstone slots: live=%d total=%d", liveCount, len(snap.Topics))
	}

	// Pruning 2 automatic rows allows adding 2 more and shrinks when adding fewer.
	board = snap.Board
	board.CoveredThroughItemID = "item-3"
	board.CoveredThroughSeq = 3
	board.UpdatedAt = conversationTopicDBAt.Add(4 * time.Minute)
	snap, err = d.ApplyAssistantConversationTopicsAutomatic(ctx, key, snap.Board.Version, board, []AssistantConversationTopicRow{
		conversationTopicTestTopic("topic-new-3"),
	}, "topic-03", "topic-04")
	if err != nil {
		t.Fatalf("automatic prune+add failed: %v", err)
	}
	byID := map[string]AssistantConversationTopicRow{}
	liveCount = 0
	for _, row := range snap.Topics {
		byID[row.ID] = row
		if row.DeletedAt == nil {
			liveCount++
		}
	}
	if liveCount != AssistantConversationTopicsMost-1 {
		t.Fatalf("expected board to shrink to %d live rows, got %d", AssistantConversationTopicsMost-1, liveCount)
	}
	if _, exists := byID["topic-03"]; exists {
		t.Fatal("pruned automatic topic-03 still exists")
	}
	if _, exists := byID["topic-04"]; exists {
		t.Fatal("pruned automatic topic-04 still exists")
	}
	if _, exists := byID["topic-new-3"]; !exists {
		t.Fatal("topic-new-3 was not inserted")
	}

	// Owner add succeeds into the freed slot (29 -> 30 live despite 2 tombstones), then 31st live returns limit error.
	userAdded := conversationTopicTestTopic("topic-user-30")
	userAdded.UpdatedAt = conversationTopicDBAt.Add(5 * time.Minute)
	snap, err = d.ApplyAssistantConversationTopicUserAdd(ctx, key, snap.Board.Version, userAdded)
	if err != nil {
		t.Fatalf("user add into live slot with tombstones present failed: %v", err)
	}
	userOverflow := conversationTopicTestTopic("topic-user-31")
	userOverflow.UpdatedAt = conversationTopicDBAt.Add(6 * time.Minute)
	if _, err := d.ApplyAssistantConversationTopicUserAdd(ctx, key, snap.Board.Version, userOverflow); !errors.Is(err, ErrAssistantConversationTopicLimit) {
		t.Fatalf("31st live topic user add = %v, want ErrAssistantConversationTopicLimit", err)
	}

	// Defense-in-depth: passing a user_override ID or tombstone ID in pruneIDs never deletes them and cannot free a slot.
	board = snap.Board
	board.CoveredThroughItemID = "item-4"
	board.CoveredThroughSeq = 4
	board.UpdatedAt = conversationTopicDBAt.Add(7 * time.Minute)
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, snap.Board.Version, board, []AssistantConversationTopicRow{
		conversationTopicTestTopic("topic-overflow-auto"),
	}, "topic-00", "topic-01"); !errors.Is(err, ErrAssistantConversationTopicLimit) {
		t.Fatalf("protected prune attempt = %v, want ErrAssistantConversationTopicLimit", err)
	}
	afterProtected, err := d.AssistantConversationTopics(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	gotByID := map[string]AssistantConversationTopicRow{}
	for _, row := range afterProtected.Topics {
		gotByID[row.ID] = row
	}
	if !gotByID["topic-00"].UserOverride || gotByID["topic-00"].Title != "Owner pinned" {
		t.Fatalf("user_override row altered or removed: %+v", gotByID["topic-00"])
	}
	if gotByID["topic-01"].DeletedAt == nil {
		t.Fatalf("tombstone row altered or removed: %+v", gotByID["topic-01"])
	}
}

// TestAssistantConversationTopicsRealPostgresRestoreCap locks the restore path to the same live-only cap as
// UserAdd and the automatic apply: at 30 live topics a tombstone->live restore is refused, while an ordinary
// edit of an already-live topic and a restore below the cap still succeed.
func TestAssistantConversationTopicsRealPostgresRestoreCap(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()

	// Seed 30 live automatic topics.
	topics := make([]AssistantConversationTopicRow, AssistantConversationTopicsMost)
	for i := range topics {
		topics[i] = conversationTopicTestTopic(fmt.Sprintf("topic-%02d", i))
		topics[i].UpdatedAt = conversationTopicDBAt.Add(time.Duration(i) * time.Second)
	}
	snap, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, key, 0,
		conversationTopicTestBoard(1, "item-1", "fresh"), topics)
	if err != nil {
		t.Fatal(err)
	}

	// Owner overrides topic-00 and tombstones topic-01/topic-02 (28 live + 2 tombstones).
	override := snap.Topics[0]
	override.Title = "Owner pinned"
	override.Status = "resolved"
	override.Resolution = "Decided by owner."
	override.UpdatedAt = conversationTopicDBAt.Add(time.Minute)
	snap, err = d.ApplyAssistantConversationTopicUserPatch(ctx, key, snap.Board.Version, override)
	if err != nil {
		t.Fatal(err)
	}
	for _, idx := range []int{1, 2} {
		del := snap.Topics[idx]
		delAt := conversationTopicDBAt.Add(2 * time.Minute)
		del.DeletedAt = &delAt
		del.UpdatedAt = delAt
		snap, err = d.ApplyAssistantConversationTopicUserPatch(ctx, key, snap.Board.Version, del)
		if err != nil {
			t.Fatal(err)
		}
	}

	// Automatic refill fills the two freed slots: 30 live plus the two tombstones.
	board := snap.Board
	board.CoveredThroughItemID = "item-2"
	board.CoveredThroughSeq = 2
	board.UpdatedAt = conversationTopicDBAt.Add(3 * time.Minute)
	snap, err = d.ApplyAssistantConversationTopicsAutomatic(ctx, key, snap.Board.Version, board,
		[]AssistantConversationTopicRow{conversationTopicTestTopic("topic-new-1"), conversationTopicTestTopic("topic-new-2")})
	if err != nil {
		t.Fatalf("refill after owner deletes: %v", err)
	}
	liveCount := 0
	for _, row := range snap.Topics {
		if row.DeletedAt == nil {
			liveCount++
		}
	}
	if liveCount != AssistantConversationTopicsMost {
		t.Fatalf("seed matrix live=%d, want %d", liveCount, AssistantConversationTopicsMost)
	}
	versionAtCap := snap.Board.Version

	// Restoring a tombstone at the cap is a capacity event and must be refused with the limit sentinel.
	var tombstone AssistantConversationTopicRow
	for _, row := range snap.Topics {
		if row.ID == "topic-01" {
			tombstone = row
		}
	}
	if tombstone.ID == "" || tombstone.DeletedAt == nil {
		t.Fatalf("topic-01 tombstone missing: %+v", tombstone)
	}
	restoreAt := conversationTopicDBAt.Add(4 * time.Minute)
	tombstone.DeletedAt = nil
	tombstone.UpdatedAt = restoreAt
	if _, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, versionAtCap, tombstone); !errors.Is(err, ErrAssistantConversationTopicLimit) {
		t.Fatalf("restore at cap = %v, want ErrAssistantConversationTopicLimit", err)
	}

	// The refused transaction rolled back: version unchanged, still 30 live, both tombstones remain deleted.
	after, err := d.AssistantConversationTopics(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if after.Board.Version != versionAtCap {
		t.Fatalf("refused restore bumped board version %d -> %d", versionAtCap, after.Board.Version)
	}
	byID := map[string]AssistantConversationTopicRow{}
	liveCount = 0
	for _, row := range after.Topics {
		byID[row.ID] = row
		if row.DeletedAt == nil {
			liveCount++
		}
	}
	if liveCount != AssistantConversationTopicsMost {
		t.Fatalf("after refused restore live=%d, want %d", liveCount, AssistantConversationTopicsMost)
	}
	if byID["topic-01"].DeletedAt == nil {
		t.Fatal("refused restore revived tombstone topic-01")
	}
	if byID["topic-02"].DeletedAt == nil {
		t.Fatal("the other tombstone topic-02 was lost")
	}

	// An ordinary PATCH of an already-live topic at the cap is not a restore and must succeed.
	liveTopic := byID["topic-03"]
	liveTopic.Title = "Edited while the board is full"
	liveTopic.UpdatedAt = conversationTopicDBAt.Add(5 * time.Minute)
	edited, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, after.Board.Version, liveTopic)
	if err != nil {
		t.Fatalf("ordinary patch of a live topic at cap failed: %v", err)
	}
	if edited.Board.Version != versionAtCap+1 || edited.Topics == nil {
		t.Fatalf("live patch snapshot version=%d, want %d", edited.Board.Version, versionAtCap+1)
	}
	var editedRow *AssistantConversationTopicRow
	for i := range edited.Topics {
		if edited.Topics[i].ID == "topic-03" {
			editedRow = &edited.Topics[i]
		}
	}
	if editedRow == nil || editedRow.Title != "Edited while the board is full" || editedRow.DeletedAt != nil {
		t.Fatalf("live topic edit not persisted: %+v", editedRow)
	}

	// Below the cap a restore succeeds: delete one live row (29 live), then restore that tombstone.
	deleted := edited.Topics
	var victim AssistantConversationTopicRow
	for _, row := range deleted {
		if row.ID == "topic-04" {
			victim = row
		}
	}
	deleteAt := conversationTopicDBAt.Add(6 * time.Minute)
	victim.DeletedAt = &deleteAt
	victim.UpdatedAt = deleteAt
	afterDelete, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, edited.Board.Version, victim)
	if err != nil {
		t.Fatalf("delete to free a slot failed: %v", err)
	}
	liveAfterDelete := 0
	for _, row := range afterDelete.Topics {
		if row.DeletedAt == nil {
			liveAfterDelete++
		}
	}
	if liveAfterDelete != AssistantConversationTopicsMost-1 {
		t.Fatalf("after delete live=%d, want %d", liveAfterDelete, AssistantConversationTopicsMost-1)
	}
	var restoring AssistantConversationTopicRow
	for _, row := range afterDelete.Topics {
		if row.ID == "topic-04" {
			restoring = row
		}
	}
	restoreBelowCapAt := conversationTopicDBAt.Add(7 * time.Minute)
	restoring.DeletedAt = nil
	restoring.UpdatedAt = restoreBelowCapAt
	restored, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, afterDelete.Board.Version, restoring)
	if err != nil {
		t.Fatalf("restore below cap failed: %v", err)
	}
	liveAfterRestore := 0
	for _, row := range restored.Topics {
		if row.DeletedAt == nil {
			liveAfterRestore++
		}
	}
	if liveAfterRestore != AssistantConversationTopicsMost {
		t.Fatalf("after below-cap restore live=%d, want %d", liveAfterRestore, AssistantConversationTopicsMost)
	}
	var restoredRow *AssistantConversationTopicRow
	for i := range restored.Topics {
		if restored.Topics[i].ID == "topic-04" {
			restoredRow = &restored.Topics[i]
		}
	}
	if restoredRow == nil || restoredRow.DeletedAt != nil {
		t.Fatalf("below-cap restore did not bring topic-04 back live: %+v", restoredRow)
	}
}

func TestAssistantConversationTopicSummariesBatchHonestCoverage(t *testing.T) {
	d, _ := historyDB(t)
	ctx := context.Background()
	for _, pair := range [][2]string{
		{"m1", "chat-pending"},
		{"m1", "chat-resolved"},
		{"m1", "chat-no-board"},
		{"m1", "chat-other-space"},
		{"m1", "chat-deleted"},
		{"m2", "chat-m2"},
	} {
		if err := d.AdoptConversation(ctx, pair[0], pair[1], "seg-"+pair[1], "claude", "hist-"+pair[1]); err != nil {
			t.Fatal(err)
		}
	}

	// Empty inputs return nil without error.
	if got, err := d.AssistantConversationTopicSummaries(ctx, nil, "", []string{"chat-pending"}); err != nil || len(got) != 0 {
		t.Fatalf("empty machines: got=%+v err=%v", got, err)
	}
	if got, err := d.AssistantConversationTopicSummaries(ctx, []string{"m1"}, "", nil); err != nil || len(got) != 0 {
		t.Fatalf("empty ids: got=%+v err=%v", got, err)
	}

	// chat-pending: 2 needs_action, 1 handed_off, 1 resolved + 1 tombstoned needs_action (must not be counted).
	pendingKey := AssistantConversationTopicKey{MachineID: "m1", Space: "", LogicalConversationID: "chat-pending"}
	snap, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, pendingKey, 0,
		AssistantConversationTopicBoardRow{LogicalConversationID: "chat-pending", MachineID: "m1", Space: "", Goal: "Ship release", Version: 1, CoveredThroughItemID: "i1", Freshness: "fresh", UpdatedAt: conversationTopicDBAt},
		[]AssistantConversationTopicRow{
			{LogicalConversationID: "chat-pending", ID: "t1", Title: "Pending A", Status: "needs_action", SourceItemID: "i1", UpdatedAt: conversationTopicDBAt},
			{LogicalConversationID: "chat-pending", ID: "t2", Title: "Pending B", Status: "needs_action", SourceItemID: "i1", UpdatedAt: conversationTopicDBAt},
			{LogicalConversationID: "chat-pending", ID: "t3", Title: "Handed off", Status: "handed_off", TodoID: "todo_1", SourceItemID: "i1", UpdatedAt: conversationTopicDBAt},
			{LogicalConversationID: "chat-pending", ID: "t4", Title: "Resolved", Status: "resolved", Resolution: "Done", SourceItemID: "i1", UpdatedAt: conversationTopicDBAt},
			{LogicalConversationID: "chat-pending", ID: "t5", Title: "To delete", Status: "needs_action", SourceItemID: "i1", UpdatedAt: conversationTopicDBAt},
		})
	if err != nil {
		t.Fatal(err)
	}
	delAt := conversationTopicDBAt.Add(time.Second)
	tombstone := snap.Topics[4]
	tombstone.DeletedAt = &delAt
	tombstone.UpdatedAt = delAt
	if _, err := d.ApplyAssistantConversationTopicUserPatch(ctx, pendingKey, snap.Board.Version, tombstone); err != nil {
		t.Fatal(err)
	}

	// chat-resolved: durable board with 0 needs_action and 1 resolved (stale freshness).
	resolvedKey := AssistantConversationTopicKey{MachineID: "m1", Space: "", LogicalConversationID: "chat-resolved"}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, resolvedKey, 0,
		AssistantConversationTopicBoardRow{LogicalConversationID: "chat-resolved", MachineID: "m1", Space: "", Goal: "All done", Version: 1, CoveredThroughItemID: "i2", Freshness: "stale", UpdatedAt: conversationTopicDBAt},
		[]AssistantConversationTopicRow{
			{LogicalConversationID: "chat-resolved", ID: "r1", Title: "Settled", Status: "resolved", Resolution: "Agreed", SourceItemID: "i2", UpdatedAt: conversationTopicDBAt},
		}); err != nil {
		t.Fatal(err)
	}

	// chat-other-space: board in "health" space must not leak into "" space.
	otherSpaceKey := AssistantConversationTopicKey{MachineID: "m1", Space: "health", LogicalConversationID: "chat-other-space"}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, otherSpaceKey, 0,
		AssistantConversationTopicBoardRow{LogicalConversationID: "chat-other-space", MachineID: "m1", Space: "health", Goal: "Health", Version: 1, CoveredThroughItemID: "i3", Freshness: "fresh", UpdatedAt: conversationTopicDBAt},
		[]AssistantConversationTopicRow{
			{LogicalConversationID: "chat-other-space", ID: "h1", Title: "Check lab", Status: "needs_action", SourceItemID: "i3", UpdatedAt: conversationTopicDBAt},
		}); err != nil {
		t.Fatal(err)
	}

	// chat-deleted: logical conversation marked deleted_at must not be returned.
	deletedKey := AssistantConversationTopicKey{MachineID: "m1", Space: "", LogicalConversationID: "chat-deleted"}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, deletedKey, 0,
		AssistantConversationTopicBoardRow{LogicalConversationID: "chat-deleted", MachineID: "m1", Space: "", Goal: "Old", Version: 1, CoveredThroughItemID: "i4", Freshness: "fresh", UpdatedAt: conversationTopicDBAt},
		[]AssistantConversationTopicRow{
			{LogicalConversationID: "chat-deleted", ID: "d1", Title: "Old item", Status: "needs_action", SourceItemID: "i4", UpdatedAt: conversationTopicDBAt},
		}); err != nil {
		t.Fatal(err)
	}
	if _, err := d.pool.Exec(ctx, `UPDATE logical_conversations SET deleted_at = now() WHERE machine_id='m1' AND session_id='chat-deleted'`); err != nil {
		t.Fatal(err)
	}

	// chat-m2: board on m2 must not match when querying only m1, and must match when m2 is requested.
	m2Key := AssistantConversationTopicKey{MachineID: "m2", Space: "", LogicalConversationID: "chat-m2"}
	if _, err := d.ApplyAssistantConversationTopicsAutomatic(ctx, m2Key, 0,
		AssistantConversationTopicBoardRow{LogicalConversationID: "chat-m2", MachineID: "m2", Space: "", Goal: "Other box", Version: 1, CoveredThroughItemID: "i5", Freshness: "incomplete", UpdatedAt: conversationTopicDBAt},
		[]AssistantConversationTopicRow{
			{LogicalConversationID: "chat-m2", ID: "m2-1", Title: "Follow up", Status: "needs_action", SourceItemID: "i5", UpdatedAt: conversationTopicDBAt},
		}); err != nil {
		t.Fatal(err)
	}

	allIDs := []string{"chat-pending", "chat-resolved", "chat-no-board", "chat-other-space", "chat-deleted", "chat-m2"}
	gotM1, err := d.AssistantConversationTopicSummaries(ctx, []string{"m1"}, "", allIDs)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotM1) != 2 {
		t.Fatalf("m1 default-space summaries = %+v, want 2 rows (chat-pending, chat-resolved)", gotM1)
	}
	if gotM1[0].LogicalConversationID != "chat-pending" || gotM1[0].Version != 2 || gotM1[0].Freshness != "fresh" ||
		gotM1[0].NeedsAction != 2 || gotM1[0].HandedOff != 1 || gotM1[0].Resolved != 1 || gotM1[0].Total != 4 {
		t.Fatalf("chat-pending summary = %+v", gotM1[0])
	}
	if gotM1[1].LogicalConversationID != "chat-resolved" || gotM1[1].Version != 1 || gotM1[1].Freshness != "stale" ||
		gotM1[1].NeedsAction != 0 || gotM1[1].Resolved != 1 || gotM1[1].Total != 1 {
		t.Fatalf("chat-resolved summary = %+v", gotM1[1])
	}

	// Space isolation: health space returns only chat-other-space.
	gotHealth, err := d.AssistantConversationTopicSummaries(ctx, []string{"m1", "m2"}, "health", allIDs)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotHealth) != 1 || gotHealth[0].LogicalConversationID != "chat-other-space" || gotHealth[0].NeedsAction != 1 {
		t.Fatalf("health space summaries = %+v", gotHealth)
	}

	// Multi-machine batch returns both m1 and m2 rows in one query.
	gotBoth, err := d.AssistantConversationTopicSummaries(ctx, []string{"m1", "m2"}, "", allIDs)
	if err != nil {
		t.Fatal(err)
	}
	if len(gotBoth) != 3 || gotBoth[0].LogicalConversationID != "chat-m2" || gotBoth[0].Freshness != "incomplete" || gotBoth[0].NeedsAction != 1 {
		t.Fatalf("multi-machine summaries = %+v", gotBoth)
	}
}
