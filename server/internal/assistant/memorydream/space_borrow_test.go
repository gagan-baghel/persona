package memorydream

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/spaceborrow"
	"github.com/nwverse/persona/server/internal/proto"
)

// borrowDreamHost records what the dreaming model is given.
type borrowDreamHost struct {
	preferencesTestHost
	inputs []string
}

func (h *borrowDreamHost) Generate(_ context.Context, input string) (string, error) {
	h.generated++
	h.inputs = append(h.inputs, input)
	return "", nil
}

// A turn that holds a private space's one-time borrow is never distilled: not the owner's question that led to it,
// not the borrowed text, not the reply, not a scheduled turn before the owner's next message (#29609).
func TestMemoryDreamSkipsABorrowTurn(t *testing.T) {
	const word = "hypertension-reading-162"
	store := make(preferencesTestStore)
	if err := store.PutSetting(t.Context(), ProgressKey, Progress{Machine: "server", Session: "main-dream-borrow",
		History: "h", CheckedAt: time.Now().UTC().Add(-25 * time.Hour)}); err != nil {
		t.Fatal(err)
	}
	h := &borrowDreamHost{preferencesTestHost: preferencesTestHost{page: Page{History: "h", Items: []proto.Item{
		{Seq: 1, Role: "user", Kind: proto.KindText, Text: "I prefer tea in the morning."},
		{Seq: 2, Role: "assistant", Kind: proto.KindText, Text: "Noted."},
		{Seq: 3, Role: "user", Kind: proto.KindText, Text: "what did my health notes say about " + word + "?"},
		{Seq: 4, Role: "assistant", Kind: proto.KindToolUse, ToolUseID: "t1", ToolName: "conversation_read"},
		{Seq: 5, Role: "user", Kind: proto.KindToolResult, ToolUseID: "t1", Text: spaceborrow.Envelope("b1", "health", 2, word)},
		{Seq: 6, Role: "assistant", Kind: proto.KindText, Text: "They mention " + word + "."},
		{Seq: 7, Role: "user", Kind: proto.KindText, Text: "I always want short answers."},
	}}}}
	PreferencesOn(store, h).Run(t.Context(), "server", "main-dream-borrow", "/home/example", "default")
	if len(h.inputs) != 1 {
		t.Fatalf("model calls = %d, want 1", len(h.inputs))
	}
	in := h.inputs[0]
	if strings.Contains(in, word) || strings.Contains(in, "health notes") {
		t.Fatalf("the borrow turn reached the dreaming model:\n%s", in)
	}
	if !strings.Contains(in, "prefer tea") || !strings.Contains(in, "short answers") {
		t.Fatalf("the other turns are missing:\n%s", in)
	}
	if got := readPreferenceProgress(t, store); got.Seq != 7 {
		t.Fatalf("checkpoint = %d, want 7 (past the skipped turn)", got.Seq)
	}
}
