package records

import (
	"context"
	"encoding/json"
	"errors"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/freshness"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

// GatesTool runs task_gates for conversation self on machine: it lists the task's gates, or, once the owner allows
// the change, adds one, removes one or marks one satisfied.
func (c *Component) GatesTool(ctx context.Context, machine, self string, args json.RawMessage) (string, error) {
	var in struct {
		taskToolTarget
		Action string                      `json:"action"`
		GateID assistantwire.TodoBlockerID `json:"gate_id"`
		assistantwire.TaskGateInput
	}
	if err := decodeTaskToolArgs(args, &in, "id*, action*, gate_id, kind, target, condition"); err != nil {
		return "", err
	}
	id, title, closed, err := c.host.ToolTask(ctx, in.ID)
	if err != nil {
		return "", err
	}
	switch in.Action {
	case "list":
		gates, err := c.host.TaskGates(ctx, id)
		return taskToolJSON(assistantwire.TaskGatesReply{Gates: gates}, err)
	case "add":
		if closed {
			return "", db.ErrTodoCompleted
		}
	case "remove", "satisfy":
		if strings.TrimSpace(string(in.GateID)) == "" {
			return "", errors.New("gate_id is required")
		}
	default:
		return "", errors.New("action must be list, add, remove or satisfy")
	}
	if refusal, ok, err := c.host.ConfirmToolWrite(ctx, machine, self, "task_gates", title, args); !ok {
		return refusal, err
	}
	if in.Action == "add" {
		gate, err := c.host.AddTaskGate(ctx, id, in.TaskGateInput)
		if err != nil {
			return "", err
		}
		return taskToolJSON(assistantwire.TaskGateReply{Gate: gate}, nil)
	}
	err = c.host.FinishTaskGate(ctx, id, strings.TrimSpace(string(in.GateID)), in.Action == "satisfy")
	return taskToolJSON(assistantwire.TaskWriteOK{OK: true}, err)
}

// LinksTool runs task_links for conversation self on machine: it lists the task's links (never to a conversation that
// writes to other people), or, once the owner allows the change, adds, updates or removes one.
func (c *Component) LinksTool(ctx context.Context, machine, self string, args json.RawMessage) (string, error) {
	var in struct {
		taskToolTarget
		Action string                      `json:"action"`
		Link   assistantwire.TaskLinkInput `json:"link"`
	}
	if err := decodeTaskToolArgs(args, &in, "id*, action*, link"); err != nil {
		return "", err
	}
	id, title, _, err := c.host.ToolTask(ctx, in.ID)
	if err != nil {
		return "", err
	}
	switch in.Action {
	case "list":
		if c.host.OutwardCall(ctx) {
			return "", i18n.Err("http-status.forbidden")
		}
		links, err := c.host.TaskLinks(ctx, id)
		return taskToolJSON(assistantwire.TaskLinksReply{Links: links}, err)
	case "add", "update", "remove":
	default:
		return "", errors.New("action must be list, add, update or remove")
	}
	if refusal, ok, err := c.host.ConfirmToolWrite(ctx, machine, self, "task_links", title, args); !ok {
		return refusal, err
	}
	if in.Action == "remove" {
		err := c.host.DeleteTaskLink(ctx, id, string(in.Link.ID))
		return taskToolJSON(assistantwire.TaskWriteOK{OK: true}, err)
	}
	link, err := c.host.SaveTaskLink(ctx, id, in.Link, in.Action == "add")
	return taskToolJSON(assistantwire.TaskLinkReply{Link: link}, err)
}

// DecisionsTool runs task_decisions for conversation self on machine: it lists the task's decisions (the settled ones
// too with all), or, once the owner allows it, records an outcome.
func (c *Component) DecisionsTool(ctx context.Context, machine, self string, args json.RawMessage) (string, error) {
	var in struct {
		taskToolTarget
		Action   string `json:"action"`
		All      bool   `json:"all"`
		Question string `json:"question"`
		Choice   string `json:"choice"`
		Reason   string `json:"reason"`
	}
	if err := decodeTaskToolArgs(args, &in, "id*, action*, all, question, choice, reason"); err != nil {
		return "", err
	}
	id, title, _, err := c.host.ToolTask(ctx, in.ID)
	if err != nil {
		return "", err
	}
	if err := c.host.DecisionStoreMissing(); err != nil {
		return "", err
	}
	switch in.Action {
	case "list":
		rows, err := c.host.TaskDecisions(ctx, id, in.All)
		return taskToolJSON(map[string]any{"decisions": nonNilSlice(rows)}, err)
	case "record":
	default:
		return "", errors.New("action must be list or record")
	}
	row := c.host.NewTaskDecision(id, in.Question, in.Choice, in.Reason, machine, self)
	if row.Question == "" || row.Choice == "" {
		return "", errors.New("question and choice are required to record an outcome")
	}
	if refusal, ok, err := c.host.ConfirmToolWrite(ctx, machine, self, "task_decisions", title, args); !ok {
		return refusal, err
	}
	inserted, err := c.host.SaveTaskDecision(ctx, row)
	return taskToolJSON(map[string]any{"decision": row, "inserted": inserted}, err)
}

// ExternalRunTool runs task_external_run for conversation self on machine: once the owner allows the change, it links,
// updates or unlinks the task's external run.
func (c *Component) ExternalRunTool(ctx context.Context, machine, self string, args json.RawMessage) (string, error) {
	var in struct {
		taskToolTarget
		Action string                        `json:"action"`
		Run    assistantwire.TaskExternalRun `json:"run"`
	}
	if err := decodeTaskToolArgs(args, &in, "id*, action*, run"); err != nil {
		return "", err
	}
	switch in.Action {
	case externalRunLink, externalRunUpdate, "unlink":
	default:
		return "", errors.New("action must be link, update or unlink")
	}
	id, title, _, err := c.host.ToolTask(ctx, in.ID)
	if err != nil {
		return "", err
	}
	if refusal, ok, err := c.host.ConfirmToolWrite(ctx, machine, self, "task_external_run", title, args); !ok {
		return refusal, err
	}
	var task assistantwire.TaskWritten
	var changed bool
	if in.Action == "unlink" {
		task, changed, err = c.host.ClearTaskExternalRun(ctx, id)
	} else {
		task, changed, err = c.host.PutTaskExternalRun(ctx, id, freshness.TodoExternalRunFromTask(in.Run), in.Action)
	}
	return taskToolJSON(assistantwire.TaskExternalRunReply{Task: task, Changed: changed}, err)
}
