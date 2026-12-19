package node

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// A side chat the node opened is drawn under the session it was opened from, also when either is listed under an id
// its row names in aliases; a parent not listed, a link back to the side and a parent the row already has leave it be.
func TestLinkPersonaSides(t *testing.T) {
	row := func(id string, aliases ...string) proto.Session {
		s := proto.Session{SessionID: id}
		if len(aliases) > 0 {
			s.SetAliases(aliases)
		}
		return s
	}
	desktop := row("desktop-side")
	desktop.SetParentAgentID("p")
	list := []proto.Session{row("p"), row("side"), row("pane-2", "agy-conv"), row("orphan"), row("a"), row("b"), desktop, row("agy-parent-row", "agy-parent")}
	linkPersonaSides(list, map[string]string{
		"side":         "p",          // plain
		"agy-conv":     "agy-parent", // both by alias
		"orphan":       "gone",       // parent not listed
		"a":            "b",          // a loop
		"b":            "a",
		"desktop-side": "side", // the desktop app's own link wins
	})
	got := map[string]string{}
	for i := range list {
		got[list[i].SessionID] = list[i].ParentAgentID()
	}
	want := map[string]string{"p": "", "side": "p", "pane-2": "agy-parent-row", "orphan": "", "a": "", "b": "", "desktop-side": "p", "agy-parent-row": ""}
	for id, w := range want {
		if got[id] != w {
			t.Errorf("%s: parent_agent_id %q, want %q", id, got[id], w)
		}
	}
}

func TestSideRefusalAndRunning(t *testing.T) {
	for _, c := range []struct {
		s         proto.Session
		assistant bool
		refused   bool
	}{
		{proto.Session{SessionID: "x", Agent: "agy"}, false, false},
		{proto.Session{SessionID: "x", Agent: "codex"}, false, false},
		{proto.Session{SessionID: "x", Assistant: true}, false, true},
		{proto.Session{SessionID: "x"}, true, true},
		{proto.Session{SessionID: "x", IsSubagent: true}, false, true},
		{proto.Session{SessionID: "x" + subagentSep + "y"}, false, true},
		{proto.Session{SessionID: "x", Archived: true}, false, true},
		{proto.Session{SessionID: "x", Starting: true}, false, true},
	} {
		if got := sideRefusal(c.s, c.assistant) != ""; got != c.refused {
			t.Errorf("%+v assistant=%v: refused %v, want %v", c.s.SessionID, c.assistant, got, c.refused)
		}
	}
	for status, want := range map[string]bool{proto.StatusWorking: true, proto.StatusBlocked: true, proto.StatusIdle: false, proto.StatusDone: false, proto.StatusOffline: false} {
		if got := sideRunning(proto.Session{Status: status}); got != want {
			t.Errorf("%s: running %v, want %v", status, got, want)
		}
	}
}

// markSide keeps the session's record (a fork's launcher and folder) and adds the link, or makes a record for a
// session with none; sideLinks reads them back.
func TestMarkSideKeepsTheRecord(t *testing.T) {
	n, _ := testNode(t)
	n.state.put("fork", sessionState{Cwd: "/work", Launcher: "claude-max"})
	n.markSide("fork", "parent")
	n.markSide("runtime-fork", "parent")
	n.markSide("parent", "parent") // never its own side
	if st, _ := n.state.get("fork"); st.SideOf != "parent" || st.Cwd != "/work" || st.Launcher != "claude-max" {
		t.Fatalf("fork's record %+v", st)
	}
	if st, ok := n.state.get("runtime-fork"); !ok || st.SideOf != "parent" {
		t.Fatalf("runtime fork's record %+v %v", st, ok)
	}
	links := n.state.sideLinks()
	if len(links) != 2 || links["fork"] != "parent" || links["runtime-fork"] != "parent" {
		t.Fatalf("links %v", links)
	}
}

func TestSideRefusesBeforeTouchingAnything(t *testing.T) {
	n, _ := testNode(t)
	for _, c := range []struct{ text, code string }{
		{"  ", "side_text_required"},
		{strings.Repeat("x", sideTextCap+1), "side_text_too_long"},
		{"what did we decide?", "side_unsupported"}, // no such session on the list
	} {
		_, err := n.side(context.Background(), "missing", c.text, "en", "")
		if rpcCode(err) != c.code {
			t.Errorf("%.20q: %v, want %s", c.text, err, c.code)
		}
	}
	if links := n.state.sideLinks(); len(links) != 0 {
		t.Fatalf("a refused side left links %v", links)
	}
}

// A session that cannot fork natively, or is mid-turn, gets a record of its conversation built from its transcript:
// framed as read-only context, with what was said in it.
func TestSideRecordFromTheTranscript(t *testing.T) {
	n, _, id := forkFixture(t)
	rec := n.sideRecord(context.Background(), proto.Session{SessionID: id, Agent: "claude"})
	for _, want := range []string{"[Record of the main session · read-only context]", "remember BANANA", "== End of the record =="} {
		if !strings.Contains(rec, want) {
			t.Errorf("record lacks %q:\n%s", want, rec)
		}
	}
	for _, unwanted := range []string{"Session handoff", "continue it", "End of handoff note"} {
		if strings.Contains(rec, unwanted) {
			t.Errorf("record says %q, an engine switch's framing:\n%s", unwanted, rec)
		}
	}
	if got := n.sideRecord(context.Background(), proto.Session{SessionID: "no-such-session", Agent: "claude"}); got != "" {
		t.Fatalf("a session with nothing to read has a record:\n%s", got)
	}
}

// The whole way through a native fork: the side is a copy under a new id linked to the parent, the parent's
// transcript is byte for byte what it was, and the side is listed with parent_agent_id naming the parent.
func TestSideForksAndLinks(t *testing.T) {
	n, dir, id := forkFixture(t)
	parentPath := filepath.Join(dir, id+".jsonl")
	before, err := os.ReadFile(parentPath)
	if err != nil {
		t.Fatal(err)
	}
	n.state.put(id, sessionState{Cwd: "/work", Launcher: "claude"})
	n.forked = map[string]bool{id: true} // listed however short the fixture is (scanOffline)
	res, err := n.side(context.Background(), id, "what did we decide about the fruit?", "en", "")
	if err != nil {
		t.Fatal(err)
	}
	if res.SessionID == "" || res.SessionID == id {
		t.Fatalf("side %+v", res)
	}
	if after, _ := os.ReadFile(parentPath); string(after) != string(before) {
		t.Fatal("the parent's transcript changed")
	}
	if got := readUUIDs(t, filepath.Join(dir, res.SessionID+".jsonl"), res.SessionID); len(got) < 7 || got[6] != "a4" {
		t.Fatalf("the side's copy %v", got)
	}
	if st, _ := n.state.get(res.SessionID); st.SideOf != id || st.Cwd != "/work" {
		t.Fatalf("the side's record %+v", st)
	}
	var side *proto.Session
	list := n.sessionList(context.Background(), false)
	for i := range list {
		if list[i].SessionID == res.SessionID {
			side = &list[i]
		}
	}
	if side == nil {
		t.Fatal("the side is not listed")
	}
	if side.ParentAgentID() != id {
		t.Fatalf("the side's parent_agent_id %q, want %q", side.ParentAgentID(), id)
	}
}

func TestSideStartPreservesHostEffortLauncherAndCwd(t *testing.T) {
	t.Run("routes to enabled runtime host and forwards effort and fallback state", func(t *testing.T) {
		n, _ := runtimeNode(t)
		if _, err := n.handle(context.Background(), "engine.use", json.RawMessage(`{"hosts":["herdr","paseo"],"default":"herdr"}`)); err != nil {
			t.Fatal(err)
		}
		hello := paseoEngineHello()
		hello["caps"].(map[string]any)["readonly"] = true
		paseo := dialRuntime(t, n, hello)
		cwd := t.TempDir()
		var gotStart map[string]any
		paseo.mu.Lock()
		paseo.answer = func(method string, params json.RawMessage) (any, error) {
			if method == "session.start" {
				_ = json.Unmarshal(params, &gotStart)
				return map[string]any{"session": map[string]any{
					"session_id": "paseo-side-1",
					"agent":      "claude",
					"status":     "working",
					"cwd":        cwd,
				}}, nil
			}
			return map[string]any{"ok": true}, nil
		}
		paseo.mu.Unlock()

		const parentID = "paseo-parent-1"
		n.state.put(parentID, sessionState{
			Cwd:         cwd,
			Launcher:    "paseo-claude",
			Model:       "opus",
			ModelEffort: "high",
		})
		parent := proto.Session{
			SessionID:      parentID,
			Agent:          "claude",
			Host:           proto.EnginePaseo,
			Model:          "opus",
			PermissionMode: proto.ModePlan,
			Title:          "Parent chat",
		}
		id, err := n.sideStart(context.Background(), parent, "side question", "msg-1")
		if err != nil {
			t.Fatalf("sideStart failed: %v", err)
		}
		if id != "paseo-side-1" {
			t.Fatalf("side id = %q, want paseo-side-1", id)
		}
		if gotStart["cwd"] != cwd {
			t.Errorf("start cwd = %v, want %q", gotStart["cwd"], cwd)
		}
		if gotStart["launcher"] != "paseo-claude" {
			t.Errorf("start launcher = %v, want paseo-claude", gotStart["launcher"])
		}
		if gotStart["effort"] != "high" {
			t.Errorf("start effort = %v, want high", gotStart["effort"])
		}
		if gotStart["permission_mode"] != proto.ModePlan {
			t.Errorf("start permission_mode = %v, want %q", gotStart["permission_mode"], proto.ModePlan)
		}
	})

	t.Run("sideStartParams filters stale model effort, invalid effort, and disabled hosts", func(t *testing.T) {
		n, _ := testNode(t)
		n.state.put("s-stale", sessionState{Cwd: "/w/s", Launcher: "my_codex", Model: "gpt-old", ModelEffort: "ultra"})
		got := n.sideStartParams(proto.Session{
			SessionID: "s-stale",
			Agent:     "codex",
			Model:     "gpt-new",
			Host:      "tmux", // not an enabled engine host
		}, "q", "")
		if _, has := got["effort"]; has {
			t.Errorf("stale ModelEffort for old model must not be forwarded: %v", got)
		}
		if _, has := got["host"]; has {
			t.Errorf("disabled/unknown host must not be forwarded: %v", got)
		}
		if got["cwd"] != "/w/s" || got["launcher"] != "my_codex" {
			t.Errorf("state fallback cwd/launcher missing: %v", got)
		}

		// Custom Codex launcher name must still validate Codex effort levels using parent.Agent.
		gotCodex := n.sideStartParams(proto.Session{
			SessionID: "s-codex",
			Agent:     "codex",
			Launcher:  "my_codex",
			Cwd:       "/w/c",
			Effort:    "ultra",
		}, "q", "")
		if gotCodex["effort"] != "ultra" {
			t.Errorf("custom codex launcher effort = %v, want ultra", gotCodex["effort"])
		}

		// Invalid effort for TRAE ("auto") must be omitted instead of breaking session.start.
		gotTrae := n.sideStartParams(proto.Session{
			SessionID: "s-trae",
			Agent:     traexAgent,
			Cwd:       "/w/t",
			Effort:    effortAuto,
		}, "q", "")
		if _, has := gotTrae["effort"]; has {
			t.Errorf("invalid traex effort %q must be omitted: %v", effortAuto, gotTrae)
		}

		// Invalid parent permission_mode must be omitted, and invalid parent effort must not shadow valid fallback state effort.
		n.state.put("s-fallback", sessionState{Cwd: "/w/fb", Model: "gpt-5.4", ModelEffort: "high"})
		gotFallback := n.sideStartParams(proto.Session{
			SessionID:      "s-fallback",
			Agent:          traexAgent,
			Model:          "gpt-5.4",
			PermissionMode: "unknownMode",
			Effort:         effortAuto,
		}, "q", "")
		if _, has := gotFallback["permission_mode"]; has {
			t.Errorf("invalid permission_mode must be omitted: %v", gotFallback)
		}
		if gotFallback["effort"] != "high" {
			t.Errorf("valid fallback effort = %v, want high", gotFallback["effort"])
		}

		// Conversation-level AppEffort survives a model switch while stale ModelEffort is dropped.
		n.state.put("s-app-effort", sessionState{Cwd: "/w/ae", Model: "gpt-old", AppEffort: "medium", ModelEffort: "ultra"})
		gotAppEffort := n.sideStartParams(proto.Session{
			SessionID: "s-app-effort",
			Agent:     "codex",
			Model:     "gpt-new",
		}, "q", "")
		if gotAppEffort["effort"] != "medium" {
			t.Errorf("conversation-level AppEffort = %v, want medium across model switch", gotAppEffort["effort"])
		}

		// Invalid AppEffort must not shadow a valid matching ModelEffort.
		n.state.put("s-invalid-app-effort", sessionState{Cwd: "/w/iae", Model: "opus", AppEffort: "ultra", ModelEffort: "high"})
		gotInvalidApp := n.sideStartParams(proto.Session{
			SessionID: "s-invalid-app-effort",
			Agent:     "claude",
			Model:     "opus",
		}, "q", "")
		if gotInvalidApp["effort"] != "high" {
			t.Errorf("valid ModelEffort fallback = %v, want high when AppEffort is engine-invalid", gotInvalidApp["effort"])
		}
	})
}
