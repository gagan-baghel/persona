package proto

import (
	"encoding/json"
	"testing"
)

func TestUserInputPositionJSONCompatibility(t *testing.T) {
	type oldPosition struct {
		ID  string `json:"id"`
		Seq int    `json:"seq"`
	}
	const oldJSON = `{"id":"input#0","seq":3}`
	var current UserInputPosition
	if err := json.Unmarshal([]byte(oldJSON), &current); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(current)
	if err != nil || string(encoded) != oldJSON {
		t.Fatalf("old position round trip: %s, %v", encoded, err)
	}
	const newJSON = `{"id":"input#0","seq":3,"preview":"Question","answer":"Answer","attachments":2}`
	original := UserInputPosition{ID: "input#0", Seq: 3, Preview: "Question", Answer: "Answer", Attachments: 2}
	encoded, err = json.Marshal(original)
	if err != nil || string(encoded) != newJSON {
		t.Fatalf("new position: %s, %v", encoded, err)
	}
	var old oldPosition
	if err := json.Unmarshal(encoded, &old); err != nil || old != (oldPosition{"input#0", 3}) {
		t.Fatalf("old client read: %+v, %v", old, err)
	}

	highlighted := UserInputPosition{
		ID:      "turn#0",
		Seq:     7,
		Preview: "Ship release",
		Answer:  "Confirmed rollout scope and final checklist.",
		Marks:   MergeHighlightMarks([]string{MarkConclusion}, MarkStarred, MarkNeedsYou, MarkDecision, MarkConclusion),
		Origin:  OriginSupervision,
	}
	const wantHighlighted = `{"id":"turn#0","seq":7,"preview":"Ship release","answer":"Confirmed rollout scope and final checklist.","marks":["needs_you","starred","decision","conclusion"],"origin":"supervision"}`
	encoded, err = json.Marshal(highlighted)
	if err != nil || string(encoded) != wantHighlighted {
		t.Fatalf("highlighted position: %s, %v", encoded, err)
	}
	if err := json.Unmarshal(encoded, &old); err != nil || old != (oldPosition{"turn#0", 7}) {
		t.Fatalf("old client read highlighted: %+v, %v", old, err)
	}
	stripped := highlighted.WithoutExcerpts()
	wantStripped := UserInputPosition{
		ID:     "turn#0",
		Seq:    7,
		Marks:  []string{MarkNeedsYou, MarkStarred, MarkDecision, MarkConclusion},
		Origin: OriginSupervision,
	}
	if !stripped.Equal(wantStripped) {
		t.Fatalf("WithoutExcerpts: got %+v, want %+v", stripped, wantStripped)
	}
}

func TestSanitizeHighlightMarks(t *testing.T) {
	got := SanitizeHighlightMarks([]string{MarkDelivered, MarkConclusion, MarkError, MarkNeedsYou, MarkInterrupted, MarkDecision, MarkStarred, "future_mark", ""})
	want := []string{MarkNeedsYou, MarkStarred, MarkDecision, MarkConclusion, "future_mark"}
	if len(got) != len(want) {
		t.Fatalf("SanitizeHighlightMarks: got %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("SanitizeHighlightMarks[%d]: got %q, want %q (all=%v)", i, got[i], want[i], got)
		}
	}
	if got := SanitizeHighlightMarks([]string{MarkError, MarkInterrupted, MarkDelivered}); len(got) != 0 {
		t.Fatalf("expected nil/empty after stripping only legacy marks, got %v", got)
	}
}

func TestUserInputIndexHighlightsPendingOmitEmpty(t *testing.T) {
	plain, err := json.Marshal(UserInputIndex{Total: 1, Inputs: []UserInputPosition{{ID: "u1#0", Seq: 1}}, History: "h1"})
	if err != nil {
		t.Fatal(err)
	}
	const wantPlain = `{"total":1,"inputs":[{"id":"u1#0","seq":1}],"history":"h1"}`
	if string(plain) != wantPlain {
		t.Fatalf("plain index: got %s, want %s", plain, wantPlain)
	}
	pending, err := json.Marshal(UserInputIndex{Total: 1, Inputs: []UserInputPosition{{ID: "u1#0", Seq: 1}}, History: "h1", HighlightsPending: true})
	if err != nil {
		t.Fatal(err)
	}
	const wantPending = `{"total":1,"inputs":[{"id":"u1#0","seq":1}],"history":"h1","highlights_pending":true}`
	if string(pending) != wantPending {
		t.Fatalf("pending index: got %s, want %s", pending, wantPending)
	}
}
