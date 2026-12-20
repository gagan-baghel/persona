package kb

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/aiwire"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestKBWritersDisableThinkingOnWire(t *testing.T) {
	var (
		mu       sync.Mutex
		requests []map[string]any
		replyFn  func() string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode request: %v", err)
		}
		mu.Lock()
		requests = append(requests, body)
		reply := replyFn()
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"model":"m-kb","content":[{"type":"text","text":%q}],"stop_reason":"end_turn","usage":{"input_tokens":20,"output_tokens":30}}`, reply)
	}))
	defer srv.Close()

	client := ai.New(ai.Config{API: "messages", BaseURL: srv.URL, APIKey: "example-key", Model: "m-kb"})
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: store, Model: client, Owner: "Owner"}
	ctx := context.Background()
	now := time.Date(2026, 12, 8, 10, 0, 0, 0, time.UTC)

	assertAllDisabled := func(t *testing.T, label string, before int) {
		t.Helper()
		mu.Lock()
		defer mu.Unlock()
		if len(requests) <= before {
			t.Fatalf("%s: expected at least one model call, got 0", label)
		}
		for i := before; i < len(requests); i++ {
			thinking, _ := requests[i]["thinking"].(map[string]any)
			if thinking == nil || thinking["type"] != "disabled" {
				t.Fatalf("%s call %d: thinking = %#v, want {type: disabled}", label, i-before+1, requests[i]["thinking"])
			}
		}
	}

	// 1. kb.compress (chat)
	t.Run("kb.compress chat", func(t *testing.T) {
		before := len(requests)
		replyFn = func() string {
			return `{"summary":"Weekly planning chat.","one_line":"Weekly planning","importance":"P2","relevance":6,"tags":["planning"],"projects":[],"people":[]}`
		}
		chat := &Chat{
			ID: "lark-c-chat", Source: "lark", SourceID: "c-chat", Name: "Planning", Kind: "group",
			Pending: 1, Created: now.Add(-2 * time.Hour), LastAt: now.Add(-time.Hour),
		}
		if err := store.PutChat(chat); err != nil {
			t.Fatal(err)
		}
		if err := store.AppendMessages(chat, []Line{{At: now.Add(-time.Hour), Sender: "Ada", Text: "Let us finalize the schedule."}}); err != nil {
			t.Fatal(err)
		}
		c, ok := store.Chat("lark-c-chat")
		if !ok {
			t.Fatal("chat missing")
		}
		if err := e.Compress(ctx, c); err != nil {
			t.Fatalf("Compress: %v", err)
		}
		assertAllDisabled(t, "kb.compress chat", before)
	})

	// 2. kb.compress (recording summary)
	t.Run("kb.compress recording summary", func(t *testing.T) {
		before := len(requests)
		replyFn = func() string {
			return `{"title":"Sync","summary":"Short sync.","one_line":"Short sync","importance":"P2","relevance":5,"tags":["sync"],"projects":[]}`
		}
		rec := &recordingwire.Recording{
			ID: "11111111-1111-1111-1111-111111111111", Name: "Sync", Revision: 1,
			StartedAt: now.Add(-time.Hour), Duration: 60, Complete: true, Segments: 1, Chars: 30,
			Kind: recordingwire.RecordingNote,
		}
		if err := store.commitRecording(rec, []kbwire.RecordingSegment{{Start: 0, End: 10, Text: "Discussed rollout schedule."}}); err != nil {
			t.Fatal(err)
		}
		if n := e.SummarizeRecordings(ctx, 1); n != 1 {
			t.Fatalf("SummarizeRecordings = %d, want 1", n)
		}
		assertAllDisabled(t, "kb.compress recording", before)
	})

	// 3. kb.project
	t.Run("kb.project refresh", func(t *testing.T) {
		before := len(requests)
		replyFn = func() string {
			return `{"summary":"Alpha project status.","one_line":"Alpha active","goal":"Ship Alpha","my_role":"Owner","status":"active","importance":"P1","relevance":8,"tags":["alpha"],"keywords":["alpha"]}`
		}
		if err := store.PutProject(&Project{Slug: "alpha", Name: "Alpha", Kind: "short", Status: "active", Dirty: true, Created: now, Updated: now}); err != nil {
			t.Fatal(err)
		}
		if n := e.RefreshProjects(ctx, 1); n != 1 {
			t.Fatalf("RefreshProjects = %d, want 1", n)
		}
		assertAllDisabled(t, "kb.project", before)
	})

	// 4. kb.items
	t.Run("kb.items tag", func(t *testing.T) {
		before := len(requests)
		replyFn = func() string {
			return `{"items":[{"key":"docs/d1","one_line":"Spec doc","importance":"P2","relevance":6,"tags":["spec"],"projects":[]}]}`
		}
		if err := store.PutItem(&Item{Kind: KindDoc, Content: "Body", ID: "d1", Title: "Design Spec", At: now}); err != nil {
			t.Fatal(err)
		}
		if _, err := e.TagItems(ctx, 5); err != nil {
			t.Fatalf("TagItems: %v", err)
		}
		assertAllDisabled(t, "kb.items", before)
	})

	// 5. kb.dedupe
	t.Run("kb.dedupe", func(t *testing.T) {
		before := len(requests)
		replyFn = func() string {
			return `{"same":false,"sure":true,"keep":"A","reason":"different goals"}`
		}
		p1 := &Project{Slug: "beta-1", Name: "Beta", Kind: "short", Status: "active", Chats: []string{"lark-c-chat"}, Created: now, Updated: now}
		p2 := &Project{Slug: "beta-2", Name: "Beta Launch", Kind: "short", Status: "active", Chats: []string{"lark-c-chat"}, Created: now, Updated: now}
		if err := store.PutProject(p1); err != nil {
			t.Fatal(err)
		}
		if err := store.PutProject(p2); err != nil {
			t.Fatal(err)
		}
		if _, _, _, err := e.judgeDuplicate(ctx, dedupeCandidate{a: p1, b: p2, shared: 1}); err != nil {
			t.Fatalf("judgeDuplicate: %v", err)
		}
		assertAllDisabled(t, "kb.dedupe", before)
	})

	// 6. kb.topics distill & merge
	t.Run("kb.topics distill and merge", func(t *testing.T) {
		before := len(requests)
		e.TopicsOn = func() bool { return true }
		replyFn = func() string {
			return `{"points":[{"topic":"Testing","claim":"Run race detector","kind":"practice","evidence":"Weekly planning"}]}`
		}
		if err := store.PutSummary(KindChat, "lark-c-chat", "# Planning\n\nAlways run the race detector."); err != nil {
			t.Fatal(err)
		}
		if n := e.DistillTopics(ctx, 1); n != 1 {
			t.Fatalf("DistillTopics = %d, want 1", n)
		}
		assertAllDisabled(t, "kb.topics distill", before)

		beforeMerge := len(requests)
		if err := store.writeTopic(&Topic{Slug: "testing", Name: "Testing", Dirty: true, Created: now, Updated: now}, topicFile{
			Pending: []TopicPoint{{Kind: "fact", Text: "Always run the race detector", Sources: []TopicSource{{Kind: KindChat, ID: "lark-c-chat"}}, When: "2026-12-08"}},
		}, now); err != nil {
			t.Fatal(err)
		}
		replyFn = func() string {
			return `{"summary":"Testing practices.","one_line":"Testing","importance":"P2","relevance":6,"tags":["testing"],"points":[{"claim":"Run race detector","kind":"fact","keep":["c1"]}]}`
		}
		if n := e.RefreshTopics(ctx, 1); n != 1 {
			t.Fatalf("RefreshTopics = %d, want 1", n)
		}
		assertAllDisabled(t, "kb.topics merge", beforeMerge)
	})
}

type errModel struct{ err error }

func (m errModel) JSONMax(context.Context, string, string, int, any) error { return m.err }

func TestClearStaleCompressBackoff(t *testing.T) {
	store, err := NewStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	e := &Engine{Store: store, Model: errModel{err: fmt.Errorf("cut: %w", aiwire.ErrTruncated)}}
	now := time.Now().UTC()

	seed := func(id string, c *Chat) {
		t.Helper()
		c.ID = id
		c.Source = "lark"
		c.SourceID = id
		c.Name = id
		c.Kind = "group"
		c.Created = now.Add(-4 * time.Hour)
		c.LastAt = now.Add(-time.Hour)
		if err := store.PutChat(c); err != nil {
			t.Fatal(err)
		}
	}

	// Pre-deploy backed-off chat (rev 0, 2h40m retry wait).
	seed("pre-deploy", &Chat{
		Pending:          10,
		CompressFailures: 5,
		CompressRetryAt:  now.Add(160 * time.Minute),
	})
	// Post-deploy truncation-caused backoff (rev 1, reason "truncated").
	seed("post-truncated", &Chat{
		Pending:            4,
		CompressFailures:   2,
		CompressRetryAt:    now.Add(20 * time.Minute),
		CompressFailReason: compressFailTruncated,
		CompressBackoffRev: compressBackoffRev,
	})
	// Post-deploy non-truncation backoff (rev 1, empty reason): must be preserved.
	seed("post-other", &Chat{
		Pending:            4,
		CompressFailures:   2,
		CompressRetryAt:    now.Add(20 * time.Minute),
		CompressBackoffRev: compressBackoffRev,
	})
	// Already settled chat (Pending == 0): untouched.
	seed("settled", &Chat{
		Pending:          0,
		CompressFailures: 3,
		CompressRetryAt:  now.Add(40 * time.Minute),
	})

	if due := e.DueForCompression(now); len(due) != 0 {
		t.Fatalf("before clear: expected 0 due chats, got %d", len(due))
	}
	if n := e.ClearStaleCompressBackoff(); n != 2 {
		t.Fatalf("ClearStaleCompressBackoff = %d, want 2", n)
	}

	// Second call is a no-op because rev was updated and truncation reason cleared.
	if n := e.ClearStaleCompressBackoff(); n != 0 {
		t.Fatalf("second ClearStaleCompressBackoff = %d, want 0", n)
	}

	pre, _ := store.Chat("pre-deploy")
	if pre.CompressFailures != 0 || !pre.CompressRetryAt.IsZero() || pre.CompressBackoffRev != compressBackoffRev {
		t.Fatalf("pre-deploy after clear = %+v", pre)
	}
	trunc, _ := store.Chat("post-truncated")
	if trunc.CompressFailures != 0 || !trunc.CompressRetryAt.IsZero() || trunc.CompressFailReason != "" {
		t.Fatalf("post-truncated after clear = %+v", trunc)
	}
	other, _ := store.Chat("post-other")
	if other.CompressFailures != 2 || other.CompressRetryAt.IsZero() {
		t.Fatalf("post-other should keep backoff, got %+v", other)
	}

	due := e.DueForCompression(now)
	if len(due) != 2 {
		t.Fatalf("after clear: due = %d, want 2", len(due))
	}

	// Verify compressFailed records CompressFailReason="truncated" on ErrTruncated and clears it on other errors.
	if err := e.compressFailed(context.Background(), pre, compressWindow{}, fmt.Errorf("wrap: %w", aiwire.ErrTruncated)); !errors.Is(err, aiwire.ErrTruncated) {
		t.Fatalf("compressFailed truncated err = %v", err)
	}
	pre, _ = store.Chat("pre-deploy")
	if pre.CompressFailReason != compressFailTruncated || pre.CompressBackoffRev != compressBackoffRev || pre.CompressFailures != 1 {
		t.Fatalf("after truncated failure: %+v", pre)
	}
	if err := e.compressFailed(context.Background(), pre, compressWindow{}, errors.New("generic bad json")); err == nil {
		t.Fatal("expected error")
	}
	pre, _ = store.Chat("pre-deploy")
	if pre.CompressFailReason != "" || pre.CompressFailures != 2 {
		t.Fatalf("after non-truncated failure: %+v", pre)
	}
}
