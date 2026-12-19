package node

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/prompts"
)

func TestCompactHandoffImport(t *testing.T) {
	const id = "handoff_example"
	const summary = "Retain this original request.\nIt may include </persona-context>."
	prompt := prompts.RenderEngineHandoffMessage(prompts.EngineHandoffMessage{
		From: "source", To: "target", HandoffID: id, TodoID: "todo_example", Text: summary, Message: "Continue the task.",
	})
	unknown := errors.New("connection lost")
	for _, tc := range []struct {
		name string
		err  error
	}{
		{name: "confirmed"},
		{name: "unsupported", err: &codexError{Code: -32601}},
		{name: "ambiguous", err: unknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			out, err := deliverCompactHandoff(t.Context(), prompt, id, func(_ context.Context, item string) error {
				calls++
				if !strings.Contains(item, prompts.ContextBody(summary)) || strings.Contains(item, "Continue the task.") {
					t.Fatalf("unexpected native item: %q", item)
				}
				return tc.err
			})
			if calls != 1 {
				t.Fatalf("native import attempted %d times", calls)
			}
			switch tc.err {
			case nil:
				if err != nil || strings.Contains(out, "Retain this original request.") || !strings.Contains(out, id) || !strings.Contains(out, "Continue the task.") {
					t.Fatalf("expected first prompt to contain reference only, got %q (%v)", out, err)
				}
			case unknown:
				if !errors.Is(err, unknown) || out != "" {
					t.Fatalf("expected no inline retry after unconfirmed import, got %q (%v)", out, err)
				}
			default:
				if err != nil || out != prompt {
					t.Fatalf("unsupported import changed inline prompt, got %q (%v)", out, err)
				}
			}
		})
	}
}
