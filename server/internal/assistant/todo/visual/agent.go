package visual

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/todo/journey"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
)

// AgentTool refreshes the open todo already resolved from the calling Agent's active session. The caller cannot
// select another todo or supply provenance/revision fields; the server derives those from the current assignment.
func AgentTool(ctx context.Context, store any, current any, assigned bool, machine, session string, args json.RawMessage, now time.Time) (string, error) {
	if !assigned {
		return "", errors.New("you are not working on an open todo; no visual was written")
	}
	todo, err := journey.DecodeTodo(current)
	if err != nil {
		return "", err
	}
	var in struct {
		TodoID       string          `json:"todo_id"`
		View         json.RawMessage `json:"view"`
		Summary      string          `json:"summary"`
		ExpectedHash string          `json:"expected_hash"`
	}
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&in); err != nil {
		return "", fmt.Errorf("arguments: %v", err)
	}
	if id := strings.TrimSpace(in.TodoID); id != "" && id != string(todo.ID) {
		return "", errors.New("todo_visual only updates your currently assigned todo")
	}
	st, ok := store.(Store)
	if !ok {
		return "", ErrStoreUnavailable
	}
	conversation := strings.TrimSpace(string(todo.ConversationID))
	if conversation == "" {
		conversation = strings.TrimSpace(todo.Origin)
	}
	if conversation == "" {
		conversation = session
	}
	observed, err := freshnessTimes(ctx, store, todo)
	if err != nil {
		return "", err
	}
	if strings.TrimSpace(in.ExpectedHash) == "" {
		return "", errors.New("call todo_decisions first and pass its exact material_revision as expected_hash")
	}
	out, err := Put(ctx, st, string(todo.ID), Input{View: assistantwire.UIV14ViewJSON(in.View), Summary: in.Summary,
		SourceConversationID: &conversation, GeneratedBy: "agent:" + machine + "/" + session, ExpectedHash: strings.TrimSpace(in.ExpectedHash)}, now, observed...)
	if err != nil {
		return "", err
	}
	return assistantwire.ToolJSON(map[string]any{"todo_id": todo.ID, "stale": out.Stale, "updated_at": out.UpdatedAt})
}

func freshnessTimes(ctx context.Context, store any, todo assistantwire.TodoJourneyTodo) ([]time.Time, error) {
	var out []time.Time
	if todo.ExternalRun != nil {
		out = append(out, todo.ExternalRun.UpdatedAt)
	}
	if todo.PRStatus != nil {
		out = append(out, todo.PRStatus.CheckedAt)
	}
	for _, pr := range todo.OtherPRs {
		out = append(out, pr.CheckedAt)
	}
	signals, ok := store.(interface {
		ListTodoFreshnessSignals(context.Context, string, int) ([]db.TodoFreshnessSignal, error)
	})
	if !ok {
		return out, nil
	}
	rows, err := signals.ListTodoFreshnessSignals(ctx, string(todo.ID), 20)
	if err != nil {
		return nil, err
	}
	for _, row := range rows {
		out = append(out, row.MaterialChangedAt)
	}
	return out, nil
}
