//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/archiveread"
	"github.com/nwverse/persona/server/internal/assistant/fleetlive"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestBuildFleetDecorateAndDisplayHideAgentIntroducedUnread(t *testing.T) {
	now := time.Now().UTC()
	u, a, n := proto.Session{MachineID: "m1", SessionID: "u1", State: proto.StateUnread, UpdatedAt: now}, proto.Session{MachineID: "m1", SessionID: "a1", State: proto.StateUnread, UpdatedAt: now}, proto.Session{MachineID: "m1", SessionID: "a2", State: proto.StateNeedsYou, PendingInteractions: 1, UpdatedAt: now}
	a.SetAgentIntroduced(true)
	n.SetAgentIntroduced(true)
	rows := []fleetlive.Input{{Machine: "m1", Session: &u}, {Machine: "m1", Session: &a}, {Machine: "m1", Session: &n}}
	if off, on := (&fleetlive.FleetRound{}).BuildRound(i18n.En, rows, nil), fleetlive.HidingIntroducedRound().BuildRound(i18n.En, rows, nil); off.Unread != 2 || on.Unread != 1 || on.NeedsYou != 1 {
		t.Fatalf("fleet counts off=%+v on=%+v", off, on)
	}
	s, _ := newQuietService(t)
	s.recordAgentIntroduced("m1", "a-task")
	c := proto.Session{SessionID: "a-creation", Status: proto.StatusDone}
	c.SetCreationID("todo_abc")
	list := []proto.Session{{SessionID: "u-manual", Status: proto.StatusDone}, {SessionID: "a-task", Status: proto.StatusDone}, c}
	s.decorateSubagents(context.Background(), "m1", list)
	if list[0].Hierarchy != nil || !list[1].AgentIntroduced() || !list[2].AgentIntroduced() {
		t.Fatalf("decorate: %+v", list)
	}
	s.pruneSubagentChecked("m1", []proto.Session{{SessionID: "u-manual"}}, archiveread.Part{})
	if _, still := s.fleet.subagents[[2]string{"m1", "a-task"}]; still {
		t.Fatal("pruneSubagentChecked leaked vanished entry")
	}

	var bare Service
	if bare.hideAgentIntroducedUnread(context.Background()) || bare.agentPrefs().HideAgentIntroStateForTest() != 0 {
		t.Fatal("nil store poisoned cache")
	}
	svc, _ := navigationService(t, &agentsDisplayStore{settingsBoardStore: newSettingsBoardStore()})
	call := func(m, body, role string) (int, assistantwire.AgentsDisplay) {
		w := boardCall(svc, m, "/api/v1/agents/display-settings", body, role)
		var got assistantwire.AgentsDisplay
		_ = json.Unmarshal(w.Body.Bytes(), &got)
		return w.Code, got
	}
	if code, got := call("GET", "", roleAnswer); code != http.StatusOK || got.HideAgentIntroducedUnread || svc.hideAgentIntroducedUnread(context.Background()) {
		t.Fatalf("default GET: %d %+v", code, got)
	}
	if code, _ := call("PUT", `{"hide_agent_introduced_unread":true}`, roleAnswer); code != http.StatusForbidden {
		t.Fatalf("roleAnswer PUT: %d", code)
	}
	for _, bad := range []string{`{"hide_agent_introduced_unread":null}`, `{"hide_agent_introduced_unread":"true"}`, `{"hide_agent_introduced_unread":true,"show_botmux":false}`, `{"hide_agent_introduced_unread":true,"only_if_unset":true}`} {
		if code, _ := call("PUT", bad, roleFull); code != http.StatusBadRequest {
			t.Fatalf("bad %s: %d", bad, code)
		}
	}
	for _, tc := range []struct {
		body string
		want bool
	}{{`{"hide_agent_introduced_unread":true}`, true}, {`{"hide_agent_introduced_unread":false}`, false}} {
		if code, got := call("PUT", tc.body, roleFull); code != http.StatusOK || got.HideAgentIntroducedUnread != tc.want || svc.hideAgentIntroducedUnread(context.Background()) != tc.want {
			t.Fatalf("PUT %v: %d %+v", tc.want, code, got)
		}
	}
}

func TestFinishedPushQuietAgentIntroducedUnread(t *testing.T) {
	for _, tc := range []struct {
		name, err               string
		hide, intro, asks, want bool
	}{
		{"off", "", false, true, false, true}, {"quiet", "", true, true, false, false},
		{"user", "", true, false, false, true}, {"err", "rate limited", true, true, false, true}, {"asks", "", true, true, true, true},
	} {
		runFleetBubble(t, tc.name, func(t *testing.T, ft *fleetTest) { // the push's delay and the 150 ms that see none pass on its clock
			fastDone(ft)
			ft.s.agentPrefs().SetHideAgentIntroForTest(tc.hide)
			w := proto.Session{SessionID: "s1", Title: "T", Cwd: "/app", Agent: "codex", Status: proto.StatusWorking, PaneID: "p1", UpdatedAt: time.Now()}
			w.SetAgentIntroduced(tc.intro)
			d := w
			d.Status, d.LastText, d.TurnError, d.AwaitsReply = proto.StatusDone, "Done.", tc.err, tc.asks
			if tc.asks {
				d.Asks = "Proceed?"
			}
			ft.sessions("mac", w)
			ft.sessions("mac", d)
			wait := 150 * time.Millisecond
			if tc.want {
				wait = 2 * time.Second
			}
			if (len(ft.pushesOf(assistantwire.NotifyDone, 1, wait)) > 0) != tc.want {
				t.Fatalf("wantPush=%v", tc.want)
			}
		})
	}
}
