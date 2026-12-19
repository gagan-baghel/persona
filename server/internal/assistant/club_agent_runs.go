package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/clubagentread"
	"github.com/nwverse/persona/server/internal/assistant/rolepipeline"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

// Personal Agents (the club connector's club_agent_start / club_agent_send) as to-do external runs.
//
// A run handed to a personal Agent is followed on a Persona to-do as its external run (source "club_agent", run_id the
// session_key), so the to-do shows it as working and its supervisor is woken when the Agent replies (the run is done:
// review it) or stops on a confirmation (waiting). The connector's tools keep their arguments: Persona adds two optional
// ones (todo_id, todo_title) to the assistant's copy of the schema and takes them off before the connector sees the
// call. The connector does not push session state, so clubAgentRunLoop reads each followed session's latest turn, and keeps
// reading a finished one for a while in case the Agent answers again (an acknowledgement first, the result later).

const (
	clubAgentStartTool = rolepipeline.StartTool
	clubAgentSendTool  = rolepipeline.SendTool
	clubAgentReadTool  = rolepipeline.ReadTool
	clubAgentRunSource = "club_agent"
	// clubAgentNoTodo as todo_id: do not follow this run on any to-do.
	clubAgentNoTodo = "none"
)

// clubAgentPollEvery is how often followed personal Agent sessions are read; tests shorten it.
var clubAgentPollEvery = 30 * time.Second

func isClubAgentWrite(name string) bool {
	return name == clubAgentStartTool || name == clubAgentSendTool
}

// clubAgentBinding is the optional to-do arguments of one club_agent_start / club_agent_send call.
type clubAgentBinding struct {
	todoID, todoTitle string
}

// takeClubAgentBinding takes todo_id and todo_title off a club write's arguments. Arguments that do not hold them, that
// are no object, or that repeat a field (which the gate refuses as they are) are passed on byte for byte.
func takeClubAgentBinding(name string, args json.RawMessage) (clubAgentBinding, json.RawMessage) {
	if !isClubAgentWrite(name) || len(args) == 0 || connector.HasRepeatedField(args) {
		return clubAgentBinding{}, args
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(args, &fields) != nil || fields == nil {
		return clubAgentBinding{}, args
	}
	rawID, hasID := fields["todo_id"]
	rawTitle, hasTitle := fields["todo_title"]
	if !hasID && !hasTitle {
		return clubAgentBinding{}, args
	}
	var b clubAgentBinding
	_ = json.Unmarshal(rawID, &b.todoID)
	_ = json.Unmarshal(rawTitle, &b.todoTitle)
	b.todoID, b.todoTitle = strings.TrimSpace(b.todoID), strings.TrimSpace(b.todoTitle)
	delete(fields, "todo_id")
	delete(fields, "todo_title")
	out, err := json.Marshal(fields)
	if err != nil {
		return clubAgentBinding{}, args
	}
	return b, out
}

// withClubAgentTodoArgs adds the optional to-do arguments to the club write tools in an assistant's tool list.
func withClubAgentTodoArgs(tools []proto.Tool) []proto.Tool {
	var extra map[string]json.RawMessage
	for i, t := range tools {
		if !isClubAgentWrite(t.Name) {
			continue
		}
		var schema map[string]json.RawMessage
		if json.Unmarshal(t.InputSchema, &schema) != nil || schema == nil {
			continue
		}
		var props map[string]json.RawMessage
		if raw := schema["properties"]; len(raw) > 0 && json.Unmarshal(raw, &props) != nil {
			continue
		}
		if props == nil {
			props = map[string]json.RawMessage{}
		}
		if extra == nil {
			if json.Unmarshal([]byte(prompts.RenderClubAgentTodoProperties()), &extra) != nil {
				return tools
			}
		}
		changed := false
		for k, v := range extra {
			if _, ok := props[k]; !ok {
				props[k], changed = v, true
			}
		}
		if !changed {
			continue
		}
		rawProps, err := json.Marshal(props)
		if err != nil {
			continue
		}
		schema["properties"] = rawProps
		out, err := json.Marshal(schema)
		if err != nil {
			continue
		}
		tools[i].InputSchema = out
	}
	return tools
}

// clubAgentRunOf is the open to-do that follows personal Agent session key.
func (s *Service) clubAgentRunOf(key string) (Todo, bool) {
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	for _, t := range s.todos.todos {
		if t.DoneAt == nil && t.ExternalRun != nil && t.ExternalRun.Source == clubAgentRunSource && string(t.ExternalRun.RunID) == key {
			return copyTodoLocked(t), true
		}
	}
	return Todo{}, false
}

// clubAgentTracked follows a club write that went through on a to-do and returns res with a line saying which. The tool's
// own result is never turned into a failure: a run Persona cannot follow is only logged.
func (s *Service) clubAgentTracked(ctx context.Context, session, name string, args json.RawMessage, b clubAgentBinding, res proto.ToolResult) proto.ToolResult {
	if res.IsError || b.todoID == clubAgentNoTodo || !s.externalRunSupervisionEnabled(ctx) {
		return res
	}
	var a struct {
		SessionKey string `json:"session_key"`
		Title      string `json:"title"`
		Text       string `json:"text"`
	}
	_ = json.Unmarshal(args, &a)
	key := strings.TrimSpace(a.SessionKey)
	if name == clubAgentStartTool {
		key = clubagentread.StartedKey(res)
	}
	if key == "" {
		return res
	}
	if err := s.ensureTodosLoaded(ctx); err != nil {
		s.logf("club agent %s: to-dos: %v", key, err)
		return res
	}
	var todo Todo
	created := false
	switch linked, ok := s.clubAgentRunOf(key); {
	case b.todoID != "":
		t, ok := s.todoNow(b.todoID)
		if !ok || t.DoneAt != nil {
			s.logf("club agent %s: no open to-do %s to follow it on", key, b.todoID)
			return res
		}
		todo = t
	case ok:
		todo = linked
	case name == clubAgentStartTool || b.todoTitle != "":
		title := firstNonEmpty(b.todoTitle, strings.TrimSpace(a.Title), firstLine(a.Text))
		if title == "" {
			return res
		}
		t, err := s.createTodo(ctx, clipRunesTo(title, 120), "", session, "")
		if err != nil {
			s.logf("club agent %s: open a to-do: %v", key, err)
			return res
		}
		todo, created = t, true
	default:
		return res // a send to a session no to-do follows, with no to-do asked for
	}
	s.ensureSupervisor(ctx, todo.ID)
	if err := s.startClubAgentRun(ctx, todo.ID, key); err != nil {
		s.logf("club agent %s: follow on to-do %s: %v", key, todo.ID, err)
		return res
	}
	res.Content = append(append([]proto.Content(nil), res.Content...), proto.Content{Type: "text",
		Text: prompts.RenderClubAgentTracked(prompts.ClubAgentTracked{TodoID: todo.ID, Title: todo.Title, Created: created})})
	return res
}

// startClubAgentRun marks session key running on to-do id: a new stretch of the run. A finished stretch of the same
// session, or another personal Agent session that finished, is unlinked first (a terminal run never moves back); a
// different external run that is still active is left alone.
func (s *Service) startClubAgentRun(ctx context.Context, id, key string) error {
	t, ok := s.todoNow(id)
	if !ok {
		return errors.New("the to-do is gone")
	}
	if cur := t.ExternalRun; cur != nil {
		same := cur.Source == clubAgentRunSource && string(cur.RunID) == key
		switch {
		case same && cur.Status == assistantwire.TodoExternalRunStatusRunning:
			s.clubAgents.Stretch(key, time.Now().UTC())
			return nil
		case externalRunTerminal(cur) && (same || cur.Source == clubAgentRunSource):
			if _, _, err := s.clearTodoExternalRun(ctx, id); err != nil {
				return err
			}
		case !same:
			return errTodoExternalRunLinked
		}
	}
	now := s.nextClubAgentRunAt(id)
	_, _, err := s.putTodoExternalRun(ctx, id, assistantwire.TodoExternalRun{
		Source: clubAgentRunSource, RunID: assistantwire.TodoExternalRunID(key),
		Status: assistantwire.TodoExternalRunStatusRunning, UpdatedAt: now,
	}, externalRunUpsert)
	if err == nil {
		s.clubAgents.Stretch(key, now)
	}
	return err
}

// nextClubAgentRunAt is now, at the store's precision and strictly after the to-do's run's last update.
func (s *Service) nextClubAgentRunAt(id string) time.Time {
	now := time.Now().UTC().Truncate(time.Microsecond)
	if t, ok := s.todoNow(id); ok && t.ExternalRun != nil && !now.After(t.ExternalRun.UpdatedAt) {
		now = t.ExternalRun.UpdatedAt.UTC().Truncate(time.Microsecond).Add(time.Microsecond)
	}
	return now
}

// clubAgentRunLoop reads the followed personal Agent sessions until ctx ends.
func (s *Service) clubAgentRunLoop(ctx context.Context) {
	t := time.NewTicker(clubAgentPollEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			s.pollClubAgentRuns(ctx, time.Now())
			s.pollPersonalStages(ctx)
			s.pollRoleDeliveries(ctx)
		}
	}
}

// pollClubAgentRuns hands the open to-dos that follow a personal Agent run to the follower (clubagentread.Follower).
func (s *Service) pollClubAgentRuns(ctx context.Context, now time.Time) {
	if s.ext == nil || !s.externalRunSupervisionEnabled(ctx) {
		return
	}
	var ids []string
	s.todos.mu.RLock()
	for id, t := range s.todos.todos {
		if t.DoneAt == nil && t.ExternalRun != nil && t.ExternalRun.Source == clubAgentRunSource {
			ids = append(ids, id)
		}
	}
	s.todos.mu.RUnlock()
	s.clubAgents.Poll(ctx, clubAgentHost{s}, ids, now)
}

// clubAgentHost is the Service as the personal Agent follower sees it.
type clubAgentHost struct{ s *Service }

func (h clubAgentHost) Run(id string) (assistantwire.TodoExternalRun, bool) {
	t, ok := h.s.todoNow(id)
	if !ok || t.DoneAt != nil || t.ExternalRun == nil || t.ExternalRun.Source != clubAgentRunSource {
		return assistantwire.TodoExternalRun{}, false
	}
	return *t.ExternalRun, true
}

func (h clubAgentHost) Read(ctx context.Context, key string) (proto.ToolResult, bool) {
	args, _ := json.Marshal(map[string]any{"session_key": key, "turns": 1})
	readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, ok := h.s.ext.CallTool(readCtx, "", "", clubAgentReadTool, args, true)
	return res, ok && !res.IsError
}

func (h clubAgentHost) Put(ctx context.Context, id string, run assistantwire.TodoExternalRun, link bool) error {
	mode := externalRunUpdate
	if link {
		mode = externalRunUpsert
	}
	_, _, err := h.s.putTodoExternalRun(ctx, id, run, mode)
	return err
}

func (h clubAgentHost) Clear(ctx context.Context, id string) error {
	_, _, err := h.s.clearTodoExternalRun(ctx, id)
	return err
}

func (h clubAgentHost) At(id string) time.Time          { return h.s.nextClubAgentRunAt(id) }
func (h clubAgentHost) Summary(reply string) string     { return clipRunesTo(oneLine(reply), 300) }
func (h clubAgentHost) Logf(format string, args ...any) { h.s.logf(format, args...) }
