package hub

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/testkit/fakeexe"
)

func TestAssistantStartModelPersistsAcrossFollowUpsAndRefusesRemovedModel(t *testing.T) {
	h := newTestHub(t)
	h.store = &batchAssistantStore{assistantStore: &assistantStore{memStore: newMemStore(), cfg: assistant.Settings{MachineID: "box"}}}
	m := newMachine(h, MachineConfig{ID: "box", Name: "Work Box"})
	h.byID["box"] = m
	h.machines = append(h.machines, m)

	hubIn, nodeOut := io.Pipe()
	nodeIn, hubOut := io.Pipe()
	hubPeer, nodePeer := rpc.New("h", hubOut), rpc.New("n", nodeOut)

	var (
		mu       sync.Mutex
		nextSeq  int
		sentRPCs []map[string]any
		offered  = []proto.AgentModel{
			{ID: "synth-alpha", Name: "Synth Alpha", Efforts: []string{"low", "high"}},
			{ID: "synth-beta", Name: "Synth Beta", Efforts: []string{"low", "medium", "high"}},
			{ID: "synth-gamma", Name: "Synth Gamma", Efforts: []string{"low", "high"}},
		}
	)
	nodePeer.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "launchers.list":
			return map[string]any{"launchers": []any{}}, nil
		case "launchers.model.check":
			return map[string]any{"ok": true, "agent": "claude"}, nil
		case "launchers.models":
			var req struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(params, &req)
			if req.Name == "synth-fixed-claude" {
				mu.Lock()
				modelsCopy := slices.Clone(offered)
				mu.Unlock()
				return proto.LauncherModels{Agent: "claude", ModelPolicy: proto.ModelPolicyFixed, Models: modelsCopy}, nil
			}
			return nil, &rpc.Error{Code: "not_found", Message: "unknown launcher"}
		case "assistant.send", "session.send":
			var p map[string]any
			_ = json.Unmarshal(params, &p)
			mu.Lock()
			sentRPCs = append(sentRPCs, p)
			sid, _ := p["session_id"].(string)
			if sid == "" {
				nextSeq++
				sid = fmt.Sprintf("conv-%d", nextSeq)
			}
			mu.Unlock()
			return map[string]any{"ok": true, "session_id": sid}, nil
		}
		return map[string]any{"ok": true}, nil
	}

	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = hubOut.Close(); _ = nodeOut.Close() })
	go func() { _ = hubPeer.Serve(ctx, hubIn) }()
	go func() { _ = nodePeer.Serve(ctx, nodeIn) }()

	m.mu.Lock()
	m.peer, m.online = hubPeer, true
	m.info.Home = "/home/u"
	m.info.ClaudeVersion = "2.1.0"
	m.mu.Unlock()

	connectAssistant(t, h)
	mux := h.routes()
	extToken := extTokensOf(t, h).issue("lark-extension", "Lark", []string{extension.ScopeAssistantAsk, extension.ScopeAgentsRead, extension.ScopeAgentsControl})

	saveFixedChannel := func(models []proto.ChannelModel) {
		t.Helper()
		body, _ := json.Marshal(proto.ChannelConfig{
			DisplayName: "Synth Fixed",
			BaseURL:     "https://fixed.example.com/v1",
			APIKey:      "sk-example-fixed",
			Endpoints:   []proto.ChannelEndpoint{{Protocol: proto.ProtocolAnthropicMessages}},
			Models:      models,
			ModelPolicy: &proto.ModelPolicy{Mode: proto.ModelPolicyFixed},
		})
		if code, out := call(t, mux, http.MethodPut, "/api/v1/execution/channels/synth-fixed", h.cfg.Token, string(body)); code != http.StatusOK {
			t.Fatalf("save fixed channel: %d %v", code, out)
		}
	}
	saveFixedChannel([]proto.ChannelModel{
		{Canonical: "synth-alpha", Name: "Synth Alpha", Efforts: []string{"low", "high"}},
		{Canonical: "synth-beta", Name: "Synth Beta", Efforts: []string{"low", "medium", "high"}},
		{Canonical: "synth-gamma", Name: "Synth Gamma", Efforts: []string{"low", "high"}},
	})
	setLarkAgentPurpose := func(provider, model, effort string) {
		t.Helper()
		code, cur := call(t, mux, http.MethodGet, "/api/v1/model-config/purposes/lark.agent", h.cfg.Token, "")
		if code != http.StatusOK {
			t.Fatalf("GET lark.agent purpose: %d %v", code, cur)
		}
		pMap, _ := cur["purpose"].(map[string]any)
		rev, _ := pMap["revision"].(float64)
		patch := map[string]any{
			"revision": int64(rev),
			"provider": provider,
		}
		if model != "" {
			patch["model"] = model
		}
		if effort != "" {
			patch["effort"] = effort
		}
		body, _ := json.Marshal(patch)
		if code, out := call(t, mux, http.MethodPatch, "/api/v1/model-config/purposes/lark.agent", h.cfg.Token, string(body)); code != http.StatusOK {
			t.Fatalf("PATCH lark.agent purpose: %d %v", code, out)
		}
	}
	// Bind lark.agent to launcher default ("") so any silent fallback would clear the model to "".
	setLarkAgentPurpose("launcher.synth-fixed-claude", "", "")

	lastSent := func() map[string]any {
		mu.Lock()
		defer mu.Unlock()
		return sentRPCs[len(sentRPCs)-1]
	}
	sentCount := func() int {
		mu.Lock()
		defer mu.Unlock()
		return len(sentRPCs)
	}
	pushNodeSessions := func(list ...proto.Session) {
		raw, _ := json.Marshal(map[string]any{"sessions": list})
		m.onEvent("sessions.changed", raw)
		editSessions(m, func([]proto.Session) []proto.Session { return list })
	}

	// 1. Open a lark.agent conversation as an extension with an explicit non-default model and effort.
	code, out := call(t, mux, http.MethodPost, "/api/v1/assistant/conversations", extToken,
		`{"purpose":"lark.agent","machine_id":"box","launcher":"synth-fixed-claude","model":"synth-beta","effort":"high","prompt":"turn 1"}`)
	if code != http.StatusOK {
		t.Fatalf("start explicit lark.agent = %d %v", code, out)
	}
	sessMap, _ := out["session"].(map[string]any)
	sid, _ := sessMap["session_id"].(string)
	if sid == "" || sessMap["requested_model"] != "synth-beta" {
		t.Fatalf("start response missing requested_model: %v", sessMap)
	}
	pickMap, _ := sessMap["model_pick"].(map[string]any)
	if pickMap["launcher"] != "synth-fixed-claude" || pickMap["model"] != "synth-beta" || pickMap["effort"] != "high" {
		t.Fatalf("start response missing model_pick: %v", sessMap)
	}
	turn1 := lastSent()
	if turn1["launcher"] != "synth-fixed-claude" || turn1["model"] != "synth-beta" || turn1["effort"] != "high" {
		t.Fatalf("turn 1 RPC params = %v", turn1)
	}
	turn1FP, _ := turn1["model_fingerprint"].(string)
	turn1ProcFP, _ := turn1["proc_fingerprint"].(string)
	if turn1FP == "" || turn1ProcFP == "" {
		t.Fatalf("turn 1 missing fingerprints: %v", turn1)
	}

	// 2. Before the first reply arrives, even if an older node reports model="" and requested_model="",
	// the hub surfaces requested_model and model_pick from the persisted pick.
	empty := ""
	pushNodeSessions(proto.Session{
		MachineID:      "box",
		SessionID:      sid,
		Assistant:      true,
		Launcher:       "synth-fixed-claude",
		Agent:          "claude",
		Cwd:            "/home/u/.persona/assistant",
		Model:          "",
		RequestedModel: &empty,
		Status:         proto.StatusWorking,
		State:          proto.StateWorking,
	})
	eventually(t, 5*time.Second, "pre-reply session decorated with requested_model", func() bool {
		code, listOut := call(t, mux, http.MethodGet, "/api/v1/assistant", h.cfg.Token, "")
		if code != http.StatusOK {
			return false
		}
		convs, _ := listOut["conversations"].([]any)
		for _, raw := range convs {
			row, _ := raw.(map[string]any)
			if row["session_id"] == sid && row["requested_model"] == "synth-beta" {
				if mp, _ := row["model_pick"].(map[string]any); mp["model"] == "synth-beta" {
					return true
				}
			}
		}
		return false
	})

	// 3. Follow-up message without model (as sent by mobile/web) keeps exact model, effort, and fingerprints.
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 2 without model"}`)
	if code != http.StatusOK {
		t.Fatalf("turn 2 send = %d %v", code, out)
	}
	turn2 := lastSent()
	if turn2["launcher"] != "synth-fixed-claude" || turn2["model"] != "synth-beta" || turn2["effort"] != "high" {
		t.Fatalf("turn 2 reverted model: %v", turn2)
	}
	if turn2["model_fingerprint"] != turn1FP || turn2["proc_fingerprint"] != turn1ProcFP {
		t.Fatalf("turn 2 fingerprints drifted: got (%v, %v), want (%q, %q)", turn2["model_fingerprint"], turn2["proc_fingerprint"], turn1FP, turn1ProcFP)
	}

	// 4. Restart the manager and change lark.agent's default binding: persisted pick still holds.
	restartAssistant(t, h)
	setLarkAgentPurpose("launcher.synth-fixed-claude", "synth-alpha", "low")
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 3 after restart"}`)
	if code != http.StatusOK {
		t.Fatalf("turn 3 after restart = %d %v", code, out)
	}
	turn3 := lastSent()
	if turn3["launcher"] != "synth-fixed-claude" || turn3["model"] != "synth-beta" || turn3["effort"] != "high" {
		t.Fatalf("turn 3 after restart did not keep persisted start model: %v", turn3)
	}

	// 5. Follow-up message with an explicit model takes effect AND becomes the persisted model for later turns.
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token,
		`{"text":"turn 4 switch","model":"synth-gamma","effort":"low"}`)
	if code != http.StatusOK {
		t.Fatalf("turn 4 explicit model = %d %v", code, out)
	}
	if p := lastSent(); p["launcher"] != "synth-fixed-claude" || p["model"] != "synth-gamma" || p["effort"] != "low" {
		t.Fatalf("turn 4 explicit model params = %v", p)
	}
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 5 after message switch"}`)
	if code != http.StatusOK {
		t.Fatalf("turn 5 model-less = %d %v", code, out)
	}
	if p := lastSent(); p["launcher"] != "synth-fixed-claude" || p["model"] != "synth-gamma" || p["effort"] != "low" {
		t.Fatalf("turn 5 did not keep explicit message switch: %v", p)
	}

	// 6. Switching via PUT /api/v1/assistant/conversations/{id}/model takes effect and persists.
	code, out = call(t, mux, http.MethodPut, "/api/v1/assistant/conversations/"+sid+"/model", h.cfg.Token,
		`{"machine_id":"box","launcher":"synth-fixed-claude","model":"synth-beta","effort":"medium"}`)
	if code != http.StatusOK {
		t.Fatalf("PUT model = %d %v", code, out)
	}
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 6 after app switch"}`)
	if code != http.StatusOK {
		t.Fatalf("turn 6 after PUT = %d %v", code, out)
	}
	if p := lastSent(); p["launcher"] != "synth-fixed-claude" || p["model"] != "synth-beta" || p["effort"] != "medium" {
		t.Fatalf("turn 6 did not keep App switch: %v", p)
	}

	// 7. Remove the remembered model from the fixed channel: model-less follow-up is refused (409 model_not_offered)
	// instead of silently substituting another model.
	mu.Lock()
	offered = []proto.AgentModel{
		{ID: "synth-alpha", Name: "Synth Alpha", Efforts: []string{"low", "high"}},
		{ID: "synth-gamma", Name: "Synth Gamma", Efforts: []string{"low", "high"}},
	}
	mu.Unlock()
	saveFixedChannel([]proto.ChannelModel{
		{Canonical: "synth-alpha", Name: "Synth Alpha", Efforts: []string{"low", "high"}},
		{Canonical: "synth-gamma", Name: "Synth Gamma", Efforts: []string{"low", "high"}},
	})
	beforeRefusal := sentCount()
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 7 after catalog removal"}`)
	if code != http.StatusConflict || out["code"] != proto.CodeModelNotOffered {
		t.Fatalf("removed remembered model = %d %v, want 409 model_not_offered", code, out)
	}
	if avail := stringSlice(out["available_models"]); !slices.Equal(avail, []string{"synth-alpha", "synth-gamma"}) {
		t.Fatalf("available_models = %v, want [synth-alpha synth-gamma]", avail)
	}
	if sentCount() != beforeRefusal {
		t.Fatalf("node RPC must not run when remembered model is no longer offered")
	}

	// 8. A conversation opened without an explicit launcher or model keeps no pick and continues following lark.agent.
	code, out = call(t, mux, http.MethodPost, "/api/v1/assistant/conversations", extToken,
		`{"purpose":"lark.agent","machine_id":"box","prompt":"default start"}`)
	if code != http.StatusOK {
		t.Fatalf("default lark.agent start = %d %v", code, out)
	}
	defSess, _ := out["session"].(map[string]any)
	defSID, _ := defSess["session_id"].(string)
	if defSess["model_pick"] != nil {
		t.Fatalf("default start unexpectedly persisted model_pick: %v", defSess["model_pick"])
	}
	pushNodeSessions(
		proto.Session{MachineID: "box", SessionID: sid, Assistant: true, Launcher: "synth-fixed-claude", Agent: "claude", Cwd: "/home/u/.persona/assistant"},
		proto.Session{MachineID: "box", SessionID: defSID, Assistant: true, Launcher: "synth-fixed-claude", Agent: "claude", Cwd: "/home/u/.persona/assistant", Model: "synth-alpha"},
	)
	setLarkAgentPurpose("launcher.synth-fixed-claude", "synth-gamma", "high")
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+defSID+"/messages", h.cfg.Token, `{"text":"follow purpose update"}`)
	if code != http.StatusOK {
		t.Fatalf("default conv follow-up = %d %v", code, out)
	}
	if p := lastSent(); p["launcher"] != "synth-fixed-claude" || p["model"] != "synth-gamma" || p["effort"] != "high" {
		t.Fatalf("default conversation stopped following lark.agent: %v", p)
	}

	// 9. When a follow-up message on a default-opened lark.agent conversation explicitly names a model, that model
	// persists for subsequent model-less follow-ups.
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+defSID+"/messages", h.cfg.Token,
		`{"text":"explicit model on default lark conv","model":"synth-alpha","effort":"low"}`)
	if code != http.StatusOK {
		t.Fatalf("default conv explicit model = %d %v", code, out)
	}
	if p := lastSent(); p["launcher"] != "synth-fixed-claude" || p["model"] != "synth-alpha" || p["effort"] != "low" {
		t.Fatalf("default conv explicit model params = %v", p)
	}
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+defSID+"/messages", h.cfg.Token,
		`{"text":"follow-up after explicit model on default lark conv"}`)
	if code != http.StatusOK {
		t.Fatalf("default conv model-less after switch = %d %v", code, out)
	}
	if p := lastSent(); p["launcher"] != "synth-fixed-claude" || p["model"] != "synth-alpha" || p["effort"] != "low" {
		t.Fatalf("default conv did not keep explicit follow-up model: %v", p)
	}
}

func TestAssistantStartModelEndToEndWithRealNodeAndFakeClaude(t *testing.T) {
	// Keep $HOME short so runner unix sockets stay well under OS path limits.
	home, err := os.MkdirTemp("", "p-e2e-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	fakeDir := filepath.Join(home, "fake")
	binDir := filepath.Join(home, "bin")
	for _, dir := range []string{fakeDir, binDir} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}

	const fakeClaudeScript = `#!/bin/sh
case " $* " in
  *" auth status "*)
    echo '{"loggedIn":true}'
    exit 0 ;;
  *" --version "*)
    echo '2.1.0 (Claude Code)'
    exit 0 ;;
esac
printf '%s\n' "$*" >> "$CLI_FAKE_DIR/cli-argv"
echo '{"type":"system","subtype":"init"}'
while IFS= read -r line; do
  printf '%s\n' "$line" >> "$CLI_FAKE_DIR/stdin.jsonl"
  case "$line" in
    *'"type":"control_request"'*)
      id=$(printf '%s' "$line" | sed -n 's/.*"request_id":"\([^"]*\)".*/\1/p')
      echo "{\"type\":\"control_response\",\"response\":{\"subtype\":\"success\",\"request_id\":\"$id\"}}" ;;
    *'"type":"user"'*)
      echo '{"type":"stream_event","event":{"type":"message_start","message":{"usage":{"input_tokens":5}}},"parent_tool_use_id":null}'
      echo '{"type":"stream_event","event":{"type":"content_block_delta","delta":{"type":"text_delta","text":"ok"}},"parent_tool_use_id":null}'
      echo '{"type":"stream_event","event":{"type":"message_stop"},"parent_tool_use_id":null}'
      echo '{"type":"result","subtype":"success","result":"ok"}' ;;
  esac
done
`
	// claude.exe beside the script on Windows: PowerShell hands an extensionless #! file to "Choose an app" (#33155).
	fakeexe.WriteMode(t, filepath.Join(binDir, "claude"), fakeClaudeScript, 0o700)
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("CLI_FAKE_DIR", fakeDir)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	n, err := node.New("test")
	if err != nil {
		t.Fatal(err)
	}

	h := newTestHub(t)
	h.store = &batchAssistantStore{assistantStore: &assistantStore{memStore: newMemStore(), cfg: assistant.Settings{MachineID: "box"}}}
	m := newMachine(h, MachineConfig{ID: "box", Name: "Work Box"})
	h.byID["box"] = m
	h.machines = append(h.machines, m)

	h2nR, h2nW := io.Pipe()
	n2hR, n2hW := io.Pipe()
	var (
		stateMu    sync.Mutex
		nodeStates = map[string]json.RawMessage{}
	)
	peer := rpc.New("h", h2nW)
	peer.OnEvent = func(event string, params json.RawMessage) {
		switch event {
		case "sessions.changed":
			var p struct {
				Sessions []proto.Session `json:"sessions"`
			}
			if json.Unmarshal(params, &p) == nil {
				m.mu.Lock()
				m.sessions = p.Sessions
				m.raws, m.rawsOf = nil, keptList{}
				m.mu.Unlock()
			}
		case "state.put":
			var p struct {
				SessionID string          `json:"session_id"`
				State     json.RawMessage `json:"state"`
			}
			if json.Unmarshal(params, &p) == nil && p.SessionID != "" {
				stateMu.Lock()
				nodeStates[p.SessionID] = slices.Clone(p.State)
				stateMu.Unlock()
			}
		}
		m.onEvent(event, params)
	}
	peer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "state.load":
			stateMu.Lock()
			cp := make(map[string]json.RawMessage, len(nodeStates))
			for k, v := range nodeStates {
				cp[k] = v
			}
			stateMu.Unlock()
			return map[string]any{"sessions": cp}, nil
		case "assistant.lark":
			return proto.AssistantLark{}, nil
		case "assistant.context":
			return map[string]any{"text": ""}, nil
		}
		return m.onRequest(ctx, method, params)
	}

	ctx, cancel := context.WithCancel(context.Background())
	nodeDone := make(chan struct{})
	t.Cleanup(func() {
		cancel()
		_ = h2nW.Close()
		_ = n2hW.Close()
		_ = h2nR.Close()
		_ = n2hR.Close()
		select {
		case <-nodeDone:
		case <-time.After(3 * time.Second):
		}
	})
	go func() { _ = peer.Serve(ctx, n2hR) }()
	go func() {
		defer close(nodeDone)
		_ = node.ServeStandalone(ctx, n, node.DefaultLocalConfig(), h2nR, n2hW)
	}()

	m.mu.Lock()
	m.peer, m.online = peer, true
	m.info.Home = home
	m.info.ClaudeVersion = "2.1.0"
	m.mu.Unlock()

	// Wait until the real node finishes its RPC listener setup and open its session listing gate.
	eventually(t, 5*time.Second, "real node answers node.info", func() bool {
		var info proto.NodeInfo
		return peer.Call(ctx, "node.info", map[string]any{}, &info) == nil
	})
	var initSessions map[string]any
	if err := peer.Call(ctx, "sessions.list", map[string]any{}, &initSessions); err != nil {
		t.Fatalf("sessions.list: %v", err)
	}

	connectAssistant(t, h)
	mux := h.routes()
	extToken := extTokensOf(t, h).issue("lark-extension", "Lark", []string{extension.ScopeAssistantAsk, extension.ScopeAgentsRead, extension.ScopeAgentsControl})
	// Bind lark.agent to claude default (no model) so reverting on Turn 2 would strip --model to "".
	if code, out := call(t, mux, http.MethodPatch, "/api/v1/model-config/purposes/lark.agent", h.cfg.Token,
		`{"revision":0,"provider":"launcher.claude"}`); code != http.StatusOK {
		t.Fatalf("PATCH lark.agent: %d %v", code, out)
	}

	readFile := func(name string) string {
		b, _ := os.ReadFile(filepath.Join(fakeDir, name))
		return string(b)
	}
	spawnCount := func() int {
		n := 0
		for _, line := range strings.Split(readFile("cli-argv"), "\n") {
			if strings.Contains(line, "--session-id") || strings.Contains(line, "--resume") {
				n++
			}
		}
		return n
	}
	userTurnCount := func() int {
		return strings.Count(readFile("stdin.jsonl"), `"type":"user"`)
	}
	waitIdle := func(sid string, wantTurns int) proto.Session {
		t.Helper()
		var settled proto.Session
		eventually(t, 10*time.Second, fmt.Sprintf("turn %d done", wantTurns), func() bool {
			if userTurnCount() < wantTurns {
				return false
			}
			var listed struct {
				Sessions []proto.Session `json:"sessions"`
			}
			if err := peer.Call(ctx, "sessions.list", map[string]any{}, &listed); err != nil {
				return false
			}
			m.mu.Lock()
			m.sessions = listed.Sessions
			m.raws, m.rawsOf = nil, keptList{}
			m.mu.Unlock()
			for _, s := range listed.Sessions {
				if s.SessionID == sid && (s.Status == proto.StatusIdle || s.Status == proto.StatusDone) {
					settled = s
					return true
				}
			}
			return false
		})
		return settled
	}

	// Turn 1: open a lark.agent conversation as an extension with explicit model and effort.
	code, out := call(t, mux, http.MethodPost, "/api/v1/assistant/conversations", extToken,
		`{"purpose":"lark.agent","machine_id":"box","launcher":"claude","model":"synth-sonnet","effort":"high","prompt":"turn 1"}`)
	if code != http.StatusOK {
		t.Fatalf("E2E start = %d %v", code, out)
	}
	sessMap, _ := out["session"].(map[string]any)
	sid, _ := sessMap["session_id"].(string)
	if sid == "" || sessMap["requested_model"] != "synth-sonnet" {
		t.Fatalf("E2E start session = %v", sessMap)
	}
	t.Cleanup(func() {
		_, _ = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/kill", h.cfg.Token, `{}`)
	})
	persistedNodeModel := func(sid string) string {
		stateMu.Lock()
		raw := nodeStates[sid]
		stateMu.Unlock()
		var st struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(raw, &st)
		return st.Model
	}
	s1 := waitIdle(sid, 1)
	if s1.RequestedModel == nil || *s1.RequestedModel != "synth-sonnet" {
		t.Fatalf("node session after turn 1 missing requested_model: %+v", s1)
	}
	if got := persistedNodeModel(sid); got != "synth-sonnet" {
		t.Fatalf("persisted node_model after turn 1 = %q, want synth-sonnet", got)
	}
	argv := readFile("cli-argv")
	if spawnCount() != 1 || !strings.Contains(argv, "--model synth-sonnet") {
		t.Fatalf("expected 1 claude spawn with --model synth-sonnet, got count=%d argv=%q", spawnCount(), argv)
	}

	// Turn 2: model-less follow-up from App stays in the same process with zero restarts and no set_model revert.
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 2 from app"}`)
	if code != http.StatusOK {
		t.Fatalf("E2E turn 2 = %d %v", code, out)
	}
	s2 := waitIdle(sid, 2)
	if s2.RequestedModel == nil || *s2.RequestedModel != "synth-sonnet" {
		t.Fatalf("node session after model-less turn 2 lost requested_model: %+v", s2)
	}
	if got := persistedNodeModel(sid); got != "synth-sonnet" {
		t.Fatalf("persisted node_model after model-less turn 2 = %q, want synth-sonnet", got)
	}
	if spawnCount() != 1 {
		t.Fatalf("model-less follow-up restarted claude (%d spawns): argv=%q", spawnCount(), readFile("cli-argv"))
	}
	if strings.Contains(readFile("stdin.jsonl"), `"subtype":"set_model"`) {
		t.Fatalf("model-less follow-up unexpectedly sent set_model: %s", readFile("stdin.jsonl"))
	}

	// Turn 3: explicit model on follow-up message live-switches and persists.
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token,
		`{"text":"turn 3 switch","model":"synth-haiku","effort":"low"}`)
	if code != http.StatusOK {
		t.Fatalf("E2E turn 3 = %d %v", code, out)
	}
	s3 := waitIdle(sid, 3)
	if s3.RequestedModel == nil || *s3.RequestedModel != "synth-haiku" {
		t.Fatalf("node session after explicit switch missing requested_model=synth-haiku: %+v", s3)
	}
	if stdin := readFile("stdin.jsonl"); !strings.Contains(stdin, `"subtype":"set_model"`) || !strings.Contains(stdin, `"model":"synth-haiku"`) {
		t.Fatalf("explicit switch did not live-switch to synth-haiku: %s", stdin)
	}
	setModelAfterTurn3 := strings.Count(readFile("stdin.jsonl"), `"subtype":"set_model"`)

	// Turn 4: subsequent model-less follow-up stays on synth-haiku without restarting or reverting.
	code, out = call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+sid+"/messages", h.cfg.Token, `{"text":"turn 4 after switch"}`)
	if code != http.StatusOK {
		t.Fatalf("E2E turn 4 = %d %v", code, out)
	}
	s4 := waitIdle(sid, 4)
	if s4.RequestedModel == nil || *s4.RequestedModel != "synth-haiku" {
		t.Fatalf("node session after turn 4 lost switched requested_model: %+v", s4)
	}
	if got := persistedNodeModel(sid); got != "synth-haiku" {
		t.Fatalf("persisted node_model after turn 4 = %q, want synth-haiku", got)
	}
	if spawnCount() != 1 {
		t.Fatalf("turn 4 restarted claude (%d spawns): argv=%q", spawnCount(), readFile("cli-argv"))
	}
	if got := strings.Count(readFile("stdin.jsonl"), `"subtype":"set_model"`); got != setModelAfterTurn3 {
		t.Fatalf("turn 4 triggered unexpected set_model (%d -> %d): %s", setModelAfterTurn3, got, readFile("stdin.jsonl"))
	}
}

func TestUnpickedMainAndTaskKeepFollowingAssistantSetting(t *testing.T) {
	h := newTestHub(t)
	h.store = &assistantStore{memStore: newMemStore(), cfg: assistant.Settings{MachineID: "box", Launcher: "ccc", Main: "main-1"}}
	m := newMachine(h, MachineConfig{ID: "box", Name: "box"})
	h.byID["box"] = m
	h.machines = append(h.machines, m)

	hubIn, nodeOut := io.Pipe()
	nodeIn, hubOut := io.Pipe()
	hubPeer, nodePeer := rpc.New("h", hubOut), rpc.New("n", nodeOut)
	var mu sync.Mutex
	var got map[string]any
	nodePeer.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		switch method {
		case "session.send":
			mu.Lock()
			got = map[string]any{}
			_ = json.Unmarshal(params, &got)
			mu.Unlock()
		case "launchers.list":
			return map[string]any{"launchers": []any{map[string]any{"name": "other"}, map[string]any{"name": "ccc"}}}, nil
		}
		return map[string]any{"ok": true}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = hubOut.Close(); _ = nodeOut.Close() })
	go func() { _ = hubPeer.Serve(ctx, hubIn) }()
	go func() { _ = nodePeer.Serve(ctx, nodeIn) }()

	m.mu.Lock()
	m.peer, m.online = hubPeer, true
	m.info.Home = "/home/u"
	m.sessions = []proto.Session{
		{SessionID: "main-1", Launcher: "ccc", Assistant: true, Cwd: "/home/u/.persona/assistant"},
		{SessionID: "daily-4", Launcher: "ccc", Assistant: true, Cwd: "/home/u/.persona/assistant"},
	}
	m.mu.Unlock()
	seedTasks(t, h, schedule.Task{ID: "r", Title: "Daily", Repeat: "daily", Time: "09:00", Enabled: true, RunMachineID: "box", RunSessionID: "daily-4"})
	if err := h.store.PutSetting(context.Background(), "execution.discovered_opt_in", map[string]any{
		"version":     1,
		"initialized": true,
		"enabled": []map[string]any{
			{"machine": "box", "launcher": "other", "enabled": true},
			{"machine": "box", "launcher": "ccc", "enabled": true},
		},
	}); err != nil {
		t.Fatal(err)
	}
	connectAssistant(t, h)
	mux := h.routes()

	for _, tc := range []struct{ sid, body, wantLauncher, wantModel string }{
		{"main-1", `{"text":"hi","launcher":"other"}`, "other", ""},
		{"main-1", `{"text":"plain after launcher"}`, "ccc", ""},
		{"main-1", `{"text":"hi","model":"m3"}`, "ccc", "m3"},
		{"main-1", `{"text":"plain after model"}`, "ccc", ""},
		{"daily-4", `{"text":"hi","launcher":"other"}`, "other", ""},
		{"daily-4", `{"text":"plain task after launcher"}`, "ccc", ""},
	} {
		if code, out := call(t, mux, http.MethodPost, "/api/v1/sessions/box/"+tc.sid+"/messages", h.cfg.Token, tc.body); code != http.StatusOK {
			t.Fatalf("%s %s: %d %v", tc.sid, tc.body, code, out)
		}
		mu.Lock()
		l, _ := got["launcher"].(string)
		model, _ := got["model"].(string)
		mu.Unlock()
		if l != tc.wantLauncher || model != tc.wantModel {
			t.Errorf("%s %s: launcher=%q model=%q, want (%q, %q)", tc.sid, tc.body, l, model, tc.wantLauncher, tc.wantModel)
		}
	}
}
