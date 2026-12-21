package kb

import (
	"context"
	"encoding/json"
	"slices"
	"testing"
	"time"
)

type tagReplyModel struct {
	calls int
	fn    func(ctx context.Context, system, user string, out any) error
}

func (m *tagReplyModel) JSONMax(ctx context.Context, system, user string, _ int, out any) error {
	m.calls++
	return m.fn(ctx, system, user, out)
}

func TestTagItemsOmittedItemStaysUntaggedAndRetries(t *testing.T) {
	ctx := context.Background()
	reply := `{"items":[{"id":"docs/d1","importance":"P1","relevance":85,"tags":["design"],"note":"Design doc"}]}`
	m := &tagReplyModel{fn: func(_ context.Context, _, _ string, out any) error {
		return json.Unmarshal([]byte(reply), out)
	}}
	e := testEngine(t, m)
	if err := e.Store.PutItem(&Item{Kind: KindDoc, Content: "Body", ID: "d1", Title: "Architecture Plan"}); err != nil {
		t.Fatal(err)
	}
	if err := e.Store.PutItem(&Item{Kind: KindDoc, Content: "Body", ID: "d2", Title: "Release Checklist"}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("first TagItems: %v", err)
	}
	if m.calls != 1 {
		t.Fatalf("calls = %d, want 1", m.calls)
	}

	d1, ok := e.Store.Item(KindDoc, "d1")
	if !ok || d1.TaggedAt.IsZero() || d1.Importance != "P1" || d1.Relevance != 85 || !slices.Equal(d1.Tags, []string{"design"}) {
		t.Fatalf("tagged item d1 = %+v (ok=%v)", d1, ok)
	}
	d2, ok := e.Store.Item(KindDoc, "d2")
	if !ok || !d2.TaggedAt.IsZero() || d2.Relevance != 0 || d2.Importance != "" {
		t.Fatalf("omitted item d2 should stay untagged, got %+v (ok=%v)", d2, ok)
	}
	if got := e.retries().items.len(); got != 1 {
		t.Fatalf("waiting retry count = %d, want 1", got)
	}

	// While in retry backoff, an immediate run does not re-call the model.
	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("second TagItems during backoff: %v", err)
	}
	if m.calls != 1 {
		t.Fatalf("calls during backoff = %d, want 1", m.calls)
	}

	// Once backoff expires, the omitted item is retried and receives its real tags and relevance.
	e.retries().items.over()
	reply = `{"items":[{"id":"docs/d2","importance":"P2","relevance":65,"tags":["release"],"note":"Launch steps"}]}`
	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("third TagItems after backoff: %v", err)
	}
	if m.calls != 2 {
		t.Fatalf("calls after retry = %d, want 2", m.calls)
	}
	d2, _ = e.Store.Item(KindDoc, "d2")
	if d2.TaggedAt.IsZero() || d2.Importance != "P2" || d2.Relevance != 65 || !slices.Equal(d2.Tags, []string{"release"}) {
		t.Fatalf("retried item d2 = %+v", d2)
	}
	if got := e.retries().items.len(); got != 0 {
		t.Fatalf("waiting retry count after recovery = %d, want 0", got)
	}
}

func TestTagItemsEmptyReplyDoesNotLockRelevanceZeroAndRetriesOnEdit(t *testing.T) {
	ctx := context.Background()
	reply := `{"items":[]}`
	m := &tagReplyModel{fn: func(_ context.Context, _, _ string, out any) error {
		return json.Unmarshal([]byte(reply), out)
	}}
	e := testEngine(t, m)
	for _, it := range []*Item{
		{Kind: KindDoc, Content: "Body", ID: "d1", Title: "Draft RFC"},
		{Kind: KindDoc, Content: "Body", ID: "d2", Title: "Weekly Notes"},
	} {
		if err := e.Store.PutItem(it); err != nil {
			t.Fatal(err)
		}
	}

	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("first TagItems: %v", err)
	}
	if untagged(e) != 2 || e.retries().items.len() != 2 {
		t.Fatalf("after empty reply: untagged=%d waiting=%d, want 2 and 2", untagged(e), e.retries().items.len())
	}

	// Immediate re-run respects backoff for both omitted items.
	if _, err := e.TagItems(ctx, 5); err != nil || m.calls != 1 {
		t.Fatalf("during backoff: err=%v calls=%d, want nil and 1", err, m.calls)
	}

	// Editing an omitted item bypasses its backoff on the next run.
	d1, _ := e.Store.Item(KindDoc, "d1")
	d1.Title = "Finalized RFC"
	if err := e.Store.PutItem(d1); err != nil {
		t.Fatal(err)
	}
	reply = `{"items":[{"id":"docs/d1","importance":"P1","relevance":75,"tags":["rfc"],"note":"Approved RFC"}]}`
	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("TagItems after edit: %v", err)
	}
	if m.calls != 2 {
		t.Fatalf("calls after edit = %d, want 2", m.calls)
	}
	d1, _ = e.Store.Item(KindDoc, "d1")
	if d1.TaggedAt.IsZero() || d1.Relevance != 75 || d1.Importance != "P1" {
		t.Fatalf("edited item d1 = %+v", d1)
	}
	d2, _ := e.Store.Item(KindDoc, "d2")
	if !d2.TaggedAt.IsZero() {
		t.Fatalf("unedited omitted item d2 should still be untagged, got TaggedAt=%v", d2.TaggedAt)
	}
	if got := e.retries().items.len(); got != 1 {
		t.Fatalf("waiting retry count = %d, want 1 (only d2)", got)
	}
}

func TestTagItemsOmittedDeletedItemIsNotRestoredOrRetried(t *testing.T) {
	e := testEngine(t, nil)
	if err := e.Store.PutItem(&Item{Kind: KindEvent, ID: "e1", Source: "example", Title: "Sync", At: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	e.Model = forgettingConnectorModel{engine: e, answer: `{"items":[]}`}
	e.Index = func(_, _, _ string, _ Tagging, _ string, _ time.Time) {
		t.Error("deleted item must not be indexed")
	}

	if _, err := e.TagItems(context.Background(), 5); err != nil {
		t.Fatalf("TagItems: %v", err)
	}
	if _, exists := e.Store.Item(KindEvent, "e1"); exists {
		t.Fatal("omitted deleted item was restored")
	}
	if got := e.retries().items.len(); got != 0 {
		t.Fatalf("deleted item left in retry set: %d", got)
	}
}

func TestTagItemsTimeoutSkipsTaggedAtAndRecovers(t *testing.T) {
	ctx := context.Background()
	fail := true
	m := &tagReplyModel{fn: func(_ context.Context, _, _ string, out any) error {
		if fail {
			return context.DeadlineExceeded
		}
		return json.Unmarshal([]byte(`{"items":[{"id":"docs/d1","importance":"P1","relevance":90,"tags":["core"],"note":"Critical doc"}]}`), out)
	}}
	e := testEngine(t, m)
	if err := e.Store.PutItem(&Item{Kind: KindDoc, Content: "Body", ID: "d1", Title: "Critical Runbook"}); err != nil {
		t.Fatal(err)
	}

	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("TagItems on timeout: %v", err)
	}
	d1, _ := e.Store.Item(KindDoc, "d1")
	if !d1.TaggedAt.IsZero() || d1.Relevance != 0 {
		t.Fatalf("timed-out item must remain untagged, got %+v", d1)
	}
	if got := e.retries().items.len(); got != 1 {
		t.Fatalf("waiting retry count = %d, want 1", got)
	}

	fail = false
	e.retries().items.over()
	if _, err := e.TagItems(ctx, 5); err != nil {
		t.Fatalf("TagItems after timeout recovery: %v", err)
	}
	d1, _ = e.Store.Item(KindDoc, "d1")
	if d1.TaggedAt.IsZero() || d1.Relevance != 90 || d1.Importance != "P1" {
		t.Fatalf("recovered item d1 = %+v", d1)
	}
	if got := e.retries().items.len(); got != 0 {
		t.Fatalf("waiting retry count after recovery = %d, want 0", got)
	}
}
