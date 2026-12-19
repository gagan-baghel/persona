package kb

import (
	"os"
	"strings"
	"testing"
)

func TestCommunicationStyleDreamReceiptAndUndoRecovery(t *testing.T) {
	e := editEngine(t)
	const id = "example-person"
	const style = "Short updates with a clear next step"
	if err := e.Store.PutPerson(&Person{ID: id, Name: "Example"}); err != nil {
		t.Fatal(err)
	}
	revision, err := e.CommunicationStyleDreamRevision(KindPerson, id, "")
	if err != nil {
		t.Fatal(err)
	}
	// Let meta.json commit, but interrupt the derived summary write.
	summary := e.Store.Path(KindPerson, id, "summary.md")
	if err := os.Mkdir(summary, 0o700); err != nil {
		t.Fatal(err)
	}
	if state, err := e.ApplyCommunicationStyleDream(KindPerson, id, "run-a", revision, "", style); state != CommunicationStyleDreamApplied || err == nil {
		t.Fatalf("metadata commit without summary = (%v, %v)", state, err)
	}
	if err := os.Remove(summary); err != nil {
		t.Fatal(err)
	}
	state, err := e.CommunicationStyleDreamReceipt(KindPerson, id, "run-a")
	checkStyleDreamState(t, state, err, CommunicationStyleDreamApplied)
	if !strings.Contains(e.Store.Summary(KindPerson, id), style) {
		t.Fatal("receipt replay did not restore the derived summary")
	}
	state, err = e.ApplyCommunicationStyleDream(KindPerson, id, "run-a", revision, "", style)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamApplied)
	state, err = e.ApplyCommunicationStyleDream(KindPerson, id, "run-a", revision, "", "Different content")
	checkStyleDreamState(t, state, err, CommunicationStyleDreamConflict)
	detail, err := e.Get(KindPerson, id, 0)
	if err != nil || strings.Contains(string(detail.Meta), styleDreamReceiptKey) || strings.Contains(string(detail.Meta), styleDreamRevisionKey) {
		t.Fatalf("internal operation metadata leaked from KB detail: %v", err)
	}
	state, err = e.UndoCommunicationStyleDream(KindPerson, id, "run-a", "", style)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	state, err = e.UndoCommunicationStyleDream(KindPerson, id, "run-a", "", style)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	state, err = e.ApplyCommunicationStyleDream(KindPerson, id, "run-a", revision, "", style)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	p, ok := e.Store.Person(id)
	if !ok || p.CommunicationStyle != "" || strings.Contains(e.Store.Summary(KindPerson, id), style) {
		t.Fatalf("undo failed to restore absent style across both files: %+v", p)
	}
}

func TestCommunicationStyleDreamUndoRejectsOnlyConflictingStyleChanges(t *testing.T) {
	e := editEngine(t)
	const id = "example-chat"
	const original = "Use a friendly greeting"
	const learned = "Start with the decision"
	if err := e.Store.PutChat(&Chat{ID: id, Name: "Example", CommunicationStyle: original}); err != nil {
		t.Fatal(err)
	}
	apply := func(opID string) {
		t.Helper()
		revision, err := e.CommunicationStyleDreamRevision(KindChat, id, original)
		if err != nil {
			t.Fatal(err)
		}
		state, err := e.ApplyCommunicationStyleDream(KindChat, id, opID, revision, original, learned)
		checkStyleDreamState(t, state, err, CommunicationStyleDreamApplied)
	}
	apply("run-a")
	if _, _, err := e.Store.editChatAs(id, false, func(c *Chat) { c.Name = "Updated title" }); err != nil {
		t.Fatal(err)
	}
	state, err := e.UndoCommunicationStyleDream(KindChat, id, "run-a", original, learned)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	c, _ := e.Store.Chat(id)
	if c.Name != "Updated title" || c.CommunicationStyle != original {
		t.Fatalf("style rollback overwrote other metadata or restored the wrong value: %+v", c)
	}

	apply("run-b")
	if _, err := e.ApplyCommunicationStyle(KindChat, id, learned, "Use a brief introduction"); err != nil {
		t.Fatal(err)
	}
	if _, err := e.ApplyCommunicationStyle(KindChat, id, "Use a brief introduction", learned); err != nil {
		t.Fatal(err)
	}
	state, err = e.CommunicationStyleDreamReceipt(KindChat, id, "run-b")
	checkStyleDreamState(t, state, err, CommunicationStyleDreamApplied)
	state, err = e.UndoCommunicationStyleDream(KindChat, id, "run-b", original, learned)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamConflict)
	c, _ = e.Store.Chat(id)
	if c.CommunicationStyle != learned {
		t.Fatalf("undo overwrote a later style edit: %q", c.CommunicationStyle)
	}
}

func TestCommunicationStyleDreamRecoversOlderUndoAfterNewerRun(t *testing.T) {
	e := editEngine(t)
	const id = "example-person"
	const original = "Use a friendly greeting"
	const first = "Start with the decision"
	const newer = "Summarize action items in bullets"
	if err := e.Store.PutPerson(&Person{ID: id, Name: "Example", CommunicationStyle: original}); err != nil {
		t.Fatal(err)
	}
	apply := func(opID, style string) string {
		t.Helper()
		revision, err := e.CommunicationStyleDreamRevision(KindPerson, id, original)
		if err != nil {
			t.Fatal(err)
		}
		state, err := e.ApplyCommunicationStyleDream(KindPerson, id, opID, revision, original, style)
		checkStyleDreamState(t, state, err, CommunicationStyleDreamApplied)
		return revision
	}
	firstRevision := apply("run-a", first)
	// The first undo reached KB, but the manager did not keep its reply before another run updated the same person.
	state, err := e.UndoCommunicationStyleDream(KindPerson, id, "run-a", original, first)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	apply("run-b", newer)
	reopened, err := NewStore(e.Store.Dir)
	if err != nil {
		t.Fatal(err)
	}
	e.Store = reopened

	metaPath := e.Store.Path(KindPerson, id, "meta.json")
	beforeRetry, err := os.ReadFile(metaPath)
	if err != nil {
		t.Fatal(err)
	}
	summary := e.Store.Summary(KindPerson, id)
	state, err = e.UndoCommunicationStyleDream(KindPerson, id, "run-a", original, first)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	state, err = e.CommunicationStyleDreamReceipt(KindPerson, id, "run-a")
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	state, err = e.ApplyCommunicationStyleDream(KindPerson, id, "run-a", firstRevision, original, first)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamUndone)
	state, err = e.UndoCommunicationStyleDream(KindPerson, id, "run-a", original, newer)
	checkStyleDreamState(t, state, err, CommunicationStyleDreamConflict)
	state, err = e.CommunicationStyleDreamReceipt(KindPerson, id, "run-b")
	checkStyleDreamState(t, state, err, CommunicationStyleDreamApplied)
	meta, err := os.ReadFile(metaPath)
	p, ok := e.Store.Person(id)
	if err != nil || string(meta) != string(beforeRetry) || !ok || p.CommunicationStyle != newer ||
		!strings.Contains(summary, newer) || e.Store.Summary(KindPerson, id) != summary {
		t.Fatalf("an older retry changed the newer style or its summary: %+v (%v)", p, err)
	}
}

func checkStyleDreamState(t *testing.T, got CommunicationStyleDreamState, err error, want CommunicationStyleDreamState) {
	t.Helper()
	if got != want || err != nil {
		t.Fatalf("style dream receipt = (%v, %v), want (%v, nil)", got, err, want)
	}
}
