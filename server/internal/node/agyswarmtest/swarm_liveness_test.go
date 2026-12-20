package agyswarmtest_test

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/fleetstate"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func listedRow(t *testing.T, hub *rpc.Peer, id string) proto.Session {
	t.Helper()
	var out struct {
		Sessions []proto.Session `json:"sessions"`
	}
	if err := hub.Call(t.Context(), "sessions.list", map[string]any{}, &out); err != nil {
		t.Fatalf("sessions.list: %v", err)
	}
	for _, s := range out.Sessions {
		if s.SessionID == id {
			return s
		}
	}
	t.Fatalf("%s is not listed: %+v", id, out.Sessions)
	return proto.Session{}
}

// What the manager makes of a Swarm coordinator's row once its own turn is over (#34430): at work, its finished push
// held, while a worker works; done when all wait or stopped, or when members.json only still says a worker works.
func TestSwarmKeepsItsCoordinatorAtWorkForTheManager(t *testing.T) {
	hub, sock, cleanup := startStandaloneNode(t)
	defer cleanup()
	data := filepath.Join(t.TempDir(), "agy2", ".gemini", "antigravity-cli")
	coordinator, plain := "agy2-"+coordUUID, "agy2-"+plainUUID
	members := filepath.Join(data, "brain", coordUUID, ".system_generated", "swarm", "members.json")
	transcript := filepath.Join(data, "brain", worker1UUID, ".system_generated", "logs", "transcript.jsonl")
	if err := os.MkdirAll(filepath.Dir(transcript), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(data, "brain", plainUUID), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(transcript, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-2 * time.Hour)
	age := func(path string) {
		t.Helper()
		if err := os.Chtimes(path, old, old); err != nil {
			t.Fatal(err)
		}
	}
	writeSwarmFixture(t, data, coordUUID, "Parser", true)
	age(members)
	rt := connectFakeRuntime(t, sock, "agy2", "agy", data, []proto.Session{
		{SessionID: coordinator, Agent: "agy", Title: "Coordinator", Status: proto.StatusDone},
		{SessionID: plain, Agent: "agy", Title: "Plain", Status: proto.StatusDone},
	})
	defer rt.Close()
	waitUntilSessionKnown(t, hub, coordinator)

	check := func(when string, atWork bool) {
		t.Helper()
		row := listedRow(t, hub, coordinator)
		host := fleetstate.AgentState(row, time.Time{})
		if host != proto.StateUnread {
			t.Fatalf("%s: the coordinator's own turn is %q, want it over", when, host)
		}
		state, background := fleetstate.StateWithBackground(host, row)
		// BackgroundRunning is what holds the finished push (agent_done) and the to-do's triage.
		if held := todoruntime.BackgroundRunning(row); held != atWork || background != atWork || (state == proto.StateWorking) != atWork {
			t.Fatalf("%s: state %q, push held %v, want at work %v (background %+v)", when, state, held, atWork, row.Background)
		}
	}

	check("worker-a is in a long turn", true)
	age(transcript)
	check("worker-a left no sign of life for two hours", false)
	writeSwarmFixture(t, data, coordUUID, "Parser", false)
	check("every worker is killed", false)
	writeSwarmFixture(t, data, coordUUID, "Parser", true)
	check("worker-a was just put to work", true)
	writeSwarmFixture(t, data, coordUUID, "Parser", false)
	check("every worker is killed", false)
	if row := listedRow(t, hub, plain); len(row.Background) != 0 {
		t.Fatalf("a session with no Swarm has background work: %+v", row.Background)
	}
}
