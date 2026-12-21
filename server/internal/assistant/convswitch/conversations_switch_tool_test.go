package convswitch

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestConversationSwitchFreshSegmentToolSchema(t *testing.T) {
	for _, language := range []string{"", "en", "zh-Hans", "ja"} {
		tool := prompts.Tool("conversations_switch", language)
		if !strings.Contains(tool.Description, "`fresh_segment` queues") || !strings.Contains(tool.Description, "end this turn") {
			t.Errorf("language %q lacks guidance for a queued self-switch: %s", language, tool.Description)
		}
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if _, ok := schema.Properties["fresh_segment"]; !ok {
			t.Errorf("language %q does not expose fresh_segment: %s", language, tool.InputSchema)
		}
	}
}

func TestFreshSegmentRechecksTheTurnBeforeHandoff(t *testing.T) {
	c := New(fakeHost{})
	item := ConversationSwitchItem{FreshSegment: true, Outcome: Queued}
	row := proto.Session{Status: proto.StatusWorking, State: proto.StateWorking}
	if got, _ := c.readiness(&item, row); got != Queued {
		t.Fatalf("running turn: %s", got)
	}
	row.State = proto.StateNeedsYou
	if got, reason := c.readiness(&item, row); got != Refused || reason != ReasonNeedsYou {
		t.Fatalf("approval during turn: %s (%s)", got, reason)
	}
	row.Status, row.State = proto.StatusOffline, proto.StateOffline
	if got, reason := c.readiness(&item, row); got != Ready || reason != "" {
		t.Fatalf("offline source with no old process to depend on: %s (%s)", got, reason)
	}
	row.Status, row.State = proto.StatusIdle, proto.StateIdle
	if got, _ := c.readiness(&item, row); got != Ready {
		t.Fatalf("idle turn: %s", got)
	}
}

type blockedReadinessHost struct {
	fakeHost
	blocked  bool
	needsYou bool
}

func (h blockedReadinessHost) ConversationSwitchBlocked(string, string, proto.Session, bool) (bool, bool) {
	return h.blocked, h.needsYou
}

func TestFreshSegmentReadinessReasons(t *testing.T) {
	base := proto.Session{Status: proto.StatusIdle, State: proto.StateIdle}
	for _, tc := range []struct {
		name   string
		row    proto.Session
		host   blockedReadinessHost
		want   string
		reason string
	}{
		{name: "offline source", row: proto.Session{Status: proto.StatusOffline, State: proto.StateOffline}, want: Ready},
		{name: "offline state with done status", row: proto.Session{Status: proto.StatusDone, State: proto.StateOffline}, want: Ready},
		{name: "needs user", row: func() proto.Session { r := base; r.State = proto.StateNeedsYou; return r }(), want: Refused, reason: ReasonNeedsYou},
		{name: "switch pending", row: func() proto.Session {
			r := base
			r.SetPendingChanges(&proto.PendingSwitch{Launcher: "alpha"}, nil)
			return r
		}(), want: Refused, reason: ReasonPendingSwitch},
		{name: "unknown state", row: func() proto.Session { r := base; r.State = proto.StateUnknown; return r }(), want: Refused, reason: ReasonUnknown},
		{name: "pending interaction from host", row: base, host: blockedReadinessHost{blocked: true, needsYou: true}, want: Refused, reason: ReasonNeedsYou},
		{name: "blocked", row: base, host: blockedReadinessHost{blocked: true}, want: Refused, reason: ReasonBlocked},
		{name: "offline state with stale working status", row: proto.Session{Status: proto.StatusWorking, State: proto.StateOffline}, want: Ready},
		{name: "unavailable status", row: proto.Session{Status: proto.StatusInterrupted, State: proto.StateIdle}, want: Refused, reason: ReasonStateUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := tc.host
			h.fakeHost = fakeHost{}
			c := New(h)
			item := ConversationSwitchItem{FreshSegment: true}
			got, reason := c.readiness(&item, tc.row)
			if got != tc.want || reason != tc.reason {
				t.Fatalf("readiness = %s (%s), want %s (%s)", got, reason, tc.want, tc.reason)
			}
		})
	}
}

func TestLogicalSwitchRequestFreshSegmentExecutionResolution(t *testing.T) {
	req := LogicalSwitchRequest{OperationID: "op-1", ExpectedEpoch: 1, FreshSegment: true}
	if !req.NeedsFreshSegmentExecution() {
		t.Fatal("fresh_segment without machine/launcher should require server-first execution resolution")
	}
	cur := models.ConversationExecution{
		Machine: "server", Runtime: "agy", Channel: "agy", Launcher: "gem-agy", Model: "test-model", Effort: "high", PermissionMode: "default",
	}
	req.ApplyFreshSegmentExecution(cur)
	if req.MachineID != "server" || req.Launcher != "gem-agy" || req.Runtime != "agy" || req.Channel != "agy" ||
		req.Model != "test-model" || req.Effort != "high" || req.PermissionMode != "default" {
		t.Fatalf("ApplyFreshSegmentExecution mismatch: %+v", req)
	}
	if req.NeedsFreshSegmentExecution() {
		t.Fatal("resolved fresh_segment request should no longer require resolution")
	}
}
