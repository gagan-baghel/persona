package assistant

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
)

// Quiet relays folded into one event list every relay, not a cut of the first one, and the folded block stays within
// the FYI budget while expand_event still has every relay in full (#34743).
func TestQuietRelayFoldListsEveryRelay(t *testing.T) {
	ctx := t.Context()
	d, err := db.Open(ctx, newMigratedDatabase(t, db.ManagerSet), db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(d.Close)
	s, _ := newQuietServiceOn(t, d)
	const machine, session = "server", "conv1"
	at := time.Now().Add(-time.Hour)
	titles := []string{"Release lead", "Infra duty", "Test line", "Legacy cleanup", "Search ranking"}
	var queued []relayMsg
	for i, title := range titles {
		queued = append(queued, relayMsg{From: fmt.Sprintf("conv-%d", i), FromTitle: title, Tool: "conversation_send",
			Text: fmt.Sprintf("Ask %d: update the goal page.\n", i) + strings.Repeat("背景细节。", 60) + fmt.Sprintf("\nEnd of relay %d", i),
			At:   at.Add(time.Duration(i) * time.Minute)})
	}
	carry := buildRelayLaterSend(queued, s.location(ctx), answerLanguage(s.hello(ctx).Locale))
	if len(carry.Text) <= eventFYIBytes {
		t.Fatalf("fixture is %d bytes, not over the FYI budget", len(carry.Text))
	}
	folded, err := s.budgetQuietRelays(ctx, machine, session, "once-1", carry)
	if err != nil {
		t.Fatal(err)
	}
	if len(folded) > eventFYIBytes {
		t.Fatalf("folded block is %d bytes, over the %d-byte budget:\n%s", len(folded), eventFYIBytes, folded)
	}
	lines := strings.SplitN(folded, "\n", 3)
	body, ok := strings.CutSuffix(lines[2], "\n</persona-context>")
	if !ok || !strings.HasPrefix(lines[0], "<persona-context ") {
		t.Fatalf("folded block lost its context frame:\n%s", folded)
	}
	var summary struct {
		Excerpt string `json:"excerpt"`
		EventID string `json:"event_id"`
	}
	if err := json.Unmarshal([]byte(body), &summary); err != nil {
		t.Fatalf("folded body is not the event summary: %v\n%s", err, body)
	}
	for i, title := range titles {
		if !strings.Contains(summary.Excerpt, title) || !strings.Contains(summary.Excerpt, fmt.Sprintf("Ask %d:", i)) {
			t.Errorf("excerpt does not show relay %d (%s) and the start of its text:\n%s", i, title, summary.Excerpt)
		}
	}
	if strings.Contains(folded, "End of relay") {
		t.Error("a relay's full text went inline instead of into the event")
	}
	stored, err := d.SystemEventPayloadPage(ctx, machine, session, summary.EventID, 0, len(carry.Text)+1)
	if err != nil || string(stored) != carry.Text {
		t.Fatalf("expand_event would not return every relay in full: %v", err)
	}

	// A relay held back by the sender's wake cap goes in whole, ahead of the folded rest; over the relay budget, or
	// quiet with a wake_by deadline, it folds like the others (#34760).
	fold := func(once string, first relayMsg) string {
		out, err := s.budgetQuietRelays(ctx, machine, session, once, buildRelayLaterSend(append([]relayMsg{first}, queued[1:]...),
			s.location(ctx), answerLanguage(s.hello(ctx).Locale)))
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	held := queued[0]
	held.DeferredWake = true
	if out := fold("once-held", held); strings.Count(out, "End of relay") != 1 || !strings.Contains(out, "End of relay 0") ||
		!strings.Contains(out, "Infra duty") {
		t.Fatalf("the held relay should go in whole and the others fold:\n%s", out)
	}
	deadline := held
	deadline.WakeAt = time.Now().Add(time.Hour)
	held.Text += strings.Repeat("x", eventRelayBytes)
	for i, m := range []relayMsg{held, deadline} {
		if out := fold(fmt.Sprintf("once-fold-%d", i), m); strings.Contains(out, "End of relay") {
			t.Fatalf("an oversized held relay or a wake_by relay should fold:\n%s", out)
		}
	}

	small := buildRelayLaterSend(queued[:1], s.location(ctx), answerLanguage(s.hello(ctx).Locale))
	small.Text = strings.Replace(small.Text, strings.Repeat("背景细节。", 60), "short", 1)
	if inline, err := s.budgetQuietRelays(ctx, machine, session, "once-2", small); err != nil || inline != small.Text {
		t.Fatalf("relays within the budget changed: %v\n%s", err, inline)
	}
}
