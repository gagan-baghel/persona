package traexstore

import (
	"encoding/json"
	"strconv"
	"strings"

	"github.com/nwverse/persona/integrations/codex-sdk-go/rollout"
	runtimesdk "github.com/nwverse/persona/integrations/runtime-sdk-go"
)

// eventsToItems projects a whole decoded rollout into stable transcript items.
// Sequence numbers are 1-based and advance once per projected item; a single
// rollout line can yield one item (message/tool/lifecycle).
func eventsToItems(events []*rollout.Event) []runtimesdk.SessionItem {
	items := make([]runtimesdk.SessionItem, 0, len(events))
	seq := int64(0)
	for _, ev := range events {
		mapped := eventToItems(ev, seq+1)
		items = append(items, mapped...)
		seq += int64(len(mapped))
	}
	return items
}

// eventToItems maps one rollout event to zero or one wire item. seq is the
// first sequence number to assign; at most one item is emitted per event.
// legacyAgentMessageID builds the stable identity for an id-less agent_message
// record. The physical line offset is the primary discriminator; the turn id
// namespaces it when present. Records without any position signal (synthetic
// callers) return "" so the book falls back to a content fingerprint.
func legacyAgentMessageID(ev *rollout.Event) string {
	if ev.Offset <= 0 && ev.Ordinal <= 0 {
		return ""
	}
	pos := strconv.FormatInt(ev.Offset, 10)
	if ev.Offset <= 0 {
		pos = "ord" + strconv.FormatInt(ev.Ordinal, 10)
	}
	if ev.Message != nil && ev.Message.TurnID != "" {
		return "agentmsg:" + ev.Message.TurnID + "@" + pos
	}
	return "agentmsg@" + pos
}

func eventToItems(ev *rollout.Event, seq int64) []runtimesdk.SessionItem {
	if ev == nil {
		return nil
	}
	ts := ""
	if !ev.Timestamp.IsZero() {
		ts = ev.Timestamp.UTC().Format("2006-01-02T15:04:05.000Z07:00")
	}

	// Agent text message lifecycle event. These legacy records carry no item
	// id, so give each physical record a stable position-scoped identity. The
	// byte offset is invariant across repeated scans of the same rollout and
	// differs between two turns that happen to contain identical text, so the
	// sequence book never collapses independent replies (P2-7).
	if ev.PayloadType == rollout.PayloadAgentMessage && ev.Message != nil {
		text := strings.TrimSpace(ev.Message.Message)
		if text == "" {
			text = strings.TrimSpace(ev.Message.LastAgentMessage)
		}
		if text == "" {
			return nil
		}
		return []runtimesdk.SessionItem{{
			ID:        legacyAgentMessageID(ev),
			Seq:       seq,
			Kind:      "text",
			Role:      "assistant",
			Text:      text,
			Timestamp: ts,
		}}
	}

	// Structured response item: user/assistant messages and tool calls.
	if ev.Item != nil {
		it := ev.Item
		switch it.Type {
		case "message":
			text := strings.TrimSpace(it.TextContent())
			if text == "" {
				return nil
			}
			role := it.Role
			if role == "" {
				role = "assistant"
			}
			kind := "text"
			return []runtimesdk.SessionItem{{
				ID: it.ID, Seq: seq, Kind: kind, Role: role, Text: text, Timestamp: ts,
			}}
		case "reasoning":
			text := strings.TrimSpace(it.Text)
			if text == "" && len(it.SummaryText) > 0 {
				text = strings.Join(it.SummaryText, "\n")
			}
			if text == "" {
				return nil
			}
			return []runtimesdk.SessionItem{{
				ID: it.ID, Seq: seq, Kind: "thinking", Role: "assistant", Text: text, Timestamp: ts,
			}}
		case "function_call", "custom_tool_call", "local_shell_call":
			name := it.Name
			if name == "" {
				name = it.Tool
			}
			input := it.Input
			if input == "" && len(it.Arguments) > 0 {
				input = string(it.Arguments)
			}
			toolInput := json.RawMessage(nil)
			if input != "" {
				if json.Valid([]byte(input)) {
					toolInput = json.RawMessage(input)
				} else {
					b, _ := json.Marshal(map[string]string{"command": input})
					toolInput = b
				}
			}
			return []runtimesdk.SessionItem{{
				ID: it.ID, Seq: seq, Kind: "tool_call", Role: "assistant",
				ToolName: name, ToolUseID: it.CallID, ToolInput: toolInput, Timestamp: ts,
			}}
		case "function_call_output", "custom_tool_call_output", "tool":
			text := strings.TrimSpace(it.Text)
			if text == "" && len(it.Result) > 0 {
				text = string(it.Result)
			}
			if text == "" && it.AggregatedOutput != "" {
				text = it.AggregatedOutput
			}
			return []runtimesdk.SessionItem{{
				ID: it.ID, Seq: seq, Kind: "tool_result", Role: "tool",
				ToolUseID: it.CallID, Text: text, IsError: it.IsError, Timestamp: ts,
			}}
		case "command_execution":
			text := strings.TrimSpace(it.AggregatedOutput)
			if text == "" {
				text = strings.TrimSpace(it.Stdout)
			}
			toolInput, _ := json.Marshal(map[string]any{"command": it.Command})
			item := runtimesdk.SessionItem{
				ID: it.ID, Seq: seq, Kind: "tool_call", Role: "assistant",
				ToolName: "shell", ToolUseID: it.CallID, ToolInput: toolInput, Timestamp: ts,
			}
			out := []runtimesdk.SessionItem{item}
			if text != "" {
				out = append(out, runtimesdk.SessionItem{
					Seq: seq + 1, Kind: "tool_result", Role: "tool",
					ToolUseID: it.CallID, Text: text, Timestamp: ts,
				})
			}
			return out
		case "file_change":
			toolInput, _ := json.Marshal(it.Changes)
			return []runtimesdk.SessionItem{{
				ID: it.ID, Seq: seq, Kind: "tool_call", Role: "assistant",
				ToolName: "file_change", ToolInput: toolInput, Timestamp: ts,
			}}
		}
	}

	// Turn lifecycle markers map to the duration/end items the settlement guard
	// recognizes for Codex-family transcripts. The marker id matches the live
	// turn/completed marker (turn:<turn_id>) so the two sources dedupe.
	if ev.Message != nil {
		switch ev.Message.Type {
		case rollout.PayloadTaskComplete:
			text := strings.TrimSpace(ev.Message.LastAgentMessage)
			id := ""
			if ev.Message.TurnID != "" {
				id = "turn:" + ev.Message.TurnID
			}
			return []runtimesdk.SessionItem{{
				ID: id, Seq: seq, Kind: "turn_end", Role: "system", Text: text, Timestamp: ts,
			}}
		case rollout.PayloadTurnAborted:
			id := ""
			if ev.Message.TurnID != "" {
				id = "turn:" + ev.Message.TurnID
			}
			return []runtimesdk.SessionItem{{
				ID: id, Seq: seq, Kind: "turn_aborted", Role: "system", Timestamp: ts,
			}}
		}
	}
	return nil
}
