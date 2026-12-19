//go:build !assistant_shard || assistant_conversation

package topics

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type topicModelHost struct {
	Host
	model JSONModel
}

func (h topicModelHost) KnowledgeModel() JSONModel { return h.model }

func TestConversationTopicsModelOverride(t *testing.T) {
	configured, override := &conversationTopicIntegrationModelTP1{}, &conversationTopicIntegrationModelTP1{}
	c := New(topicModelHost{model: configured})
	c.SetJSONModel(override)
	if c.conversationTopicModel() != override {
		t.Fatal("model override was ignored")
	}
	c.SetJSONModel(nil)
	if c.conversationTopicModel() != configured {
		t.Fatal("clearing the override did not restore the knowledge model")
	}
}

func TestConversationTopicsMixedProposalsPreserveSavedTopics(t *testing.T) {
	h := newConversationTopics22454Harness(t)
	saved := conversationTopicRow("saved", "Previously saved topic", "needs_action")
	saved.LogicalConversationID = h.key.LogicalConversationID
	h.store.snap = &db.AssistantConversationTopicSnapshot{
		Board:  db.AssistantConversationTopicBoardRow{Goal: "Existing goal", Version: 1, Freshness: "stale"},
		Topics: []db.AssistantConversationTopicRow{saved},
	}
	h.model.results = []ConversationTopicModelResult{{
		Topics: []ModelTopic{
			{ID: "new", Title: " ", SourceItemID: "m1"},
			{ID: "new", Title: "First valid title", SourceItemID: "m1"},
			{ID: " new ", Title: "Duplicate title", SourceItemID: "m2"},
			{ID: "empty", Title: " ", SourceItemID: "m1"},
			{ID: "invalid", Title: "\x00", SourceItemID: "m1"},
			{ID: "other", Title: "Other valid title", SourceItemID: "m2"},
		},
	}}
	if err := h.s.organizeConversationTopics(t.Context(), h.resolved()); err != nil {
		t.Fatal(err)
	}
	got := h.store.snap
	if got.Board.Freshness != "fresh" || got.Board.CoveredThroughSeq != 2 {
		t.Fatalf("mixed response did not commit the valid updates: %+v", got.Board)
	}
	want := map[string]string{"saved": saved.Title, "new": "First valid title", "other": "Other valid title"}
	if len(got.Topics) != len(want) {
		t.Fatalf("got %d topics, want %d: %+v", len(got.Topics), len(want), got.Topics)
	}
	for _, topic := range got.Topics {
		if want[topic.ID] != topic.Title {
			t.Errorf("topic %q has title %q, want %q", topic.ID, topic.Title, want[topic.ID])
		}
	}
}

func TestConversationTopicsMixedFailuresStopAtSourceRevision(t *testing.T) {
	h := newConversationTopics22454Harness(t)
	now := conversationTopicTestAt
	h.book().Now = func() time.Time { return now }
	badTitle := ConversationTopicModelResult{Topics: []ModelTopic{{ID: "x", Title: " ", SourceItemID: "m2"}}}
	badSource := ConversationTopicModelResult{Topics: []ModelTopic{{ID: "x", Title: "A title", SourceItemID: "m99"}}}
	good := ConversationTopicModelResult{Topics: []ModelTopic{{ID: "new", Title: "Recovered topic", SourceItemID: "m2"}}}
	h.model.results = []ConversationTopicModelResult{{}, badTitle, badSource, {}, badTitle, good}
	h.model.errs = []error{ai.ErrTruncated, nil, nil, ai.ErrUnterminated}
	run := func() {
		t.Helper()
		if err := h.s.organizeConversationTopics(t.Context(), h.resolved()); err != nil {
			t.Fatal(err)
		}
	}
	wantErrors := []assistantwire.ConversationTopicFailure{
		assistantwire.ConversationTopicModelTruncated, assistantwire.ConversationTopicReconcileFailed,
		assistantwire.ConversationTopicInvalidSource, assistantwire.ConversationTopicModelError,
		assistantwire.ConversationTopicReconcileFailed,
	}
	wantDelays := []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 0}
	for i, want := range wantErrors {
		h.capturedDelay = 0
		run()
		if h.model.Calls() != i+1 || h.store.snap.Board.LastError != string(want) {
			t.Fatalf("attempt %d: calls=%d board=%+v, want %q", i+1, h.model.Calls(), h.store.snap.Board, want)
		}
		if h.capturedDelay != wantDelays[i] {
			t.Fatalf("attempt %d: retry delay=%s, want %s", i+1, h.capturedDelay, wantDelays[i])
		}
		now = now.Add(wantDelays[i])
	}
	now = now.Add(24 * time.Hour)
	h.s.applyConversationTopicsItemsSnapshot(t.Context(), h.resolved(), h.store.snap)
	run()
	if calls := h.model.Calls(); calls != len(wantErrors) {
		t.Fatalf("exhausted source revision still calls the model: %d calls", calls)
	}
	h.logical.Revision++
	run()
	if h.model.Calls() != len(wantErrors)+1 || h.store.snap.Board.Freshness != "fresh" || len(h.store.snap.Topics) != 1 {
		t.Fatalf("new source revision did not recover: calls=%d snapshot=%+v", h.model.Calls(), h.store.snap)
	}
	if _, ok := h.book().Backoff[conversationTopicJobKey(h.key)]; ok {
		t.Fatal("successful output left a retry count behind")
	}
}

type conversationTopicRawReply string

func (r conversationTopicRawReply) JSONRequest(_ context.Context, _ ai.Request, out any) error {
	return json.Unmarshal([]byte(r), out)
}

func TestConversationTopicsTruncatedReplyPreservesBoardAndRecovers(t *testing.T) {
	h := newConversationTopics22454Harness(t)
	ctx := t.Context()
	now := conversationTopicTestAt
	h.book().Now = func() time.Time { return now }
	h.model.results = []ConversationTopicModelResult{{
		Goal: "Plan the release", Topics: []ModelTopic{{ID: "saved", Title: "Previously saved topic", SourceItemID: "m1"}},
	}}
	if err := h.s.organizeConversationTopics(ctx, h.resolved()); err != nil {
		t.Fatal(err)
	}
	before := h.store.snap
	if before == nil || len(before.Topics) != 1 || before.Board.CoveredThroughSeq != 2 {
		t.Fatalf("seed board = %+v", before)
	}
	h.runtime.items = append(h.runtime.items, proto.Item{ID: "item-3", Seq: 3, Role: "user", Kind: proto.KindText, Text: "Add release notes"})
	h.s.conversationTopicJSON = conversationTopicRawReply(`{"goal":"Unfinished","topics":[{"title":"Broken response"`)
	if err := h.s.organizeConversationTopics(ctx, h.resolved()); err != nil {
		t.Fatal(err)
	}
	failed := h.store.snap
	if failed.Board.Freshness != "error" || failed.Board.Goal != before.Board.Goal ||
		failed.Board.CoveredThroughSeq != before.Board.CoveredThroughSeq ||
		failed.Board.CoveredThroughItemID != before.Board.CoveredThroughItemID ||
		len(failed.Topics) != 1 || failed.Topics[0].Title != before.Topics[0].Title {
		t.Fatalf("truncation changed the saved content: before=%+v after=%+v", before, failed)
	}

	now = now.Add(30 * time.Second)
	h.s.conversationTopicJSON = conversationTopicRawReply(`{"topics":[
		{"id":"saved","title":17,"source_item_id":"m1"},
		{"id":"new","title":"Write release notes","source_item_id":"m1"}
	],"removed_topic_ids":["saved"]}`)
	if err := h.s.organizeConversationTopics(ctx, h.resolved()); err != nil {
		t.Fatal(err)
	}
	recovered := h.store.snap
	if recovered.Board.Freshness != "fresh" || recovered.Board.LastError != "" ||
		recovered.Board.CoveredThroughSeq != 3 || len(recovered.Topics) != 2 ||
		recovered.Topics[0].Title != before.Topics[0].Title || recovered.Topics[1].Title != "Write release notes" {
		t.Fatalf("valid model output did not recover on the same revision: %+v", recovered)
	}
	if _, ok := h.book().Backoff[conversationTopicJobKey(h.key)]; ok {
		t.Fatal("successful output left a retry count behind")
	}
}
