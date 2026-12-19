package integration_test

import (
	"encoding/json"
	"maps"
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/db/dbtest"
	"github.com/nwverse/persona/server/internal/proto"
)

// Exercise discovery and dispatch through the manager. In particular, the
// second computer has a session with exactly the same ID as the first one.
func TestA2ALaneCallerScopeAndReplay(t *testing.T) {
	ctx := t.Context()
	base := os.Getenv(dbtest.Env)
	if base == "" {
		t.Skip(dbtest.Env + " not set")
	}
	dsn, drop, err := dbtest.Own(ctx, base)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(drop)
	st, err := db.Open(ctx, dsn, db.ManagerSet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(st.Close)
	hub := &a2aSpyHub{
		hello: assistantwire.Hello{Owner: "owner", Assistant: assistantwire.Placement{MachineID: "server", Machines: []string{"server"}}},
		devices: []assistantwire.Device{
			{ID: "server", Name: "Server", Online: true, Reachable: true},
			{ID: "box", Name: "Box", Online: true, Reachable: true},
		},
		sessions: map[string][]proto.Session{
			"server": {
				{SessionID: "main", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
				{SessionID: "other", MachineID: "server", Assistant: true, Status: proto.StatusIdle},
				{SessionID: "coder", MachineID: "server", Status: proto.StatusIdle, PaneID: "w1:p1"},
			},
			"box": {{SessionID: "coder", MachineID: "box", Status: proto.StatusIdle, PaneID: "w1:p1"}},
		},
	}
	open := func(main string) *assistant.Service {
		t.Helper()
		cfg := assistant.Settings{Main: main, MachineID: "server", ToolFolding: new(false)}
		if err := st.PutSetting(ctx, "assistant", cfg); err != nil {
			t.Fatal(err)
		}
		return assistant.New(assistant.Options{Hub: hub, Devices: &a2aSpyDevices{hub: hub}, Store: func() assistant.Store { return st }, Logf: t.Logf})
	}
	s := open("main")
	const lane, control = assistantwire.ResourceLaneTool, assistantwire.ResourceLaneControlTool
	for _, tc := range []struct {
		id        string
		assistant bool
		want      string
	}{
		{"main", true, control}, {"other", true, ""}, {"coder", false, lane}, {"", false, ""},
	} {
		query, _ := json.Marshal(map[string]any{"assistant": tc.assistant, "session_id": tc.id})
		result, handled, err := s.NodeRequest(ctx, "server", "mcp.tools", query)
		if !handled || err != nil {
			t.Fatalf("discovery %q: %v", tc.id, err)
		}
		var tools assistantwire.MCPToolsReply
		b, _ := json.Marshal(result)
		if err := json.Unmarshal(b, &tools); err != nil {
			t.Fatal(err)
		}
		var got string
		for _, tool := range tools.Tools {
			if assistantwire.IsResourceLaneTool(tool.Name) {
				got += tool.Name
			}
		}
		if got != tc.want {
			t.Errorf("discovery %q got %q, want %q", tc.id, got, tc.want)
		}
	}
	call := func(machine, session, name, op string, args, overrides map[string]any, want string) map[string]any {
		t.Helper()
		args["lane"] = "staging:example"
		params := map[string]any{"session_id": session, "name": name, "op_id": op, "verified_lane_caller": true, "assistant": name == control, "args": args}
		maps.Copy(params, overrides)
		payload, _ := json.Marshal(params)
		out, handled, err := s.NodeRequest(ctx, machine, "mcp.call", payload)
		if !handled || err != nil {
			t.Fatalf("call %s: %v", name, err)
		}
		r := out.(proto.ToolResult)
		if want == "denied" {
			if !r.IsError {
				t.Fatalf("%s %q on %s accepted: %+v", name, session, machine, r)
			}
			return nil
		}
		var result map[string]any
		if r.IsError || len(r.Content) != 1 || json.Unmarshal([]byte(r.Content[0].Text), &result) != nil || want != "" && result["status"] != want {
			t.Fatalf("want %s: %+v", want, r)
		}
		return result
	}
	setup := map[string]any{"action": "set", "capacity": 1}
	for _, extra := range []map[string]any{{"verified_lane_caller": false}, {"guest": true}, {"visibility_unattributed": true}} {
		call("server", "main", control, "", setup, extra, "denied")
	}
	call("server", "other", control, "", setup, nil, "denied")
	call("box", "main", control, "", setup, nil, "denied")
	call("server", "main", control, "configure", setup, nil, "")
	take := map[string]any{"action": "take"}
	call("server", "main", lane, "", take, nil, "denied")
	call("server", "coder", lane, "", map[string]any{"action": "take", "session_id": "other"}, nil, "denied")
	a := call("server", "coder", lane, "once", take, nil, "granted")
	b := call("box", "coder", lane, "", take, nil, "queued")
	release := map[string]any{"action": "release", "lease_id": a["lease_id"], "token": a["token"]}
	call("box", "coder", lane, "", release, nil, "denied")
	call("server", "coder", lane, "", release, nil, "released")
	call("box", "coder", lane, "", map[string]any{"action": "claim", "lease_id": b["lease_id"]}, nil, "granted")

	// Even a previously authorized receipt must pass today's role check. A
	// replay from the old holder must not return the cached grant either.
	s = open("other")
	call("server", "main", control, "configure", setup, nil, "denied")
	call("server", "coder", lane, "once", take, nil, "released")
}
