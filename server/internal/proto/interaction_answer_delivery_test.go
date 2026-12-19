package proto

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestInteractionAnswerDeliveryLegacyWire(t *testing.T) {
	at := time.Date(2026, 12, 3, 8, 0, 0, 0, time.UTC)
	for _, code := range []string{AnswerQueued, AnswerUnconfirmed, "input_draft", "dialog_open", CodexAnswerGone} {
		t.Run(code, func(t *testing.T) {
			ix := Interaction{ID: "question", SessionID: "session", Kind: IxQuestion, AnswerState: QueueAnswer(at).AfterAttempt(code),
				Questions: []Question{{Question: "Color?", Options: []QuestionOption{{Label: "Blue"}}}}, AnswerWaitReason: "native_unavailable", CanInterruptAnswer: true}
			raw, err := json.Marshal(ix)
			if err != nil {
				t.Fatal(err)
			}
			// An old Web/App decoder still receives the same flat strings, not a new nested status object.
			var legacy struct {
				ID           string     `json:"id"`
				Delivery     string     `json:"answer_delivery"`
				QueuedAt     string     `json:"answer_queued_at"`
				Reason       string     `json:"answer_wait_reason"`
				CanInterrupt bool       `json:"can_interrupt_answer"`
				Questions    []Question `json:"questions"`
			}
			if err := json.Unmarshal(raw, &legacy); err != nil {
				t.Fatal(err)
			}
			if legacy.ID != ix.ID || legacy.Delivery != code || legacy.QueuedAt != at.Format(time.RFC3339Nano) || legacy.Reason != ix.AnswerWaitReason || !legacy.CanInterrupt || len(legacy.Questions) != 1 {
				t.Fatalf("legacy client contract changed: %s", raw)
			}
			var decoded Interaction
			if err := json.Unmarshal(raw, &decoded); err != nil {
				t.Fatal(err)
			}
			if decoded.AnswerState.Code() != code || !decoded.AnswerState.QueuedAt().Equal(at) || decoded.ID != ix.ID || len(decoded.Questions) != 1 {
				t.Fatalf("round trip: %+v", decoded)
			}
		})
	}
}

func TestInteractionAnswerDeliveryReadsOldData(t *testing.T) {
	for _, tc := range []struct {
		name, raw, code string
		dated           bool
	}{
		{"before queued feedback", `{"id":"old","kind":"question"}`, "", false},
		{"legacy queued", `{"id":"old","answer_delivery":"queued"}`, AnswerQueued, false},
		{"legacy null timestamp", `{"id":"old","answer_delivery":"queued","answer_queued_at":null}`, AnswerQueued, false},
		{"published timestamp", `{"id":"old","answer_delivery":"queued","answer_queued_at":"2026-12-03T08:00:00Z"}`, AnswerQueued, true},
		{"unknown future state", `{"id":"old","answer_delivery":"future_state"}`, AnswerUnconfirmed, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			// A reused decode target must not retain delivery or dates from its previous value.
			ix := Interaction{AnswerState: QueueAnswer(time.Now())}
			if err := json.Unmarshal([]byte(tc.raw), &ix); err != nil {
				t.Fatal(err)
			}
			if ix.ID != "old" || ix.AnswerState.Code() != tc.code || ix.AnswerState.QueuedAt().IsZero() == tc.dated {
				t.Fatalf("legacy fallback: %+v", ix.AnswerState)
			}
			raw, err := json.Marshal(ix)
			if err != nil {
				t.Fatal(err)
			}
			if !tc.dated && strings.Contains(string(raw), `"answer_queued_at"`) {
				t.Fatalf("fabricated legacy timestamp: %s", raw)
			}
			if tc.code == "" && strings.Contains(string(raw), `"answer_delivery"`) {
				t.Fatalf("fabricated legacy delivery: %s", raw)
			}
		})
	}
}
