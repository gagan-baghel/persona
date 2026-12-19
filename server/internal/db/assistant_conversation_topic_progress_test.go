package db

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

func conversationTopicProgressTestBoard(version int64, covered, freshness string) AssistantConversationTopicBoardRow {
	board := conversationTopicTestBoard(version, covered, freshness)
	board.History, board.Epoch = "history-one", 1
	return board
}

func conversationTopicTestProgress(topic AssistantConversationTopicRow, fingerprint int, changed string) AssistantConversationTopicRow {
	topic.Progress = &AssistantConversationTopicProgressPayload{
		ConversationID: wireids.ConversationID(topic.LogicalConversationID),
		TopicID:        assistantwire.ConversationTopicID(topic.ID), Title: topic.Title,
		Status: assistantwire.ConversationTopicStatus(topic.Status), Resolution: topic.Resolution,
		Changed: changed, EvidenceItemIDs: []assistantwire.ConversationItemID{assistantwire.ConversationItemID(topic.SourceItemID)},
		SourceItemID: assistantwire.ConversationItemID(topic.SourceItemID), Fingerprint: fmt.Sprintf("%064x", fingerprint),
	}
	return topic
}

func conversationTopicProgressRows(t *testing.T, d *DB, space string) []AssistantConversationTopicProgressRow {
	t.Helper()
	rows, err := d.AssistantConversationTopicProgressForBriefing(context.Background(), space, AssistantConversationTopicProgressMost)
	if err != nil {
		t.Fatal(err)
	}
	return rows
}

func TestAssistantConversationTopicProgressRealPostgresLifecycleIdempotenceAndFencing(t *testing.T) {
	d, url := historyDB(t)
	ctx := context.Background()
	if err := d.AdoptConversation(ctx, "root-machine", "root-chat", "segment-one", "claude", "history-one"); err != nil {
		t.Fatal(err)
	}
	key := conversationTopicTestKey()
	created, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 0,
		conversationTopicProgressTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{
			conversationTopicTestProgress(conversationTopicTestTopic("topic-a"), 1, "The rollout window changed."),
		})
	if err != nil || created.Board.Version != 1 {
		t.Fatalf("create progress: %+v, %v", created, err)
	}
	var table string
	if err := d.pool.QueryRow(ctx, `SELECT to_regclass('assistant_conversation_topic_progress')`).Scan(&table); err != nil || table == "" {
		t.Fatalf("additive migration did not create progress sidecar: %q, %v", table, err)
	}
	rows := conversationTopicProgressRows(t, d, key.Space)
	if len(rows) != 1 || rows[0].Payload.Changed != "The rollout window changed." || rows[0].LatestFingerprint != fmt.Sprintf("%064x", 1) {
		t.Fatalf("initial reportable rows = %+v", rows)
	}

	// Rephrasing the same semantics replaces bounded prose without creating another semantic fingerprint.
	board := conversationTopicProgressTestBoard(2, "item-1", "fresh")
	board.UpdatedAt = board.UpdatedAt.Add(time.Second)
	if _, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 1, board, []AssistantConversationTopicRow{
		conversationTopicTestProgress(conversationTopicTestTopic("topic-a"), 1, "A rephrased rollout delta."),
	}); err != nil {
		t.Fatal(err)
	}
	rows = conversationTopicProgressRows(t, d, key.Space)
	if len(rows) != 1 || rows[0].Payload.Changed != "A rephrased rollout delta." {
		t.Fatalf("same-fingerprint rephrase = %+v", rows)
	}

	ref := AssistantConversationTopicProgressBriefRef{LogicalConversationID: key.LogicalConversationID, TopicID: "topic-a", Fingerprint: fmt.Sprintf("%064x", 1)}
	briefedAt := conversationTopicDBAt.Add(time.Hour)
	var wg sync.WaitGroup
	errs := make(chan error, 8)
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := d.MarkAssistantConversationTopicProgressBriefed(ctx, []AssistantConversationTopicProgressBriefRef{ref}, briefedAt); err != nil {
				errs <- err
			}
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatal(err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 0 {
		t.Fatalf("briefed fingerprint remained reportable: %+v", rows)
	}

	// A new manager opening the same database observes the durable last-briefed fingerprint.
	restarted, err := Open(ctx, url, ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	var persistedFingerprint string
	if err := restarted.pool.QueryRow(ctx, `SELECT last_briefed_fingerprint FROM assistant_conversation_topic_progress
		WHERE logical_conversation_id=$1 AND topic_id=$2`, key.LogicalConversationID, "topic-a").Scan(&persistedFingerprint); err != nil ||
		persistedFingerprint != ref.Fingerprint {
		t.Fatalf("restart did not retain last-briefed fingerprint: %q, %v", persistedFingerprint, err)
	}
	if rows := conversationTopicProgressRows(t, restarted, key.Space); len(rows) != 0 {
		t.Fatalf("restart replayed briefed fingerprint: %+v", rows)
	}

	board = conversationTopicProgressTestBoard(3, "item-2", "fresh")
	board.UpdatedAt = board.UpdatedAt.Add(2 * time.Second)
	topic := conversationTopicTestTopic("topic-a")
	topic.SourceItemID = "item-2"
	if _, err := restarted.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 2, board, []AssistantConversationTopicRow{
		conversationTopicTestProgress(topic, 2, "A genuinely new milestone."),
	}); err != nil {
		t.Fatal(err)
	}
	// A late acknowledgement for fingerprint 1 cannot consume fingerprint 2.
	if err := restarted.MarkAssistantConversationTopicProgressBriefed(ctx, []AssistantConversationTopicProgressBriefRef{ref}, briefedAt.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	rows = conversationTopicProgressRows(t, restarted, key.Space)
	if len(rows) != 1 || rows[0].LatestFingerprint != fmt.Sprintf("%064x", 2) {
		t.Fatalf("late old acknowledgement consumed newer progress: %+v", rows)
	}

	// Stale and error boards create no claim. Current incomplete coverage keeps the source-valid informational row
	// reportable without becoming fresh for archive decisions. Restoring the same fresh generation carries the pending
	// row across unrelated board versions without rewriting its semantic fingerprint.
	for _, freshness := range []string{"stale", "incomplete", "error"} {
		current, err := restarted.AssistantConversationTopics(ctx, key)
		if err != nil {
			t.Fatal(err)
		}
		board = current.Board
		board.Freshness = freshness
		board.UpdatedAt = board.UpdatedAt.Add(time.Second)
		if _, err := restarted.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, current.Board.Version, board, nil); err != nil {
			t.Fatal(err)
		}
		rows := conversationTopicProgressRows(t, restarted, key.Space)
		want := 0
		if freshness == "incomplete" {
			want = 1
		}
		if len(rows) != want {
			t.Fatalf("%s board reportable rows = %+v, want %d", freshness, rows, want)
		}
		board.Freshness = "fresh"
		board.UpdatedAt = board.UpdatedAt.Add(time.Second)
		if _, err := restarted.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, current.Board.Version+1, board, nil); err != nil {
			t.Fatal(err)
		}
		if rows := conversationTopicProgressRows(t, restarted, key.Space); len(rows) != 1 {
			t.Fatalf("fresh %s recovery stranded pending progress: %+v", freshness, rows)
		}
	}
	current, err := restarted.AssistantConversationTopics(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	board = current.Board
	board.UpdatedAt = board.UpdatedAt.Add(time.Second)
	if _, err := restarted.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, current.Board.Version-1, board, nil); !errors.Is(err, ErrAssistantConversationTopicVersion) {
		t.Fatalf("late board write was not fenced: %v", err)
	}
}

func TestAssistantConversationTopicProgressRealPostgresReadFencesReopenGeneration(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	at := conversationTopicDBAt
	if err := d.CreateTodo(ctx, TodoRow{ID: "todo-progress", Title: "Linked work", CreatedAt: at, UpdatedAt: at}); err != nil {
		t.Fatal(err)
	}
	topic := conversationTopicTestTopic("topic-linked")
	topic.Status = "handed_off"
	topic.TodoID = "todo-progress"
	topic = conversationTopicTestProgress(topic, 1, "Linked progress.")
	topic.Progress.TodoID = "todo-progress"
	topic.Progress.NextAction = &assistantwire.TodoJourneyNextAction{Action: assistantwire.TodoJourneyActionStartOrPlan,
		Reason: assistantwire.TodoJourneyReasonOpenIdle, Target: assistantwire.TodoJourneyTargetPlan}
	if _, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 0,
		conversationTopicProgressTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{topic}); err != nil {
		t.Fatal(err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 1 {
		t.Fatalf("current linked generation is not reportable: %+v", rows)
	}
	reopened := at.Add(2 * time.Hour).UTC().Truncate(time.Microsecond)
	if _, err := d.pool.Exec(ctx, `UPDATE todos SET reopened_at=$2 WHERE id=$1`, "todo-progress", reopened); err != nil {
		t.Fatal(err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 0 {
		t.Fatalf("old generation survived reopen without an organizer call: %+v", rows)
	}
	// A new organizer result for the current generation is independently reportable.
	topic.Progress.ReopenGeneration = reopened.Format(time.RFC3339Nano)
	topic.Progress.Fingerprint = fmt.Sprintf("%064x", 2)
	board := conversationTopicProgressTestBoard(2, "item-2", "fresh")
	board.UpdatedAt = reopened
	if _, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 1, board, []AssistantConversationTopicRow{topic}); err != nil {
		t.Fatal(err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 1 || rows[0].ReopenedAt == nil || !rows[0].ReopenedAt.Equal(reopened) {
		t.Fatalf("current reopen generation was not restored: %+v", rows)
	}
}

func TestAssistantConversationTopicProgressRealPostgresLegacyOwnerWriterFence(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	if _, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 0,
		conversationTopicProgressTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{
			conversationTopicTestProgress(conversationTopicTestTopic("topic-a"), 1, "Pending before an old-manager edit."),
		}); err != nil {
		t.Fatal(err)
	}
	// Simulate an N-1 manager: it knows neither the sidecar nor the new Go invalidation call.
	if _, err := d.pool.Exec(ctx, `UPDATE assistant_conversation_topics SET user_override=true
		WHERE logical_conversation_id=$1 AND id=$2`, key.LogicalConversationID, "topic-a"); err != nil {
		t.Fatal(err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 0 {
		t.Fatalf("old-manager owner edit left a briefing claim: %+v", rows)
	}
	var count int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM assistant_conversation_topic_progress`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("database owner fence left sidecar rows: count=%d err=%v", count, err)
	}
}

func TestAssistantConversationTopicProgressRealPostgresFeedAcknowledgementIsAtomic(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	fingerprint := fmt.Sprintf("%064x", 1)
	if _, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 0,
		conversationTopicProgressTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{
			conversationTopicTestProgress(conversationTopicTestTopic("topic-a"), 1, "Atomic briefing delta."),
		}); err != nil {
		t.Fatal(err)
	}
	feed := FeedRow{ID: "feed-topic-progress-atomic", Conversation: key.LogicalConversationID, At: conversationTopicDBAt,
		Kind: "brief", Ref: "morning", Body: []byte(`{"topic_progress":[]}`)}
	bad := []AssistantConversationTopicProgressBriefRef{{LogicalConversationID: key.LogicalConversationID, TopicID: "topic-a", Fingerprint: "bad"}}
	if err := d.AppendFeedWithTopicProgress(ctx, feed, bad, conversationTopicDBAt); err == nil {
		t.Fatal("invalid acknowledgement unexpectedly committed")
	}
	if item, err := d.FeedItem(ctx, feed.ID); err != nil || item != nil {
		t.Fatalf("failed acknowledgement left a feed row: %+v, %v", item, err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 1 {
		t.Fatalf("failed atomic write consumed pending progress: %+v", rows)
	}
	good := []AssistantConversationTopicProgressBriefRef{{LogicalConversationID: key.LogicalConversationID, TopicID: "topic-a", Fingerprint: fingerprint}}
	if err := d.AppendFeedWithTopicProgress(ctx, feed, good, conversationTopicDBAt); err != nil {
		t.Fatal(err)
	}
	if item, err := d.FeedItem(ctx, feed.ID); err != nil || item == nil {
		t.Fatalf("atomic feed commit missing: %+v, %v", item, err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 0 {
		t.Fatalf("atomic feed commit left the same fingerprint reportable: %+v", rows)
	}
}

func TestAssistantConversationTopicProgressRealPostgresSidecarFailureLogsWithoutBoardFailure(t *testing.T) {
	ctx := context.Background()
	var logs []string
	d, err := Open(ctx, freshDatabase(t), ManagerSet, WithLogf(func(format string, args ...any) {
		logs = append(logs, fmt.Sprintf(format, args...))
	}))
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	key := conversationTopicTestKey()
	if err := d.AdoptConversation(ctx, key.MachineID, key.LogicalConversationID, "segment-one", "claude", "history-one"); err != nil {
		t.Fatal(err)
	}
	if err := d.Transaction(ctx, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `CREATE FUNCTION reject_topic_progress() RETURNS trigger LANGUAGE plpgsql AS $$
			BEGIN RAISE EXCEPTION 'synthetic sidecar failure'; END; $$`); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `CREATE TRIGGER reject_topic_progress BEFORE INSERT ON assistant_conversation_topic_progress
			FOR EACH ROW EXECUTE FUNCTION reject_topic_progress()`)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	created, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 0,
		conversationTopicProgressTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{
			conversationTopicTestProgress(conversationTopicTestTopic("topic-a"), 1, "A valid delta whose sidecar fails."),
		})
	if err != nil || created.Board.Freshness != "fresh" || len(created.Topics) != 1 {
		t.Fatalf("sidecar failure failed the board: %+v, %v", created, err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 0 {
		t.Fatalf("rejected sidecar became reportable: %+v", rows)
	}
	if !strings.Contains(strings.Join(logs, "\n"), "sidecar write failed after board commit") {
		t.Fatalf("best-effort sidecar failure was not logged: %q", logs)
	}
}

func TestAssistantConversationTopicProgressRealPostgresOwnerEditsAndDeletionCascade(t *testing.T) {
	d, ctx := openConversationTopicDB(t), context.Background()
	key := conversationTopicTestKey()
	created, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, 0,
		conversationTopicProgressTestBoard(1, "item-1", "fresh"), []AssistantConversationTopicRow{
			conversationTopicTestProgress(conversationTopicTestTopic("topic-a"), 1, "Pending model progress."),
		})
	if err != nil {
		t.Fatal(err)
	}
	edited := created.Topics[0]
	edited.Title = "Owner correction"
	edited.UpdatedAt = edited.UpdatedAt.Add(time.Second)
	if _, err := d.ApplyAssistantConversationTopicUserPatch(ctx, key, 1, edited); err != nil {
		t.Fatal(err)
	}
	if rows := conversationTopicProgressRows(t, d, key.Space); len(rows) != 0 {
		t.Fatalf("owner action became a briefing claim: %+v", rows)
	}
	var count int
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM assistant_conversation_topic_progress`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("owner edit left pending sidecar: count=%d err=%v", count, err)
	}

	current, err := d.AssistantConversationTopics(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	second := conversationTopicTestTopic("topic-b")
	second.Title = "Independent topic"
	second.SourceItemID = "item-2"
	board := current.Board
	board.CoveredThroughItemID = "item-2"
	board.UpdatedAt = board.UpdatedAt.Add(time.Second)
	if _, err := d.ApplyAssistantConversationTopicsAutomaticWithProgress(ctx, key, current.Board.Version, board, []AssistantConversationTopicRow{
		conversationTopicTestProgress(second, 2, "Independent new progress."),
	}); err != nil {
		t.Fatal(err)
	}
	if err := d.PutConversationDeletion(ctx, key.MachineID, key.LogicalConversationID,
		[]byte(`{"machine_id":"root-machine","session_id":"root-chat","at":"2026-11-30T12:00:00Z"}`)); err != nil {
		t.Fatal(err)
	}
	if err := d.pool.QueryRow(ctx, `SELECT count(*) FROM assistant_conversation_topic_progress`).Scan(&count); err != nil || count != 0 {
		t.Fatalf("conversation deletion left progress rows: count=%d err=%v", count, err)
	}
}
