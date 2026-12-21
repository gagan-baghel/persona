// Package meetingtools owns the meeting room conversation's tool allowlist and privacy scoping.
//
// Everything a meeting room writes may be displayed on the meeting page and spoken aloud to everyone
// in the meeting. As an initial conservative policy default (adjustable), only read-only work lookups
// (busy/free owner calendar times, scoped knowledge base for non-sensitive docs and non-private meeting
// recordings, and read-only shared-doc access) plus explicitly phone-confirmed calendar creation are
// permitted beyond the meeting's own tools. Earlier meetings go through meeting_earlier and schedule
// lookups go through busy/free phone_calendar_events; imported meetings, KB events, private chats,
// people profiles, projects, topics, private or all-day recordings, health, location, phone photos,
// contacts, mail, reminders, notes, shell, agents, local paths, and secrets are excluded.
//
//persona:layer library
package meetingtools

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/phonetools"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/recordingwire"
)

// RoomPhoneConfirmWait is the maximum time a live meeting room waits for the owner to approve a
// phone write before returning a non-blocking confirmation notice so the room can keep answering.
var RoomPhoneConfirmWait = 2 * time.Minute

// workTools is the single authoritative list of non-meeting work tools a live meeting room may
// request and invoke. Every phone write in this list is forced non-autonomous so it always requires
// owner phone confirmation.
var workTools = []recordingwire.RoomWorkTool{
	{Name: "kb_search", Legacy: true},
	{Name: "kb_list"},
	{Name: "kb_get"},
	{Name: "phone_calendar_events", Legacy: true},
	{Name: "phone_calendar_create_event", Write: true},
}

// allowedKBKinds are the knowledge-base kinds readable from a meeting room.
// Imported meetings ("meetings") and KB calendar items ("events") are excluded because they do not
// carry per-meeting privacy marks: earlier meetings stay behind meeting_earlier, and schedule checks
// go through busy/free phone_calendar_events. Private chats ("chats"), people profiles ("people"),
// and distilled "projects"/"topics" (which can carry quotes from private chats) are also excluded.
// Recordings are further gated by RoomRecordingAllowed (meeting recordings explicitly marked not
// private, matching meeting_earlier).
var allowedKBKinds = []string{
	kb.KindDoc,
	kb.KindRecording,
}

// RoomWorkTools returns a copy of the work tools permitted for meeting rooms with their metadata.
func RoomWorkTools() []recordingwire.RoomWorkTool { return slices.Clone(workTools) }

// WorkToolNames returns the names of the work tools permitted for meeting rooms.
func WorkToolNames() []string {
	out := make([]string, len(workTools))
	for i, t := range workTools {
		out[i] = t.Name
	}
	return out
}

// IsAllowedWorkTool reports whether name is one of the non-meeting work tools permitted for a meeting room.
func IsAllowedWorkTool(name string) bool {
	return slices.ContainsFunc(workTools, func(t recordingwire.RoomWorkTool) bool { return t.Name == name })
}

// IsKBTool reports whether name is one of the scoped read-only KB tools permitted for a meeting room.
func IsKBTool(name string) bool {
	return name == "kb_search" || name == "kb_list" || name == "kb_get"
}

// IsCalendarTool reports whether name is one of the calendar phone tools permitted for a meeting room.
func IsCalendarTool(name string) bool {
	return name == "phone_calendar_events" || name == "phone_calendar_create_event"
}

// IsWriteWorkTool reports whether name is a state-changing work tool that should be dropped first
// when a node advertises fewer tool slots than the full room tool set.
func IsWriteWorkTool(name string) bool {
	for _, t := range workTools {
		if t.Name == name {
			return t.Write
		}
	}
	return false
}

// AllowedKBKind reports whether kind is readable from a meeting room.
func AllowedKBKind(kind string) bool {
	return slices.Contains(allowedKBKinds, strings.TrimSpace(kind))
}

// RoomRecordingAllowed reports whether recording id may be read by a live meeting room's kb_* tools.
// The rule matches meeting_earlier: EarlierMeetingsInAnswers must be enabled, and the recording must
// be a meeting recording explicitly marked not private (unmarked recordings and all-day recordings
// are refused).
func RoomRecordingAllowed(e *kb.Engine, id string) bool {
	if e == nil || e.Store == nil || !e.EarlierMeetingsInAnswers {
		return false
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return false
	}
	r, ok := e.Store.Recording(id)
	if !ok {
		return false
	}
	return r.IsMeeting() && r.MarkedNotPrivate()
}

// FilterRoomKBItems filters kb_list entries for a live meeting room, dropping disallowed kinds and
// recordings that fail RoomRecordingAllowed (private, unmarked, or all-day recordings).
func FilterRoomKBItems(e *kb.Engine, kind string, items []kb.Entry) []kb.Entry {
	if !AllowedKBKind(kind) {
		return nil
	}
	if kind != kb.KindRecording {
		return items
	}
	filtered := make([]kb.Entry, 0, len(items))
	for _, it := range items {
		if RoomRecordingAllowed(e, it.ID) {
			filtered = append(filtered, it)
		}
	}
	return filtered
}

// KBEntityAllow returns the entity-level access predicate for kb_get under outward-reader or
// meeting-room scoping, or nil when no extra gate applies.
func KBEntityAllow(ctx context.Context, e *kb.Engine, kind string, outward bool, docSensitive func(bool, string) bool) func(string) bool {
	if IsRoomScope(ctx) && !AllowedKBKind(kind) {
		return func(string) bool { return false }
	}
	roomRec := kind == kb.KindRecording && IsRoomScope(ctx)
	if !outward && !roomRec {
		return nil
	}
	return func(id string) bool {
		if roomRec && !RoomRecordingAllowed(e, id) {
			return false
		}
		if outward && docSensitive != nil {
			if sens, cat, ok := e.EntitySensitivity(kind, id); ok && docSensitive(sens, cat) {
				return false
			}
		}
		return true
	}
}

// FilterListed builds the MCP tool list visible to a meeting room: its own meeting tools plus any
// currently available work tool in WorkTools, intersected with the room's persisted allowed list.
func FilterListed(meetingTools, allAssistantTools []proto.Tool, allowed []string) []proto.Tool {
	out := make([]proto.Tool, 0, len(allowed))
	seen := make(map[string]bool, len(allowed))
	for _, t := range meetingTools {
		if slices.Contains(allowed, t.Name) && !seen[t.Name] {
			seen[t.Name] = true
			out = append(out, t)
		}
	}
	for _, t := range allAssistantTools {
		if IsAllowedWorkTool(t.Name) && slices.Contains(allowed, t.Name) && !seen[t.Name] {
			seen[t.Name] = true
			out = append(out, t)
		}
	}
	return out
}

// SanitizeKBArgs enforces the meeting room's KB privacy boundary on kb_search, kb_list, and kb_get:
//   - Refuses disallowed kinds (chats, people, projects, topics, meetings, events, or unknown kinds)
//   - Forces messages=false on kb_search so private chat messages are never searched
//   - Requires an explicit allowed kind on kb_list and kb_get
func SanitizeKBArgs(name string, args json.RawMessage) (json.RawMessage, error) {
	if !IsKBTool(name) {
		return nil, fmt.Errorf("unknown tool %s", name)
	}
	obj := map[string]any{}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &obj); err != nil {
			return nil, fmt.Errorf("invalid %s arguments: %w", name, err)
		}
	}
	kind, _ := obj["kind"].(string)
	kind = strings.TrimSpace(kind)

	switch name {
	case "kb_search":
		if kind != "" && !AllowedKBKind(kind) {
			return nil, fmt.Errorf("kind %q is not accessible in a meeting room; allowed kinds: %s", kind, strings.Join(allowedKBKinds, ", "))
		}
		if kind != "" {
			obj["kind"] = kind
		}
		obj["messages"] = false
		out, err := json.Marshal(obj)
		return out, err
	case "kb_list", "kb_get":
		if !AllowedKBKind(kind) {
			return nil, fmt.Errorf("kind %q is not accessible in a meeting room; allowed kinds: %s", kind, strings.Join(allowedKBKinds, ", "))
		}
		obj["kind"] = kind
		out, err := json.Marshal(obj)
		return out, err
	default:
		return nil, fmt.Errorf("unknown tool %s", name)
	}
}

// SkipKBPath wraps base (e.g. sensitive-doc filter) so unscoped and scoped kb_search from a meeting
// room never reads files outside allowedKBKinds (blocking chats/, people/, projects/, topics/,
// meetings/, events/, and external folders) and never reads private, unmarked, or all-day
// recordings under recordings/.
func SkipKBPath(e *kb.Engine, base func(rel string) bool) func(rel string) bool {
	return func(rel string) bool {
		top, second := splitTopTwo(rel)
		if !AllowedKBKind(top) {
			return true
		}
		if top == kb.KindRecording && !RoomRecordingAllowed(e, second) {
			return true
		}
		return base != nil && base(rel)
	}
}

func splitTopTwo(rel string) (top, second string) {
	p := strings.TrimPrefix(filepath.ToSlash(strings.TrimSpace(rel)), "/")
	if idx := strings.IndexByte(p, '/'); idx >= 0 {
		top = p[:idx]
		rest := p[idx+1:]
		if j := strings.IndexByte(rest, '/'); j >= 0 {
			second = rest[:j]
		} else {
			second = rest
		}
		return top, second
	}
	return p, ""
}

type roomScopeKey struct{}

// WithRoomScope marks ctx as a scoped KB tool call originating from a live meeting room.
func WithRoomScope(ctx context.Context) context.Context {
	return context.WithValue(ctx, roomScopeKey{}, true)
}

// IsRoomScope reports whether ctx originated from a live meeting room KB call.
func IsRoomScope(ctx context.Context) bool {
	v, _ := ctx.Value(roomScopeKey{}).(bool)
	return v
}

// SanitizeCalendarEventsArgs keeps only time-window arguments (start, end, limit) for meeting rooms,
// stripping query so a room cannot probe hidden event titles, locations, or notes on the phone.
func SanitizeCalendarEventsArgs(args json.RawMessage) json.RawMessage {
	if len(args) == 0 {
		return args
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(args, &obj); err != nil || obj == nil {
		return args
	}
	clean := make(map[string]json.RawMessage, 3)
	for _, k := range []string{"start", "end", "limit"} {
		if v, ok := obj[k]; ok {
			clean[k] = v
		}
	}
	out, err := json.Marshal(clean)
	if err != nil {
		return args
	}
	return out
}

// ProjectCalendarEventsResult projects phone_calendar_events responses on the hub for a live meeting
// room: returns busy/free time windows only (start, end, and all_day per event), dropping title, id,
// location, notes, attendees, calendar name, and all other fields because EventKit payloads carry no
// per-event privacy flag.
func ProjectCalendarEventsResult(res proto.ToolResult) proto.ToolResult {
	if res.IsError {
		return res
	}
	out := res
	out.Content = slices.Clone(res.Content)
	for i, c := range out.Content {
		var payload map[string]json.RawMessage
		if err := json.Unmarshal([]byte(c.Text), &payload); err != nil || payload == nil {
			return proto.TextResult("calendar events could not be filtered for the meeting room", true)
		}
		projected := map[string]any{}
		for _, k := range []string{"start", "end", "truncated"} {
			if raw, ok := payload[k]; ok {
				var v any
				if json.Unmarshal(raw, &v) == nil {
					projected[k] = v
				}
			}
		}
		var rawEvents []map[string]any
		if evRaw, ok := payload["events"]; ok && len(evRaw) > 0 && string(evRaw) != "null" {
			if err := json.Unmarshal(evRaw, &rawEvents); err != nil {
				return proto.TextResult("calendar events could not be filtered for the meeting room", true)
			}
		}
		events := make([]map[string]any, 0, len(rawEvents))
		for _, ev := range rawEvents {
			allDay, _ := ev["all_day"].(bool)
			startStr, _ := ev["start"].(string)
			endStr, _ := ev["end"].(string)
			events = append(events, map[string]any{
				"start":   startStr,
				"end":     endStr,
				"all_day": allDay,
			})
		}
		projected["count"] = len(events)
		projected["events"] = events
		text, err := json.Marshal(projected)
		if err != nil {
			return proto.TextResult("calendar events could not be filtered for the meeting room", true)
		}
		out.Content[i].Text = string(text)
	}
	return out
}

// DispatchWorkTool executes an allowlisted non-meeting work tool on behalf of a live meeting room.
// KB calls are sanitized and forced into room-scoped outward-reader mode; calendar reads strip query
// and project busy/free slots only (start, end, all_day); calendar writes invoke callPhoneManual
// (never autonomous) with a bounded RoomPhoneConfirmWait timeout so an unconfirmed phone prompt
// never stalls the meeting room.
func DispatchWorkTool(
	ctx context.Context,
	lang i18n.Lang,
	name string,
	args json.RawMessage,
	withOutward func(context.Context) context.Context,
	runKB func(ctx context.Context, name string, args json.RawMessage) (string, error),
	callPhoneManual func(ctx context.Context, name string, args json.RawMessage) proto.ToolResult,
	redactOutward func(string) string,
) proto.ToolResult {
	if !IsAllowedWorkTool(name) {
		return proto.TextResult("unknown tool "+name, true)
	}
	if IsKBTool(name) {
		cleanArgs, err := SanitizeKBArgs(name, args)
		if err != nil {
			return proto.TextResult(err.Error(), true)
		}
		kctx := WithRoomScope(ctx)
		if withOutward != nil {
			kctx = withOutward(kctx)
		}
		out, err := runKB(kctx, name, cleanArgs)
		if err != nil {
			return proto.TextResult(err.Error(), true)
		}
		if redactOutward != nil {
			out = redactOutward(out)
		}
		return proto.TextResult(out, false)
	}
	if name == "phone_calendar_events" {
		res := callPhoneManual(ctx, name, SanitizeCalendarEventsArgs(args))
		return ProjectCalendarEventsResult(res)
	}
	if name == "phone_calendar_create_event" {
		writeCtx, cancel := context.WithTimeout(ctx, RoomPhoneConfirmWait)
		defer cancel()
		res := callPhoneManual(writeCtx, name, args)
		if writeCtx.Err() == context.DeadlineExceeded && ctx.Err() == nil {
			return proto.TextResult(i18n.T(lang, "assistant-meeting.phone_confirm_sent"), false)
		}
		return phonetools.CreateResultWithSource(name, res)
	}
	return proto.TextResult("unknown tool "+name, true)
}
