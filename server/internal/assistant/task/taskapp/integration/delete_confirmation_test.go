package integration_test

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/proto"
)

type deleteApprovalHub struct {
	inboxHub
	cards chan []proto.Interaction
}

func (h deleteApprovalHub) Snapshot(_ context.Context, s assistant.Snapshot) (assistant.SnapshotResult, error) {
	if len(s.Interactions) > 0 {
		select {
		case h.cards <- s.Interactions:
		default:
		}
	}
	return assistant.SnapshotResult{}, nil
}

func TestTodoDeleteConfirmation(t *testing.T) {
	for _, tool := range []string{"todo_delete", "task_delete"} {
		for _, outcome := range []string{"approve", "decline", "chat", "expire", "missing", "single", "duplicate"} {
			t.Run(tool+"/"+outcome, func(t *testing.T) { testDeleteConfirmation(t, tool, outcome) })
		}
	}
}

func testDeleteConfirmation(t *testing.T, tool, outcome string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	hub := deleteApprovalHub{cards: make(chan []proto.Interaction, 16)}
	store := &platformtest.MemStore{}
	if err := store.PutSetting(ctx, "assistant", map[string]any{"tasks_kernel": tool == "task_delete"}); err != nil {
		t.Fatal(err)
	}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }})
	create := func(title string) string {
		t.Helper()
		return request[struct{ Todo assistant.Todo }](t, s, "POST", "/api/v1/todos", "full", map[string]string{"title": title}, 200).Todo.ID
	}
	first, second := create("Clean the desk"), create("Return books")
	args := fmt.Sprintf(`{"ids":[%q,%q,%q]}`, first, second, first)
	single := outcome == "single" || outcome == "duplicate"
	switch outcome {
	case "single":
		args = fmt.Sprintf(`{"id":%q}`, " "+first+" ")
	case "duplicate":
		args = fmt.Sprintf(`{"ids":[%q,%q]}`, first, first)
	case "missing":
		args = fmt.Sprintf(`{"ids":[%q,"todo_missing"]}`, first)
	}
	const machine, session = "hub", "conv1"
	done := make(chan proto.ToolResult, 1)
	go func() {
		done <- s.Tool(ctx, assistant.ToolCall{MachineID: machine, SessionID: session, Name: tool, Arguments: json.RawMessage(args)})
	}()
	var cardID string
	if outcome == "missing" {
		select {
		case cards := <-hub.cards:
			t.Fatalf("missing ID raised a card: %+v", cards)
		case result := <-done:
			if !result.IsError || len(result.Content) == 0 || !strings.Contains(result.Content[0].Text, "todo_missing") {
				t.Fatalf("missing ID result: %+v", result)
			}
		case <-ctx.Done():
			t.Fatal("missing ID did not return")
		}
	} else {
		var card proto.Interaction
		select {
		case cards := <-hub.cards:
			if len(cards) != 1 {
				t.Fatalf("got %d cards, want one", len(cards))
			}
			card = cards[0]
		case result := <-done:
			t.Fatalf("tool returned before confirmation: %+v", result)
		case <-ctx.Done():
			t.Fatal("no confirmation arrived")
		}
		cardID = card.ID
		if card.Kind != proto.IxPermission || card.ToolName != "todo_delete" || card.DecisionClass != proto.DecisionIrreversible {
			t.Fatalf("wrong confirmation: %+v", card)
		}
		if single {
			if card.Summary != "Delete the to-do “Clean the desk”" {
				t.Fatalf("single summary changed: %q", card.Summary)
			}
		} else if !strings.Contains(card.Summary, "2 to-dos") || !strings.Contains(card.Summary, "Clean the desk") || !strings.Contains(card.Summary, "Return books") {
			t.Fatalf("batch summary: %q", card.Summary)
		}
		if outcome == "chat" {
			s.UserSpoke(ctx, assistant.SessionRef{MachineID: machine, SessionID: session})
		} else {
			allow := outcome == "approve" || single
			answer := proto.Resolution{Allow: &allow}
			if outcome == "expire" {
				answer = proto.Resolution{Dismiss: true, Reason: proto.DismissedExpired}
			}
			raw, _ := json.Marshal(answer)
			if _, err := s.Action(ctx, assistant.Action{Op: "answer", InteractionID: card.ID, Answer: raw}); err != nil {
				t.Fatal(err)
			}
		}
		select {
		case result := <-done:
			if result.IsError || len(result.Content) == 0 {
				t.Fatalf("tool result: %+v", result)
			}
			if single && result.Content[0].Text != fmt.Sprintf("Deleted %s %q.", first, "Clean the desk") {
				t.Fatalf("single result changed: %+v", result)
			}
			if text := result.Content[0].Text; outcome == "approve" &&
				(!strings.Contains(text, "Deleted 2 of 2 to-dos") || !strings.Contains(text, first) || !strings.Contains(text, second)) {
				t.Fatalf("batch result: %q", text)
			}
		case <-ctx.Done():
			t.Fatal("the tool did not return after one card")
		}
	}
	for len(hub.cards) > 0 {
		for _, card := range <-hub.cards {
			if card.ID != cardID {
				t.Fatalf("unexpected confirmation: %+v", card)
			}
		}
	}
	listed := request[struct{ Todos []assistant.Todo }](t, s, "GET", "/api/v1/todos", "full", nil, 200)
	remaining := make(map[string]bool)
	for _, todo := range listed.Todos {
		remaining[todo.ID] = true
	}
	if remaining[first] != (outcome != "approve" && !single) || remaining[second] != (outcome != "approve") {
		t.Fatalf("unexpected remaining to-dos: %v", remaining)
	}
}
