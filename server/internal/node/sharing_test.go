package node

import (
	"context"
	"encoding/json"
	"errors"
	"log"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/devicewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

func TestShareCreationResultDistinguishesAbsentAndPartialReceiptRequests(t *testing.T) {
	for _, tc := range []struct{ creation, incarnation, result string }{
		{"", "", "receipt_not_requested"},
		{"creation", "", "identity_missing"},
		{"", "incarnation", "identity_missing"},
	} {
		t.Run(tc.result+tc.creation, func(t *testing.T) {
			var line strings.Builder
			n := &Node{state: newState(), logger: log.New(&line, "", 0)}
			const id = "synthetic-start"
			out, err := n.creationResult(&proto.Session{SessionID: id}, nil, "", tc.creation, tc.incarnation)
			if err != nil || len(out.(map[string]any)) != 1 {
				t.Fatalf("unexpected reply: %+v %v", out, err)
			}
			if _, ok := n.state.get(id); ok || !strings.Contains(line.String(), `"result":"`+tc.result+`"`) {
				t.Fatalf("unexpected receipt state or log: %v %s", ok, line.String())
			}
		})
	}
}

func TestShareCreationResultPreservesReceiptAcrossStateUpdates(t *testing.T) {
	n := &Node{state: newState()}
	count := 0
	n.state.persist = func(id string, s sessionState) {
		if s.CreationID != "" {
			count++
		}
	}
	for _, id := range []string{"synthetic-terminal", "synthetic-async", "synthetic-runtime-launcher", "synthetic-engine-runtime"} {
		s := &proto.Session{SessionID: id, Launcher: "synthetic-launcher", Cwd: "/workspace", Starting: id == "synthetic-async"}
		if _, err := n.creationResult(s, nil, "", "creation:"+id, "incarnation:"+id); err != nil {
			t.Fatal(err)
		}
		n.state.put(id, sessionState{Launcher: "synthetic-launcher", Cwd: "/workspace"})
		state, ok := n.state.get(id)
		if !ok || state.CreationID != "creation:"+id || state.Incarnation != "incarnation:"+id {
			t.Fatal("state update lost immutable receipt")
		}
	}
	if count != 8 {
		t.Fatal("creation state was not emitted durably")
	}
	resumed := &proto.Session{SessionID: "synthetic-resume"}
	_, _ = n.creationResult(resumed, nil, "old-session", "new-creation", "new-incarnation")
	if _, ok := n.state.get(resumed.SessionID); ok {
		t.Fatal("resume established ownership receipt")
	}
	_, _ = n.creationResult(&proto.Session{SessionID: "synthetic-failed"}, errors.New("synthetic failure"), "", "new-creation", "new-incarnation")
	if _, ok := n.state.get("synthetic-failed"); ok {
		t.Fatal("failure established receipt")
	}
}

func TestShareProjectionRefusesAssistantSessions(t *testing.T) {
	home := t.TempDir()
	agentSID := "11111111-1111-4111-8111-111111111111"
	assistantProcSID := "22222222-2222-4222-8222-222222222222"
	assistantDirSID := "33333333-3333-4333-8333-333333333333"
	assistantStateSID := "44444444-4444-4444-8444-444444444444"

	sampleJSONL := []byte(`{"type":"user","uuid":"u1","origin":{"kind":"human"},"message":{"role":"user","content":"Hello"}}
{"type":"assistant","uuid":"a1","parentUuid":"u1","message":{"role":"assistant","content":"Hi there"}}
{"type":"system","subtype":"turn_duration","uuid":"e1","parentUuid":"a1"}
`)

	agentDir := filepath.Join(home, ".claude", "projects", "-tmp-workspace")
	assistantDir := filepath.Join(home, ".claude", "projects", "-home-dev--persona-assistant")
	if err := os.MkdirAll(agentDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(assistantDir, 0o755); err != nil {
		t.Fatal(err)
	}
	agentPath := filepath.Join(agentDir, agentSID+".jsonl")
	procPath := filepath.Join(agentDir, assistantProcSID+".jsonl")
	dirPath := filepath.Join(assistantDir, assistantDirSID+".jsonl")
	statePath := filepath.Join(agentDir, assistantStateSID+".jsonl")
	for _, p := range []string{agentPath, procPath, dirPath, statePath} {
		if err := os.WriteFile(p, sampleJSONL, 0o600); err != nil {
			t.Fatal(err)
		}
	}

	n := &Node{
		home:  home,
		state: newState(),
		paths: map[string]string{
			agentSID:          agentPath,
			assistantProcSID:  procPath,
			assistantDirSID:   dirPath,
			assistantStateSID: statePath,
		},
	}
	n.processes.Register(assistantProcSID, "", &assistantProc{})
	n.state.put(assistantStateSID, sessionState{RuntimeAssistant: true, Cwd: filepath.Join(home, ".persona", "assistant")})

	project := func(sid string) devicewire.ShareProjection {
		t.Helper()
		raw, err := json.Marshal(devicewire.ShareProjectionRequest{
			Inspect:     true,
			SessionID:   wireids.SessionID(sid),
			Incarnation: "inc-1",
		})
		if err != nil {
			t.Fatal(err)
		}
		got, err := n.shareProjection(context.Background(), raw)
		if err != nil {
			t.Fatalf("shareProjection(%s) error: %v", sid, err)
		}
		return got
	}

	// Ordinary Agent transcript still projects cleanly.
	okProj := project(agentSID)
	if !okProj.Complete || len(okProj.Messages) == 0 {
		t.Fatalf("ordinary agent session failed to project: %+v", okProj)
	}

	// Assistant conversations are refused with source_unsupported (never projected).
	for _, tc := range []struct {
		name string
		sid  string
	}{
		{"live_assistant_proc", assistantProcSID},
		{"assistant_transcript_dir", assistantDirSID},
		{"runtime_assistant_state", assistantStateSID},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := project(tc.sid)
			if got.Complete || got.Reason != "source_unsupported" || len(got.Messages) != 0 {
				t.Fatalf("assistant session %s projected = %+v, want Complete=false Reason=source_unsupported Messages=[]", tc.name, got)
			}
		})
	}
}
