package kb

import (
	"testing"
	"time"
)

// What the organize lane waits on: the user's hand on a topics (topic_user_edit.go).

// The user's hand on a topic is noted for a PUT or kb_update on it; not for what the pipeline or an extension writes,
// nor for their answers to an organizing batch.
func TestTopicEditedByUserAt(t *testing.T) {
	e := organizeFixture(t) // its own setup sets a parent as the user: noted at the real time
	fixture := e.TopicEditedByUserAt()
	if fixture.IsZero() {
		t.Fatal("the user's own parent edit was not noted")
	}
	at := time.Date(2026, 3, 2, 9, 0, 0, 0, time.UTC)
	e.SetClock(func() time.Time { return at })
	organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{MovePoints: []TopicMove{{IDs: []TopicPointID{"p5"}, To: []string{"Soil"}}}}}, PipelineWriter, true)
	if _, err := e.ApplyExtension("topics", "beds", Update{Note: "from an extension"}, ExtensionWrite{Extension: "tidy"}); err != nil {
		t.Fatalf("extension write: %v", err)
	}
	if got := e.TopicEditedByUserAt(); !got.Equal(fixture) {
		t.Fatalf("the pipeline's or an extension's write was taken for the user's: %v, was %v", got, fixture)
	}
	if _, err := e.Apply(KindTopic, "beds", Update{Note: "by hand"}); err != nil {
		t.Fatal(err)
	}
	if got := e.TopicEditedByUserAt(); !got.Equal(at) {
		t.Fatalf("a hand edit noted at %v, want %v", got, at)
	}
	// Their answers to an organizing batch are the interface's own, and not noted; nor is the pipeline's undo.
	later := at.Add(time.Hour)
	pend := organize(t, e, "compost", TopicOrganize{Pending: true, TopicEdits: TopicEdits{Parent: strPtr("garden")}, Why: "group it"}, ExtensionWriter("tidy"), true)
	if pend.Batch == "" {
		t.Fatalf("no pending batch: %+v", pend)
	}
	if _, err := e.RejectTopicBatch("compost", pend.Batch, later); err != nil {
		t.Fatalf("reject: %v", err)
	}
	applied := organize(t, e, "beds", TopicOrganize{TopicEdits: TopicEdits{FoldPath: []TopicFold{{Path: []string{"Soil", "Mixing"}}}}}, PipelineWriter, true)
	if _, err := e.UndoTopicBatch("beds", applied.Batch, UserWriter, later.Add(time.Hour)); err != nil {
		t.Fatalf("undo by the user: %v", err)
	}
	if got := e.TopicEditedByUserAt(); !got.Equal(at) {
		t.Fatalf("an answer to a batch was taken for a hand edit: %v, was %v", got, at)
	}
	if _, err := e.Apply(KindTopic, "beds", Update{Note: "again"}); err != nil {
		t.Fatal(err)
	}
	if got := e.TopicEditedByUserAt(); !got.Equal(at) { // the engine's clock is still at
		t.Fatalf("second hand edit noted at %v", got)
	}
	e.SetClock(func() time.Time { return later })
	if _, err := e.Apply(KindTopic, "beds", Update{Note: "much later"}); err != nil {
		t.Fatal(err)
	}
	if got := e.TopicEditedByUserAt(); !got.Equal(later) {
		t.Fatalf("a later hand edit noted at %v, want %v", got, later)
	}
}
