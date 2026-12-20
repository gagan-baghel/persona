package extmgr

import (
	"context"
	"encoding/json"
	"slices"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/meetings"
	"github.com/nwverse/persona/server/internal/meetingwire"
	"github.com/nwverse/persona/server/internal/proto"
)

// The assistant's meeting tools (meetings.ToolNames: meeting_upcoming, meeting_book, meeting_bookings,
// meeting_cancel; docs/protocol/protocol.md "Meetings: joining and booking ahead", "Assistant tools"): what the owner
// asks in a conversation goes through the meetings layer the routes use (meetings.Service.Tool), and the bookings it
// makes carry the source chat. They are offered while some provider can join meetings here now (none while a provider
// cannot tell yet), to the owner's assistant conversations and never a guest's. Like every tool outside the core sets
// they are deferred: found through tool search, so the core prompt does not carry them. The owner's request in the
// chat is the consent, so no card is added (the tools tell the model to act only when the owner asks); reads and
// writes are classified as the other tools are (ToolAccess, visiblewrite), and what they do is audited as the routes'
// requests are, by the assistant.

// meetingTools are the meeting tools while some provider can join meetings here now (not while it cannot tell yet).
func (h *Manager) meetingTools() []proto.Tool {
	if h == nil || h.isMember() || !h.meetings().CanJoin() {
		return nil
	}
	names := meetings.ToolNames()
	out := make([]proto.Tool, 0, len(names))
	for _, n := range names {
		out = append(out, mcpTool(n))
	}
	return out
}

func isMeetingTool(name string) bool { return slices.Contains(meetings.ToolNames(), name) }

// meetingToolReads reports whether a meeting tool only reads (ToolAccess).
func meetingToolReads(name string) bool { return meetings.ToolReads(name) }

// callMeetingTool runs one for the owner's assistant conversation: JSON for the model, an error result when the
// meetings layer refused (its code and its reason in the owner's language).
func (h *Manager) callMeetingTool(ctx context.Context, name string, args json.RawMessage) proto.ToolResult {
	if _, guest, known := connector.ToolCallScopeOf(ctx); known && guest {
		return proto.TextResult(name+" is not offered in this conversation", true)
	}
	ctx, cancel := context.WithTimeout(ctx, meetingsRequestTimeout)
	defer cancel()
	out, refused := h.meetings().Tool(ctx, name, args, h.userLocation())
	if !refused {
		h.auditMeetingTool(ctx, name, out)
	}
	return proto.TextResult(string(out), refused)
}

// meetingToolDone is what the audit reads of a meeting tool's answer: never a title, number, link or passcode.
type meetingToolDone struct {
	Status    string                         `json:"status"`
	Meeting   *meetingwire.MeetingOccurrence `json:"meeting"`
	Join      *meetingwire.MeetingJoin       `json:"join"`
	Booking   *meetingwire.MeetingBooking    `json:"booking"`
	Replaced  []json.RawMessage              `json:"replaced"`
	Calendars []struct {
		Provider   meetingwire.MeetingProviderID `json:"provider"`
		GrantAsked bool                          `json:"grant_asked"`
	} `json:"calendars"`
}

// auditMeetingTool records what a meeting tool did as the routes' requests are recorded (meetings_api.go), with the
// assistant as the actor and the source chat: an authorization of the calendar asked for, a join now, a booking made
// (with the once bookings a series took over) or given a new passcode, a booking cancelled.
func (h *Manager) auditMeetingTool(ctx context.Context, name string, out []byte) {
	var done meetingToolDone
	if json.Unmarshal(out, &done) != nil {
		return
	}
	var records []botRecord
	for _, c := range done.Calendars {
		if c.GrantAsked {
			records = append(records, botRecord{action: auditMeetingsCalendarGrant, detail: map[string]any{"provider": string(c.Provider),
				"source": string(meetingwire.MeetingBookingSourceChat)}})
		}
	}
	calendar := done.Meeting != nil
	if j := done.Join; j != nil {
		records = append(records, botRecord{action: auditMeetingsJoin, detail: map[string]any{"provider": string(j.Provider),
			"state": string(j.State), "reason": j.Reason, "calendar": calendar, "source": string(meetingwire.MeetingBookingSourceChat)}})
	}
	if b := done.Booking; b != nil {
		switch {
		case name == meetings.ToolBook && done.Status != "already_booked":
			detail := map[string]any{"provider": string(b.Provider), "repeat": string(b.Repeat), "calendar": calendar,
				"source": string(meetingwire.MeetingBookingSourceChat)}
			if done.Status == "passcode_changed" {
				detail["passcode"] = "changed"
			}
			if len(done.Replaced) > 0 {
				detail["replaced"] = len(done.Replaced)
			}
			records = append(records, botRecord{action: auditMeetingsBook, detail: detail})
		case name == meetings.ToolCancel && done.Status == "cancelled":
			records = append(records, botRecord{action: auditMeetingsBookCancel, detail: map[string]any{"repeat": string(b.Repeat),
				"source": string(meetingwire.MeetingBookingSourceChat)}})
		}
	}
	h.auditBot(withActor(ctx, actorAssistant), records...)
}
