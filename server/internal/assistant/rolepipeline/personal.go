package rolepipeline

import (
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// Connector exposes only the two operations needed to discover and read a stage.
type Connector interface {
	ConnectorTool(name string) bool
	CallTool(ctx context.Context, machine, session, name string, args json.RawMessage, assistant bool) (proto.ToolResult, bool)
}

const (
	StartTool = "club_agent_start"
	SendTool  = "club_agent_send"
	ReadTool  = "club_agent_read"
)
const ListTool = "club_agents_list"

// The connector may surround a JSON response with explanatory text.
func personalJSON(res proto.ToolResult, out any) bool {
	if res.IsError {
		return false
	}
	for _, c := range res.Content {
		if i := strings.IndexByte(c.Text, '{'); i >= 0 && json.NewDecoder(strings.NewReader(c.Text[i:])).Decode(out) == nil {
			return true
		}
	}
	return false
}

// Read only the visible, writable part of the connector's catalog. Never infer
// permission from the role, an old plan or a client-supplied label.
func PersonalAgents(ctx context.Context, ext Connector, session assistantwire.PersonalSessionKey) []assistantwire.RolePersonalAgent {
	if ext == nil || !ext.ConnectorTool(ListTool) || !ext.ConnectorTool(ReadTool) {
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	args := json.RawMessage("{}")
	if session != "" {
		args, _ = json.Marshal(map[string]any{"session_keys": []assistantwire.PersonalSessionKey{session}})
	}
	res, ok := ext.CallTool(ctx, "", "", ListTool, args, true)
	var listing struct {
		Accounts []struct {
			ID                     assistantwire.PersonalAccountID `json:"account_id"`
			Name, Provider, Status string
			Control                string `json:"assistant_control"`
			Start                  bool   `json:"can_start"`
			Sessions               []struct {
				Key   assistantwire.PersonalSessionKey `json:"session_key"`
				Title string
				Send  bool `json:"can_send"`
				Lease *struct {
					Status     string
					Background bool `json:"allow_background"`
					Remaining  int  `json:"remaining_turns"`
				} `json:"follow_lease"`
			}
		}
	}
	if !ok || !personalJSON(res, &listing) {
		return nil
	}
	var agents []assistantwire.RolePersonalAgent
	for _, a := range listing.Accounts {
		if a.ID == "" || a.Status != "active" || (a.Control != "confirm" && a.Control != "follow" && a.Control != "auto") {
			continue
		}
		name := cmp.Or(a.Name, a.Provider)
		if a.Start && session == "" && ext.ConnectorTool(StartTool) {
			agents = append(agents, assistantwire.RolePersonalAgent{AccountID: a.ID, Name: name})
		}
		if !ext.ConnectorTool(SendTool) {
			continue
		}
		for _, c := range a.Sessions {
			if !c.Send || c.Key == "" || session != "" && c.Key != session {
				continue
			}
			bg := a.Control == "follow" && c.Lease != nil && c.Lease.Status == "active" && c.Lease.Background && c.Lease.Remaining > 0
			agents = append(agents, assistantwire.RolePersonalAgent{AccountID: a.ID, SessionKey: c.Key, Name: name + " · " + c.Title, Background: bg})
		}
	}
	return agents
}

func Resolve(ctx context.Context, ext Connector, target *assistantwire.RolePersonalAgent) (*assistantwire.RolePersonalAgent, error) {
	for _, a := range PersonalAgents(ctx, ext, target.SessionKey) {
		if a.AccountID == target.AccountID && a.SessionKey == target.SessionKey {
			return &a, nil
		}
	}
	return nil, fmt.Errorf("%w: this personal Agent is unavailable or cannot receive messages", ErrInvalid)
}

func PersonalStage(p *assistantwire.RolePipeline) bool {
	return p != nil && (p.State == assistantwire.RolePipelineRunning || p.State == assistantwire.RolePipelineStateRework) &&
		p.Current >= 0 && p.Current < len(p.Stages) && p.Stages[p.Current].PersonalAgent != nil
}

// Poll reads one live turn. A nil receipt means no transition; the manager
// persists a change to Waiting separately from any completed receipt.
func Poll(ctx context.Context, ext Connector, p *assistantwire.RolePipeline, now time.Time) *assistantwire.RolePipelineReceipt {
	blocked := func(reason string) *assistantwire.RolePipelineReceipt {
		return &assistantwire.RolePipelineReceipt{StageIndex: p.Current, Kind: assistantwire.RoleReceiptBlocked, Summary: reason}
	}
	if !PersonalStage(p) || p.PersonalTurn == nil || p.PersonalTurn.ID == "" {
		return nil
	}
	turn := p.PersonalTurn
	if turn.SessionKey == "" {
		if now.Sub(turn.StartedAt) > 17*time.Minute {
			return blocked("Unconfirmed personal Agent dispatch; check the conversation before retrying")
		}
		return nil
	}
	if now.Sub(turn.StartedAt) > 24*time.Hour {
		return blocked("No matching personal Agent receipt within 24 hours")
	}
	if ext == nil || !ext.ConnectorTool(ReadTool) {
		return nil
	}
	args, _ := json.Marshal(map[string]any{"session_key": turn.SessionKey, "turns": 2})
	readCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	res, ok := ext.CallTool(readCtx, "", "", ReadTool, args, true)
	var reply struct {
		Key           assistantwire.PersonalSessionKey `json:"session_key"`
		State, Status string
		Messages      []struct {
			Role, Text string
			Truncated  bool
		}
	}
	if !ok || !personalJSON(res, &reply) || reply.Key != turn.SessionKey {
		return nil
	}
	state := cmp.Or(reply.State, reply.Status)
	turn.Waiting = false
	switch state {
	case "waiting", "needs_confirmation", "awaiting_confirmation":
		turn.Waiting = true
		return nil
	case "failed", "error":
		return blocked("Personal Agent reported a failure")
	case "running", "working", "busy":
		return nil
	}
	// Only a whole assistant response carrying the unpredictable turn ID can
	// satisfy this stage. Never interpret an echo, a conversation title, a
	// generic idle status or an old answer from the same session as a receipt.
	for i := len(reply.Messages) - 1; i >= 0; i-- {
		msg := reply.Messages[i]
		if msg.Role != "assistant" || msg.Truncated || len(msg.Text) > BodyMost {
			continue
		}
		var result struct {
			Turn                   assistantwire.RoleTurnID      `json:"turn"`
			Kind                   assistantwire.RoleReceiptKind `json:"kind"`
			Summary, Head, Verdict string
			Artifact               string   `json:"artifact_ref"`
			Findings               []string `json:"findings"`
		}
		raw := strings.TrimSpace(msg.Text)
		if strings.HasPrefix(raw, "```") && strings.HasSuffix(raw, "```") {
			raw = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(raw, "```"), "json"), "```"))
		}
		if json.Unmarshal([]byte(raw), &result) != nil || result.Turn != turn.ID {
			continue
		}
		if !result.Kind.Valid() {
			return blocked("Invalid personal Agent receipt kind")
		}
		return &assistantwire.RolePipelineReceipt{StageIndex: p.Current, Kind: result.Kind,
			Summary: result.Summary, Head: result.Head, ArtifactRef: result.Artifact, Verdict: result.Verdict, Findings: result.Findings}
	}
	return nil
}
