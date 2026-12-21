package summarywriter_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/kbdoc"
	sw "github.com/nwverse/persona/server/extensions/recording/summarywriter"
)

// interceptCommitStore runs onFirstCommit once on the first Commit call to
// simulate a concurrent writer winning the CAS race.
type interceptCommitStore struct {
	*fakeStore
	fired         bool
	onFirstCommit func(ctx context.Context, base *fakeStore) error
}

func (s *interceptCommitStore) Commit(ctx context.Context, c kbdoc.Commit) (kbdoc.CommitReceipt, error) {
	if !s.fired && s.onFirstCommit != nil {
		s.fired = true
		if err := s.onFirstCommit(ctx, s.fakeStore); err != nil {
			return kbdoc.CommitReceipt{}, err
		}
		return kbdoc.CommitReceipt{}, &kbdoc.Error{Code: kbdoc.CodeConflict, Field: "base_revision", Message: "stale"}
	}
	return s.fakeStore.Commit(ctx, c)
}

func TestSetMinutesTodosCASRetryDoesNotOverwriteNewerVersion(t *testing.T) {
	ctx := context.Background()
	base := newFakeStore()
	model := newFakeModel()
	model.setResponse(sw.PurposeMeetingMinutes, validMinutesAnswer)

	const id = "00000000-0000-4000-8000-000000000051"
	seedMeeting(t, base, id, nil)
	seedSvc := newTestService(t, base, model, nil)
	if _, err := seedSvc.WriteMinutes(ctx, 1); err != nil {
		t.Fatalf("seed WriteMinutes: %v", err)
	}

	did := kbdoc.DomainID(id)
	st := &interceptCommitStore{
		fakeStore: base,
		onFirstCommit: func(ctx context.Context, f *fakeStore) error {
			// Concurrent WriteMinutes commits version 2 before SetMinutesTodos lands.
			var v2 map[string]any
			if err := json.Unmarshal(f.partBytes(did, kbdoc.DocMinutes), &v2); err != nil {
				return err
			}
			v2["version"] = float64(2)
			v2["title"] = "Version 2 minutes"
			rawMin, err := json.MarshalIndent(v2, "", "  ")
			if err != nil {
				return err
			}
			meta := f.meta(did)
			meta["minutes_version"] = float64(2)
			rawMeta, err := json.MarshalIndent(meta, "", "  ")
			if err != nil {
				return err
			}
			snap, err := f.ReadSnapshot(ctx, did)
			if err != nil {
				return err
			}
			_, err = f.Commit(ctx, kbdoc.Commit{
				DomainID:     did,
				BaseRevision: snap.Revision,
				Docs: []kbdoc.DocPart{
					{Kind: kbdoc.DocMinutes, Content: append(rawMin, '\n')},
					{Kind: kbdoc.DocMeta, Content: append(rawMeta, '\n')},
				},
			})
			return err
		},
	}

	svc := sw.New(st, model, sw.WithClock(func() time.Time { return fixedNow }))
	if _, err := svc.SetMinutesTodos(ctx, id, 1, map[string]string{"a1": "todo-1"}, nil); !errors.Is(err, sw.ErrMinutesStale) {
		t.Fatalf("SetMinutesTodos err = %v, want ErrMinutesStale", err)
	}

	var stored map[string]any
	if err := json.Unmarshal(base.partBytes(did, kbdoc.DocMinutes), &stored); err != nil {
		t.Fatal(err)
	}
	if got, _ := stored["version"].(float64); got != 2 {
		t.Fatalf("stored minutes version = %v, want 2 (must not be reverted to v1)", stored["version"])
	}
}

func TestSetMinutesTodosCASRetryMergesConcurrentTodoUpdate(t *testing.T) {
	ctx := context.Background()
	base := newFakeStore()
	model := newFakeModel()
	const twoActionsAnswer = `{
  "title": "Export review",
  "where": "",
  "attendees": ["Ada", "Bo"],
  "headline": "Keep export cap and add tests.",
  "conclusions": [{"text": "Keep the 4 MB export cap", "line": 3}],
  "topics": [{
    "title": "Export limit",
    "points": [{"text": "Exports above 4 MB drop items", "line": 2, "who": "Ada"}],
    "decisions": [{"text": "Keep the 4 MB cap in this release", "line": 3}]
  }],
  "points": [{"text": "Exports above 4 MB drop items", "line": 2, "who": "Ada"}],
  "decisions": [{"text": "Keep the 4 MB cap in this release", "line": 3}],
  "actions": [
    {"who": "Bo", "what": "Add regression test", "by": "Friday", "due_date": "2026-11-13", "line": 4},
    {"who": "Ada", "what": "Document export limit", "by": "Friday", "due_date": "2026-11-13", "line": 2}
  ],
  "open": [],
  "debates": []
}`
	model.setResponse(sw.PurposeMeetingMinutes, twoActionsAnswer)

	const id = "00000000-0000-4000-8000-000000000052"
	seedMeeting(t, base, id, nil)
	seedSvc := newTestService(t, base, model, nil)
	if _, err := seedSvc.WriteMinutes(ctx, 1); err != nil {
		t.Fatalf("seed WriteMinutes: %v", err)
	}

	did := kbdoc.DomainID(id)
	st := &interceptCommitStore{
		fakeStore: base,
		onFirstCommit: func(ctx context.Context, f *fakeStore) error {
			// Concurrent writer sets TodoID on a2 before our update to a1 lands.
			var doc map[string]any
			if err := json.Unmarshal(f.partBytes(did, kbdoc.DocMinutes), &doc); err != nil {
				return err
			}
			actions := doc["actions"].([]any)
			actions[1].(map[string]any)["todo_id"] = "todo-a2"
			rawMin, err := json.MarshalIndent(doc, "", "  ")
			if err != nil {
				return err
			}
			meta := f.meta(did)
			rawMeta, err := json.MarshalIndent(meta, "", "  ")
			if err != nil {
				return err
			}
			snap, err := f.ReadSnapshot(ctx, did)
			if err != nil {
				return err
			}
			_, err = f.Commit(ctx, kbdoc.Commit{
				DomainID:     did,
				BaseRevision: snap.Revision,
				Docs: []kbdoc.DocPart{
					{Kind: kbdoc.DocMinutes, Content: append(rawMin, '\n')},
					{Kind: kbdoc.DocMeta, Content: append(rawMeta, '\n')},
				},
			})
			return err
		},
	}

	svc := sw.New(st, model, sw.WithClock(func() time.Time { return fixedNow }))
	doc, err := svc.SetMinutesTodos(ctx, id, 1, map[string]string{"a1": "todo-a1"}, nil)
	if err != nil {
		t.Fatalf("SetMinutesTodos: %v", err)
	}
	if len(doc.Actions) != 2 {
		t.Fatalf("actions len = %d, want 2", len(doc.Actions))
	}
	if doc.Actions[0].TodoID != "todo-a1" || doc.Actions[1].TodoID != "todo-a2" {
		t.Fatalf("actions after CAS retry = %+v, want a1=todo-a1 and a2=todo-a2", doc.Actions)
	}
}
