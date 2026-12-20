package node

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/acceptloop"
	"github.com/nwverse/persona/server/internal/agentexec/claude/peer"
	"github.com/nwverse/persona/server/internal/agentexec/cursor"
	"github.com/nwverse/persona/server/internal/agentexec/termhost/hostproc"
	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/herdr"
	"github.com/nwverse/persona/server/internal/herdrcore"
	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/localport"
	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/moduleswitch"
	"github.com/nwverse/persona/server/internal/node/agygeminidir"
	"github.com/nwverse/persona/server/internal/node/codexapptest"
	"github.com/nwverse/persona/server/internal/node/larkgateport"
	"github.com/nwverse/persona/server/internal/node/workspace/gitops"
	"github.com/nwverse/persona/server/internal/nodeclient"
	"github.com/nwverse/persona/server/internal/orcart"
	"github.com/nwverse/persona/server/internal/orcart/orcarttest"
	"github.com/nwverse/persona/server/internal/osproc/osproctest"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/runtimepkg"
	"github.com/nwverse/persona/server/internal/testkit/fakeexe"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Shared test helpers for the node compile shards (W10-1e0, Refs #33387). This file is compiled in every shard: it
// carries no //go:build shard tag and must stay free of Test/Benchmark/Fuzz/Example functions. Helpers referenced by
// more than one shard, or by an untagged test, live here so each `-tags node_shard[,node_<cluster>]` build resolves.

// Process-wide safe defaults for every shard binary. These package-level init hooks used to live in cluster-tagged
// files (herdrstart_test.go -> node_host, claude_start_signin_test.go -> node_claude); a tagged init is absent from
// every other shard, so those binaries could start a real herdr or probe the machine's real Claude. testkit is
// untagged and compiled by every shard, and init is not a Test/Benchmark/Fuzz/Example function, so it keeps the
// helper-only size exemption. Tests that need another answer override the global and restore it via t.Cleanup.
func init() {
	// The package's tests never start a real herdr: a node whose (fake) herdr is down would otherwise run
	// `herdr server` on the machine running the tests. Tests of starting replace it (withLaunchHerdr).
	launchHerdr = func(context.Context, string, string) (<-chan error, error) {
		return nil, errors.New("tests do not start a real herdr")
	}
	herdr.ReportSeq = func() int64 { return 7 } // traces compare reports whole
	// Tests start Claude with its sign-in not known, which the start gate lets through unless a test answers the gate
	// itself. Without this default the probe would ask whatever Claude Code the machine's login shell finds.
	claudeStartAuthOf = func(*Node, context.Context, string, claudeAuthOpts) (proto.ClaudeAuthStatus, error) {
		return proto.ClaudeAuthStatus{State: proto.ClaudeAuthUnknown}, nil
	}
}

// W10-1e2: the Windows native-model test binary is copied/linked to codex.exe and re-executed as a fake CLI. This
// child-mode dispatch used to live in the node_runtime-tagged modelrun_native_windows_test.go; a tagged init is absent
// from every other shard binary, so the dispatch moves here (untagged, every shard compiles it). It is a no-op unless
// the process is actually running as codex.exe with the fixture environment, so on every non-Windows or normal test
// invocation it returns immediately. It must run during init, before TestMain clears agent environments.
func init() {
	if filepath.Base(os.Args[0]) == "codex.exe" && slices.Equal(os.Args[1:], []string{"debug", "models", "--bundled"}) {
		fmt.Println(`{"models":[{"slug":"fixture"}]}`)
		os.Exit(0)
	}
	mode := os.Getenv("PERSONA_TEST_MODEL_NATIVE")
	if mode == "" || filepath.Base(os.Args[0]) != "codex.exe" {
		return
	}
	if mode == "wait" {
		// Run until the node's cancellation kills this process. Wait for a signal rather than a fixed while or
		// select {}: a goroutine waiting for a signal never counts as a deadlock (docs/lessons/testing.md, #17740).
		stop := make(chan os.Signal, 1)
		signal.Notify(stop, os.Interrupt)
		<-stop
		os.Exit(0)
	}
	if mode == "quiet" {
		os.Exit(17)
	}
	if mode == "error" {
		fmt.Fprintln(os.Stderr, "error: native CLI refused the request")
		os.Exit(2)
	}
	cwd, _ := os.Getwd()
	in, _ := io.ReadAll(os.Stdin)
	config, _ := os.ReadFile(filepath.Join(os.Getenv("CODEX_HOME"), "config.toml"))
	record := struct {
		Args                       []string
		Cwd, Input, Source, Config string
	}{os.Args[1:], cwd, string(in), os.Getenv(modelSourceEnv), string(config)}
	raw, _ := json.Marshal(record)
	if os.WriteFile(os.Getenv("PERSONA_TEST_MODEL_RECORD"), raw, 0600) != nil {
		os.Exit(3)
	}
	fmt.Println(`{"type":"item.completed","item":{"type":"agent_message","text":"ok"}}`)
	fmt.Println(`{"type":"turn.completed","usage":{"input_tokens":3,"output_tokens":1}}`)
	os.Exit(0)
}

// W10-1e2: the codex remote private-Unix-socket fixture needs the Windows protected-DACL directory maker. That
// wiring used to be a tagged init in runtimepipe_windows_test.go (`makePrivateDir = EnsurePrivateDir`); move it here
// so every shard binary has the default. EnsurePrivateDir is windows-only, so route through the cross-platform
// prepareNodeSocketDir (on Windows it is EnsurePrivateDir(parent of the given path)); pass a child name so the
// directory made is the one the caller asked for. On non-Windows leave makePrivateDir nil, preserving the Unix layout.
func init() {
	if runtime.GOOS != "windows" {
		return
	}
	makePrivateDir = func(dir string) error {
		return prepareNodeSocketDir(filepath.Join(dir, "node.sock"))
	}
}

func cursorACPTestPeerPair(t *testing.T, onReq func(context.Context, string, json.RawMessage) (any, error), onEvt func(string, json.RawMessage)) *rpc.Peer {
	t.Helper()
	serverConn, clientConn := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	srv := rpc.New("srv", serverConn)
	srv.OnRequest = onReq
	srv.OnEvent = onEvt
	cli := rpc.New("cli", clientConn)
	go func() { _ = srv.Serve(ctx, serverConn) }()
	go func() { _ = cli.Serve(ctx, clientConn) }()
	t.Cleanup(func() {
		cancel()
		_ = serverConn.Close()
		_ = clientConn.Close()
	})
	return cli
}

func setupCursorACPQueueTest(t *testing.T, uuid string) (*Node, string) {
	t.Helper()
	home := t.TempDir()
	cursorHome := filepath.Join(home, ".cursor")
	t.Setenv("PERSONA_CURSOR_HOME", cursorHome)
	if err := os.MkdirAll(cursorHome, 0o755); err != nil {
		t.Fatal(err)
	}
	workDir := filepath.Join(t.TempDir(), "repo")
	if err := os.MkdirAll(workDir, 0o755); err != nil {
		t.Fatal(err)
	}
	traceFile := filepath.Join(t.TempDir(), "trace.jsonl")
	useFakeCursorACP(t, cursorHome, "normal", uuid, traceFile)
	n, _, _, _ := setupCursorACPTestNode(t, home, nil)
	return n, workDir
}

func runFakeCursorACPServer() {
	scenario := os.Getenv("FAKE_CURSOR_ACP_SCENARIO")
	cursorHome := os.Getenv("PERSONA_CURSOR_HOME")
	traceFile := os.Getenv("FAKE_CURSOR_ACP_TRACE")

	if scenario == "unknown_subcommand" {
		_, _ = fmt.Fprintln(os.Stderr, "error: unknown command 'acp'")
		os.Exit(2)
	}
	if scenario == "handshake_crash" {
		_, _ = fmt.Fprintln(os.Stderr, "fatal: handshake crash")
		os.Exit(1)
	}

	// Capture startup argv/env/cwd into trace file.
	startupModel := ""
	for i := 0; i < len(os.Args)-1; i++ {
		if os.Args[i] == "--model" {
			startupModel = os.Args[i+1]
		}
	}
	cwd, _ := os.Getwd()
	appendCursorACPTrace(traceFile, map[string]any{
		"event":          "spawn",
		"pid":            os.Getpid(),
		"cwd":            cwd,
		"model_flag":     startupModel,
		"herdr_pane_id":  os.Getenv("HERDR_PANE_ID"),
		"hc_terminal_id": os.Getenv("HC_TERMINAL_ID"),
		"tmux_pane":      os.Getenv("TMUX_PANE"),
	})

	enc := json.NewEncoder(os.Stdout)
	var writeMu sync.Mutex
	send := func(v any) {
		writeMu.Lock()
		defer writeMu.Unlock()
		_ = enc.Encode(v)
	}

	pendingServerReq := make(map[int64]chan cursor.EAcpRPCMessage)
	var pendingMu sync.Mutex
	var nextSrvID int64 = 100

	callClient := func(method string, params any) cursor.EAcpRPCMessage {
		pendingMu.Lock()
		nextSrvID++
		id := nextSrvID
		ch := make(chan cursor.EAcpRPCMessage, 1)
		pendingServerReq[id] = ch
		pendingMu.Unlock()
		send(map[string]any{
			"jsonrpc": "2.0",
			"id":      id,
			"method":  method,
			"params":  params,
		})
		return <-ch
	}

	var curSession *fakeACPState
	var sessionMu sync.Mutex
	var parameterizedPicker bool

	buildParamConfigOptions := func(st *fakeACPState) []map[string]any {
		curModel := st.Model
		if curModel == "" {
			curModel = "auto-smart"
		}
		opts := []map[string]any{
			{
				"id": "mode", "name": "Mode", "category": "mode", "type": "select", "currentValue": st.Mode,
				"options": []map[string]any{
					{"value": "agent", "name": "Agent"},
					{"value": "plan", "name": "Plan"},
				},
			},
			{
				"id": "model", "name": "Model", "category": "model", "type": "select", "currentValue": curModel,
				"options": []map[string]any{
					{"value": "auto-smart", "name": "Auto"},
					{"value": "gemini-4-neon", "name": "Gemini 4 Neon"},
					{"value": "gpt-5.3-codex", "name": "Codex 5.3"},
					{"value": "gpt-5.5", "name": "GPT-5.5"},
				},
			},
		}
		switch curModel {
		case "gemini-4-neon":
			eff := st.Effort
			if eff == "" {
				eff = "medium"
			}
			ctxVal := st.Context
			if ctxVal == "" {
				ctxVal = "300k"
			}
			opts = append(opts,
				map[string]any{
					"id": "context", "name": "Context", "category": "model_config", "type": "select", "currentValue": ctxVal,
					"options": []map[string]any{{"value": "300k", "name": "300k"}, {"value": "1m", "name": "1m"}},
				},
				map[string]any{
					"id": "reasoning_effort", "name": "Reasoning Effort", "category": "thought_level", "type": "select", "currentValue": eff,
					"options": []map[string]any{
						{"value": "low", "name": "Low"},
						{"value": "medium", "name": "Medium"},
						{"value": "high", "name": "High"},
						{"value": "xhigh", "name": "Extra High"},
					},
				},
			)
		case "gpt-5.3-codex", "gpt-5.5":
			eff := st.Effort
			if eff == "" {
				eff = "medium"
			}
			opts = append(opts,
				map[string]any{
					"id": "reasoning", "name": "Reasoning", "category": "thought_level", "type": "select", "currentValue": eff,
					"options": []map[string]any{
						{"value": "low", "name": "Low"},
						{"value": "medium", "name": "Medium"},
						{"value": "high", "name": "High"},
						{"value": "extra-high", "name": "Extra High"},
					},
				},
			)
		}
		return opts
	}

	saveSession := func(st *fakeACPState) {
		if cursorHome == "" || st == nil || st.UUID == "" {
			return
		}
		dir := filepath.Join(cursorHome, "acp-sessions", st.UUID)
		_ = os.MkdirAll(dir, 0o755)
		meta, _ := json.Marshal(cursor.ECursorACPMeta{SchemaVersion: 1, Cwd: st.Cwd, Title: "Fake ACP Chat"})
		_ = os.WriteFile(filepath.Join(dir, "meta.json"), meta, 0o600)
		raw, _ := json.Marshal(st)
		_ = os.WriteFile(filepath.Join(dir, "store.db"), raw, 0o600)
	}

	loadSession := func(uuid string) *fakeACPState {
		if cursorHome == "" {
			return nil
		}
		raw, err := os.ReadFile(filepath.Join(cursorHome, "acp-sessions", uuid, "store.db"))
		if err != nil {
			return nil
		}
		var st fakeACPState
		if json.Unmarshal(raw, &st) != nil {
			return nil
		}
		return &st
	}

	cancelCh := make(chan struct{}, 16)

	handleClientRequest := func(msg cursor.EAcpRPCMessage) {
		replyOK := func(res any) {
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "result": res})
		}
		replyErr := func(code int, message string) {
			send(map[string]any{"jsonrpc": "2.0", "id": msg.ID, "error": map[string]any{"code": code, "message": message}})
		}

		switch msg.Method {
		case "initialize":
			var p map[string]any
			_ = json.Unmarshal(msg.Params, &p)
			if caps, _ := p["clientCapabilities"].(map[string]any); caps != nil {
				if meta, _ := caps["_meta"].(map[string]any); meta != nil {
					if v, _ := meta["parameterizedModelPicker"].(bool); v {
						parameterizedPicker = true
					}
				}
			}
			appendCursorACPTrace(traceFile, map[string]any{"event": "initialize", "params": p, "parameterized": parameterizedPicker})
			replyOK(map[string]any{
				"protocolVersion": 1,
				"agentInfo":       map[string]any{"name": "cursor-agent-fake", "version": "1.0.0"},
				"agentCapabilities": map[string]any{
					"loadSession":        true,
					"promptCapabilities": map[string]any{"image": true},
				},
			})

		case "session/new":
			if scenario == "auth_required" {
				replyErr(-32000, "Authentication required. Please run 'cursor-agent login' first.")
				return
			}
			var p struct {
				Cwd        string           `json:"cwd"`
				MCPServers []map[string]any `json:"mcpServers"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appendCursorACPTrace(traceFile, map[string]any{
				"event":        "session/new",
				"cwd":          p.Cwd,
				"pid":          os.Getpid(),
				"persona_home": os.Getenv("PERSONA_HOME"),
				"mcpServers":   p.MCPServers,
			})
			uuid := "11111111-2222-4333-8444-555555555555"
			if fixed := os.Getenv("FAKE_CURSOR_ACP_UUID"); fixed == "random" {
				pid := uint32(os.Getpid())
				ns := uint64(time.Now().UnixNano())
				uuid = fmt.Sprintf("%08x-%04x-4%03x-8%03x-%012x",
					pid, uint16(ns>>32), uint16(ns>>20)&0x0fff, uint16(ns>>8)&0x0fff, ns&0xffffffffffff)
			} else if fixed != "" {
				uuid = fixed
			}
			initModel := startupModel
			initEffort := "medium"
			if scenario == "parameterized" {
				// Real cursor-agent acp ignores --model on session/new and starts from config default.
				initModel = "auto-smart"
				initEffort = "low"
			}
			st := &fakeACPState{
				UUID:   uuid,
				Cwd:    p.Cwd,
				Model:  initModel,
				Mode:   "agent",
				Effort: initEffort,
			}
			sessionMu.Lock()
			curSession = st
			sessionMu.Unlock()
			saveSession(st)
			// Emit available_commands_update to verify bridge ignores it.
			send(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": uuid,
					"update": map[string]any{
						"sessionUpdate":     "available_commands_update",
						"availableCommands": []map[string]any{{"name": "skill-1", "description": "noise"}},
					},
				},
			})
			if scenario == "parameterized" && parameterizedPicker {
				replyOK(map[string]any{
					"sessionId":     uuid,
					"modes":         map[string]any{"currentModeId": "agent"},
					"models":        map[string]any{"currentModelId": st.Model},
					"configOptions": buildParamConfigOptions(st),
				})
				return
			}
			if scenario == "parameterized" {
				// Without parameterizedModelPicker, real cursor-agent exposes only bracketed variant IDs and no thought_level option.
				replyOK(map[string]any{
					"sessionId": uuid,
					"modes":     map[string]any{"currentModeId": "agent"},
					"models": map[string]any{
						"currentModelId": "auto-smart[optimize_for=balanced]",
						"availableModels": []map[string]any{
							{"modelId": "auto-smart[optimize_for=balanced]", "name": "Auto"},
							{"modelId": "gemini-4-neon[context=300k,reasoning_effort=medium]", "name": "Gemini 4 Neon Medium"},
						},
					},
					"configOptions": []map[string]any{
						{
							"id": "model", "name": "Model", "category": "model", "type": "select",
							"currentValue": "auto-smart[optimize_for=balanced]",
							"options": []map[string]any{
								{"value": "auto-smart[optimize_for=balanced]", "name": "Auto"},
								{"value": "gemini-4-neon[context=300k,reasoning_effort=medium]", "name": "Gemini 4 Neon Medium"},
							},
						},
					},
				})
				return
			}
			replyOK(map[string]any{
				"sessionId": uuid,
				"modes":     map[string]any{"currentModeId": "agent"},
				"models":    map[string]any{"currentModelId": st.Model},
				"configOptions": []map[string]any{
					{
						"id":           "reasoning_effort",
						"name":         "Reasoning Effort",
						"category":     "thought_level",
						"type":         "select",
						"currentValue": "medium",
						"options": []map[string]any{
							{"value": "low", "name": "Low"},
							{"value": "medium", "name": "Medium"},
							{"value": "high", "name": "High"},
						},
					},
				},
			})

		case "session/load":
			if scenario == "auth_required" {
				replyErr(-32000, "Authentication required. Please run 'cursor-agent login' first.")
				return
			}
			var p struct {
				SessionID  string           `json:"sessionId"`
				Cwd        string           `json:"cwd"`
				MCPServers []map[string]any `json:"mcpServers"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			st := loadSession(p.SessionID)
			if st == nil {
				st = &fakeACPState{UUID: p.SessionID, Cwd: p.Cwd, Mode: "agent"}
			}
			if scenario == "parameterized" {
				// On restart, real cursor-agent acp defaults back to config unless re-applied.
				st.Model = "auto-smart"
				st.Effort = "low"
			}
			sessionMu.Lock()
			curSession = st
			sessionMu.Unlock()
			appendCursorACPTrace(traceFile, map[string]any{
				"event":              "session/load",
				"sessionId":          p.SessionID,
				"pid":                os.Getpid(),
				"persona_home":       os.Getenv("PERSONA_HOME"),
				"persona_session_id": os.Getenv("PERSONA_SESSION_ID"),
				"mcpServers":         p.MCPServers,
			})
			// Replay history via session/update before returning.
			for _, ev := range st.History {
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update":    ev,
					},
				})
			}
			loadResp := map[string]any{
				"modes":  map[string]any{"currentModeId": st.Mode},
				"models": map[string]any{"currentModelId": st.Model},
			}
			if scenario == "parameterized" && parameterizedPicker {
				loadResp["configOptions"] = buildParamConfigOptions(st)
			}
			replyOK(loadResp)

		case "session/set_mode":
			var p struct {
				SessionID string `json:"sessionId"`
				ModeID    string `json:"modeId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appendCursorACPTrace(traceFile, map[string]any{"event": "session/set_mode", "modeId": p.ModeID})
			sessionMu.Lock()
			if curSession != nil {
				curSession.Mode = p.ModeID
				saveSession(curSession)
			}
			sessionMu.Unlock()
			replyOK(map[string]any{})

		case "session/set_model":
			var p struct {
				SessionID string `json:"sessionId"`
				ModelID   string `json:"modelId"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appendCursorACPTrace(traceFile, map[string]any{"event": "session/set_model", "modelId": p.ModelID})
			sessionMu.Lock()
			if curSession != nil {
				curSession.Model = p.ModelID
				saveSession(curSession)
			}
			sessionMu.Unlock()
			replyOK(map[string]any{})

		case "session/set_config_option":
			var p struct {
				SessionID string `json:"sessionId"`
				ConfigID  string `json:"configId"`
				Value     string `json:"value"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			appendCursorACPTrace(traceFile, map[string]any{"event": "session/set_config_option", "configId": p.ConfigID, "value": p.Value})
			if p.ConfigID == "model" && os.Getenv("FAKE_CURSOR_ACP_REJECT_MODEL") == "1" {
				replyErr(-32602, "rejected model "+p.Value)
				return
			}
			sessionMu.Lock()
			var respOpts any = []any{}
			if curSession != nil {
				if p.ConfigID == "model" {
					curSession.Model = p.Value
					curSession.Context = ""
					// Real cursor-agent resets model-scoped thought_level when switching models
					// unless explicitly set next. Keep "medium" as the default for models with effort.
					if p.Value == "auto-smart" {
						curSession.Effort = ""
					} else {
						curSession.Effort = "medium"
					}
				} else if p.ConfigID == "context" {
					curSession.Context = p.Value
				} else {
					curSession.Effort = p.Value
				}
				saveSession(curSession)
				if scenario == "parameterized" && parameterizedPicker {
					respOpts = buildParamConfigOptions(curSession)
				}
			}
			sessionMu.Unlock()
			replyOK(map[string]any{"configOptions": respOpts})

		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type     string `json:"type"`
					Text     string `json:"text"`
					Data     string `json:"data"`
					MimeType string `json:"mimeType"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(msg.Params, &p)
			var text string
			var imgBlocks []map[string]any
			for _, b := range p.Prompt {
				if b.Type == "text" {
					text += b.Text
				} else if b.Type == "image" && b.Data != "" {
					mime := b.MimeType
					if mime == "" {
						mime = "image/png"
					}
					imgBlocks = append(imgBlocks, map[string]any{
						"type":     "image",
						"data":     b.Data,
						"mimeType": mime,
					})
				}
			}
			appendCursorACPTrace(traceFile, map[string]any{"event": "session/prompt", "text": text, "images": len(imgBlocks)})
			sessionMu.Lock()
			st := curSession
			sessionMu.Unlock()
			if st != nil {
				if text != "" {
					st.History = append(st.History, map[string]any{
						"sessionUpdate": "user_message_chunk",
						"content":       map[string]any{"type": "text", "text": text},
					})
				}
				for _, ib := range imgBlocks {
					st.History = append(st.History, map[string]any{
						"sessionUpdate": "user_message_chunk",
						"content":       ib,
					})
				}
			}

			switch {
			case strings.Contains(text, "RUN_PERM"):
				// Emit tool_call + tool_call_update carrying rawInput.command, then
				// request_permission WITHOUT rawInput and with a newline in toolCallId.
				// Use non-read-only commands (different on "second") to prove hub AlwaysKeys ("tool:Bash")
				// auto-approves subsequent Bash commands in the same session without mutating cli-config.json.
				cmd := "npm run build"
				if strings.Contains(text, "second") {
					cmd = "npm test"
				}
				callID := "call-bash\nwith-newline"
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call",
							"toolCallId":    callID,
							"title":         "`" + cmd + "`",
							"kind":          "execute",
							"status":        "pending",
							"rawInput":      map[string]any{"command": cmd},
						},
					},
				})
				permResp := callClient("session/request_permission", map[string]any{
					"sessionId": p.SessionID,
					"toolCall": map[string]any{
						"toolCallId": callID,
						"title":      "`npm`",
						"kind":       "execute",
						"status":     "pending",
					},
					"options": []map[string]any{
						{"optionId": "allow-once", "name": "Allow Once", "kind": "allow_once"},
						{"optionId": "allow-always", "name": "Allow Always", "kind": "allow_always"},
						{"optionId": "reject-once", "name": "Reject", "kind": "reject_once"},
					},
				})
				appendCursorACPTrace(traceFile, map[string]any{"event": "perm_response", "result": permResp.Result})
				send(map[string]any{
					"jsonrpc": "2.0",
					"method":  "session/update",
					"params": map[string]any{
						"sessionId": p.SessionID,
						"update": map[string]any{
							"sessionUpdate": "tool_call_update",
							"toolCallId":    callID,
							"status":        "completed",
							"rawOutput":     map[string]any{"stdout": "M file.go"},
						},
					},
				})
				chunk := map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": "perm-done"},
				}
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": chunk}})
				if st != nil {
					st.History = append(st.History, chunk)
				}

			case strings.Contains(text, "ASK_PRIMARY"):
				resp := callClient("_cursor/ask_question", map[string]any{
					"toolCallId": "ask-1",
					"title":      "Pick stack",
					"questions": []map[string]any{
						{
							"id":            "q1",
							"prompt":        "Which format?",
							"allowMultiple": true,
							"options": []map[string]any{
								{"id": "opt-json", "label": "JSON"},
								{"id": "opt-yaml", "label": "YAML"},
							},
						},
					},
				})
				appendCursorACPTrace(traceFile, map[string]any{"event": "ask_primary_response", "result": resp.Result})

			case strings.Contains(text, "ASK_FALLBACK"):
				resp := callClient("session/request_permission", map[string]any{
					"sessionId": p.SessionID,
					"toolCall": map[string]any{
						"toolCallId": "ask-fb-1",
						"title":      "Choose deploy target",
						"kind":       "other",
						"status":     "pending",
						"content": []map[string]any{
							{"type": "content", "content": map[string]any{"type": "text", "text": "Where to deploy?"}},
						},
					},
					"options": []map[string]any{
						{"optionId": "env-staging", "name": "Staging", "kind": "allow_once"},
						{"optionId": "env-prod", "name": "Production", "kind": "allow_once"},
						{"optionId": "__ask_question_skip__", "name": "Skip", "kind": "reject_once"},
					},
				})
				appendCursorACPTrace(traceFile, map[string]any{"event": "ask_fallback_response", "result": resp.Result})

			case strings.Contains(text, "CREATE_PLAN"):
				resp := callClient("_cursor/create_plan", map[string]any{
					"toolCallId": "plan-1",
					"name":       "Migrate DB",
					"overview":   "Switch to pooled connections",
					"plan":       "1. Add pool\n2. Run tests",
					"todos":      []map[string]any{{"id": "t1", "content": "Add pool", "status": "pending"}},
				})
				appendCursorACPTrace(traceFile, map[string]any{"event": "create_plan_response", "result": resp.Result})

			case strings.Contains(text, "MULTI_CHUNK"):
				thought := map[string]any{
					"sessionUpdate": "agent_thought_chunk",
					"content":       map[string]any{"type": "text", "text": "Checking model and effort..."},
				}
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": thought}})
				chunks := []string{
					"Model: Gemini 4 Neon\n",
					"Effort: 0.50 (",
					"high)",
				}
				for _, c := range chunks {
					ev := map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": c},
					}
					send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": ev}})
				}
				if st != nil {
					st.History = append(st.History, thought, map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": strings.Join(chunks, "")},
					})
				}

			case strings.Contains(text, "HOLD_UNTIL_CANCEL"):
				select {
				case <-cancelCh:
				case <-time.After(10 * time.Second):
				}
				saveSession(st)
				replyOK(map[string]any{"stopReason": "cancelled"})
				return

			case strings.Contains(text, "FAIL_USAGE_LIMIT"):
				saveSession(st)
				replyErr(-32000, "429 Too Many Requests: You've hit your usage limit.")
				return

			case strings.Contains(text, "FAIL_TRANSIENT"):
				saveSession(st)
				replyErr(-32000, "upstream 503 Service Unavailable")
				return

			case strings.Contains(text, "FAIL_AUTH"):
				saveSession(st)
				replyErr(-32000, "Authentication required. Please run 'cursor-agent login' first.")
				return

			default:
				replyText := "echo:" + text
				chunk := map[string]any{
					"sessionUpdate": "agent_message_chunk",
					"content":       map[string]any{"type": "text", "text": replyText},
				}
				send(map[string]any{"jsonrpc": "2.0", "method": "session/update", "params": map[string]any{"sessionId": p.SessionID, "update": chunk}})
				if st != nil {
					st.History = append(st.History, chunk)
				}
			}

			saveSession(st)
			replyOK(map[string]any{"stopReason": "end_turn"})
		}
	}

	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64<<10), 4<<20)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var msg cursor.EAcpRPCMessage
		if json.Unmarshal([]byte(line), &msg) != nil {
			continue
		}
		if msg.Method != "" && len(msg.ID) > 0 && string(msg.ID) != "null" {
			go handleClientRequest(msg)
			continue
		}
		if msg.Method == "session/cancel" {
			appendCursorACPTrace(traceFile, map[string]any{"event": "session/cancel"})
			select {
			case cancelCh <- struct{}{}:
			default:
			}
			continue
		}
		if len(msg.ID) > 0 {
			var id int64
			if json.Unmarshal(msg.ID, &id) == nil {
				pendingMu.Lock()
				ch := pendingServerReq[id]
				delete(pendingServerReq, id)
				pendingMu.Unlock()
				if ch != nil {
					ch <- msg
				}
			}
		}
	}
}

func readCursorACPTrace(t *testing.T, path string) []map[string]any {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var m map[string]any
		if json.Unmarshal([]byte(line), &m) == nil {
			out = append(out, m)
		}
	}
	return out
}

func useFakeCursorACP(t *testing.T, cursorHome, scenario, uuid, traceFile string) {
	t.Helper()
	restore := setCursorACPCommandForTest(func(ctx context.Context, model string) (*exec.Cmd, error) {
		args := []string{"-test.run=^TestCursorACPHelperProcess$", "--"}
		if model != "" {
			args = append(args, "--model", model)
		}
		args = append(args, "acp")
		cmd := exec.CommandContext(ctx, os.Args[0], args...)
		cmd.Env = append(os.Environ(),
			"GO_WANT_FAKE_CURSOR_ACP=1",
			"FAKE_CURSOR_ACP_SCENARIO="+scenario,
			"FAKE_CURSOR_ACP_UUID="+uuid,
			"FAKE_CURSOR_ACP_TRACE="+traceFile,
			"PERSONA_CURSOR_HOME="+cursorHome,
			"HERDR_PANE_ID=%99",
			"HC_TERMINAL_ID=hc-1",
			"TMUX_PANE=%77",
		)
		return cmd, nil
	})
	t.Cleanup(restore)
}

func setCursorHookBuildForTest(fn func(context.Context, string) (string, error)) func() {
	return cursor.SetHookBuildForTest(fn)
}

func setCursorApprovalWaitForTest(d time.Duration) func() {
	return cursor.SetApprovalWaitForTest(d)
}

func setCursorWatchEveryForTest(d time.Duration) func() {
	return cursor.SetWatchEveryForTest(d)
}

type fakeACPState struct {
	UUID    string           `json:"uuid"`
	Cwd     string           `json:"cwd"`
	Model   string           `json:"model"`
	Mode    string           `json:"mode"`
	Effort  string           `json:"effort"`
	Context string           `json:"context"`
	History []map[string]any `json:"history"`
	Events  []map[string]any `json:"events"`
}

func appendCursorACPTrace(path string, entry map[string]any) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(entry)
	_, _ = f.Write(append(b, '\n'))
}

func setupCursorACPTestNode(t *testing.T, home string, onAsk func(proto.Interaction) proto.Resolution) (*Node, *RuntimeHost, *[]proto.Interaction, context.CancelFunc) {
	t.Helper()
	n, rh, asked, _, cleanup := setupCursorACPTestNodeWithEvents(t, home, onAsk)
	return n, rh, asked, cleanup
}

func setupCursorACPTestNodeWithEvents(t *testing.T, home string, onAsk func(proto.Interaction) proto.Resolution) (*Node, *RuntimeHost, *[]proto.Interaction, func() []cursorACPTestNotify, context.CancelFunc) {
	t.Helper()
	n, _ := testNode(t)
	n.home = home
	n.logger = log.New(io.Discard, "", 0)
	// shortTempDir: a unix socket path has a length limit (108 bytes on Linux), which a long test name under t.TempDir()
	// passes.
	runtimeSock := filepath.Join(shortTempDir(t), "runtime.sock")
	n.setCursorHistory(false)

	var askedMu sync.Mutex
	var asked []proto.Interaction
	var notifyMu sync.Mutex
	var notifies []cursorACPTestNotify

	// Wire a fake hub RPC peer so Node.ask forwards interaction.create cards to onAsk.
	nodeEnd, hubEnd := net.Pipe()
	ctx, cancel := context.WithCancel(context.Background())

	hubPeer := rpc.New("h", hubEnd)
	hubPeer.OnEvent = func(method string, params json.RawMessage) {
		notifyMu.Lock()
		notifies = append(notifies, cursorACPTestNotify{Method: method, Params: slices.Clone(params)})
		notifyMu.Unlock()
	}
	hubPeer.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method == "interaction.create" {
			var wrap struct {
				Interaction proto.Interaction `json:"interaction"`
			}
			if err := json.Unmarshal(params, &wrap); err != nil {
				return nil, err
			}
			ix := wrap.Interaction
			askedMu.Lock()
			asked = append(asked, ix)
			askedMu.Unlock()
			if onAsk != nil {
				return onAsk(ix), nil
			}
			return proto.Resolution{Dismiss: true}, nil
		}
		return map[string]any{"ok": true}, nil
	}
	go func() { _ = hubPeer.Serve(ctx, hubEnd) }()

	nodePeer := rpc.New("n", nodeEnd)
	nodePeer.OnRequest = n.handle
	go func() { _ = nodePeer.Serve(ctx, nodeEnd) }()
	n.peer = nodePeer

	rh, err := listenNodeTestRuntime(ctx, n, runtimeSock)
	if err != nil {
		cancel()
		t.Fatalf("listenNodeTestRuntime: %v", err)
	}
	n.runtimes = rh.reg
	n.runtimeHost = rh
	rh.setCursorACPBridge(true)

	// Wait for cursor-acp bridge to complete runtime.hello.
	pollCursorACPCondition(t, 5*time.Second, 15*time.Millisecond, func() bool {
		return n.runtimes.connected(cursor.ECursorACPRuntimeID)
	})

	cleanup := func() {
		rh.stopBridges()
		cancel()
		_ = nodeEnd.Close()
		_ = hubEnd.Close()
		rh.waitDone()
	}
	t.Cleanup(cleanup)
	getNotifies := func() []cursorACPTestNotify {
		notifyMu.Lock()
		defer notifyMu.Unlock()
		return slices.Clone(notifies)
	}
	return n, rh, &asked, getNotifies, cleanup
}

func setCursorACPCommandForTest(fn func(context.Context, string) (*exec.Cmd, error)) func() {
	return cursor.SetACPCommandForTest(fn)
}

func pollCursorACPCondition(t *testing.T, timeout, interval time.Duration, cond func() bool) {
	t.Helper()
	if cond() {
		return
	}
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	for {
		select {
		case <-ticker.C:
			if cond() {
				return
			}
		case <-timer.C:
			if cond() {
				return
			}
			t.Fatalf("condition not met within %s", timeout)
		}
	}
}

// setupCursorACPTestNode wires a Node + RuntimeHost + in-process cursorACPBridge
// connected over net.Pipe(), with a controllable hub interaction handler.
type cursorACPTestNotify struct {
	Method string
	Params json.RawMessage
}

// W10-1e1: shared cluster fixtures/helpers referenced across shard boundaries or by untagged
// tests. Moved here (not copied) from the cluster test files; every shard compiles this file.

// writeClaudePID writes ~/.claude/sessions/<pid>.json naming the session a claude process runs.
func writeClaudePID(t *testing.T, home string, pid int, id string) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"pid": pid, "sessionId": id})
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)+".json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// hcNode is a Node whose engine is herdr-core, on a fake herdr-core; the fake herdr it also gets (herdrNode's) is not
// registered, so a call to it would show in its trace.
func hcNode(t *testing.T) (*Node, *fakeHerdr, *fakeHC, string) {
	t.Helper()
	n, f, home := herdrNode(t)
	hc := newFakeHC(t)
	n.hosts = host.NewRegistry(newHerdrCoreHost(&herdrcore.Client{Socket: hc.sock}))
	n.eng.name = proto.EngineHerdrCore
	return n, f, hc, home
}

// hcTerminal is a terminal.list entry: status nil when app is "", the Herdr app's labels when space is set.
func hcTerminal(addr, app, state string, fgPid int, fgArgv0, cwd, space, tab, where string) map[string]any {
	t := map[string]any{
		"address": addr, "argv": []string{"zsh"}, "cwd": cwd, "state": "live", "created_ms": 1, "screen": "exact",
		"cols": 120, "rows": 40, "pid": fgPid - 1, "title": "✳ " + addr, "turn": 1, "labels": map[string]string{},
		"status": nil,
	}
	if app != "" {
		t["status"] = map[string]any{"app": app, "state": state}
	}
	if fgPid > 0 {
		t["foreground"] = map[string]any{"pid": fgPid, "name": "2.1.0", "argv": []string{fgArgv0}, "cwd": cwd}
	}
	if space != "" {
		t["labels"] = map[string]string{herdrSpaceLabel: space, herdrTabLabel: tab, herdrWhereLabel: where}
	}
	return t
}

func (f *fakeHC) reset() {
	f.mu.Lock()
	f.log = nil
	f.mu.Unlock()
}

// trace is the calls so far ("method {params}"), leaving out the listing ones a refresh makes (terminal.list,
// doc.get) unless asked for.
func (f *fakeHC) trace(methods ...string) []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []string
	for _, c := range f.log {
		if len(methods) > 0 && !slices.Contains(methods, c.Method) ||
			len(methods) == 0 && (c.Method == "terminal.list" || c.Method == "doc.get" || c.Method == "hello") {
			continue
		}
		out = append(out, c.String())
	}
	return out
}

func (f *fakeHC) handle(method string, fn func(p map[string]any) any) {
	f.mu.Lock()
	f.on[method] = fn
	f.mu.Unlock()
}

func (f *fakeHC) setScreen(terminal, text string) {
	f.mu.Lock()
	f.screen[terminal] = text
	f.mu.Unlock()
}

func (f *fakeHC) setTerminals(terms ...map[string]any) {
	f.mu.Lock()
	f.terms = terms
	f.mu.Unlock()
}

// push sends one notification to every subscriber.
func (f *fakeHC) push(method string, params any) {
	f.mu.Lock()
	subs := slices.Clone(f.subs)
	f.mu.Unlock()
	for _, c := range subs {
		f.write(c, map[string]any{"jsonrpc": "2.0", "method": method, "params": params})
	}
}

func (f *fakeHC) write(c net.Conn, msg any) {
	b, _ := json.Marshal(msg)
	_, _ = c.Write(append(b, '\n'))
}

// A plain hello may be followed by events.subscribe on the same connection.
func (f *fakeHC) serveRequest(c net.Conn, r *bufio.Reader) bool {
	line, err := r.ReadBytes('\n')
	if err != nil && len(line) == 0 {
		c.Close()
		return false
	}
	var req struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params map[string]any  `json:"params"`
	}
	_ = json.Unmarshal(line, &req)
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	if req.Method == "hello" && req.Params["framed"] == true && f.framed != nil {
		defer c.Close()
		f.write(c, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"features": []string{"framed", "attach", "resize_notifications"}}})
		f.framed(c, r)
		return false
	}
	if req.Method == "events.subscribe" {
		f.write(c, map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"seq": 0, "terminals": []any{}}})
		f.mu.Lock()
		f.subs = append(f.subs, c)
		f.mu.Unlock()
		f.subbed <- struct{}{}
		return false // kept open for push
	}
	f.mu.Lock()
	f.log = append(f.log, herdrCall{Method: req.Method, Params: req.Params})
	h, delay := f.on[req.Method], f.listDelay
	var result any = map[string]any{}
	switch req.Method {
	case "terminal.list":
		result = map[string]any{"terminals": slices.Clone(f.terms), "hidden_finished": 0}
	case "terminal.get":
		result = hcFail{"not_found"}
		for _, t := range f.terms {
			if t["address"] == req.Params["terminal"] {
				result = t
			}
		}
	case "terminal.read":
		result = map[string]any{"text": f.screen[str(req.Params["terminal"])], "complete": true, "how": "screen"}
	case "terminal.label":
		if h != nil {
			break
		}
		for _, t := range f.terms {
			if t["address"] == req.Params["terminal"] {
				labels, _ := t["labels"].(map[string]any)
				if labels == nil {
					labels = map[string]any{}
					for key, value := range t["labels"].(map[string]string) {
						labels[key] = value
					}
				}
				for key, value := range req.Params["labels"].(map[string]any) {
					labels[key] = value
				}
				t["labels"], result = labels, t
			}
		}
	case "doc.get":
		result = map[string]any{"value": f.doc, "version": f.docVer}
	case "doc.set":
		if h != nil {
			break // the handler answers (and decides what is written)
		}
		if v, _ := req.Params["version"].(float64); v != f.docVer {
			result = hcFail{"conflict"}
		} else {
			f.doc, f.docVer = req.Params["value"], f.docVer+1
			result = map[string]any{"version": f.docVer}
		}
	case "terminal.run":
		if h != nil {
			break
		}
		// The machine's shell in a new terminal, in front.
		f.ran++
		cwd, _ := req.Params["cwd"].(string)
		t := hcTerminal(fmt.Sprintf("t%d", 100+f.ran), "", "", 9000+f.ran, "zsh", cwd, "", "", "")
		if l, ok := req.Params["labels"].(map[string]any); ok {
			t["labels"] = l
		}
		f.terms = append(f.terms, t)
		result = t
	}
	f.mu.Unlock()
	if req.Method == "terminal.list" && delay > 0 {
		time.Sleep(delay) // sleep-ok: the fake terminal.list injects the caller-supplied latency to exercise timing/ordering
	}
	if h != nil {
		result = h(req.Params)
	}
	resp := map[string]any{"jsonrpc": "2.0", "id": req.ID}
	if e, ok := result.(hcFail); ok {
		resp["error"] = map[string]any{"code": -32000, "message": e.Kind, "data": map[string]any{"kind": e.Kind}}
	} else {
		resp["result"] = result
	}
	f.write(c, resp)
	if req.Method == "hello" {
		return true
	}
	c.Close()
	return false
}

func (f *fakeHC) serveConn(c net.Conn) {
	r := bufio.NewReader(c)
	for f.serveRequest(c, r) {
	}
}

func newFakeHC(t *testing.T) *fakeHC {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hc")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	f := &fakeHC{sock: filepath.Join(dir, "c.sock"), screen: map[string]string{}, on: map[string]func(map[string]any) any{},
		subbed: make(chan struct{}, 8), docVer: 1}
	ln, sock, err := listenHCTest(f.sock)
	f.sock = sock
	if err != nil {
		t.Fatal(err)
	}
	f.stop = ln.Close
	t.Cleanup(func() {
		ln.Close()
		f.mu.Lock()
		for _, c := range f.subs {
			c.Close()
		}
		f.mu.Unlock()
	})
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go f.serveConn(c)
		}
	}()
	return f
}

// hcFail makes a handler answer with a herdr-core error of that kind.
type hcFail struct{ Kind string }

// fakeHC is a scriptable herdr-core socket (JSON-RPC 2.0, one message per line): it serves connections at once (an
// events.subscribe connection stays open), records every call but the subscription in order, answers terminal.list,
// terminal.get, terminal.read and doc.get from its state, and pushes events to its subscribers.
type fakeHC struct {
	sock string

	mu        sync.Mutex
	log       []herdrCall
	terms     []map[string]any
	doc       any
	docVer    float64 // the document's version: doc.set writes only at it
	ran       int     // terminals terminal.run started (t101, t102…)
	screen    map[string]string
	on        map[string]func(p map[string]any) any
	listDelay time.Duration
	framed    func(net.Conn, *bufio.Reader)
	stop      func() error
	subs      []net.Conn
	subbed    chan struct{}
}

// withOrcaInstalled makes Orca installed (found, at version, "" for none) for one test, or not (TestMain's default).
func withOrcaInstalled(t *testing.T, found bool, version string) {
	t.Helper()
	old := orcaInstalled
	orcaInstalled = func() (bool, string) { return found, version }
	t.Cleanup(func() { orcaInstalled = old })
}

func orcaSessionWithPID(t *testing.T, pid int) (*Node, *orcarttest.Fake, *fakeProcs) {
	t.Helper()
	n, _, o, procs, home := orcaNode(t)
	writeTranscript(t, home, orcaCwd, sidA, time.Now().Add(-time.Minute), `{"type":"custom-title","customTitle":"x"}`)
	writeClaudePID(t, home, pid, sidA)
	o.SetTerminals(orcaTerm("term_1", "tab1", "leaf1", "claude"))
	o.SetWorktrees(orcarttest.Worktree("repo::"+orcaCwd, orcaCwd, "refs/heads/feature-x",
		orcarttest.Agent("tab1:leaf1", "claude", "done")))
	procs.set("tab1:leaf1", orcaProc{pid: pid, agent: "claude"})
	if m := byID(listSessions(t, n)); m[sidA].PaneID != "orca:tab1:leaf1" {
		t.Fatalf("not listed: %v", m)
	}
	o.Reset()
	return n, o, procs
}

// orcaSession is a node with one claude session in Orca's terminal term_1 (pane tab1:leaf1).
func orcaSession(t *testing.T) (*Node, *orcarttest.Fake, *fakeProcs) {
	t.Helper()
	return orcaSessionWithPID(t, 4242)
}

func orcaTerm(handle, tab, leaf, identity string) map[string]any {
	return orcarttest.Terminal(handle, tab, leaf, "repo::"+orcaCwd, orcaCwd, "refs/heads/feature-x", "✳ "+handle, identity)
}

// orcaNode is a Node whose engine is Orca, on a fake runtime and process table; the fake herdr it also gets
// (herdrNode's) is not registered, so a call to it would show in its trace.
func orcaNode(t *testing.T) (*Node, *fakeHerdr, *orcarttest.Fake, *fakeProcs, string) {
	t.Helper()
	n, f, home := herdrNode(t)
	o := orcarttest.New(t)
	procs := &fakeProcs{}
	h := newOrcaHost(&orcart.Client{MetaPath: o.MetaPath})
	h.scan = procs.scan
	n.hosts = host.NewRegistry(h)
	n.eng.name = proto.EngineOrca
	t.Cleanup(n.starts.close) // before the fake Orca runtime closes
	return n, f, o, procs, home
}

func (p *fakeProcs) set(pane string, procs ...orcaProc) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.procs == nil {
		p.procs = map[string][]orcaProc{}
	}
	if len(procs) == 0 {
		delete(p.procs, pane)
		return
	}
	p.procs[pane] = procs
}

func (p *fakeProcs) scan() (map[string][]orcaProc, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.scans++
	out := map[string][]orcaProc{}
	for k, v := range p.procs {
		out[k] = slices.Clone(v)
	}
	return out, p.err
}

// fakeProcs is the process table the Orca host scans: agent processes by pane key.
type fakeProcs struct {
	mu    sync.Mutex
	procs map[string][]orcaProc
	err   error
	scans int
}

// noHerdrSocket and noHerdrCoreSocket are where the package's tests find the user's herdr and herdr-core: nowhere
// (TestMain).
const (
	noHerdrSocket     = "/tmp/persona-test-no-herdr/herdr.sock"
	noHerdrCoreSocket = "/tmp/persona-test-no-herdr-core/default.sock"
)

const orcaCwd = "/tmp/orcaproj"

// Set by the Unix external-adapter helper when it stages one copied test binary; empty on Windows and when unused.
var externalAdapterStageDir string

// nodeTestHomeMarker carries the throw-away HOME across the partition children and the special re-exec modes.
const nodeTestHomeMarker = "PERSONA_NODE_TEST_HOME"

func dialAgyPeer(t *testing.T, ctx context.Context, host *RuntimeHost) (*rpc.Peer, net.Conn) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	go host.serve(ctx, server)
	peer := rpc.New("test", client)
	go peer.Serve(ctx, client)
	return peer, client
}

// writeAgy puts a new file at path the way an installer replaces one: written beside it, then renamed over it.
func writeAgy(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	tmp := path + ".new"
	if err := os.WriteFile(tmp, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(tmp, path); err != nil {
		t.Fatal(err)
	}
}

func startAgyHello(t *testing.T, ctx context.Context, host *RuntimeHost, instance string, metadata ...map[string]any) (net.Conn, <-chan error) {
	t.Helper()
	server, client := net.Pipe()
	t.Cleanup(func() { _ = client.Close() })
	go host.serve(ctx, server)
	peer := rpc.New("test", client)
	go peer.Serve(ctx, client)
	hello := make(chan error, 1)
	params := map[string]any{"runtime": "agy", "instance": instance}
	if pkg, _ := runtimepkg.Load(agyPackage); pkg != nil {
		params["companion_hash"] = pkg.Hash
	}
	for _, fields := range metadata {
		for key, value := range fields {
			params[key] = value
		}
	}
	go func() {
		hello <- peer.Call(ctx, "runtime.hello", params, nil)
	}()
	return client, hello
}

// agyScaleNode writes conversations transcripts of steps each, all last written an hour ago.
func agyScaleNode(tb testing.TB, conversations, steps int) (*Node, []string) {
	tb.Helper()
	n := &Node{home: tb.TempDir()}
	root := n.agyDataRoot()
	old := time.Now().Add(-time.Hour)
	ids := make([]string, conversations)
	raw := agyScaleTranscript(steps, "A")
	for i := range ids {
		ids[i] = agyScaleID(i)
		file := filepath.Join(root, "brain", ids[i], agyTranscriptPath)
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			tb.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(raw), 0o600); err != nil {
			tb.Fatal(err)
		}
		if err := os.Chtimes(file, old, old); err != nil {
			tb.Fatal(err)
		}
	}
	return n, ids
}

// screenFixtureText is a permission prompt drawn under conversation rows.
func screenFixtureText(string) string {
	return "────────────────────────────────────────────────\n Bash command\n\n   git push origin main\n   Push the release commit\n\n" +
		" Do you want to proceed?\n ❯ 1. Yes\n   2. Yes, and don't ask again for git push commands in /code/app\n   3. No, and tell Claude what to do differently (esc)"
}

const (
	listPicker = "\n Effort\n\n   low\n ❯ medium\n   high\n\n Enter to set as default · s for this session only · Esc to cancel\n"
	slider     = "\n Effort  low ──●──── max\n\n ←/→ to adjust · Enter to confirm · Esc to cancel\n"

	slider330Body = "\n  Effort\n\n  Faster                             Smarter\n" +
		"  ────────────────────▲─────────────────────\n  low     medium     high     xhigh      max\n\n"
	slider330Save  = slider330Body + "  ←/→ to adjust · s to use this session only · Enter to save · Esc to cancel\n"
	slider330Enter = slider330Body + "  ←/→ to adjust · Enter to use this session only · Esc to cancel\n"
)

func setModes(t *testing.T, n *Node, id, mode, effort string) error {
	t.Helper()
	_, err := request(t, n, "session.modes", map[string]any{"session_id": id, "permission_mode": mode, "effort": effort})
	return err
}

// cycleModes makes shift+tab on pane walk default → acceptEdits → plan → auto → default (no bypass in the cycle).
func cycleModes(t *testing.T, f *fakeHerdr, pane, from string) {
	screens := footerScreens(t)
	order := []string{"default", "acceptEdits", "plan", "auto"}
	var mu sync.Mutex
	at := 0
	for i, m := range order {
		if m == from {
			at = i
		}
	}
	f.setScreen(pane, screens[order[at]])
	f.after(func(c herdrCall) {
		if !isKeys("shift+tab")(c) || str(c.Params["pane_id"]) != pane {
			return
		}
		mu.Lock()
		at = (at + 1) % len(order)
		s := screens[order[at]]
		mu.Unlock()
		f.setScreen(pane, s)
	})
}

func agyTestItems(t *testing.T, n *Node, id string, params map[string]any) ([]proto.Item, map[string]any) {
	t.Helper()
	page := agyTestCall(t, n, "session.items", id, params).(map[string]any)
	return page["items"].([]proto.Item), page
}

func agyTestCall(t *testing.T, n *Node, method, id string, params map[string]any) any {
	t.Helper()
	if params == nil {
		params = map[string]any{}
	}
	params["session_id"] = id
	raw, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	out, err := n.handle(i18n.With(context.Background(), i18n.En), method, raw)
	if err != nil {
		t.Fatalf("%s: %v", method, err)
	}
	return out
}

func agyTestAppend(t *testing.T, file, contents string) {
	t.Helper()
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if _, err := f.WriteString(contents); err != nil {
		t.Fatal(err)
	}
}

func agyTestWrite(t *testing.T, file, contents string) {
	t.Helper()
	if err := os.WriteFile(file, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
}

func agyTestFile(t *testing.T, root, id, contents string) string {
	t.Helper()
	file := filepath.Join(root, "brain", id, agyTranscriptPath)
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	agyTestWrite(t, file, contents)
	return file
}

func agyTestAgent(pane, cwd, id string) map[string]any {
	a := agentOf(agyAgent, "", proto.StatusIdle, pane, "w1:t1", "w1", cwd, "agy")
	if id != "" {
		a["agent_session"] = map[string]any{"kind": "id", "value": id, "source": "herdr:antigravity_cli", "agent": agyAgent}
	}
	return a
}

const (
	agyTestID      = "11111111-2222-4333-8444-555555555555"
	agyOtherTestID = "22222222-3333-4444-8555-666666666666"
	agyTestPane    = "w1:p1"
	agyTestRow     = "agy-w1-p1"
)

func strs(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, s := range l {
			out = append(out, str(s))
		}
	}
	return out
}

// withStartWaits shortens how long n's starts wait for the shell to run claude, then for claude's input box. Set on n
// before its first start, not on package variables: a start another test left running still reads its own node's.
func withStartWaits(n *Node, start, ready time.Duration) {
	n.claudeStart, n.claudeReady = start, ready
	n.readyPoll = 0 // timing-sensitive tests keep the production cadence
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, p string) string {
	t.Helper()
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
	return p
}

func personaDir(home string) string { return filepath.Join(home, ".persona") }

// waitReports waits until the resume report for pane has completed its per-pane turn. It follows the actual
// asynchronous work rather than sleeping for a guessed amount of time before asserting that nothing was sent.
func waitReports(n *Node, pane string) {
	unlock := n.resumes.Lock(pane)
	unlock()
}

// waitCalls waits until the fake has recorded at least n calls of method.
func waitCalls(t *testing.T, f *fakeHerdr, method string, n int) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for len(f.trace(method)) < n {
		if time.Now().After(deadline) {
			t.Fatalf("waited for %d %s calls; got:\n  %s", n, method, strings.Join(f.trace(), "\n  "))
		}
		time.Sleep(10 * time.Millisecond) // sleep-ok: deadline-bounded poll of an in-memory fake trace recorded from RPC goroutines, which exposes no signal channel
	}
}

func sendKeys(pane string, keys ...string) string {
	return call("pane.send_keys", map[string]any{"pane_id": pane, "keys": keys})
}

func paneGet(pane string) string { return call("pane.get", map[string]any{"pane_id": pane}) }

func agentGet(pane string) string { return call("agent.get", map[string]any{"target": pane}) }

func readANSI(pane string) string {
	return call("pane.read", map[string]any{"pane_id": pane, "source": "visible", "lines": 60, "format": "ansi", "strip_ansi": false})
}

func readVisible(pane string) string {
	return call("pane.read", map[string]any{"pane_id": pane, "source": "visible", "lines": 60})
}

func pluginToolsRule(dir string) string {
	return ownToolsRule + ",Bash(sh " + filepath.Join(assistantskills.PluginPath(filepath.Join(dir, "agent-plugin")), "skills", "persona-office", "scripts", "office.sh") + " *)"
}

// ownToolsRule is the --allowedTools of a Claude Agent Persona starts without its plugin: the Agent's own Persona tools
// under both registered names (agentAllowedTools); with the plugin the no-ask rule of the current version's office
// script follows (pluginToolsRule).
var ownToolsRule = strings.Join(compat.MCPAllowedToolNames(assistantwire.AgentOwnTools, true), ",")

// startCmd is the command a Claude start types into its herdr pane (and herdr's resume of it evals): the node's
// directory in front and the assistant's environment left out (agentenv.go), herdr told the agent is Claude
// (HERDR_AGENT), then the launcher with Persona's flags.
func startCmd(launcher, args, dir string) string { return claudeCmd(launcher, args, dir, shellQuote) }

// startHerdr answers agent.get for pane as a claude in status, and a snapshot with no agents.
func startHerdr(f *fakeHerdr, pane, status string) {
	f.reply("agent.get", map[string]any{"agent": map[string]any{"agent": "claude", "agent_status": status, "pane_id": pane,
		"tab_id": "tab-of-" + pane, "workspace_id": "ws-of-" + pane}})
	f.reply("session.snapshot", snapshot(nil, nil, nil, nil))
}

// assertAgentCommand checks what a Claude Agent's command line does, not how it is laid out: it runs launcher, and
// each flag of want (flag, value pairs) has that value, quoted by q as the command quotes it (shellQuote where typed,
// dquote in herdr's resume command); a flag wanted with "" must be absent.
func assertAgentCommand(t *testing.T, cmd, launcher string, q func(string) string, want ...string) {
	t.Helper()
	if !strings.Contains(cmd, " "+launcher+" ") {
		t.Errorf("runs another launcher than %q: %s", launcher, cmd)
	}
	words := strings.Fields(cmd)
	for i := 0; i+1 < len(want); i += 2 {
		flag, value := want[i], want[i+1]
		at := slices.Index(words, flag)
		switch {
		case value == "" && at >= 0:
			t.Errorf("%s in %s", flag, cmd)
		case value != "" && (at < 0 || at+1 >= len(words) || words[at+1] != q(value)):
			t.Errorf("no %s %s in %s", flag, q(value), cmd)
		}
	}
}

// startTypedInto is the command a start typed into pane (pane.send_input's text, the start file's command): exactly one,
// since a second would run a second Agent on the session.
func startTypedInto(t *testing.T, f *fakeHerdr, pane string) string {
	t.Helper()
	var typed []string
	for _, c := range callsOf(f, "pane.send_input") {
		if c.Params["pane_id"] == pane {
			typed = append(typed, str(c.Params["text"]))
		}
	}
	if len(typed) != 1 {
		t.Fatalf("%d start commands typed into %s, want 1:\n  %s", len(typed), pane, strings.Join(f.trace(), "\n  "))
	}
	return typed[0]
}

// effectMethods are the herdr calls that change what the user's terminal shows or runs.
var effectMethods = []string{"workspace.create", "tab.create", "pane.send_input", "pane.send_text", "pane.send_keys",
	"agent.prompt", "pane.close", "tab.close"}

const startID = "0e000000-0000-4000-8000-0000000000aa"

func hcSessionWithPID(t *testing.T, pid int) (*Node, *fakeHC) {
	t.Helper()
	n, _, hc, home := hcNode(t)
	writeTranscript(t, home, hcCwd, sidA, time.Now().Add(-time.Minute), `{"type":"custom-title","customTitle":"x"}`)
	writeClaudePID(t, home, pid, sidA)
	hc.setTerminals(hcTerminal("t1", "claude-code", "idle", pid, "claude", hcCwd, "", "", ""))
	if m := byID(listSessions(t, n)); m[sidA].PaneID != "herdr-core:t1" {
		t.Fatalf("not listed: %v", m)
	}
	hc.reset()
	return n, hc
}

// hcSession is a node with one claude session in herdr-core terminal t1.
func hcSession(t *testing.T) (*Node, *fakeHC) {
	t.Helper()
	return hcSessionWithPID(t, 4242)
}

const hcCwd = "/tmp/hcproj"

func askCall(id, toolUse, input string) string {
	return `{"type":"assistant","uuid":"a-` + toolUse + `","timestamp":"2026-11-04T09:00:09Z","sessionId":"` + id + `","message":{"role":"assistant",` +
		`"content":[{"type":"tool_use","id":"` + toolUse + `","name":"AskUserQuestion","input":` + input + `}]}}`
}

// multiAsk is an AskUserQuestion of four questions, one of them multi-select, the shape Claude Code writes (made-up
// words, the keys in the order the desktop app's Claude Code writes them).
const multiAsk = `{"questions":[` +
	`{"header":"Source","multiSelect":false,"options":[{"description":"The app's own setting","label":"App"},{"description":"The account's","label":"Account"}],"question":"Which setting wins?"},` +
	`{"header":"Folding","multiSelect":false,"options":[{"description":"One line","label":"Fold"},{"description":"All of it","label":"Expand"}],"question":"How are long rows shown?"},` +
	`{"header":"Badges","multiSelect":true,"options":[{"label":"Unread"},{"label":"Mentions"},{"label":"Drafts"}],"question":"Which counts show?"},` +
	`{"header":"Alerts","multiSelect":false,"options":[{"label":"Always"},{"label":"Never"}],"question":"Alert on a mention?"}]}`

func writePruneFile(t *testing.T, lines []string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), pruneID+".jsonl")
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func refusalTurnLines(text string) []string {
	return []string{
		prunePrompt("u-r-"+text, text),
		pruningLine("system", `"subtype":"model_refusal_no_fallback"`),
		pruneSynthetic("e-r-"+text, `"error":"invalid_request",`,
			pruneText("API Error: Opus 5.5 can't help with this. Start a new session to continue.")),
	}
}

// overflowFixtureText is the exact production gateway fixture (#24951), used verbatim as a positive.
const overflowFixtureText = "prompt length 1202961 exceeds max length 1040384"

func olCfg(user ...proto.LarkRule) proto.AssistantLark {
	return proto.AssistantLark{Gates: []proto.CommandGate{exampleGate("", user...)}}
}

// olGate is the example gate with its API on host.
func olGate(host string) []proto.CommandGate {
	return []proto.CommandGate{exampleGate("https://" + host)}
}

// hostProcListerFrom adapts the node's rich proc table used by white-box tests
// to the typed hostproc.Lister the extracted classic host consumes.
func hostProcListerFrom(p map[int]proc) hostproc.Lister {
	return func(context.Context) (map[int]hostproc.Proc, error) {
		out := make(map[int]hostproc.Proc, len(p))
		for pid, pr := range p {
			out[pid] = hostproc.NewProc(pr.ppid, pr.tty, pr.cmd)
		}
		return out, nil
	}
}

// hubPushes gives the node a hub connection and returns what it pushes there; closing pw ends it.
func hubPushes(n *Node) (<-chan hubPush, *io.PipeWriter) {
	pr, pw := io.Pipe()
	n.peer = rpc.New("n", pw)
	out := make(chan hubPush, 64)
	go func() {
		sc := bufio.NewScanner(pr)
		sc.Buffer(make([]byte, 1<<20), 1<<24)
		for sc.Scan() {
			var m hubPush
			if json.Unmarshal(sc.Bytes(), &m) == nil {
				out <- m
			}
		}
	}()
	return out, pw
}

// pollNode runs the node's herdr poll loop (no event stream: a snapshot every tick) with a hub connection, and
// returns what it pushes; stop ends the loop and waits until it has returned.
func pollNode(t *testing.T, n *Node) (pushes <-chan hubPush, stop func()) {
	t.Helper()
	out, pw := hubPushes(n)
	n.events = newHerdrEvents()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { n.pollAgents(ctx); close(done) }()
	var once sync.Once
	stop = func() {
		once.Do(func() {
			cancel()
			<-done
			pw.Close()
		})
	}
	t.Cleanup(stop)
	return out, stop
}

// pollRepo keeps optional Git decoration stable before a poll test changes its transcript or workflow. Otherwise
// a cold Git lookup can produce an unrelated sessions.changed on the next tick.
func pollRepo(t *testing.T) string {
	t.Helper()
	cwd := physicalTempDir(t)
	writeGitFile(t, filepath.Join(cwd, ".git", "HEAD"), "ref: refs/heads/main\n")
	if got := awaitGitPlace(t, gitops.GitPlaces, cwd); !got.EqualPlace(gitops.NewPlace(cwd, cwd, "main")) {
		t.Fatalf("poll repository: %+v", got)
	}
	return cwd
}

// hubPush is one notification the node sent the hub.
type hubPush struct {
	Event  string          `json:"event"`
	Params json.RawMessage `json:"params"`
}

// withSubmitWindow shortens how long a send waits for the transcript to take its prompt, and how often it looks.
func withSubmitWindow(t *testing.T, window, poll time.Duration) {
	w, p := submitWindow, submitPoll
	submitWindow, submitPoll = window, poll
	t.Cleanup(func() { submitWindow, submitPoll = w, p })
}

// withSubmitGrace shortens how long a prompt may sit in the box before Enter is pressed for it.
func withSubmitGrace(t *testing.T, grace time.Duration) {
	g := submitGrace
	submitGrace = grace
	t.Cleanup(func() { submitGrace = g })
}

// ageTraexStatus makes every remembered a compatible CLI status older than its 2 s cache.
func ageTraexStatus() {
	traexCache.Lock()
	for p, s := range traexCache.status {
		s.at = s.at.Add(-time.Minute)
		traexCache.status[p] = s
	}
	traexCache.Unlock()
}

// seedTraexPane stands for HERDR_PANE_ID in a live process's environment (read with ps / /proc otherwise).
func seedTraexPane(pid int, pane string) {
	traexCache.Lock()
	traexCache.panes[pid] = pane
	traexCache.Unlock()
}

// bindPane is what a hook event (or a start) tells the node: this pane runs this session.
func bindPane(n *Node, pane, id string) { n.bindPane(pane, id) }

// seedAgents makes herdr report agents (and nothing else) and lets the node see them, then forgets those calls.
func seedAgents(t *testing.T, n *Node, f *fakeHerdr, agents ...any) {
	t.Helper()
	f.reply("session.snapshot", snapshot(nil, nil, agents, nil))
	listSessions(t, n)
	f.reset()
}

// cachedSessions is the list built from the last look at herdr (what pushes carry), asking herdr nothing.
func cachedSessions(n *Node) []proto.Session { return n.sessionList(context.Background(), false) }

func decodeSessions(t *testing.T, v any) []proto.Session {
	t.Helper()
	b, _ := json.Marshal(v)
	var list []proto.Session
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatal(err)
	}
	return list
}

// listSessions is sessions.list: a fresh look at herdr and the sessions it gives.
func listSessions(t *testing.T, n *Node) []proto.Session {
	t.Helper()
	res, err := request(t, n, "sessions.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	return decodeSessions(t, res["sessions"])
}

// requestCtx is request with ctx as the hub's call (its deadline, as the hub gives it).
func requestCtx(t *testing.T, ctx context.Context, n *Node, method string, params map[string]any) (map[string]any, error) {
	t.Helper()
	b, err := json.Marshal(params)
	if err != nil {
		t.Fatal(err)
	}
	res, err := n.handle(ctx, method, b)
	out := map[string]any{}
	if res != nil {
		rb, _ := json.Marshal(res)
		_ = json.Unmarshal(rb, &out)
	}
	return out, err
}

// request runs one hub request through the node's handler; the result comes back as decoded JSON.
func request(t *testing.T, n *Node, method string, params map[string]any) (map[string]any, error) {
	t.Helper()
	return requestCtx(t, context.Background(), n, method, params)
}

// withFirstPromptWaits shortens how long a start waits for its first message to reach the transcript, and for the
// input box to come back before typing it again (firstprompt.go).
func withFirstPromptWaits(t *testing.T, wait, recover time.Duration) {
	oldWait, oldRecover, oldPoll := firstPromptWait, firstPromptRecover, firstPromptPoll
	firstPromptWait, firstPromptRecover, firstPromptPoll = wait, recover, 20*time.Millisecond
	t.Cleanup(func() { firstPromptWait, firstPromptRecover, firstPromptPoll = oldWait, oldRecover, oldPoll })
}

// herdrNode is a Node wired to a fresh fake herdr, with a temp home (~/.claude/projects exists, empty) and every map
// the herdr paths touch. The two package-level caches that outlive a test (the offline list and the compatible CLI's panes and
// statuses) are cleared before and after it; the other caches are keyed by the test's own temp paths.
func herdrNode(t *testing.T, concurrent ...bool) (*Node, *fakeHerdr, string) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	// herdr's config is the temp home's, not one the environment points at (herdr.WorktreesDir)
	t.Setenv("HERDR_CONFIG_PATH", "")
	t.Setenv("XDG_CONFIG_HOME", "")
	osproctest.HerdrTerminalShell(t)
	// The fixture's claudes are this test process or made-up pids: their engine pane variables are the fixture's, not those
	// of the terminal the tests were started in (a developer's herdr pane would otherwise make every claude "driven"
	// there, and a send would type into that pane instead of being refused). A test that wants a pane sets its own.
	oldPaneEnv := paneEnvOfPID
	paneEnvOfPID = func(int) map[string]string { return nil }
	t.Cleanup(func() { paneEnvOfPID = oldPaneEnv })
	f := newFakeHerdr(t, concurrent...)
	n, home := testNode(t)
	n.hosts, n.dir, n.bin = herdrHosts(&herdr.Client{Socket: f.sock}), filepath.Join(home, ".persona"), "/tmp/persona-test/personad"
	n.panes, n.panePIDs, n.modes, n.driving = map[string]string{}, map[string]panePID{}, map[string]sessionModes{}, map[string]bool{}
	n.files, n.metas, n.bgScans = map[string]*transcript.File{}, map[string]quickMeta{}, map[string]*bgScan{}
	for _, d := range []string{n.dir, filepath.Join(home, ".claude", "projects")} {
		if err := os.MkdirAll(d, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeNodeClaudeSettings(t, n.dir, n.bin) // its hooks name this node's personad
	resetGlobalCaches := func() {
		offlineCache.Lock()
		offlineCache.at, offlineCache.list = time.Time{}, nil
		offlineCache.Unlock()
		traexCache.Lock()
		traexCache.panes, traexCache.status = map[int]string{}, map[string]traexState{}
		traexCache.Unlock()
	}
	resetGlobalCaches()
	t.Cleanup(resetGlobalCaches)
	withFirstPromptWaits(t, 400*time.Millisecond, 3*time.Second)
	ctx, cancel := context.WithCancel(context.Background())
	n.firstPromptParent = ctx
	t.Cleanup(n.resumeWait.Wait) // background herdr resume reports can still write n.dir (op-guard) or call the fake socket
	t.Cleanup(n.engLists.Wait)   // a prompt check can still request a list before it stops
	t.Cleanup(func() {
		cancel()           // assertions are finished; do not wait out recovery on a fake that never writes a transcript
		n.firstWait.Wait() // before restoring waits or closing the socket used by an in-flight check
	})
	t.Cleanup(n.starts.close) // before firstWait, caches and the fake socket: starts can still use all of them
	return n, f, home
}

func agentOf(kind, session, status, pane, tab, ws, cwd, title string) map[string]any {
	a := map[string]any{"agent": kind, "agent_status": status, "pane_id": pane, "tab_id": tab, "workspace_id": ws,
		"cwd": cwd, "terminal_title_stripped": title, "terminal_title": title}
	if session != "" {
		a["agent_session"] = map[string]any{"kind": "id", "value": session}
	}
	return a
}

// claudeAgent is a herdr agent entry for a claude whose session herdr knows ("" leaves agent_session out).
func claudeAgent(session, status, pane, tab, ws, cwd, title string) map[string]any {
	return agentOf("claude", session, status, pane, tab, ws, cwd, title)
}

// snapshot is a session.snapshot result.
func snapshot(workspaces, tabs, agents, panes []any) map[string]any {
	nonNil := func(v []any) []any {
		if v == nil {
			return []any{}
		}
		return v
	}
	return map[string]any{"snapshot": map[string]any{"workspaces": nonNil(workspaces), "tabs": nonNil(tabs),
		"agents": nonNil(agents), "panes": nonNil(panes)}}
}

func assertTrace(t *testing.T, got, want []string) {
	t.Helper()
	if slices.Equal(got, want) {
		return
	}
	t.Fatalf("herdr calls differ\n got:\n  %s\nwant:\n  %s", strings.Join(got, "\n  "), strings.Join(want, "\n  "))
}

// squeeze collapses runs of the same call into one (polls whose count depends on timing).
func squeeze(trace []string) []string {
	var out []string
	for _, c := range trace {
		if len(out) == 0 || out[len(out)-1] != c {
			out = append(out, c)
		}
	}
	return out
}

// call builds the canonical form of an expected call.
func call(method string, params map[string]any) string {
	if params == nil {
		params = map[string]any{}
	}
	// Round-trip so numbers and slices print the way the recorder's decoded params do.
	b, _ := json.Marshal(params)
	var m map[string]any
	_ = json.Unmarshal(b, &m)
	return herdrCall{Method: method, Params: m}.String()
}

func keysOf(c herdrCall) []string {
	var out []string
	if ks, ok := c.Params["keys"].([]any); ok {
		for _, k := range ks {
			out = append(out, str(k))
		}
	}
	return out
}

func isKeys(keys ...string) func(c herdrCall) bool {
	return func(c herdrCall) bool {
		if c.Method != "pane.send_keys" {
			return false
		}
		return len(keys) == 0 || slices.Equal(keysOf(c), keys)
	}
}

// reset forgets the calls recorded so far.
func (f *fakeHerdr) reset() {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.log = nil
}

// trace is the recorded calls in canonical form; with methods, only those.
func (f *fakeHerdr) trace(methods ...string) []string {
	var out []string
	for _, c := range f.calls() {
		if len(methods) == 0 || slices.Contains(methods, c.Method) {
			out = append(out, c.String())
		}
	}
	return out
}

// calls returns every recorded call so far.
func (f *fakeHerdr) calls() []herdrCall {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.log)
}

// screenSteps shows screens[0] on pane, moving to the next one after each call that step matches.
func (f *fakeHerdr) screenSteps(pane string, step func(c herdrCall) bool, screens ...string) {
	var mu sync.Mutex
	at := 0
	f.setScreen(pane, screens[0])
	f.after(func(c herdrCall) {
		if str(c.Params["pane_id"]) != pane || !step(c) {
			return
		}
		mu.Lock()
		if at+1 < len(screens) {
			at++
		}
		s := screens[at]
		mu.Unlock()
		f.setScreen(pane, s)
	})
}

// after runs fn after every call (outside the fake's lock, so fn may call setScreen).
func (f *fakeHerdr) after(fn func(c herdrCall)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hooks = append(f.hooks, fn)
}

// setScreens gives pane a plain and a colored (format ansi) screen.
func (f *fakeHerdr) setScreens(pane, plain, ansi string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.screen[pane], f.ansi[pane] = plain, ansi
}

// setScreen is what pane.read of pane returns from now on (when pane.read has no handler).
func (f *fakeHerdr) setScreen(pane, text string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.screen[pane] = text
}

// reply answers method with a fixed result.
func (f *fakeHerdr) reply(method string, result any) {
	f.handle(method, func(map[string]any) any { return result })
}

// handle answers method with fn (a herdrFail result is sent as a herdr error).
func (f *fakeHerdr) handle(method string, fn func(p map[string]any) any) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.on[method] = fn
}

func str(v any) string { s, _ := v.(string); return s }

func (f *fakeHerdr) limitReplies(bytes int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.replyLimit = bytes
}

func (f *fakeHerdr) serveConn(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(connDeadline))
	line, err := bufio.NewReader(c).ReadBytes('\n')
	if err != nil && len(line) == 0 {
		return
	}
	var req struct {
		ID     string         `json:"id"`
		Method string         `json:"method"`
		Params map[string]any `json:"params"`
	}
	_ = json.Unmarshal(line, &req)
	if req.Params == nil {
		req.Params = map[string]any{}
	}
	call := herdrCall{Method: req.Method, Params: req.Params}
	if req.Method == "pane.send_input" {
		if cmd, ok := startFileCommand(str(req.Params["text"])); ok {
			call.Typed = str(req.Params["text"])
			call.Params["text"] = cmd
		}
	}
	f.mu.Lock()
	h := f.on[req.Method]
	var result any = map[string]any{}
	if h == nil && req.Method == "pane.read" {
		pane := str(req.Params["pane_id"])
		text, ok := f.ansi[pane]
		if !ok || req.Params["format"] != "ansi" {
			text = f.screen[pane]
		}
		result = map[string]any{"read": map[string]any{"text": text}}
	}
	if req.Method != "ping" { // the server's version (herdr.Client.ServerVersion): a read, not something the node did
		f.log = append(f.log, call)
	}
	hooks := slices.Clone(f.hooks)
	limit := f.replyLimit
	f.mu.Unlock()
	if h != nil {
		result = h(req.Params)
	}
	// Hooks run after the answer is chosen: a send_keys that changes the screen shows on the next read.
	for _, hook := range hooks {
		hook(call)
	}
	resp := map[string]any{"id": req.ID}
	if e, ok := result.(herdrFail); ok {
		resp["error"] = map[string]any{"code": e.Code, "message": e.Message}
	} else {
		resp["result"] = result
	}
	b, _ := json.Marshal(resp)
	b = append(b, '\n')
	if limit > 0 && len(b) > limit {
		b = b[:limit]
	}
	_, _ = c.Write(b)
}

func newFakeHerdr(t *testing.T, concurrent ...bool) *fakeHerdr {
	t.Helper()
	// Not under t.TempDir(): unix socket paths are limited to 108 bytes (104 on macOS), and tests bind the node's
	// runtime socket next to this one (#32723).
	dir := shortTempDir(t)
	f := &fakeHerdr{sock: filepath.Join(dir, "h.sock"), on: map[string]func(map[string]any) any{},
		screen: map[string]string{}, ansi: map[string]string{}}
	ln, err := herdr.Listen(f.sock)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			if len(concurrent) > 0 && concurrent[0] {
				go f.serveConn(c) // a guarded close keeps an idle connection open during its last reads
			} else {
				f.serveConn(c) // preserve request order in tests that assert a serial trace
			}
		}
	}()
	return f
}

// herdrFail makes a handler answer with a herdr error instead of a result.
type herdrFail struct{ Code, Message string }

func unquotePowerShellLiteral(literal string) string {
	return powerShellLiteralUnescaper.Replace(literal[1 : len(literal)-1])
}

// powerShellQuote doubles each of PowerShell's single-quote delimiters.
const powerShellLiteralPattern = `'(?:[^'‘’‚‛]|''|‘‘|’’|‚‚|‛‛)*'`

// startFileCommand reads the command behind a POSIX source line or a PowerShell start line.
// The fake reads the file before the node can remove it, so hooks see the command the pane would run.
func startFileCommand(text string) (string, bool) {
	if match := powerShellStartLineRE.FindStringSubmatch(text); match != nil {
		return powerShellStartFileCommand(unquotePowerShellLiteral(match[1]))
	}
	_, file, ok := strings.Cut(text, " ")
	if !ok || !strings.HasPrefix(text, ". ") && !strings.HasPrefix(text, "source ") {
		return "", false
	}
	file, _, _ = strings.Cut(file, " && true ")
	file = strings.TrimSuffix(strings.TrimPrefix(file, "'"), "'")
	if !strings.HasPrefix(filepath.Base(file), startScriptPrefix) {
		return "", false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	_, cmd, _ := strings.Cut(strings.TrimSuffix(string(b), "\n"), "\n") // after its rm of itself
	return cmd, true
}

// String is the canonical form tests compare: the method and its params as JSON with sorted keys.
func (c herdrCall) String() string {
	b, _ := json.Marshal(c.Params)
	return c.Method + " " + string(b)
}

// herdrCall is one recorded request.
type herdrCall struct {
	Method string
	Params map[string]any
	Typed  string // a scripted start's original input line; Params has the command from the start file
}

// fakeHerdr is a scriptable herdr API socket for node tests. It answers one JSON line per connection (like herdr),
// records every call in order, answers each method from a handler (default: an empty result), serves pane.read from
// a per-pane screen that hooks can change after given calls, and can return herdr errors.
//
// The recorder is what the characterization tests pin: the exact herdr calls (method + params) the node makes.
type fakeHerdr struct {
	sock   string
	mu     sync.Mutex
	log    []herdrCall
	on     map[string]func(p map[string]any) any
	screen map[string]string // pane id -> what pane.read returns
	ansi   map[string]string // pane id -> what pane.read with format ansi returns (else screen)
	hooks  []func(c herdrCall)
	// replyLimit simulates herdr's partial socket write; zero sends complete replies.
	replyLimit int
}

// zshWithShellPID answers pane.process_info with a login zsh in front whose shell PID is pid.
func zshWithShellPID(f *fakeHerdr, pid int) {
	f.reply("pane.process_info", map[string]any{"process_info": map[string]any{"shell_pid": pid, "foreground_processes": []any{
		map[string]any{"pid": pid, "name": "zsh", "argv0": "-zsh"}}}})
}

// sameAgyIdleThresholds holds assistant conversations to the task Agents' default thresholds, so a test of the
// compaction mechanics can run an assistant and a task session through them together. By default the assistant's are
// looser (TestAgyIdleAutoCompactAssistantFollowsAssistantSettings).
func sameAgyIdleThresholds(n *Node) {
	n.setAgyIdleCompaction(assistantwire.AgyIdleCompaction{
		Enabled: true, IdleMinutes: 10, ContextTokens: 200_000, AssistantIdleMinutes: 10, AssistantContextTokens: 200_000,
	})
}

// agyIdleReadyNow is agyIdleReady with the thresholds the node holds row's session to.
func agyIdleReadyNow(n *Node, h *runtimeConn, row proto.Session, now time.Time) (time.Duration, bool) {
	limits := n.agyIdleLimits(n.agyIdleCompactionPolicy(), row.SessionID, false)
	match := n.agyIdleReady(h, row, limits, now, true)
	return match.idleFor, match.threshold != 0
}

func pushAgyRow(t *testing.T, n *Node, host *fakeRuntime, rows ...proto.Session) {
	t.Helper()
	if err := host.peer.Notify("runtime.sessions", map[string]any{"sessions": rows}); err != nil {
		t.Fatal(err)
	}
	for _, want := range rows {
		waitFor(t, "agy row updated", func() bool {
			got, _, ok := n.runtimes.rowOf(want.SessionID)
			return ok && got.Status == want.Status && got.Rev == want.Rev &&
				got.ContextTokens == want.ContextTokens && got.TurnError == want.TurnError
		})
	}
}

func setAgyIdleClock(n *Node, start time.Time) *testAgyClock {
	c := &testAgyClock{now: start}
	n.agyIdleMu.Lock()
	n.agyIdleClock = c.get
	n.agyIdleMu.Unlock()
	return c
}

func withAgyPresenceHooks(t *testing.T, probe func(string) agyLockState, clock func() time.Time) {
	t.Helper()
	oldProbe, oldNow := agyPresenceLockProbe, agyPresenceNow
	if probe != nil {
		agyPresenceLockProbe = probe
	}
	if clock != nil {
		agyPresenceNow = clock
	}
	t.Cleanup(func() {
		agyPresenceLockProbe = oldProbe
		agyPresenceNow = oldNow
	})
}

func desktopTimes(focused, turnEdge int64) string {
	return fmt.Sprintf(`,"lastFocusedAt":%d,"lastTurnEdgeAt":%d`, focused, turnEdge)
}

// attended has the desktop app in front with someone at it (true) or not, for the test.
func attended(t *testing.T, v *bool) {
	t.Helper()
	old := claudeAppAttended
	claudeAppAttended = func() bool { return *v }
	t.Cleanup(func() { claudeAppAttended = old })
}

// bgTranscript writes a Claude transcript with a title and one exchange, padded past what the offline list skips.
func bgTranscript(t *testing.T, home, cwd, id, title string) string {
	t.Helper()
	return writeTranscript(t, home, cwd, id, time.Now(),
		`{"type":"ai-title","aiTitle":"`+title+`","sessionId":"`+id+`"}`,
		`{"type":"user","uuid":"u1","timestamp":"2026-11-04T09:00:00Z","cwd":"`+cwd+`","sessionId":"`+id+`","message":{"role":"user","content":"deploy it"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-04T09:00:05Z","sessionId":"`+id+`","message":{"role":"assistant","content":[{"type":"text","text":"on it"}]}}`,
		strings.Repeat(" ", 4096))
}

// writeClaudeProc writes sessions/<pid>.json as a running claude does, with the given fields.
func writeClaudeProc(t *testing.T, home string, pid int, fields map[string]any) {
	t.Helper()
	dir := filepath.Join(home, ".claude", "sessions")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fields["pid"] = pid
	b, _ := json.Marshal(fields)
	if err := os.WriteFile(filepath.Join(dir, strconv.Itoa(pid)+".json"), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeRoot(t *testing.T, dir string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "projects"), 0o700); err != nil {
		t.Fatal(err)
	}
	return dir
}

// orcaListed makes the fake list the source as the project's main checkout and the others as its children, as
// Orca 1.4.277's worktree.ps does.
func (w *orcaWorktreeFixture) orcaListed(children ...string) {
	main := orcarttest.Worktree(w.src, w.repo, "refs/heads/dev")
	main["isMainWorktree"], main["hostId"] = true, "local"
	trees := []map[string]any{main}
	for _, path := range children {
		c := orcarttest.Worktree("repo1::"+path, path, "refs/heads/"+branchOfPath(path))
		c["isMainWorktree"], c["hostId"], c["parentWorktreeId"] = false, "local", w.src
		trees = append(trees, c)
	}
	w.o.SetWorktrees(trees...)
}

func shortPluginWaits(t *testing.T) {
	oldPick, oldSubmit, oldConfirm := ccPluginPickupWait, ccPluginSubmitWait, ccPluginConfirmWait
	ccPluginPickupWait, ccPluginSubmitWait, ccPluginConfirmWait = 500*time.Millisecond, 300*time.Millisecond, 600*time.Millisecond
	t.Cleanup(func() { ccPluginPickupWait, ccPluginSubmitWait, ccPluginConfirmWait = oldPick, oldSubmit, oldConfirm })
}

// pluginPost is one request of the plugin's: the status and the JSON answer.
func pluginPost(t *testing.T, c *http.Client, what string, body map[string]any) (int, map[string]any) {
	t.Helper()
	b, _ := json.Marshal(body)
	res, err := c.Post("http://persona/claude-plugin/v1/"+what, "application/json", strings.NewReader(string(b)))
	if err != nil {
		t.Fatalf("%s: %v", what, err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(res.Body)
	out := map[string]any{}
	_ = json.Unmarshal(raw, &out)
	return res.StatusCode, out
}

// pluginSocket serves n's node socket at a short path of its own (the node's own path is the user's), and gives a
// client for it: what the Persona plugin's $.http.fetch is, from this test's process (the claude whose sessions/<pid>.json
// writeOutsideClaude writes).
func pluginSocket(t *testing.T, n *Node) *http.Client {
	t.Helper()
	dir, err := os.MkdirTemp("", "ccp")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, "n.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	var wg sync.WaitGroup
	var mu sync.Mutex
	conns := map[net.Conn]struct{}{}
	acceptDone := make(chan struct{})
	go func() {
		defer close(acceptDone)
		acceptloop.Run(ctx, ln, t.Logf, func(c net.Conn) {
			mu.Lock()
			conns[c] = struct{}{}
			mu.Unlock()
			wg.Add(1)
			go func() {
				defer func() {
					mu.Lock()
					delete(conns, c)
					mu.Unlock()
					wg.Done()
				}()
				n.serveSock(ctx, c)
			}()
		})
	}()
	t.Cleanup(func() {
		cancel()
		_ = ln.Close()
		<-acceptDone // no handler can add a connection or outlive the test's cleanup now
		mu.Lock()
		for c := range conns {
			_ = c.Close()
		}
		mu.Unlock()
		wg.Wait()
		_ = os.RemoveAll(dir)
	})
	return &http.Client{Timeout: 10 * time.Second, Transport: &http.Transport{DisableKeepAlives: true,
		DialContext: func(ctx context.Context, _, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", path)
		}}}
}

// shortPeerWait shortens how long a send waits for the session to take a message.
func shortPeerWait(t *testing.T, d time.Duration) {
	old := peerConfirmWait
	peerConfirmWait = d
	t.Cleanup(func() { peerConfirmWait = old })
}

// noPaneEnv makes every claude read as running outside the engines' panes (no pane variable in its environment).
func noPaneEnv(t *testing.T) {
	old := paneEnvOfPID
	paneEnvOfPID = func(int) map[string]string { return nil }
	t.Cleanup(func() { paneEnvOfPID = old })
}

// outsideClaude writes the sessions/<pid>.json of a claude outside Persona's panes (this test's own pid: alive),
// with its inbox, and the key file next to it.
func writeOutsideClaude(t *testing.T, home, id, entrypoint, status string, inbox *fakeInbox, extra map[string]any) {
	t.Helper()
	fields := map[string]any{"sessionId": id, "cwd": home, "kind": "interactive", "entrypoint": entrypoint, "status": status,
		"version": "2.1.308"}
	if inbox != nil {
		fields["messagingSocketPath"], fields["peerProtocol"] = inbox.path, 1
		fields["peerFeatures"] = []string{"notify_idle", "artifact_yield"}
	}
	for k, v := range extra {
		fields[k] = v
	}
	writeClaudeProc(t, home, os.Getpid(), fields)
	if inbox != nil {
		writeInboxKey(t, home, os.Getpid(), inbox.path, inbox.token)
	}
}

// users are the user lines the inbox read.
func (f *fakeInbox) users() []map[string]any {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []map[string]any
	for _, l := range f.lines {
		if l["type"] == "user" {
			out = append(out, l)
		}
	}
	return out
}

func (f *fakeInbox) conn(c net.Conn) {
	defer c.Close()
	f.mu.Lock()
	mode := f.mode
	f.mu.Unlock()
	if mode == "drop-auth" {
		return
	}
	sc := bufio.NewScanner(c)
	sc.Buffer(make([]byte, 64<<10), peerLineMax+64)
	authed := false
	first := true
	for sc.Scan() {
		var m map[string]any
		if json.Unmarshal(sc.Bytes(), &m) != nil {
			return
		}
		f.mu.Lock()
		f.lines = append(f.lines, m)
		f.mu.Unlock()
		if m["type"] == "auth" {
			if first {
				authed = m["token"] == f.token
				if !authed && f.requireAut {
					return
				}
			}
			first = false
			continue
		}
		first = false
		if f.requireAut && !authed {
			return
		}
		if m["type"] != "user" {
			continue
		}
		content, _ := m["message"].(map[string]any)["content"].(string)
		var line []byte
		switch {
		case mode == "discard":
			continue // refused, dropped or expired: nothing written
		case mode == "take" || (mode == peerModeBypass || mode == peerModePrompting) && claudeTakes(mode, content):
			line, _ = json.Marshal(map[string]any{"type": "queue-operation", "operation": "enqueue",
				"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "content": "Another Claude session sent a message:\n" + content})
		default: // held for approval: Claude Code's notice in the transcript (peerHeldSeen)
			name := ""
			if e := claudeEnvelopeRe.FindStringSubmatch(content); e != nil {
				name = e[4]
			}
			line, _ = json.Marshal(map[string]any{"type": "system", "subtype": "informational", "level": "warning",
				"timestamp": time.Now().UTC().Format(time.RFC3339Nano),
				"content": "Held peer message — from an unidentified session [verified pid 1] (peer claims name: " + name +
					"); preview: «…» — not delivered to Claude (1 held). Review it below."})
		}
		file, err := os.OpenFile(f.transcript, os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = file.Write(append(line, '\n'))
			_ = file.Close()
		}
	}
}

func (f *fakeInbox) serve() {
	for {
		c, err := f.ln.Accept()
		if err != nil {
			return
		}
		go f.conn(c)
	}
}

// newFakeInbox listens where a claude's messagingSocketPath would be (listenFakeInbox, per platform).
func newFakeInbox(t *testing.T, transcript string) *fakeInbox {
	t.Helper()
	ln, path := listenFakeInbox(t)
	f := &fakeInbox{t: t, ln: ln, path: path, token: "0123456789abcdef0123456789abcdef", requireAut: peerAuthRequired,
		transcript: transcript, mode: "take"}
	go f.serve()
	t.Cleanup(func() { _ = ln.Close() })
	return f
}

// setMode changes how the inbox treats the next connections. The accept loop is already running, and the socket
// between the node and the inbox orders nothing for the race detector, so the mode is written under the lock that
// each connection reads it under.
func (f *fakeInbox) setMode(mode string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.mode = mode
}

// fakeInbox is a Claude Code peer inbox as 2.1.308 runs one (claudepeer.go): a socket or pipe whose connections are
// one JSON object per line; the first line must be {"type":"auth","token":…} where the inbox requires auth; a user
// line is taken (the transcript gets a queue-operation, as the session writes when it queues a message), held (taken
// but not run, nothing written: a bypass session waiting for the person at the computer) or left alone. Nothing is
// ever written back on the connection.
type fakeInbox struct {
	t          *testing.T
	ln         net.Listener
	path       string // messagingSocketPath
	token      string
	requireAut bool
	transcript string // where a taken message is written

	mu    sync.Mutex
	mode  string           // "take" (default), "hold" (its notice written), "discard" (nothing written), "drop-auth" (close at once, like a bad auth line), or a session's class, "bypass" / "prompting" (claudeTakes, else hold); setMode
	lines []map[string]any // every line read, auth lines included
}

func hcHost(hc *fakeHC) *herdrCoreHost {
	return newHerdrCoreHost(&herdrcore.Client{Socket: hc.sock})
}

// appDoc is a Herdr app layout document: one space for folder with one tab holding t1, plus a key the node does not
// know, which an edit must keep.
func appDoc(folder string) map[string]any {
	return map[string]any{"spaces": []any{map[string]any{"id": "S1", "name": "", "folder": folder, "tabs": []any{
		map[string]any{"id": "T1", "name": "", "root": map[string]any{"id": "T1", "type": "row", "children": []any{
			map[string]any{"id": "P1", "type": "block", "content": map[string]any{"terminal": "t1"}},
		}}},
	}}}, "sidebar": map[string]any{"width": 240}}
}

func writeAgyProfileFixture(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func herdrTakes(argv []string) bool {
	size := 0
	for _, a := range argv {
		if strings.Contains(a, "'") || strings.IndexFunc(a, unicode.IsControl) >= 0 {
			return false
		}
		size += len(a)
	}
	return len(argv) > 0 && len(argv) <= 64 && size <= maxResumeArgv && argv[0] != "" && argv[0][0] != '-' &&
		strings.IndexFunc(argv[0], func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' || r == '.')
		}) < 0
}

func herdrTypes(argv []string) string {
	words := make([]string, len(argv))
	for i, a := range argv {
		if a != "" && strings.IndexFunc(a, func(r rune) bool {
			return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("_-./:@%+=", r))
		}) < 0 {
			words[i] = a
		} else {
			words[i] = "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
		}
	}
	return strings.Join(words, " ")
}

func withWindowsRestore(t *testing.T, config string) {
	t.Helper()
	withPaneShell(t, "")
	old := herdrRestoreShells
	herdrRestoreShells = windowsRestoreShells
	t.Cleanup(func() { herdrRestoreShells = old })
	withPowerShellTestBash(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	path := filepath.Join(t.TempDir(), "config.toml")
	t.Setenv("HERDR_CONFIG_PATH", path)
	if config == noConfig {
		return
	}
	body := "[terminal]\n"
	if config != "" {
		body += "default_shell = " + strconv.Quote(config) + "\n"
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func readCardBypassNode(t *testing.T, cfg proto.AssistantLark) (*Node, *fakeHub) {
	t.Helper()
	n := codexTestNode(t)
	fh := withFakeHub(t, n)
	n.setPolicy(cfg, time.Now().Add(time.Hour))
	n.processes.Register(testThread, "", &assistantProc{id: testThread, agent: "claude", exited: make(chan struct{})})
	n.persistModes(testThread, proto.ModeBypass, "")
	fh.answer = func(proto.Interaction) proto.Resolution { return proto.Resolution{Allow: boolp(false)} }
	return n, fh
}

// writeClaudeRun writes a Claude transcript in dir whose lines carry these entrypoints, one exchange each.
func writeClaudeRun(t *testing.T, dir, id string, age time.Duration, entrypoints ...string) string {
	t.Helper()
	var b strings.Builder
	for i, ep := range entrypoints {
		fmt.Fprintf(&b, `{"type":"user","uuid":"u%d","timestamp":"2026-11-05T07:31:12Z","cwd":"/src/app","entrypoint":%q,"message":{"role":"user","content":[{"type":"text","text":"summarize the diff"}]}}`+"\n", i, ep)
		fmt.Fprintf(&b, `{"type":"assistant","uuid":"a%d","timestamp":"2026-11-05T07:31:20Z","entrypoint":%q,"message":{"role":"assistant","content":[{"type":"text","text":"done"}]}}`+"\n", i, ep)
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(b.String()+strings.Repeat(" ", 4096)+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	at := time.Now().Add(-age)
	_ = os.Chtimes(p, at, at)
	return p
}

func inboxPriority(t *testing.T, inbox *fakeInbox, i int) (priority, content string) {
	t.Helper()
	users := inbox.users()
	if len(users) <= i {
		t.Fatalf("the inbox read %d messages, want message %d", len(users), i+1)
	}
	priority, _ = users[i]["priority"].(string)
	content, _ = users[i]["message"].(map[string]any)["content"].(string)
	return priority, content
}

const pruneID = "11111111-2222-3333-4444-555555555555"

// orcaBoxShown is what Claude's box shows after the writes, as Claude Code 2.1.331 takes them (checked live on Orca
// 1.4.284, #17042): suggestion shows (grey) while nothing is typed; a key or a paste goes in after the typed text;
// a backspace (DEL) deletes its last character; ctrl+k at the end changes nothing and ctrl+u deletes the last row
// (#19340); a carriage return submits the box and empties it, the suggestion gone.
func orcaBoxShown(writes []string, suggestion, typed string) string {
	for _, w := range writes {
		switch {
		case w == "\x7f":
			if r := []rune(typed); len(r) > 0 {
				typed = string(r[:len(r)-1])
			}
		case w == "\x0b":
		case w == "\x15":
			typed = typed[:strings.LastIndex(typed, "\n")+1]
		case w == "\r":
			typed, suggestion = "", ""
		case strings.HasPrefix(w, pasteStart):
			typed += strings.TrimSuffix(strings.TrimPrefix(w, pasteStart), pasteEnd)
		case strings.HasPrefix(w, "\x1b") || w == "\t":
		default:
			typed += w
		}
	}
	if typed == "" {
		return suggestion
	}
	return strings.TrimSpace(typed)
}

// orcaRead answers terminal.read with text and Orca's draft.
func orcaRead(text, draft string) map[string]any {
	lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n")
	t := map[string]any{"handle": "term_1", "status": "running", "source": "screen", "tail": lines}
	if draft != "" {
		t["draft"] = draft
	}
	return map[string]any{"terminal": t}
}

// orcaWritten is what went into term_1 so far, one string per write.
func orcaWritten(o *orcarttest.Fake) []string {
	var out []string
	for _, w := range o.Writes() {
		if w.Handle == "term_1" && !w.Close {
			out = append(out, w.Text)
		}
	}
	return out
}

const (
	orcaManualFooter = "  ⏸ manual mode on · ? for shortcuts"
	orcaEffortPicker = "❯ /effort\n" + "────────────────────────────────────────\n" + "  Effort\n" +
		"                             Faster                             Smarter\n" +
		"                             ──────────▲───────────────────────────────      Ultracode  off\n" +
		"                             low     medium     high     xhigh      max      Tab to toggle\n" +
		"  ←/→ to adjust · s to use this session only · Enter to save · Esc to cancel\n"
	orcaEffortDone = "❯ /effort\n  ⎿  Set effort level to medium (this session only): Balanced approach with standard implementation and testing\n"
)

// orcaClaudeScreen is a resting Claude Code 2.1.331 on Orca 1.4.277: its last turn, the box (its prompt row as Orca
// leaves it, the bare ❯) and the footer.
func orcaClaudeScreen(footer string) string {
	return " ▐▛███▛█   Claude Code v2.1.331\n▝▜██████▀  Opus 5.5 · API Usage Billing\n ▝▝   ▝▝   /work/repo\n" +
		"❯ again\n● Hello there, all done.\n✻ Churned for 0s · done 9:16 AM\n" + orcaRule + "\n❯\n" + orcaRule + "\n" + footer + "\n"
}

var orcaRule = strings.Repeat("─", 120)

// useSignedInClaudeProbe isolates restart tests from the developer machine's Claude login and CLI version.
func useSignedInClaudeProbe(t *testing.T) {
	t.Helper()
	fakeClaudeHomeBash(t, `case " $* " in
  *" auth status "*) echo '{"loggedIn":true,"authMethod":"api_key_helper","apiProvider":"firstParty"}'; exit 0 ;;
  *" --version"*) echo '2.1.308' ;;
esac
`)
}

func (n *Node) hookReport(pane, event, conv string) map[string]any {
	in, _ := json.Marshal(nodeclient.AgyReport{Event: event, Conversation: conv})
	return n.agyHookKind(sockRequest{Kind: nodeclient.AgyHookKind, Pane: pane, Input: in})
}

func larkCLIActor(args []string) string {
	if r := larkGateRules(); r != nil {
		return r.ActorLabel(args)
	}
	return ""
}

// needsLarkGateForCommand skips only subtests whose command exercises lark-cli when the lark module is absent, so
// generic CommandGate and dynamic-command cases continue to run in persona_without_lark and persona_core_only builds.
func needsLarkGateForCommand(t testing.TB, command string) {
	t.Helper()
	if larkgateport.Get(moduleswitch.Set{}) != nil {
		return
	}
	for _, needle := range []string{"lark-cli", `lark\-cli`, "lark-c?i", "lark-{cli", "lark''-cli", `lark""-cli`, `lark-c\li`} {
		if strings.Contains(command, needle) {
			t.Skip("built without the lark module (internal/node/larkgateport)")
		}
	}
}

// needsLarkGate skips tests of Feishu/Lark-specific lark-cli gate rules when the build leaves out the lark module
// (-tags persona_without_lark or -tags persona_core_only).
func needsLarkGate(t testing.TB) {
	t.Helper()
	if larkgateport.Get(moduleswitch.Set{}) == nil {
		t.Skip("built without the lark module (internal/node/larkgateport)")
	}
}

func (h *stateless) Agent(context.Context, host.PaneRef) (*host.Agent, error) {
	return &host.Agent{Agent: "claude", AgentStatus: proto.StatusUnknown}, nil
}

// stateless is a screenHost whose engine sees claude in front of every pane but reports no state for it, as an Orca
// fork does after the tab's rename until claude's first hook (#4438).
type stateless struct{ screenHost }

func (h *screenHost) Read(context.Context, host.PaneRef, host.ReadOpts) (string, error) {
	return h.screen, nil
}

// screenHost is a bareHost whose panes all show screen.
type screenHost struct {
	bareHost
	screen string
}

// withPaneShell makes the shell herdr opens panes with shell for the test (TestMain: zsh).
func withPaneShell(t *testing.T, shell string) {
	t.Helper()
	old := herdrPaneShell
	herdrPaneShell = func() string { return shell }
	t.Cleanup(func() { herdrPaneShell = old })
}

// wantGitWorktree: res is a Git worktree of the repository on branch at path, from base, which Orca holds as a project
// of its own (added<n>::<path>) listed under parent with a comment saying why; the source checkout is untouched.
func (w *orcaWorktreeFixture) wantGitWorktree(t *testing.T, res map[string]any, branch, path, base, parent string) {
	t.Helper()
	if str(res["path"]) != path || res["branch"] != branch || !strings.HasSuffix(str(res["workspace_id"]), "::"+path) ||
		!strings.HasPrefix(str(res["workspace_id"]), "added") || res["parent_workspace_id"] != parent {
		t.Fatalf("create = %v", res)
	}
	if branchOf(t, path) != branch || runPullGit(t, path, "rev-parse", "HEAD") != runPullGit(t, w.repo, "rev-parse", base) {
		t.Fatalf("the checkout at %s is not on %s from %s", path, branch, base)
	}
	if branchOf(t, w.repo) != "dev" {
		t.Fatal("the source checkout changed branch")
	}
	if got := w.o.Params("repo.add"); len(got) == 0 || got[len(got)-1]["path"] != path || got[len(got)-1]["kind"] != "git" {
		t.Fatalf("repo.add %v", got)
	}
	set := w.o.Params("worktree.set")
	if len(set) == 0 || set[len(set)-1]["worktree"] != "id:"+str(res["workspace_id"]) || set[len(set)-1]["parentWorktree"] != "id:"+parent ||
		!strings.Contains(str(set[len(set)-1]["comment"]), "文件夹项目") {
		t.Fatalf("worktree.set %v", set)
	}
	if inv := w.o.Invalid(); len(inv) != 0 {
		t.Fatalf("params Orca would refuse: %v", inv)
	}
}

// orcaProjects has the fake keep Orca's projects as Orca 1.4.284 does: repo.show tells each one's folder and kind,
// repo.add of a folder Orca does not hold makes a Git project whose one worktree is that checkout (id
// "<project id>::<path>", not the main checkout, on the branch git has there), and repo.rm forgets a project and its
// worktrees. kind is repo1's (the source's project): "folder", "git", or "" for an Orca whose repo.show says nothing;
// extra are more of its worktrees.
func (w *orcaWorktreeFixture) orcaProjects(kind string, extra ...map[string]any) {
	type project struct{ path, kind string }
	projects := map[string]project{"repo1": {w.repo, kind}}
	main := orcarttest.Worktree(w.src, w.repo, "refs/heads/dev")
	main["isMainWorktree"], main["hostId"] = true, "local"
	if kind == "folder" {
		main["branch"] = "" // Orca reads no Git state in a folder project
	}
	rows := append([]map[string]any{main}, extra...)
	w.o.SetWorktrees(rows...)
	w.o.Handle("repo.show", func(p map[string]any) any {
		id := strings.TrimPrefix(str(p["repo"]), "id:")
		pr, ok := projects[id]
		if !ok {
			return orcarttest.Refuse("selector_not_found", "Project not found")
		}
		repo := map[string]any{"id": id, "path": pr.path}
		if pr.kind != "" {
			repo["kind"] = pr.kind
		}
		return map[string]any{"repo": repo}
	})
	w.o.Handle("repo.add", func(p map[string]any) any {
		path := str(p["path"])
		for id, pr := range projects {
			if pr.path == path {
				return map[string]any{"repo": map[string]any{"id": id, "path": path, "kind": pr.kind}}
			}
		}
		id := fmt.Sprintf("added%d", len(projects))
		projects[id] = project{path, "git"}
		row := orcarttest.Worktree(id+"::"+path, path, "refs/heads/"+branchOfPath(path))
		row["isMainWorktree"], row["hostId"], row["repoId"], row["worktreeInstanceId"] = false, "local", id, id+"-instance"
		rows = append(rows, row)
		w.o.SetWorktrees(rows...)
		return map[string]any{"repo": map[string]any{"id": id, "path": path, "kind": "git"}}
	})
	w.o.Handle("repo.rm", func(p map[string]any) any {
		id := strings.TrimPrefix(str(p["repo"]), "id:")
		delete(projects, id)
		rows = slices.DeleteFunc(rows, func(r map[string]any) bool { return strings.HasPrefix(str(r["worktreeId"]), id+"::") })
		w.o.SetWorktrees(rows...)
		return map[string]any{"removed": true}
	})
}

// directoryWorkspace has the fake answer worktree.create as Orca does for a folder project, even one whose folder is a
// Git checkout (#13363): ok, with a directory-level workspace in that checkout at path (id
// "<repo id>::<path>::workspace:<uuid>", no branch, no head) and no git worktree add.
func (w *orcaWorktreeFixture) directoryWorkspace(path string) {
	w.o.Handle("worktree.create", func(map[string]any) any {
		return map[string]any{"worktree": map[string]any{"id": "repo1::" + path + "::workspace:eec1dd91-0000-4000-8000-000000000001",
			"path": path, "branch": "", "head": "", "isMainWorktree": false}}
	})
}

func (w *orcaWorktreeFixture) create(t *testing.T, branch string) (map[string]any, error) {
	t.Helper()
	return request(t, w.n, "worktree.create", map[string]any{"workspace_id": w.src, "branch": branch,
		"path": filepath.Join(w.dir, strings.ReplaceAll(branch, "/", "-"))})
}

func orcaWorktreeNode(t *testing.T) *orcaWorktreeFixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Sample Dev")
	t.Setenv("GIT_AUTHOR_EMAIL", "dev@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Sample Dev")
	t.Setenv("GIT_COMMITTER_EMAIL", "dev@example.com")
	n, _, o, _, home := orcaNode(t)
	repo := mkdir(t, filepath.Join(home, "proj"))
	runPullGit(t, repo, "init", "--initial-branch=main")
	runPullGit(t, repo, "commit", "--allow-empty", "-m", "first")
	runPullGit(t, repo, "branch", "spare")
	runPullGit(t, repo, "checkout", "-b", "dev")
	runPullGit(t, repo, "commit", "--allow-empty", "-m", "on dev only")
	w := &orcaWorktreeFixture{n: n, o: o, home: home, repo: repo, src: "repo1::" + repo, terminal: true,
		devHead: runPullGit(t, repo, "rev-parse", "HEAD"), dir: filepath.Join(home, "orca", "workspaces", "proj")}
	src := orcarttest.Worktree(w.src, repo, "refs/heads/dev")
	o.SetWorktrees(src)
	o.Handle("worktree.create", func(p map[string]any) any {
		name, branch, base := str(p["name"]), str(p["branchNameOverride"]), str(p["baseBranch"])
		if branch == "" {
			branch = "devuser/" + name
		}
		path := filepath.Join(w.dir, name)
		at, _ := branchCheckedOutAt(t.Context(), repo, branch)
		if _, err := os.Lstat(path); err == nil || at != "" {
			path = path + "-2"
			if p["branchIntent"] != "open-existing-v2" && p["branchIntent"] != "open-existing" {
				branch += "-2"
			} // Legacy naming may suffix the branch too.
		}
		args := []string{"worktree", "add", "-b", branch, "--", path}
		if base != "" {
			args = append(args, base)
		}
		if _, err := git(t.Context(), repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			args = []string{"worktree", "add", "--", path, branch}
		}
		if out, err := gitRun(t.Context(), repo, gitOpTimeout, args...); err != nil {
			return orcarttest.Fail{Code: "git: " + out}
		}
		id := "repo1::" + path
		o.SetWorktrees(src, orcarttest.Worktree(id, path, "refs/heads/"+branch))
		if w.terminal {
			o.SetTerminals(orcarttest.Terminal("term_new", "tab-new", "leaf-new", id, path, "refs/heads/"+branch, "zsh", ""))
		}
		return map[string]any{"worktree": map[string]any{"id": id, "path": path, "branch": "refs/heads/" + branch}}
	})
	return w
}

type orcaWorktreeFixture struct {
	n        *Node
	o        *orcarttest.Fake
	home     string
	repo     string // the source workspace: the repository itself, on branch dev
	src      string // its Orca worktree id
	devHead  string
	terminal bool // the fake opens a terminal in each new worktree
	dir      string
}

func dialAgyCompanionForStoppedTest(t *testing.T, n *Node, convRow string, updatedAt time.Time) *fakeRuntime {
	t.Helper()
	hello := assistantRuntimeHello()
	hello["runtime"], hello["agent"], hello["launcher"] = agyAgent, agyAgent, agyAgent
	caps := hello["caps"].(map[string]any)
	caps["queue_send_now"] = true
	host := dialRuntime(t, n, hello)
	if err := host.peer.Notify("runtime.sessions", map[string]any{
		"sessions": []map[string]any{{
			"session_id": convRow,
			"cwd":        n.home,
			"status":     proto.StatusDone,
			"title":      "Stopped conversation",
			"updated_at": updatedAt.UTC().Format(time.RFC3339Nano),
			"capabilities": map[string]any{
				"read":             true,
				"send":             true,
				"a2a_wake_on_send": true,
			},
		}},
	}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "agy companion session listed", func() bool {
		return n.runtimes.ownerOf(convRow) != nil
	})
	return host
}

func setRuntimeAnswer(host *fakeRuntime, fn func(string, json.RawMessage) (any, error)) {
	host.mu.Lock()
	host.answer = fn
	host.mu.Unlock()
}

func newBypassScriptPolicyTestNode(t *testing.T, policy proto.CommandGatePolicy, mode string, authProxy bool, extraRules ...proto.LarkRule) (*Node, *fakeHub, string, string) {
	t.Helper()
	home := t.TempDir()
	work := filepath.Join(home, "work")
	if err := os.MkdirAll(work, 0o700); err != nil {
		t.Fatal(err)
	}
	olGate := exampleGate("http://127.0.0.1:18000", extraRules...)
	olGate.Command = "ol"
	olGate.Script = "example/scripts/ol.sh"
	if authProxy {
		olGate.Auth = &proto.GateAuth{Header: "Authorization", Value: "Bearer ${EXAMPLE_TOKEN}"}
	}
	cfg := proto.AssistantLark{
		CLI:    &proto.LarkCLI{Bin: "/nonexistent/lark-cli"},
		Gates:  []proto.CommandGate{olGate},
		Policy: policy,
	}
	n, fh := readCardBypassNode(t, cfg)
	n.home = home
	n.dir = filepath.Join(home, ".persona")
	n.persistModes(testThread, mode, "")
	n.larkRisks = map[string]string{
		"\x00im +chat-messages-list": "read",
		"\x00auth status":            "read",
		"\x00im +messages-send":      "write",
		"\x00im +messages-reply":     "write",
	}
	return n, fh, home, work
}

func newOwnerTmuxTestNode(t *testing.T, status, plain, ansi string, withInbox, withPlugin bool) *ownerTmuxTestNode {
	t.Helper()
	n, f, home := herdrNode(t)
	noPaneEnv(t)
	shortPeerWait(t, 2*time.Second)
	withSubmitGrace(t, 20*time.Millisecond)
	withSubmitWindow(t, 2*time.Second, 20*time.Millisecond)
	f.reply("session.snapshot", snapshot(nil, nil, nil, nil))

	transcript := bgTranscript(t, home, home, sidA, "plan")
	var inbox *fakeInbox
	if withInbox {
		inbox = newFakeInbox(t, transcript)
	}
	writeOutsideClaude(t, home, sidA, "cli", status, inbox, map[string]any{"tmux": "orc:@11.%11"})

	pane := &ownerTmuxPane{plain: plain, ansi: ansi}
	pane.confirmRead = func(text string) {
		appendTranscript(t, home, home, sidA, promptLine(home, text, 0))
	}
	n.hosts.Set(append(n.hosts.All(), pane)...)

	var plugin *fakePlugin
	if withPlugin {
		shortPluginWaits(t)
		plugin = startFakePlugin(t, pluginSocket(t, n), sidA, transcript, "submit")
		waitPolling(t, n, sidA)
	}
	f.reset()
	return &ownerTmuxTestNode{n: n, pane: pane, inbox: inbox, plugin: plugin, transcript: transcript}
}

func (h *ownerTmuxPane) sentKeys() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.keys...)
}

func (h *ownerTmuxPane) submitted() []ownerTmuxSubmission {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]ownerTmuxSubmission(nil), h.submissions...)
}

func (h *ownerTmuxPane) writeCount() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.writes)
}

func (h *ownerTmuxPane) CanDriveScreen() bool { return true }

func (h *ownerTmuxPane) PaneProcesses(context.Context, host.PaneRef) ([]int, error) {
	return nil, nil
}

func (h *ownerTmuxPane) Prompt(_ context.Context, pane host.PaneRef, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writes = append(h.writes, "prompt")
	h.submissions = append(h.submissions, ownerTmuxSubmission{pane: pane.String(), text: text})
	h.unconfirmed = text
	if h.failReadAfterPrompt {
		h.readErr = errors.New("capture failed after the prompt")
	}
	return nil
}

func (h *ownerTmuxPane) SendKeys(_ context.Context, pane host.PaneRef, keys ...string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writes = append(h.writes, "keys")
	for _, key := range keys {
		h.keys = append(h.keys, pane.String()+":"+key)
		if key == "enter" && h.draft != "" {
			h.submissions = append(h.submissions, ownerTmuxSubmission{pane: pane.String(), text: h.draft})
			h.unconfirmed = h.draft
			h.draft = ""
		}
	}
	return nil
}

func (h *ownerTmuxPane) SendText(_ context.Context, _ host.PaneRef, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.writes = append(h.writes, "text")
	h.draft += text
	return nil
}

func (h *ownerTmuxPane) Read(_ context.Context, _ host.PaneRef, opts host.ReadOpts) (string, error) {
	h.mu.Lock()
	text := h.plain
	if opts.ANSI && h.ansi != "" {
		text = h.ansi
	}
	confirm := h.unconfirmed
	h.unconfirmed = ""
	readErr := h.readErr
	h.mu.Unlock()
	if readErr != nil {
		return "", readErr
	}
	if confirm != "" {
		h.confirmRead(confirm)
	}
	return text, nil
}

func (h *ownerTmuxPane) Agent(context.Context, host.PaneRef) (*host.Agent, error) {
	return nil, fmt.Errorf("%w: tmux", host.ErrNoAgent)
}

func (h *ownerTmuxPane) Agents(context.Context) ([]host.Agent, error) { return nil, nil }

func (h *ownerTmuxPane) Snapshot(context.Context) (*host.Layout, error) { return &host.Layout{}, nil }

func (h *ownerTmuxPane) Version(context.Context) string {
	return ""
}

func (h *ownerTmuxPane) PaneEnv() string { return "TMUX_PANE" }

func (h *ownerTmuxPane) Kind() string { return host.Tmux }

// ownerTmuxPane is the observable terminal behind an outside Claude's tmux pane. A submission is recorded whether
// the node uses the host's prompt operation or types text and presses Enter. The next screen read makes it visible in
// Claude's transcript, so a send that never does the ordinary post-prompt confirmation read cannot pass as delivered.
type ownerTmuxPane struct {
	mu                  sync.Mutex
	plain, ansi         string
	draft               string
	writes              []string
	keys                []string
	submissions         []ownerTmuxSubmission
	unconfirmed         string
	confirmRead         func(string)
	readErr             error
	failReadAfterPrompt bool
}

func waitAsyncStart(t *testing.T, n *Node) error {
	t.Helper()
	rec := n.starts.get(startID)
	if rec == nil {
		t.Fatal("no async start")
	}
	select {
	case <-rec.done:
	case <-time.After(5 * time.Second):
		t.Fatal("the async start did not end")
	}
	n.starts.mu.Lock()
	defer n.starts.mu.Unlock()
	return rec.err
}

func startLineIn(o *orcarttest.Fake) string {
	for _, w := range o.Writes() {
		if !w.Close && strings.Contains(w.Text, " && true "+shellQuote(startID)) {
			return w.Handle
		}
	}
	return ""
}

func isKept(n *Node, pane string) (until time.Time, kept bool) {
	n.mu.Lock()
	defer n.mu.Unlock()
	k, ok := n.keptStarts[pane]
	return k.until, ok && !k.taken
}

func keptOrcaStart(t *testing.T, used bool) (*Node, *orcaHost, *orcarttest.Fake, *host.Created, string) {
	t.Helper()
	withPaneShell(t, "/bin/bash")
	n, _, o, _, home := orcaNode(t)
	root := mkdir(t, filepath.Join(home, "proj"))
	o.SetWorktrees(orcarttest.Worktree("wt-proj", root, "refs/heads/main"))
	h := n.hosts.Get(host.Orca).(*orcaHost)
	c, err := h.CreateSpace(context.Background(), root, "kept")
	if err != nil {
		t.Fatal(err)
	}
	if used {
		if err := h.Run(context.Background(), c.Pane, "claude"); err != nil {
			t.Fatal(err)
		}
	}
	n.keepStartTab(h, c, "", "")
	withStartWaits(n, 100*time.Millisecond, 100*time.Millisecond)
	return n, h, o, c, root
}

func orcaTypedStarts(o *orcarttest.Fake) func() []string {
	var mu sync.Mutex
	var cmds []string
	o.Handle("terminal.send", func(p map[string]any) any {
		text, _ := p["text"].(string)
		_, line, _ := strings.Cut(strings.TrimSuffix(text, "\r"), " && ")
		if cmd, ok := startFileCommand(line); ok {
			mu.Lock()
			cmds = append(cmds, cmd)
			mu.Unlock()
		}
		return map[string]any{"send": map[string]any{"handle": p["terminal"], "accepted": true, "bytesWritten": len(text)}}
	})
	return func() []string {
		mu.Lock()
		defer mu.Unlock()
		return slices.Clone(cmds)
	}
}

func builtinAgyRemoteRow() proto.Launcher {
	return proto.Launcher{Name: agyRemoteCLILauncher, Agent: agyAgent, Source: "zshrc", DisplayName: agyRemoteCLIDisplayName, RemoteAgent: true}
}

func autoApproveCheck(t *testing.T, n *Node, cwd, cmd string) larkCheckOutcome {
	t.Helper()
	res, err := n.larkCheckOutcome(context.Background(), testThread, cwd, cmd,
		proto.Interaction{SessionID: testThread, ExpiresAt: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	return res
}

var autoApprovePolicy = proto.CommandGatePolicy{}

func mustRel(t *testing.T, base, p string) string {
	t.Helper()
	r, err := filepath.Rel(base, p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// claudeHome lays out a home with the default ~/.claude and a profile directory, each with a transcript.
func claudeHome(t *testing.T) (*Node, string) {
	t.Helper()
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	home := t.TempDir()
	profile := filepath.Join(home, ".config", "cc", "work")
	for dir, id := range map[string]string{filepath.Join(home, ".claude"): "aaaaaaaa-0000-0000-0000-000000000001", profile: "bbbbbbbb-0000-0000-0000-000000000002"} {
		p := filepath.Join(dir, "projects", "-src-app")
		_ = os.MkdirAll(p, 0o700)
		_ = os.WriteFile(filepath.Join(p, id+".jsonl"), []byte("{}\n"), 0o600)
		_ = os.MkdirAll(filepath.Join(dir, "sessions"), 0o700)
	}
	n := &Node{home: home, paths: map[string]string{}, cdirs: newClaudeDirs()}
	n.cdirs.scan = func() map[int]procEnv { return map[int]procEnv{4242: {ConfigDir: profile}} }
	return n, profile
}

// useDesktopDirs points the desktop app's data directories at two under a test directory: the first-party app's and
// the third-party build's.
func useDesktopDirs(t *testing.T) (first, third string) {
	t.Helper()
	base := t.TempDir()
	first, third = filepath.Join(base, "Claude"), filepath.Join(base, "Claude-3p")
	old, oldOpens := claudeDesktopDirs, claudeDesktopOpens
	claudeDesktopDirs = func(string) []string { return []string{first, third} }
	claudeDesktopOpens = true // the Mac's app, on any system the tests run on
	t.Cleanup(func() { claudeDesktopDirs, claudeDesktopOpens = old, oldOpens })
	return first, third
}

// writeDesktopEntry writes one session of the desktop app's index under appDir (extra: more JSON fields, or "").
func writeDesktopEntry(t *testing.T, appDir, name, transcript string, archived bool, prior []string, extra string) string {
	t.Helper()
	dir := filepath.Join(appDir, "claude-code-sessions", "account", "org")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	priorJSON, _ := json.Marshal(prior)
	body := fmt.Sprintf(`{"sessionId":"local_%s","cliSessionId":%q,"isArchived":%v,"priorCliSessionIds":%s,"title":"t","cwd":"/src/app"%s}`,
		name, transcript, archived, priorJSON, extra)
	p := filepath.Join(dir, "local_"+name+".json")
	if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// envelopeHead is the first line (the envelope's opening tag) of the i-th message the inbox read.
func envelopeHead(t *testing.T, inbox *fakeInbox, i int) string {
	t.Helper()
	us := inbox.users()
	if len(us) <= i {
		t.Fatalf("the inbox read %d messages, want %d", len(us), i+1)
	}
	content, _ := us[i]["message"].(map[string]any)["content"].(string)
	h, _, _ := strings.Cut(content, "\n")
	return h
}

// modeTranscript is session sidA's transcript, its user line in permission mode mode, under cwd.
func modeTranscript(t *testing.T, home, cwd, mode string) string {
	t.Helper()
	c, _ := json.Marshal(cwd)
	return writeTranscript(t, home, cwd, sidA, time.Now(),
		`{"type":"user","uuid":"u1","timestamp":"2026-11-16T03:00:00Z","cwd":`+string(c)+`,"sessionId":"`+sidA+`","permissionMode":"`+mode+`","message":{"role":"user","content":"deploy it"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-16T03:00:05Z","sessionId":"`+sidA+`","message":{"role":"assistant","content":[{"type":"text","text":"on it"}]}}`,
		strings.Repeat(" ", 4096))
}

func (n *Node) editPolicy(edit func(*proto.AssistantLark)) {
	snapshot := n.policy.Snapshot()
	cfg := snapshot.Config()
	edit(&cfg)
	n.policy.Publish(snapshot, cfg, snapshot.FetchedAt())
}

func (n *Node) policyConfig() proto.AssistantLark { return n.policy.Snapshot().Config() }

// Fixtures publish detached configurations through the same store as a refresh.
func (n *Node) setPolicy(cfg proto.AssistantLark, at time.Time) {
	n.policy.Publish(n.policy.Snapshot(), cfg, at)
}

// refusalData is a refusal's data as JSON.
func refusalData(t *testing.T, err error) string {
	t.Helper()
	var re *rpc.Error
	if !errors.As(err, &re) {
		t.Fatalf("not a refusal: %v", err)
	}
	return string(re.Data)
}

// downHerdrNode is a node on herdr whose socket nothing serves (herdr not running), under /tmp (socket path limit).
func downHerdrNode(t *testing.T) (*Node, string) {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "hs")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	sock := filepath.Join(dir, "herdr", "herdr.sock")
	n, _ := testNode(t)
	// Its own state directory: a start writes its task instructions there, not into the package's source (#13393).
	n.hosts, n.dir = herdrHosts(&herdr.Client{Socket: sock}), t.TempDir()
	return n, sock
}

func (fl *fakeLaunch) launch(_ context.Context, bin, sock string) (<-chan error, error) {
	fl.starts.Add(1)
	fl.mu.Lock()
	fl.bins = append(fl.bins, bin)
	fl.mu.Unlock()
	exited := make(chan error, 1)
	if fl.fail != nil {
		exited <- fl.fail
		return exited, nil
	}
	go func() {
		if fl.gate != nil {
			<-fl.gate // a server takes a moment to listen: concurrent callers find it down meanwhile
		}
		serveSocket(fl.t, sock)
	}()
	return exited, nil
}

func withLaunchHerdr(t *testing.T, fl *fakeLaunch) {
	t.Helper()
	fl.t = t
	prevLaunch, prevFind, prevWait := launchHerdr, findHerdr, herdrReadyWait
	launchHerdr = fl.launch
	findHerdr = func(context.Context, string) string { return "/opt/test/bin/herdr" }
	herdrReadyWait = 3 * time.Second
	t.Cleanup(func() { launchHerdr, findHerdr, herdrReadyWait = prevLaunch, prevFind, prevWait })
}

// fakeLaunch counts starts of herdr's server and, unless fail says why not, serves its socket like a started one.
type fakeLaunch struct {
	t      *testing.T
	starts atomic.Int32
	gate   chan struct{} // a slow server opens only once the test lets it
	fail   error         // the server exits with it
	bins   []string
	mu     sync.Mutex
}

// agyNoticeScreen is agy's input box under its start notice, which swallows typed input until Esc (#11437).
const agyNoticeScreen = " Antigravity CLI\n\n ┃ Auto is now the default agent mode\n ┃ Press Shift+Tab to switch agent modes, or change Agent Mode in /config.\n" +
	" ┃ esc to dismiss\n────────\n> Auto mode: edits & safe commands auto-approved (shift+tab to cycle)\n────────\n? for shortcuts\n"

// isEnter: c is a send_keys whose keys include enter.
func isEnter(c herdrCall) bool {
	return c.Method == "pane.send_keys" && slices.ContainsFunc(keysOf(c), func(k string) bool { return strings.EqualFold(k, "enter") })
}

// withAgyTrustWait shortens how long a start watches for agy's trust dialog.
func withAgyTrustWait(t *testing.T, wait time.Duration) {
	t.Helper()
	oldWait, oldInit, oldPoll := agyTrustWait, agyInitWait, agyTrustPoll
	agyTrustWait, agyInitWait, agyTrustPoll = wait, wait, 10*time.Millisecond
	t.Cleanup(func() { agyTrustWait, agyInitWait, agyTrustPoll = oldWait, oldInit, oldPoll })
}

// agyTrustScreen is agy's folder-trust dialog as the Antigravity CLI draws it in a folder it has not trusted (#11424).
const agyTrustScreen = "Accessing workspace:\n\n/work/example-project\n\nDo you trust the contents of this project?\n\n" +
	"Antigravity CLI requires permission to read, edit, and execute files here.\n\n> Yes, I trust this folder\n  No, exit\n\n" +
	"  ↑/↓ Navigate · enter Confirm\n                                                   auto · Example model · medium\n"

// writeTraexOwner writes the thread-writer lock naming the pid that writes thread.
func writeTraexOwner(t *testing.T, home, thread string, pid int) {
	t.Helper()
	dir := filepath.Join(home, ".trae", "cli", "thread-writer-locks")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	b, _ := json.Marshal(map[string]any{"pid": pid})
	if err := os.WriteFile(filepath.Join(dir, thread+".owner.json"), b, 0o644); err != nil {
		t.Fatal(err)
	}
}

// writeTranscript writes ~/.claude/projects/<cwd as claude names it>/<id>.jsonl with lines, modified at mtime.
func writeTranscript(t *testing.T, home, cwd, id string, mtime time.Time, lines ...string) string {
	t.Helper()
	dir := filepath.Join(home, ".claude", "projects", nonAlnum.ReplaceAllString(cwd, "-"))
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(dir, id+".jsonl")
	if err := os.WriteFile(p, []byte(strings.Join(lines, "\n")+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(p, mtime, mtime); err != nil {
		t.Fatal(err)
	}
	return p
}

func ids(list []proto.Session) []string {
	var out []string
	for _, s := range list {
		out = append(out, s.SessionID)
	}
	sort.Strings(out)
	return out
}

func byID(list []proto.Session) map[string]proto.Session {
	m := map[string]proto.Session{}
	for _, s := range list {
		m[s.SessionID] = s
	}
	return m
}

const (
	sidA = "0d000000-0000-4000-8000-00000000000a"
	sidB = "0d000000-0000-4000-8000-00000000000b"
	sidC = "0d000000-0000-4000-8000-00000000000c"

	// a compatible CLI thread ids (placeholders).
	thread1 = "0f000000-0000-4000-8000-000000000001"
	thread2 = "0f000000-0000-4000-8000-000000000002"
	thread3 = "0f000000-0000-4000-8000-000000000003"
)

func agyCompanionHello() map[string]any {
	return map[string]any{
		"runtime":  agyAgent,
		"name":     "Antigravity",
		"agent":    agyAgent,
		"launcher": agyAgent,
		"caps": map[string]any{
			"start":     true,
			"send":      true,
			"interrupt": true,
			"modes":     true,
			"readonly":  true,
			"assistant": true,
		},
		"launchers": []map[string]any{
			{"name": agyAgent, "agent": agyAgent, "models": []proto.AgentModel{{ID: "companion-model"}}},
		},
	}
}

func setAgentStatus(n *Node, id, status string) {
	n.mu.Lock()
	defer n.mu.Unlock()
	a := n.agents[id]
	a.AgentStatus = status
	n.agents[id] = a
}

func workingClaude() map[string]any {
	return claudeAgent(sidA, proto.StatusWorking, "w1:p1", "w1:t1", "w1", "/tmp/s", "")
}

func (h *readinessFrames) Agent(ctx context.Context, pane host.PaneRef) (*host.Agent, error) {
	if h.missing {
		return &host.Agent{}, nil
	}
	return h.stateless.Agent(ctx, pane)
}

func (h *readinessFrames) Read(context.Context, host.PaneRef, host.ReadOpts) (string, error) {
	frame := h.frames[min(len(h.reads), len(h.frames)-1)]
	h.reads = append(h.reads, time.Now())
	return frame, nil
}

// Reuse the in-memory screen host: virtual-time tests must not wrap a real socket.
// Each read observes a complete captured screen, with a working frame between ready ones.
type readinessFrames struct {
	stateless
	frames  []string
	reads   []time.Time
	missing bool
}

func startDesktop(t *testing.T, n *Node, params map[string]any) (proto.Session, error) {
	t.Helper()
	b, _ := json.Marshal(params)
	res, err := n.handle(context.Background(), "session.start", b)
	if err != nil {
		return proto.Session{}, err
	}
	out, _ := json.Marshal(res)
	var r struct {
		Session proto.Session `json:"session"`
	}
	if err := json.Unmarshal(out, &r); err != nil {
		t.Fatal(err)
	}
	return r.Session, nil
}

func (a *fakeDesktopApp) inbox(id string) *fakeInbox {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.inboxes[id]
}

func (a *fakeDesktopApp) opened() []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]string(nil), a.links...)
}

func (a *fakeDesktopApp) seeded() []fakeSeed {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]fakeSeed(nil), a.seeds...)
}

func (a *fakeDesktopApp) importedMode(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.modes[id]
}

func (a *fakeDesktopApp) dirOf(id string) string {
	a.mu.Lock()
	defer a.mu.Unlock()
	for _, s := range a.seeds {
		if s.id == id {
			return s.dir
		}
	}
	return ""
}

func newFakeDesktopApp(t *testing.T, home string) *fakeDesktopApp {
	t.Helper()
	_, third := useDesktopDirs(t)
	if err := os.MkdirAll(filepath.Join(third, "claude-code-sessions"), 0o700); err != nil {
		t.Fatal(err)
	}
	a := &fakeDesktopApp{t: t, home: home, index: third, inboxes: map[string]*fakeInbox{}, modes: map[string]string{}}
	oldSeed, oldOpen := seedDesktopSession, openDesktopLink
	seedDesktopSession = func(_ context.Context, claude, dir, id, title string) error {
		a.mu.Lock()
		a.seeds = append(a.seeds, fakeSeed{claude, dir, id, title})
		a.mu.Unlock()
		writeTranscript(t, home, dir, id, time.Now(),
			fmt.Sprintf(`{"type":"custom-title","customTitle":%q,"sessionId":%q}`, title, id),
			fmt.Sprintf(`{"type":"user","uuid":"u1","timestamp":"2026-11-12T09:00:00Z","cwd":%q,"sessionId":%q,"message":{"role":"user","content":"<command-name>/rename</command-name>"}}`, dir, id))
		return nil
	}
	openDesktopLink = func(_ context.Context, link string) error {
		a.mu.Lock()
		a.links = append(a.links, link)
		noImport := a.noImport
		a.mu.Unlock()
		switch {
		case strings.HasPrefix(link, "claude://resume?session="):
			id := strings.TrimPrefix(link, "claude://resume?session=")
			mode := importedDesktopMode(t, findTranscript(t, home, id))
			a.mu.Lock()
			a.modes[id] = mode
			a.mu.Unlock()
			if !noImport {
				writeDesktopEntry(t, a.index, id, id, false, nil, fmt.Sprintf(`,"cwd":%q`, a.dirOf(id)))
			}
		case strings.HasPrefix(link, "claude://claude.ai/epitaxy/local_"):
			id := strings.TrimPrefix(link, "claude://claude.ai/epitaxy/local_")
			inbox := newFakeInbox(t, findTranscript(t, home, id))
			a.mu.Lock()
			a.inboxes[id] = inbox
			a.mu.Unlock()
			go func() {
				time.Sleep(200 * time.Millisecond) // sleep-ok: the app takes a moment to start the session's claude
				writeOutsideClaude(t, home, id, "claude-desktop-3p", "idle", inbox, nil)
			}()
		}
		return nil
	}
	t.Cleanup(func() { seedDesktopSession, openDesktopLink = oldSeed, oldOpen })
	return a
}

// fakeDesktopApp stands in for Claude's desktop app and the CLI that writes a new session: seeds records what the CLI
// was asked to write (and writes it, in home's ~/.claude), imports writes the app's index entry for a session it is
// asked to import, and a session it is asked to open gets a claude with inbox.
type fakeDesktopApp struct {
	t     *testing.T
	home  string
	index string // the app data directory its entries go in

	mu       sync.Mutex
	seeds    []fakeSeed
	links    []string
	modes    map[string]string // the mode each session was imported in, read as the app reads it
	inboxes  map[string]*fakeInbox
	noImport bool
}

// orcaPlainNode is an Orca node with one plain terminal, term_1 (pane tab1:leaf1), listed once.
func orcaPlainNode(t *testing.T) (*Node, *orcarttest.Fake, *fakeProcs, *orcaHost) {
	t.Helper()
	n, _, o, procs, _ := orcaNode(t)
	o.SetTerminals(orcaTerm("term_1", "tab1", "leaf1", ""))
	o.SetWorktrees(orcarttest.Worktree("repo::"+orcaCwd, orcaCwd, "refs/heads/feature-x"))
	if err := n.refreshHosts(t.Context()); err != nil {
		t.Fatal(err)
	}
	o.Reset()
	return n, o, procs, n.hosts.Get(host.Orca).(*orcaHost)
}

func withOrcaShell(t *testing.T, argv0 string) {
	t.Helper()
	old := processArgv
	processArgv = func(pid int) ([]string, error) {
		if pid == orcaShellPID {
			return []string{argv0}, nil
		}
		return nil, errors.New("no such process")
	}
	t.Cleanup(func() { processArgv = old })
}

// orcaShellPID is the shell process the fake Orca names in its evidence; withOrcaShell has processArgv name it.
const orcaShellPID = 7001

// W10-1e1: shared cluster fixtures/helpers referenced across shard boundaries or by untagged
// tests. Moved here (not copied) from the cluster test files; every shard compiles this file.

func pruneText(s string) string { return `[{"type":"text","text":` + quote(s) + `}]` }

func pruneSynthetic(uuid, extra, content string) string {
	return pruningLine("assistant", `"uuid":"`+uuid+`"`, extra,
		`"message":{"role":"assistant","model":"<synthetic>","content":`+content+`}`)
}

func prunePrompt(uuid, text string) string {
	return pruningLine("user", `"uuid":"`+uuid+`"`, `"message":{"role":"user","content":`+quote(text)+`}`)
}

func pruningLine(typ string, extra ...string) string {
	parts := []string{`"type":"` + typ + `"`}
	for _, e := range extra {
		if e = strings.TrimSuffix(e, ","); e != "" {
			parts = append(parts, e)
		}
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// serveSocket accepts (and closes) connections on sock until the test ends.
func serveSocket(t *testing.T, sock string) {
	ln, err := herdr.Listen(sock)
	if err != nil {
		t.Errorf("listen %s: %v", sock, err)
		return
	}
	t.Cleanup(func() { ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			c.Close()
		}
	}()
}

func claudeCmd(launcher, args, dir string, q func(string) string) string {
	return inAgentEnv(dir, "HERDR_AGENT=claude "+launcher+" "+args+" --settings "+q(filepath.Join(dir, "claude-settings.json"))+
		" --mcp-config "+q(filepath.Join(dir, "mcp.json"))+" --allowedTools "+q(ownToolsRule), q)
}

const noConfig = "\x00no config file"

// connDeadline bounds one connection: a client that never writes its line cannot hold up the calls behind it.
// PaneCloseIf keeps its connection idle during the final safety checks.
const connDeadline = 30 * time.Second

func powerShellStartFileCommand(file string) (string, bool) {
	if !strings.HasPrefix(filepath.Base(file), startScriptPrefix) || filepath.Ext(file) != ".ps1" {
		return "", false
	}
	b, err := os.ReadFile(file)
	if err != nil {
		return "", false
	}
	// powerShellStartScript wraps the prelude and command in a try block to restore the pane's environment.
	_, body, ok := strings.Cut(string(b), "\ntry {\n")
	end := strings.LastIndex(body, "\n} catch {")
	if !ok || end < 0 {
		return "", false
	}
	return body[:end], true
}

var powerShellLiteralUnescaper = strings.NewReplacer("''", "'", "‘‘", "‘", "’’", "’", "‚‚", "‚", "‛‛", "‛")

var powerShellStartLineRE = regexp.MustCompile(`^& (` + powerShellLiteralPattern + `)(?:; \$null = ` + powerShellLiteralPattern + `)?$`)

// writeInboxKey writes <pid>.<sha256>.key as Claude Code does.
func writeInboxKey(t *testing.T, home string, pid int, socket, token string) {
	t.Helper()
	name := peerKeyName(pid, socket)
	if name == "" {
		t.Fatalf("no key name for %s", socket)
	}
	b, _ := json.Marshal(map[string]any{"peerToken": token, "procStartFt": "1", "pidDomain": "test:host"})
	if err := os.WriteFile(filepath.Join(home, ".claude", "sessions", name), b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func claudeTakes(class, content string) bool { return peer.Takes(class, content) }

// The envelope parser/take rule live in agentexec/claude/peer; the fake inbox
// reuses the exact core expression so its fixture behavior cannot drift.
var claudeEnvelopeRe = peer.EnvelopeRe

func (c *testAgyClock) set(at time.Time) {
	c.mu.Lock()
	c.now = at
	c.mu.Unlock()
}

func (c *testAgyClock) get() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

type testAgyClock struct {
	mu  sync.Mutex
	now time.Time
}

// waitPolling waits until the node has the plugin's poll waiting.
func waitPolling(t *testing.T, n *Node, session string) {
	t.Helper()
	waitFor(t, "the plugin's poll", func() bool {
		n.ccPlugins.Mu.Lock()
		defer n.ccPlugins.Mu.Unlock()
		s := n.ccPlugins.Sessions[session]
		return s != nil && s.Poll != nil
	})
}

func (p *fakePlugin) messages() []map[string]any {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]map[string]any(nil), p.got...)
}

func (p *fakePlugin) take(m map[string]any) {
	p.mu.Lock()
	p.got = append(p.got, m)
	mode := p.mode
	p.mu.Unlock()
	text, _ := m["text"].(string)
	switch mode {
	case "submit":
		line, _ := json.Marshal(map[string]any{"type": "user", "uuid": newUUID(), "sessionId": p.session,
			"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "message": map[string]any{"role": "user", "content": text},
			"origin": map[string]any{"kind": "plugin", "name": "persona", "asUser": true}, "promptSource": "system"})
		f, err := os.OpenFile(p.transcript, os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
		pluginPost(p.t, p.c, "ack", map[string]any{"session_id": p.session, "id": m["id"], "submitted": true})
	case "queue":
		line, _ := json.Marshal(map[string]any{"type": "queue-operation", "operation": "enqueue", "sessionId": p.session,
			"timestamp": time.Now().UTC().Format(time.RFC3339Nano), "content": text})
		f, err := os.OpenFile(p.transcript, os.O_APPEND|os.O_WRONLY, 0o600)
		if err == nil {
			_, _ = f.Write(append(line, '\n'))
			_ = f.Close()
		}
		pluginPost(p.t, p.c, "ack", map[string]any{"session_id": p.session, "id": m["id"], "submitted": true})
	case "refuse":
		pluginPost(p.t, p.c, "ack", map[string]any{"session_id": p.session, "id": m["id"], "submitted": false, "reason": "late"})
	}
}

func startFakePlugin(t *testing.T, c *http.Client, session, transcript, mode string) *fakePlugin {
	return startFakePluginAs(t, c, session, transcript, mode, "0.1.0", nil)
}

// fakePlugin is Persona's plugin in a session: it polls, and does with each message what its mode says. "submit"
// writes the prompt into the transcript as Claude Code does for a plugin's asUser prompt, then says submitted;
// "queue" writes the queue entry Claude Code writes for one submitted while a turn runs or a dialog waits, then says
// submitted; "refuse" says it did not submit; "silent" takes the message and does nothing.
type fakePlugin struct {
	t          *testing.T
	c          *http.Client
	session    string
	transcript string

	mu    sync.Mutex
	mode  string
	got   []map[string]any
	ready chan struct{} // the first authenticated HTTP poll completed
}

// footerScreens are the empty-box fixture with its footer showing each permission mode.
func footerScreens(t *testing.T) map[string]string {
	t.Helper()
	base := screenFixture(t, "claude-2.1.312-empty-162.txt")
	const auto = "⏵⏵ auto mode on"
	if !strings.Contains(base, auto) {
		t.Fatal("fixture footer changed")
	}
	return map[string]string{
		"default":     strings.Replace(base, auto, "? for shortcuts", 1),
		"acceptEdits": strings.Replace(base, auto, "⏵⏵ accept edits on", 1),
		"plan":        strings.Replace(base, auto, "⏸ plan mode on", 1),
		"auto":        base,
	}
}

type ownerTmuxTestNode struct {
	n          *Node
	pane       *ownerTmuxPane
	inbox      *fakeInbox
	plugin     *fakePlugin
	transcript string
}

type ownerTmuxSubmission struct {
	pane, text string
}

// agyScaleTranscript is a plausible native export: planner turns with usage and tool calls, tool output, and
// system messages, steps of them.
func agyScaleTranscript(steps int, marker string) string {
	var b strings.Builder
	body := strings.Repeat("The quick brown fox jumps over the lazy dog. ", 40)
	for i := 0; i < steps; i++ {
		switch i % 3 {
		case 0:
			fmt.Fprintf(&b, `{"step_index":%d,"type":"PLANNER_RESPONSE","created_at":"2026-06-01T10:00:%02dZ","model":"gemini-3-pro","input_tokens":%d,"output_tokens":%d,"cache_read_tokens":100,"content":%q,"tool_calls":[{"name":"run_command","args":{"CommandLine":"ls -la"}}]}`+"\n",
				i, i%60, 1000+i, 10+i, marker+body)
		case 1:
			fmt.Fprintf(&b, `{"step_index":%d,"type":"GENERIC","created_at":"2026-06-01T10:00:%02dZ","content":%q}`+"\n", i, i%60, body)
		default:
			fmt.Fprintf(&b, `{"step_index":%d,"type":"SYSTEM_MESSAGE","created_at":"2026-06-01T10:00:%02dZ","content":%q}`+"\n", i, i%60, body+body)
		}
	}
	return b.String()
}

func agyScaleID(i int) string { return fmt.Sprintf("%08x-0000-4000-8000-%012x", i, i) }

func findTranscript(t *testing.T, home, id string) string {
	t.Helper()
	found, _ := filepath.Glob(filepath.Join(home, ".claude", "projects", "*", id+".jsonl"))
	if len(found) != 1 {
		t.Fatalf("transcript of %s: %v", id, found)
	}
	return found[0]
}

// importedDesktopMode is the mode the app imports the transcript at path in: the permissionMode of its last user line
// that names one ("" for none: the app's settings decide, and it lowers bypassPermissions to acceptEdits).
func importedDesktopMode(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	mode := ""
	for _, line := range strings.Split(string(b), "\n") {
		var row struct {
			Type           string `json:"type"`
			PermissionMode string `json:"permissionMode"`
		}
		if json.Unmarshal([]byte(line), &row) == nil && row.Type == "user" && row.PermissionMode != "" {
			mode = row.PermissionMode
		}
	}
	return mode
}

type fakeSeed struct{ claude, dir, id, title string }

// branchOfPath is the branch the fake checked out at path (orcaWorktreeNode's worktree.create).
func branchOfPath(path string) string {
	out, err := git(context.Background(), path, "branch", "--show-current")
	if err != nil {
		return ""
	}
	return strings.TrimSpace(out)
}

// W10-1e1: shared cluster fixtures/helpers referenced across shard boundaries or by untagged
// tests. Moved here (not copied) from the cluster test files; every shard compiles this file.

// fakeSocketName is a short unique name for a test inbox (an AF_UNIX path must stay under ~104 bytes).
func fakeSocketName() string {
	return fmt.Sprintf("p%d-%s", os.Getpid(), strconv.FormatInt(time.Now().UnixNano()%1e9, 36))
}

func quote(s string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"':
			b.WriteString(`\"`)
		case '\\':
			b.WriteString(`\\`)
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

// startFakePluginAs is startFakePlugin for a plugin of version with capabilities (0.2.0: busy_input, interrupt).
func startFakePluginAs(t *testing.T, c *http.Client, session, transcript, mode, version string, caps []string) *fakePlugin {
	p := &fakePlugin{t: t, c: c, session: session, transcript: transcript, mode: mode, ready: make(chan struct{})}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	t.Cleanup(func() { cancel(); <-done })
	go func() {
		defer close(done)
		var ready sync.Once
		for ctx.Err() == nil {
			b, _ := json.Marshal(map[string]any{"session_id": session, "plugin_version": version, "engine_version": "2.1.308", "capabilities": caps, "wait_ms": 1000})
			req, _ := http.NewRequestWithContext(ctx, http.MethodPost, "http://persona/claude-plugin/v1/poll", strings.NewReader(string(b)))
			res, err := c.Do(req)
			if err != nil {
				select {
				case <-ctx.Done():
				case <-time.After(20 * time.Millisecond):
				}
				continue
			}
			var answer struct {
				Messages []map[string]any `json:"messages"`
			}
			decodeErr := json.NewDecoder(res.Body).Decode(&answer)
			res.Body.Close()
			if res.StatusCode == http.StatusOK && decodeErr == nil {
				ready.Do(func() { close(p.ready) })
			}
			for _, m := range answer.Messages {
				p.take(m)
			}
		}
	}()
	return p
}

// W10-1e2 shared runtime/extgate test harness moved from cluster files so every shard compiles (Refs #33387).

// catalog is the node's workspaces.list, by source id.
func catalog(t *testing.T, n *Node) map[string]proto.Workspace {
	t.Helper()
	raw, err := nodeCall(t, n, "workspaces.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var res proto.WorkspacesResponse
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	out := map[string]proto.Workspace{}
	for _, w := range res.Workspaces {
		out[w.SourceID] = w
	}
	return out
}

// paseoWorkspacesHello is Paseo keeping workspaces of its own (caps.workspaces, runtimeworkspaces.go).
func paseoWorkspacesHello() map[string]any {
	h := paseoHello()
	caps := h["caps"].(map[string]any)
	caps["workspaces"] = true
	return h
}

func runtimeRepoNode(t *testing.T) *runtimeRepo {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Sample Dev")
	t.Setenv("GIT_AUTHOR_EMAIL", "dev@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Sample Dev")
	t.Setenv("GIT_COMMITTER_EMAIL", "dev@example.com")
	n, _ := runtimeNode(t)
	if err := n.useEngine(context.Background(), proto.EnginePaseo); err != nil {
		t.Fatal(err)
	}
	r := &runtimeRepo{n: n}
	r.repo = resolved(t, mkdir(t, filepath.Join(t.TempDir(), "proj")))
	r.trees = filepath.Join(resolved(t, t.TempDir()), "worktrees", "abcd1234")
	runPullGit(t, r.repo, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(r.repo, "app.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runPullGit(t, r.repo, "add", "app.txt")
	runPullGit(t, r.repo, "commit", "-m", "first")
	runPullGit(t, r.repo, "branch", "spare")
	r.rt = dialRuntime(t, n, paseoWorkspacesHello())
	r.rt.answer = func(method string, params json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(params, &p)
		switch method {
		case "workspace.prepare":
			return map[string]any{"checkouts": r.trees}, nil
		case "workspace.create":
			r.creates.Add(1)
			branch, name := str(p["branch"]), str(p["name"])
			if branch == "" {
				branch = fmt.Sprintf("generated-%d", r.creates.Load())
			}
			if name == "" {
				name = branch
			}
			dest := filepath.Join(r.trees, name)
			args := []string{"worktree", "add", "--", dest, branch}
			if p["create_branch"] == true {
				args = []string{"worktree", "add", "-b", branch, "--", dest, str(p["base"])}
			}
			if err := os.MkdirAll(r.trees, 0o755); err != nil {
				return nil, err
			}
			if _, err := git(context.Background(), str(p["cwd"]), args...); err != nil {
				return nil, err
			}
			return map[string]any{"workspace": map[string]any{"workspace_id": fmt.Sprintf("wks_new%d", r.creates.Load()), "title": branch,
				"cwd": dest, "kind": "worktree", "branch": branch, "space_id": "prj_1", "space_name": "proj", "repo_root": r.repo, "owned": true}}, nil
		}
		return map[string]any{"ok": true}, nil
	}
	r.mainWorkspace = map[string]any{"workspace_id": "wks_main", "title": "main", "cwd": r.repo, "kind": "checkout", "branch": "main",
		"space_id": "prj_1", "space_name": "proj", "repo_root": r.repo}
	_ = r.rt.peer.Notify("runtime.workspaces", map[string]any{"workspaces": []any{r.mainWorkspace}})
	waitFor(t, "the runtime's workspaces", func() bool { return n.isRuntimeWorkspace("wks_main") })
	return r
}

func dialRuntime(t *testing.T, n *Node, hello map[string]any) *fakeRuntime {
	t.Helper()
	return dialRuntimeAt(t, n.runtimeHost.path, hello)
}

// dialRuntimeAt connects a fake runtime to the runtime socket at path and says hello.
func dialRuntimeAt(t *testing.T, path string, hello map[string]any) *fakeRuntime {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return runtimeOn(t, c, hello)
}

func dshHello() map[string]any {
	return map[string]any{"runtime": "dsh", "name": "DSH", "version": "test", "launcher": "dsh", "launcher_model": "DeepSeek",
		"caps": map[string]any{"start": true, "send": true, "interrupt": true, "rename": true}}
}

// fakeRuntime is a runtime: what it was asked, and how it answers.
type fakeRuntime struct {
	answerCtx rpc.Handler
	peer      *rpc.Peer
	conn      net.Conn
	mu        sync.Mutex
	calls     []string
	params    map[string][]json.RawMessage
	answer    func(method string, params json.RawMessage) (any, error)
	events    []string       // event names the node pushed, in order
	hubs      []bool         // runtime.hub pushes: whether a hub is connected
	driven    []string       // runtime.driven pushes: the sessions the hub started through another runtime
	helloR    map[string]any // what runtime.hello answered
	closed    chan struct{}  // closed when the connection ends (helloAt)
}

func listed(t *testing.T, n *Node) map[string]proto.Session {
	t.Helper()
	raw, err := nodeCall(t, n, "sessions.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Sessions []proto.Session `json:"sessions"`
	}
	_ = json.Unmarshal(raw, &res)
	out := map[string]proto.Session{}
	for _, s := range res.Sessions {
		out[s.SessionID] = s
	}
	return out
}

// nodeCall is a current-manager call: an existing assistant conversation gets an explicit ordinary origin decision
// unless the fixture sets origin_known itself. nodeCallWithoutAttestation exercises older-manager/store-error upgrades.
func nodeCall(t *testing.T, n *Node, method string, params any) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(params)
	if method == "assistant.send" || method == "session.send" {
		var p map[string]any
		if json.Unmarshal(raw, &p) == nil && p["session_id"] != "" && p["session_id"] != nil {
			if _, set := p["origin_known"]; !set {
				p["origin_known"] = true
				raw, _ = json.Marshal(p)
			}
		}
	}
	return nodeCallRaw(t, n, method, raw)
}

func nodeCallWithoutAttestation(t *testing.T, n *Node, method string, params any) (json.RawMessage, error) {
	t.Helper()
	raw, _ := json.Marshal(params)
	return nodeCallRaw(t, n, method, raw)
}

func (f *fakeRuntime) got(method string) []json.RawMessage {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]json.RawMessage(nil), f.params[method]...)
}

func launchersFor(t *testing.T, n *Node, host string) listedLaunchers {
	t.Helper()
	params := map[string]any{}
	if host != "" {
		params["host"] = host
	}
	raw, err := nodeCall(t, n, "launchers.list", params)
	if err != nil {
		t.Fatal(err)
	}
	var ls listedLaunchers
	if err := json.Unmarshal(raw, &ls); err != nil {
		t.Fatal(err)
	}
	return ls
}

type listedLaunchers struct {
	Launchers []struct {
		proto.Launcher
		AgentType string `json:"agent_type"`
	} `json:"launchers"`
	Host        string `json:"host"`
	HostRuntime bool   `json:"host_runtime"`
}

// sameKindPaseoHello is Paseo's bridge on a machine shaped like the report's: Claude Code's and Codex's built-in
// providers off, a Claude Code provider, a Codex one, and one named like a launcher of the login shell's (krcc).
func sameKindPaseoHello() map[string]any {
	h := paseoHello()
	h["caps"] = map[string]any{"start": true, "send": true, "interrupt": true, "rename": true, "close": true, "modes": true,
		"resume": true, "readonly": true, "same_kind": true}
	efforts := []string{"low", "medium", "high", "max"}
	h["launchers"] = []map[string]any{
		{"name": "claude-sub", "agent": "claude", "model": "Fable", "models": []map[string]any{{"id": "fable[1m]", "default": true, "efforts": efforts}}},
		{"name": "codex-cpa", "agent": "codex", "model": "GPT", "prompt_optional": true, "models": []map[string]any{{"id": "gpt-x", "default": true, "efforts": efforts}}},
		{"name": "krcc", "agent": "claude", "model": "Opus", "models": []map[string]any{{"id": "opus-paseo", "default": true, "efforts": efforts}}},
	}
	return h
}

// shellLaunchersOf puts launchers in the login shell's list (as withShellLaunchers does with names alone), fresh, and
// restores the list and its settings after the test.
func shellLaunchersOf(t *testing.T, list ...proto.Launcher) {
	t.Helper()
	launcherCache.Lock()
	oldAt, oldList, oldSettings := launcherCache.at, launcherCache.list, launcherCache.settings
	launcherCache.at, launcherCache.list = time.Now(), list
	launcherCache.Unlock()
	t.Cleanup(func() {
		launcherCache.Lock()
		launcherCache.at, launcherCache.list, launcherCache.settings = oldAt, oldList, oldSettings
		launcherCache.Unlock()
	})
}

func (ls listedLaunchers) names() []string {
	var out []string
	for _, l := range ls.Launchers {
		out = append(out, l.Name+"/"+l.Source)
	}
	return out
}

func sourceCodexFixture(t *testing.T, config string) (string, string, []string) {
	t.Helper()
	home, cwd := t.TempDir(), t.TempDir()
	writeFile(t, filepath.Join(home, ".codex", "config.toml"), config)
	if err := os.Mkdir(filepath.Join(cwd, ".git"), 0o700); err != nil {
		t.Fatal(err)
	}
	env := modelSourceEnvironment(modelhttp.Source{Role: "task_agent", Todo: "todo_123"}, "/example/personad")
	return home, cwd, env
}

const sourceCodexProvider = `model_provider = "custom"
[model_providers.custom]
name = "Example"
base_url = "https://gw.example.com/v1"
wire_api = "responses"
http_headers = { "Authorization" = "example-credential", "X-Team" = "blue", "x-persona-todo" = "todo_old" }
env_http_headers = { "X-Extra" = "EXAMPLE_EXTRA", "x-persona-routine" = "OLD_ROUTINE" }
`

func stubProcesses(t *testing.T, fn func(context.Context, string) (bool, error)) {
	t.Helper()
	old := processCwdsIn
	processCwdsIn = fn
	t.Cleanup(func() { processCwdsIn = old })
}

func branchOf(t *testing.T, dir string) string { return runPullGit(t, dir, "branch", "--show-current") }

// createdFromCwd: worktree.create went to herdr once, from the repository's own folder (--cwd) rather than a workspace,
// and no plain workspace was opened: herdr's worktree workspace carries its repository (repo_key), so the sidebar files
// it under that repository; a plain one carried only the repository's name as its label.
func createdFromCwd(t *testing.T, w worktreeFixture, repo string) {
	t.Helper()
	calls := w.f.trace("worktree.create")
	if len(calls) != 1 || len(w.f.trace("workspace.create")) != 0 {
		t.Fatalf("must use herdr's worktree create and no plain workspace: worktree.create %v, workspace.create %d",
			calls, len(w.f.trace("workspace.create")))
	}
	if !strings.Contains(calls[0], `"cwd":`) || !strings.Contains(calls[0], filepath.Base(repo)) || strings.Contains(calls[0], `"workspace_id"`) {
		t.Fatalf("must name the requested repository's folder, not a workspace: %s", calls[0])
	}
}

func resolved(t *testing.T, dir string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(dir)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// resolved is dir as git names it: its symlinks resolved (on macOS the temporary directories are under /var, a link
// to /private/var, #2650).
// sameOnDisk reports whether a and b name the same place, links resolved, as far as each exists: paths the node reports
// as found on disk (/private/tmp on macOS) and those a test spelled (/tmp) compare equal, a missing tail lexically.
func sameOnDisk(a, b string) bool {
	canon := func(p string) string {
		p = filepath.Clean(p)
		rest := ""
		for dir := p; ; dir = filepath.Dir(dir) {
			if r, err := filepath.EvalSymlinks(dir); err == nil {
				return filepath.Join(r, rest)
			}
			if parent := filepath.Dir(dir); parent == dir {
				return p
			}
			rest = filepath.Join(filepath.Base(dir), rest)
		}
	}
	return a != "" && b != "" && canon(a) == canon(b)
}

type worktreeFixture struct {
	n    *Node
	f    *fakeHerdr
	home string
	repo string // the repository of workspace w1
}

// worktreeNode is a node on a fake herdr whose workspace w1 is a real repository (branch main, one commit, a second
// local branch "spare"). The fake's worktree.create does what herdr does: a real `git worktree add`.
func worktreeNode(t *testing.T) worktreeFixture {
	t.Helper()
	t.Setenv("GIT_CONFIG_GLOBAL", os.DevNull)
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_AUTHOR_NAME", "Sample Dev")
	t.Setenv("GIT_AUTHOR_EMAIL", "dev@example.com")
	t.Setenv("GIT_COMMITTER_NAME", "Sample Dev")
	t.Setenv("GIT_COMMITTER_EMAIL", "dev@example.com")
	setWorktreeSupport(t, true)
	streamingHerdr()
	n, f, home := herdrNode(t)
	repo := mkdir(t, filepath.Join(home, "proj"))
	runPullGit(t, repo, "init", "--initial-branch=main")
	if err := os.WriteFile(filepath.Join(repo, "app.txt"), []byte("one\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	runPullGit(t, repo, "add", "app.txt")
	runPullGit(t, repo, "commit", "-m", "first")
	runPullGit(t, repo, "branch", "spare")
	f.reply("session.snapshot", snapshot(
		[]any{map[string]any{"workspace_id": "w1", "label": "proj", "number": 1, "branch": "main"}},
		[]any{map[string]any{"tab_id": "w1:t1", "workspace_id": "w1", "label": "1", "number": 1}},
		nil, []any{map[string]any{"pane_id": "w1:p1", "tab_id": "w1:t1", "workspace_id": "w1", "cwd": repo}},
	))
	f.reply("workspace.list", map[string]any{"workspaces": []any{map[string]any{"workspace_id": "w1", "label": "proj", "number": 1}}})
	f.reply("pane.list", map[string]any{"panes": []any{map[string]any{"workspace_id": "w1", "pane_id": "w1:p1", "cwd": repo}}})
	f.handle("worktree.create", func(p map[string]any) any {
		path, branch := str(p["path"]), str(p["branch"])
		args := []string{"worktree", "add", "-b", branch, "--", path}
		if _, err := git(t.Context(), repo, "show-ref", "--verify", "--quiet", "refs/heads/"+branch); err == nil {
			args = []string{"worktree", "add", "--", path, branch}
		} else if base := str(p["base"]); base != "" {
			args = append(args, base)
		}
		if out, err := gitRun(t.Context(), repo, gitOpTimeout, args...); err != nil {
			return herdrFail{Code: "worktree_create_failed", Message: "Preparing worktree\n" + out}
		}
		return map[string]any{
			"workspace": map[string]any{"workspace_id": "w2", "label": "proj", "number": 2},
			"tab":       map[string]any{"tab_id": "w2:t1"}, "root_pane": map[string]any{"pane_id": "w2:p1"},
			"worktree": map[string]any{"path": path, "branch": branch},
		}
	})
	f.handle("workspace.create", func(p map[string]any) any {
		return map[string]any{
			"workspace": map[string]any{"workspace_id": "w3", "label": str(p["label"]), "number": 3},
			"tab":       map[string]any{"tab_id": "w3:t1"}, "root_pane": map[string]any{"pane_id": "w3:p1"},
		}
	})
	listSessions(t, n)
	f.reset()
	return worktreeFixture{n: n, f: f, home: home, repo: repo}
}

func setupFakeAgyWarm(t *testing.T, extraEnv map[string]string) *fakeAgyWarmFixture {
	t.Helper()
	sh := loginShellProgram()
	if sh == "" {
		t.Skip("no supported login shell")
	}
	if _, err := exec.LookPath(sh); err != nil {
		t.Skipf("login shell %q unavailable: %v", sh, err)
	}
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	tracePath := filepath.Join(t.TempDir(), "trace.ndjson")
	var envLines strings.Builder
	envLines.WriteString("export PERSONA_FAKE_ACP_HELPER=1\n")
	envLines.WriteString("export FAKE_ACP_TRACE=" + shellQuote(tracePath) + "\n")
	for k, v := range extraEnv {
		envLines.WriteString("export " + k + "=" + shellQuote(v) + "\n")
	}
	// Unique name keeps the AST fake-writer routing scoped to this one binding; a
	// generic name like "script" collides with dozens of unrelated locals in testkit.
	agyWarmScript := "#!/bin/sh\n" + envLines.String() + `exec ` + shellQuote(testBin) + ` -test.run=^TestAgyWarmFakeACPHelper$ -- "$@"` + "\n"
	home := t.TempDir()
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	exe := fakeexe.Write(t, filepath.Join(binDir, "agy"), agyWarmScript) // agy.exe on Windows (#32726)
	rcLine := "export PATH=" + scriptPath(binDir) + ":$PATH\n"
	for _, rc := range []string{".zshrc", ".bashrc", ".bash_profile"} {
		if err := os.WriteFile(filepath.Join(home, rc), []byte(rcLine), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	clearPersonaHome(t)
	t.Setenv("SHELL", sh)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	agygeminidir.ForgetAll() // fixtures reuse launcher names
	t.Cleanup(agygeminidir.ForgetAll)
	withShellLaunchers(t)
	launcherCache.Lock()
	launcherCache.list = []proto.Launcher{{Name: "agy", Source: "zshrc", Agent: "agy"}}
	launcherCache.Unlock()
	probeCache.Lock()
	oldAt, oldGot := probeCache.at, probeCache.got
	probeCache.at = map[string]time.Time{"agy": time.Now()}
	probeCache.got = map[string]proto.LauncherDetail{"agy": {Agent: "agy"}}
	probeCache.Unlock()
	t.Cleanup(func() {
		probeCache.Lock()
		probeCache.at, probeCache.got = oldAt, oldGot
		probeCache.Unlock()
	})
	realAgy := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(realAgy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realAgy, "antigravity-oauth-token"), []byte("tok-v1"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realAgy, "settings.json"), []byte(`{"modelProvider":"oauth"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	n := &Node{home: home, dir: filepath.Join(home, ".persona"), logger: log.New(io.Discard, "", 0)}
	t.Cleanup(n.closeAgyModelRunPool)
	return &fakeAgyWarmFixture{
		home:      home,
		realAgy:   realAgy,
		tracePath: tracePath,
		node:      n,
		exePath:   exe,
	}
}

// codexRollouts gives n a Codex home with a rollout per thread (its session_meta line only), registered as the node's
// own scan would; meta is what each thread's session_meta says beyond its id. It returns the home.
func codexRollouts(t *testing.T, n *Node, threads map[string]map[string]any) string {
	t.Helper()
	n.codices = newCodexRegistry()
	n.codices.scan = func() []codexProcess { return nil }
	n.dir = filepath.Join(n.home, ".persona")
	n.configureCodex(proto.CodexConfig{})
	home := canonicalCodexHome(t.TempDir(), n.home)
	for id, meta := range threads {
		payload := map[string]any{"id": id, "originator": "codex_cli_rs", "cwd": "/w/app"}
		for k, v := range meta {
			payload[k] = v
		}
		raw, err := json.Marshal(map[string]any{"type": "session_meta", "payload": payload})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(home, id+".jsonl")
		if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
			t.Fatal(err)
		}
		n.registerCodex(home, id, path)
	}
	return home
}

func detachTestHub(rh *RuntimeHost, n *Node) {
	if b := rh.hub.Snapshot(); b.Value() == n {
		rh.detach(b)
	}
}

func listenNodeTestRuntime(ctx context.Context, n *Node, path string) (*RuntimeHost, error) {
	rh := newNodeTestRuntime(n, path)
	if err := listenTestRuntime(ctx, rh); err != nil {
		return nil, err
	}
	rh.attach(n)
	return rh, nil
}

// listenTestRuntime isolates the runtime protocol fixtures from the manager
// and hook endpoints. Production starts runtime acceptance with its owner.
func listenTestRuntime(ctx context.Context, rh *RuntimeHost) error {
	owner := newSocketOwner(filepath.Join(filepath.Dir(rh.path), "test-node.run"), nil, rh.path)
	if err := owner.check(ctx, rh.path, false, socketLockWait); err != nil {
		return err
	}
	rh.start(ctx, nil)
	rh.startAutoCompanions()
	rh.bgWG.Go(func() {
		defer owner.close(nil)
		defer rh.stop()
		owner.serve(ctx, rh.path, rh.logger.Printf, nil, func(c net.Conn, _ *socketBinding) {
			rh.bgWG.Go(func() { rh.serve(ctx, c) })
		})
	})
	return nil
}

func lookupTestRuntime(reg *runtimeRegistry, id string) *runtimeConn {
	reg.mu.Lock()
	defer reg.mu.Unlock()
	return reg.byRuntime(id)
}

// sharedHost is a resident node's runtime host on a short temp socket, listening until the test ends.
func sharedHost(t *testing.T) *RuntimeHost {
	t.Helper()
	dir, err := os.MkdirTemp("/tmp", "jrh")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	rh := testRuntimeHost(t, "test", filepath.Join(dir, "runtime.sock"))
	rh.logger = log.New(io.Discard, "", 0)
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(cancel)
	if err := listenTestRuntime(ctx, rh); err != nil {
		t.Fatal(err)
	}
	return rh
}

// testRuntimeHost keeps the fixture's data beside its endpoint, as in the default
// installation. Hosted runner tests with separate directories pass both explicitly.
func testRuntimeHost(t testing.TB, version, path string) *RuntimeHost {
	t.Helper()
	switch path {
	case "":
		path = RuntimeSocketPath()
	case "runtime.sock":
		return NewRuntimeHost(version, shortTempDir(t), path)
	}
	return NewRuntimeHost(version, filepath.Dir(path), path)
}

func (f *fakeRuntime) hubStates() []bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.hubs)
}

func envOf(env []string, name string) (string, bool) {
	for _, kv := range env {
		if k, v, ok := strings.Cut(kv, "="); ok && k == name {
			return v, true
		}
	}
	return "", false
}

type fakeAPI struct {
	*httptest.Server
	mu   sync.Mutex
	seen []apiSeen
}

// gateNode is a node the hub gave the proxied example gate on api, with the example skill in cwd.

// ledgerNode is gateNode with a hub behind it that takes the proxy's reports.
func ledgerNode(t *testing.T, api string, user ...proto.LarkRule) (*Node, *ledgerHub, *lockedLog) {
	t.Helper()
	n, _ := gateNode(t, api, user...)
	logs := &lockedLog{}
	n.logger = log.New(logs, "", 0)
	h := &ledgerHub{}
	ctx, cancel := context.WithCancel(context.Background())
	n2hR, n2hW := io.Pipe()
	h2nR, h2nW := io.Pipe()
	n.peer = rpc.New("n", n2hW)
	hub := rpc.New("h", h2nW)
	hub.OnRequest = func(_ context.Context, method string, params json.RawMessage) (any, error) {
		if method != proto.MethodLarkSent {
			return nil, nil
		}
		h.mu.Lock()
		hold, fail := h.hold, h.fail
		h.mu.Unlock()
		if hold != nil {
			<-hold
		}
		if fail {
			return nil, errors.New("manager down")
		}
		var s proto.LarkSent
		_ = json.Unmarshal(params, &s)
		h.mu.Lock()
		h.got = append(h.got, s)
		h.mu.Unlock()
		return struct{}{}, nil
	}
	peer := n.peer
	go func() { _ = hub.Serve(ctx, n2hR) }()
	go func() { _ = peer.Serve(ctx, h2nR) }()
	t.Cleanup(func() { cancel(); _ = n2hW.Close(); _ = h2nW.Close() })
	return n, h, logs
}

// lockedLog is a log the test reads while the node writes it.
type lockedLog struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	a := &fakeAPI{}
	a.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" && slices.Contains(portProbeAgents, r.Header.Get("User-Agent")) {
			// A Persona node on the machine running these tests (the tests run under its agents) finds this server
			// among an agent's ports and probes it (ports.go): that GET / is not a request the gate passed on. Only
			// the probe's whole shape is left out, never a request the gate forwards.
			return
		}
		if r.Method == http.MethodGet && r.Header.Get("User-Agent") == larkCardContextAgent && isFakeAPICardContextPath(r.URL.Path) {
			// The node's read-only approval-card context lookup is not a gated command forwarded by the proxy.
			w.WriteHeader(http.StatusNotFound)
			return
		}
		b, _ := io.ReadAll(r.Body)
		a.mu.Lock()
		a.seen = append(a.seen, apiSeen{Method: r.Method, Path: r.URL.Path, Query: r.URL.RawQuery, Auth: r.Header.Get("Authorization"),
			Origin: r.Header.Get("Origin"), Host: r.Host, Account: r.Header.Get("X-Example-Account"), Cookie: r.Header.Get("Cookie"),
			Other: r.Header.Get("X-Other"), Body: string(b)})
		a.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if i := strings.LastIndex(r.URL.Path, "/status/"); i >= 0 { // the API answers this one with the status it names
			code, _ := strconv.Atoi(r.URL.Path[i+len("/status/"):])
			w.WriteHeader(code)
			return
		}
		if strings.HasSuffix(r.URL.Path, "/boom") { // the API fails this one
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"ok":false}`))
			return
		}
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(a.Close)
	return a
}

// portProbeAgents are the User-Agents of the port probe of any node a machine may run: today's, and that of a node
// installed before the Persona-only rename (#6079), which keeps sending it until it is replaced.
var portProbeAgents = []string{localport.Agent, compat.PortProbeAgent}

// proxiedGate is the example gate as a hub hands it over since #1317: its credentials go on the requests at the
// node's proxy (Authorization: Bearer ${EXAMPLE_TOKEN}), not into the assistant's environment.
func proxiedGate(base string, user ...proto.LarkRule) proto.CommandGate {
	g := exampleGate(base, user...)
	g.Auth = &proto.GateAuth{Header: "Authorization", Value: "Bearer ${EXAMPLE_TOKEN}"}
	return g
}

// send is a request to url, as the gated command's script, or anything else the assistant runs, would make it;
// header is name, value, ….
func send(t *testing.T, method, url, body string, header ...string) (int, string) {
	t.Helper()
	var r io.Reader
	if body != "" {
		r = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, url, r)
	if err != nil {
		t.Fatal(err)
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil { // an answer cut short is not an empty or a shorter one
		t.Errorf("%s %s: the answer broke off after %d bytes: %v", method, url, len(b), err)
	}
	return res.StatusCode, string(b)
}

func (a *fakeAPI) requests() []apiSeen {
	a.mu.Lock()
	defer a.mu.Unlock()
	return append([]apiSeen(nil), a.seen...)
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// fakeModelRunCLIHome creates a temporary HOME with a fake executable named bin (and registers it in launcherCache with agent)
// so model.run executes the script through the real login shell without touching host CLIs or user config.

// freshOffline drops the cached scan of offline transcripts (20 s), so the next list sees the ones a test just wrote.
func freshOffline() {
	offlineCache.Lock()
	offlineCache.at, offlineCache.list = time.Time{}, nil
	offlineCache.Unlock()
}

// paseoHello is a runtime running Claude Code and other agents through their SDKs (Paseo, docs/integrations/paseo.md).
func paseoHello() map[string]any {
	return map[string]any{"runtime": "paseo", "name": "Paseo", "version": "test",
		"caps": map[string]any{"start": true, "send": true, "interrupt": true, "rename": true, "close": true}}
}

const sdkSession = "dddddddd-0000-4000-8000-000000000001"

// sdkTranscript writes the Claude transcript of session id in the test home: a prompt and an answer, padded past the
// size under which a transcript is not listed offline. Returns its path.
func sdkTranscript(t *testing.T, n *Node, id, answer string) string {
	t.Helper()
	t.Cleanup(freshOffline) // the scan is the package's: the next test must not list this test's transcript
	return writeTranscript(t, n.home, "/w/app", id, time.Now().Add(-time.Minute),
		`{"type":"user","uuid":"u1","timestamp":"2026-11-04T10:00:00Z","cwd":"/w/app","message":{"role":"user","content":"fix the build"}}`,
		`{"type":"assistant","uuid":"a1","timestamp":"2026-11-04T10:00:05Z","message":{"role":"assistant","model":"claude-opus-5-5","content":[{"type":"text","text":"`+answer+`"}]}}`,
		strings.Repeat(" ", 4096))
}

// helloAt connects a fake runtime and says hello, returning the node's answer instead of failing the test on it.
func helloAt(t *testing.T, path string, hello map[string]any) (*fakeRuntime, error) {
	t.Helper()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	f := &fakeRuntime{conn: c, params: map[string][]json.RawMessage{}}
	f.peer = rpc.New("d", c)
	f.peer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		f.mu.Lock()
		f.calls = append(f.calls, method)
		f.params[method] = append(f.params[method], params)
		answer := f.answer
		f.mu.Unlock()
		if answer != nil {
			return answer(method, params)
		}
		return map[string]any{"ok": true}, nil
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { _ = f.peer.Serve(ctx, c); close(done) }()
	t.Cleanup(func() { cancel(); _ = c.Close() })
	cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer ccancel()
	var res map[string]any
	err = f.peer.Call(cctx, "runtime.hello", hello, &res)
	f.helloR = res
	f.closed = done
	return f, err
}

func withInstance(hello map[string]any, instance string) map[string]any {
	out := map[string]any{}
	for k, v := range hello {
		out[k] = v
	}
	out["instance"] = instance
	return out
}

// paseoEngineHello is the Paseo runtime with a launcher per provider, the phone's modes and session takeovers.
func paseoEngineHello() map[string]any {
	h := paseoHello()
	h["caps"] = map[string]any{"start": true, "send": true, "interrupt": true, "rename": true, "close": true, "modes": true, "resume": true}
	h["launchers"] = []map[string]any{
		{"name": "paseo-claude", "agent": "claude", "model": "Opus 5.5", "models": []map[string]any{
			{"id": "claude-opus-5-5", "name": "Opus 5.5", "default": true, "efforts": []string{"low", "high", "max", "turbo"}},
			{"id": "", "name": "no id"}}},
		{"name": "paseo-codex", "agent": "paseo", "model": "GPT"},
		{"name": "bad name!", "agent": "claude"},
		{"name": "paseo-claude", "agent": "claude"},
	}
	return h
}

// enablePaseo makes Paseo one of n's hosts: its runtime's providers are offered and started only then.
func enablePaseo(n *Node) {
	n.eng.mu.Lock()
	n.eng.set = &proto.EngineChoice{Hosts: []string{proto.EngineHerdr, proto.EnginePaseo}, Default: proto.EngineHerdr}
	n.eng.mu.Unlock()
}

func externalAdapterTestExecutable(t *testing.T, dir string) string {
	t.Helper()
	self, err := os.Executable()
	externalAdapterMust(t, err)
	// Keep the helper below the same owned root as its configuration. A hard link
	// avoids copying the test binary; the copy fallback covers separate filesystems.
	helper := filepath.Join(dir, "adapter-helper")
	if err := os.Link(self, helper); err != nil {
		staged, stageErr := externalAdapterStagedHelper()
		if stageErr != nil || os.Link(staged, helper) != nil {
			if err := copyExternalAdapterHelper(self, helper); err != nil {
				t.Fatalf("copy helper: %v", err)
			}
		}
	}
	externalAdapterMust(t, os.Chmod(helper, 0o700))
	return helper
}

// fakeCodexHome makes `codex` on the interactive shell's PATH (zsh or bash, as fakeClaudeHome does for claude) a
// stand-in for `codex app-server`: this test binary, run as TestFakeCodexAppServer. It answers the handshake and thread/start with the
// thread id given, and writes the address it was given at the example gate (EXAMPLE_BASE) to the file returned.

func newSpaceRig(t *testing.T, user ...proto.LarkRule) *spaceRig {
	t.Helper()
	t.Setenv("PERSONA_SKILLS_DIR", t.TempDir())
	api := newFakeAPI(t)
	hub := newScriptHub(t, func(context.Context, proto.Interaction) (any, error) {
		return proto.Resolution{Allow: boolp(true)}, nil
	}, notifyOK)
	n := hub.n
	n.mu.Lock()
	n.dir = t.TempDir()
	n.setPolicy(proto.AssistantLark{Gates: []proto.CommandGate{proxiedGate(api.URL, user...)}}, time.Now())
	n.mu.Unlock()
	t.Cleanup(func() { n.gates().close() })
	return &spaceRig{t: t, n: n, api: api, hub: hub, state: filepath.Join(t.TempDir(), ".persona")}
}

// sendAllowed is the kind of rule that stops confirming sends in a conversation (docs/assistant/assistant.md "Lark: skill supplied by the Lark extension", Gate).
var sendAllowed = proto.LarkRule{Method: "POST", Path: "/conversations/*/messages", Action: "allow"}

func serveFakeCodexAppServer(t *testing.T, openThread func() *codexError) {
	codexapptest.Serve(t, openThread, func(path, thread, cwd string) {
		writeOfflineAssistantHeaderAt(t, path, thread, cwd, nil)
	}, func(home, id string) (string, string) {
		path := rolloutPath(home, id)
		return path, rolloutThreadID(home, path)
	})
}

func (f *fakeRuntime) drivenSessions() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return slices.Clone(f.driven)
}

// W10-1e2 closure batch 2 (Refs #33387).

// W10-1e2 closure batch 2 (Refs #33387).

func newNodeTestRuntime(n *Node, path string) *RuntimeHost {
	rh := NewRuntimeHost(n.Version, n.dir, path)
	rh.logger, rh.autoCompanions = n.logger, n.autoCompanions
	if n.runtimes != nil {
		rh.reg = n.runtimes
	}
	if rh.reg.logf == nil && n.logger != nil {
		rh.reg.logf = n.logger.Printf
	}
	return rh
}

func nodeCallRaw(t *testing.T, n *Node, method string, raw json.RawMessage) (json.RawMessage, error) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	res, err := n.handle(ctx, method, raw)
	if err != nil {
		return nil, err
	}
	b, _ := json.Marshal(res)
	return b, nil
}

// runtimeOn is a fake runtime on connection c to the node's runtime host, once it has said hello.
func runtimeOn(t *testing.T, c net.Conn, hello map[string]any) *fakeRuntime {
	t.Helper()
	f := &fakeRuntime{conn: c, params: map[string][]json.RawMessage{}}
	f.peer = rpc.New("d", c)
	f.peer.OnRequest = func(ctx context.Context, method string, params json.RawMessage) (any, error) {
		f.mu.Lock()
		f.calls = append(f.calls, method)
		f.params[method] = append(f.params[method], params)
		answer, answerCtx := f.answer, f.answerCtx
		f.mu.Unlock()
		if answerCtx != nil {
			return answerCtx(ctx, method, params)
		}
		if answer != nil {
			return answer(method, params)
		}
		return map[string]any{"ok": true}, nil
	}
	f.peer.OnEvent = func(event string, params json.RawMessage) {
		f.mu.Lock()
		defer f.mu.Unlock()
		f.events = append(f.events, event)
		if event == "runtime.hub" {
			var p struct {
				Connected bool `json:"connected"`
			}
			_ = json.Unmarshal(params, &p)
			f.hubs = append(f.hubs, p.Connected)
		}
		if event == "runtime.driven" {
			var p struct {
				SessionID string `json:"session_id"`
			}
			_ = json.Unmarshal(params, &p)
			f.driven = append(f.driven, p.SessionID)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { _ = f.peer.Serve(ctx, c) }()
	t.Cleanup(func() { cancel(); _ = c.Close() })
	var res map[string]any
	cctx, ccancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer ccancel()
	if err := f.peer.Call(cctx, "runtime.hello", hello, &res); err != nil {
		t.Fatal(err)
	}
	if p, _ := res["protocol"].(float64); int(p) != RuntimeProtocol {
		t.Fatalf("protocol %v", res["protocol"])
	}
	f.helloR = res
	return f
}

// setWorktreeSupport decides whether the fake herdr "has" the worktree command, for this test only.
func setWorktreeSupport(t *testing.T, ok bool) {
	t.Helper()
	worktreeSupport.Set("", ok)
	t.Cleanup(func() { worktreeSupport.Clear("") })
}

// spaceRig is a node on a fake hub, with the proxied example gate (the given rules first) and a phone that says yes to
// every card. processIn starts an assistant process the way the node does, so that the address it gets at the gate
// proxy is the one a real process would.
type spaceRig struct {
	t     *testing.T
	n     *Node
	api   *fakeAPI
	hub   *scriptHub
	state string // the state directory (.persona) a conversation's directory is in
}

// skillIn puts the skill of every gate the node has in cwd, where assistantLarkEnv looks for its script.

// addGate gives the node another command gate, as a second extension would.
func (r *spaceRig) addGate(g proto.CommandGate) {
	r.n.mu.Lock()
	defer r.n.mu.Unlock()
	r.n.editPolicy(func(c *proto.AssistantLark) { c.Gates = append(c.Gates, g) })
}

// processIn starts an assistant process for session in cwd, which has the gates' skills; base is its own address at
// the example gate's proxy.
func (r *spaceRig) processIn(cwd, session string) (base string) {
	r.t.Helper()
	r.skillIn(cwd)
	env, release := r.n.assistantLarkEnv(cwd, session)
	r.t.Cleanup(release)
	base, ok := envOf(env, "EXAMPLE_BASE")
	if !ok {
		r.t.Fatalf("no address at the gate proxy in the process's environment: %v", env)
	}
	return base
}

// processNamed is processIn for a process whose conversation has no id yet (a new Codex conversation): name gives it
// one later. env is what the process got, with the address of each gate.
func (r *spaceRig) processNamed(cwd string) (env []string, name func(id string)) {
	r.t.Helper()
	r.skillIn(cwd)
	env, release, name := r.n.assistantLarkEnvNamed(cwd, "")
	r.t.Cleanup(release)
	return env, name
}

// cards is how many cards the phone was asked.
func (r *spaceRig) cards() int {
	r.hub.mu.Lock()
	defer r.hub.mu.Unlock()
	return len(r.hub.created)
}

// check runs command through the gate as the node does for a Bash call of the process's conversation, and says what it
// decided.
func (r *spaceRig) check(cwd, session, command string) string {
	r.t.Helper()
	ix := proto.Interaction{SessionID: session, ExpiresAt: time.Now().Add(time.Minute)}
	d, _, err := r.n.larkCheck(context.Background(), session, cwd, command, ix)
	if err != nil {
		r.t.Fatal(err)
	}
	return d
}

// manageAnswers has the fake runtime rename and archive its workspaces as Paseo does: a title, a project's name, and an
// archive that removes a worktree it made from the disk (forced, as Paseo's is), its branch kept. archiveErr, when
// set, is its refusal instead.
func (r *runtimeRepo) manageAnswers(t *testing.T, archiveErr error) {
	t.Helper()
	r.rt.mu.Lock()
	defer r.rt.mu.Unlock()
	prev := r.rt.answer
	r.rt.answer = func(method string, params json.RawMessage) (any, error) {
		var p map[string]any
		_ = json.Unmarshal(params, &p)
		switch method {
		case "workspace.rename":
			if id := str(p["workspace_id"]); id != "" {
				return map[string]any{"workspace": map[string]any{"workspace_id": id, "title": p["title"], "cwd": r.repo, "kind": "checkout",
					"branch": "main", "space_id": "prj_1", "space_name": "proj", "repo_root": r.repo}}, nil
			}
			return map[string]any{"space_name": "space " + str(p["title"])}, nil
		case "workspace.archive":
			if archiveErr != nil {
				return nil, archiveErr
			}
			for _, w := range r.n.runtimeWorkspaces() {
				if w.ID == str(p["workspace_id"]) && w.Owned {
					if _, err := git(context.Background(), r.repo, "worktree", "remove", "--force", w.Cwd); err != nil {
						return nil, err
					}
				}
			}
			return map[string]any{"archived_at": "2026-11-12T00:00:00.000Z"}, nil
		}
		return prev(method, params)
	}
}

// tellSessions has the fake runtime say its sessions (runtime.sessions) and waits until the node has them as said.
func (r *runtimeRepo) tellSessions(t *testing.T, sessions ...map[string]any) {
	t.Helper()
	list := make([]any, len(sessions))
	for i, s := range sessions {
		list[i] = s
	}
	_ = r.rt.peer.Notify("runtime.sessions", map[string]any{"sessions": list})
	h, _, _ := r.n.runtimeEngine(proto.EnginePaseo)
	waitFor(t, "the sessions", func() bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		if len(h.sessions) != len(sessions) {
			return false
		}
		for i, s := range sessions {
			if h.sessions[i].SessionID != s["session_id"] || h.sessions[i].Status != s["status"] || h.sessions[i].Starting != (s["starting"] == true) {
				return false
			}
		}
		return true
	})
}

// apiSeen is a request the example API got.
type apiSeen struct {
	Method, Path, Query, Auth, Origin, Host, Account, Cookie, Other, Body string
}

func isFakeAPICardContextPath(p string) bool {
	parts := strings.Split(strings.Trim(p, "/"), "/")
	if len(parts) >= 2 && (parts[0] == "api" || parts[0] == "agent") && parts[1] == "v1" {
		parts = parts[2:]
	}
	return len(parts) == 2 && (parts[0] == "conversations" || parts[0] == "messages") && parts[1] != ""
}

type fakeAgyWarmFixture struct {
	home      string
	realAgy   string
	tracePath string
	node      *Node
	exePath   string
}

func isolateModelRunCodexEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{"CODEX_HOME", "OPENAI_API_KEY", "CODEX_API_KEY", "OPENAI_BASE_URL"} {
		t.Setenv(key, "")
	}
}

const modelRunCodexCatalogFixture = `if [ "$*" = "debug models --bundled" ]; then
  test -z "${OPENAI_API_KEY-}${CODEX_API_KEY-}" && test ! -e "$CODEX_HOME/auth.json" || exit 3
  printf '%s\n' '{"models":[{"slug":"gpt-6.1-terra","shell_type":"shell_command","apply_patch_tool_type":"freeform","experimental_supported_tools":["clock"]}]}'
  exit 0
fi
`

// runtimeRepo is a node whose only engine is Paseo, its runtime keeping workspaces, on a real repository: branch main
// with one commit, a second local branch "spare". The fake runtime makes worktrees as Paseo does: git worktree add in
// its own folder (trees), a new branch from base, an existing one as it is.
type runtimeRepo struct {
	n             *Node
	rt            *fakeRuntime
	repo, trees   string
	creates       atomic.Int32
	mainWorkspace map[string]any
}

func copyExternalAdapterHelper(source, target string) (err error) {
	in, err := os.Open(source)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o700)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, out.Close()) }()
	_, err = io.Copy(out, in)
	return err
}

func externalAdapterMust(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}

// The staged copy lives under GOTMPDIR, where testing.T.TempDir creates fixture directories, so later fixtures can
// hard-link it instead of copying the whole test binary again. TestMain removes the directory at exit.
var externalAdapterStagedHelper = sync.OnceValues(func() (string, error) {
	self, err := os.Executable()
	if err != nil {
		return "", err
	}
	dir, err := os.MkdirTemp(os.Getenv("GOTMPDIR"), "external-adapter-helper-*")
	if err != nil {
		return "", err
	}
	externalAdapterStageDir = dir
	helper := filepath.Join(dir, "adapter-helper")
	return helper, copyExternalAdapterHelper(self, helper)
})

// W10-1e2 universal callers of test-only methods on shared/production types (Refs #33387).

// runtimeWorkspaces is every workspace of the machine's engine runtimes (tests).
func (n *Node) runtimeWorkspaces() []runtimeWorkspace {
	runtimes, _ := n.catalogRuntimes()
	var out []runtimeWorkspace
	for _, h := range runtimes {
		out = append(out, h.workspacesCopy()...)
	}
	return out
}

func (p *gateProxy) grant(command, session string, c larkCall, through proto.LarkLetThrough) {
	snapshot := p.cur.Load().gateStore().Snapshot()
	for _, gate := range snapshot.Config().Gates {
		if gate.Command == command {
			p.issue(snapshot, gate, session, c, through, time.Now())
			return
		}
	}
	panic("unknown gate in test")
}

// open is openIn for a process outside the health space, for the tests that are not about the space.
func (p *gateProxy) open(command, session string) (base string, release func(), err error) {
	return p.openIn(command, session, false, false)
}

// lastCard is the card the phone was asked last.
func (h *scriptHub) lastCard() proto.Interaction {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.created[len(h.created)-1]
}

// W10-1e2 runtime helpers referenced by the earlier agy/t3codebridge/host shards (Refs #33387).

func runModelWithNode(t *testing.T, n *Node, p proto.ModelRunParams) (any, error) {
	t.Helper()
	raw, _ := json.Marshal(p)
	return n.modelRun(context.Background(), raw)
}

// runtimeGone: no connection of runtime rt is left.
func runtimeGone(n *Node, rt string) bool {
	n.runtimes.mu.Lock()
	defer n.runtimes.mu.Unlock()
	return n.runtimes.byRuntime(rt) == nil
}

func setModel(t *testing.T, n *Node, id, model string) error {
	t.Helper()
	_, err := request(t, n, "session.modes", map[string]any{"session_id": id, "model": model})
	return err
}

// spawnedBy is the session_meta of a Codex subagent thread: the thread that spawned it and the chat it belongs to.
func spawnedBy(parent, root string) map[string]any {
	return map[string]any{"session_id": root, "forked_from_id": parent, "parent_thread_id": parent, "thread_source": "subagent",
		"source": map[string]any{"subagent": map[string]any{"thread_spawn": map[string]any{"parent_thread_id": parent, "depth": 1}}}}
}

// workerPIDs is the PID of each process key's worker, by launcher key.
func (p *agyModelRunPool) workerPIDs() map[string]int {
	out := map[string]int{}
	for launcherKey, w := range p.WorkersByLauncher() {
		if aw := agyWarmWorkerFromMP(w); aw != nil {
			out[launcherKey] = aw.PID()
		}
	}
	return out
}

func mustAgyWarmRun(t *testing.T, n *Node, p proto.ModelRunParams) proto.ModelRunAnswer {
	t.Helper()
	got, err := runModelWithNode(t, n, p)
	a, ok := got.(proto.ModelRunAnswer)
	if err != nil || !ok {
		t.Fatalf("model.run %s: %#v %v", p.Launcher, got, err)
	}
	if !strings.HasPrefix(a.Text, "warm(") {
		t.Fatalf("model.run %s went cold: %q", p.Launcher, a.Text)
	}
	return a
}
