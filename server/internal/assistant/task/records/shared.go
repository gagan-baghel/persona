package records

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Copies of the root's helpers the record tools share with the other task tools, each under its root name and naming
// the root file it copies: the root keeps its own for the tools that stay there.

// taskToolTarget is the task a tool's arguments name (task_tools.go).
type taskToolTarget struct {
	ID assistantwire.TaskID `json:"id"`
}

// decodeTaskToolArgs reads a tool's arguments into input, refusing a field input does not have (task_tools.go).
func decodeTaskToolArgs(args json.RawMessage, input any) error {
	dec := json.NewDecoder(bytes.NewReader(args))
	dec.DisallowUnknownFields()
	if err := dec.Decode(input); err != nil {
		return fmt.Errorf("arguments: %w", err)
	}
	return nil
}

// taskToolJSON is a tool's reply: result as JSON, or err (task_tools.go).
func taskToolJSON(result any, err error) (string, error) {
	if err != nil {
		return "", err
	}
	raw, err := json.Marshal(result)
	return string(raw), err
}

// nonNilSlice is s, or an empty list for none, so a reply lists none as [] (todo_context_handoff.go).
func nonNilSlice[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

// The modes task_external_run's link and update actions write an external run in (todo_external_run.go).
const (
	externalRunLink   = "link"
	externalRunUpdate = "update"
)
