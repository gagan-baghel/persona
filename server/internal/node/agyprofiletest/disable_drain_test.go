package agyprofiletest_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/node"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/testkit/fakeexe"
)

func TestFakeAgyProfileACPHelper(t *testing.T) {
	if os.Getenv("PERSONA_FAKE_AGY_PROFILE_HELPER") != "1" {
		return
	}
	os.Exit(runFakeAgyProfileACP(os.Args[1:]))
}

func runFakeAgyProfileACP(args []string) int {
	if idx := slices.Index(args, "--"); idx >= 0 {
		args = args[idx+1:]
	}
	if len(args) == 0 || args[0] != "acp" {
		if len(args) > 0 && (args[0] == "--version" || args[0] == "version") {
			fmt.Fprintln(os.Stdout, "agy 1.5.18-fake")
			return 0
		}
		fmt.Fprintf(os.Stdout, `{"event":"result","result":{"conversation_id":"cold-1","status":"SUCCESS","response":"cold:pid=%d","num_turns":1}}`+"\n", os.Getpid())
		return 0
	}
	pid := os.Getpid()
	gateAddr := os.Getenv("FAKE_ACP_GATE_ADDR")
	var writeMu sync.Mutex
	send := func(v any) {
		b, err := json.Marshal(v)
		if err != nil {
			return
		}
		writeMu.Lock()
		_, _ = os.Stdout.Write(append(b, '\n'))
		writeMu.Unlock()
	}
	sc := bufio.NewScanner(os.Stdin)
	sc.Buffer(make([]byte, 64*1024), 4*1024*1024)
	seq := 0
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		var req struct {
			ID     json.RawMessage `json:"id"`
			Method string          `json:"method"`
			Params json.RawMessage `json:"params"`
		}
		if json.Unmarshal([]byte(line), &req) != nil {
			continue
		}
		switch req.Method {
		case "initialize":
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result": map[string]any{
					"protocolVersion": 1,
					"agentInfo":       map[string]any{"name": "fake-agy", "version": "1.5.18-fake"},
					"agentCapabilities": map[string]any{
						"_meta": map[string]any{
							"antigravity": map[string]any{
								"systemPrompt": map[string]any{"append": true},
							},
						},
					},
				},
			})
		case "session/new":
			seq++
			send(map[string]any{
				"jsonrpc": "2.0",
				"id":      req.ID,
				"result":  map[string]any{"sessionId": fmt.Sprintf("sid-%d-%d", pid, seq)},
			})
		case "session/close":
			send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{}})
		case "session/prompt":
			var p struct {
				SessionID string `json:"sessionId"`
				Prompt    []struct {
					Type string `json:"type"`
					Text string `json:"text"`
				} `json:"prompt"`
			}
			_ = json.Unmarshal(req.Params, &p)
			var text string
			for _, block := range p.Prompt {
				if block.Type == "text" {
					text += block.Text
				}
			}
			if text == "BLOCK_GATE_1" && gateAddr != "" {
				if conn, err := net.Dial("tcp", gateAddr); err == nil {
					_, _ = io.ReadAll(conn)
					_ = conn.Close()
				}
			}
			send(map[string]any{
				"jsonrpc": "2.0",
				"method":  "session/update",
				"params": map[string]any{
					"sessionId": p.SessionID,
					"update": map[string]any{
						"sessionUpdate": "agent_message_chunk",
						"content":       map[string]any{"type": "text", "text": fmt.Sprintf("acp:pid=%d", pid)},
					},
				},
			})
			send(map[string]any{"jsonrpc": "2.0", "id": req.ID, "result": map[string]any{"stopReason": "end_turn"}})
		}
	}
	return 0
}

func startNodePeer(t *testing.T, home string) (*rpc.Peer, func()) {
	t.Helper()
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("PERSONA_HOME", "")
	t.Setenv("HERDR_SOCKET_PATH", filepath.Join(home, "h.sock"))
	t.Setenv("ANTIGRAVITY_CLI_CONFIG_DIR", filepath.Join(home, ".gemini", "antigravity-cli"))
	n, err := node.New("test")
	if err != nil {
		t.Fatal(err)
	}
	c1, c2 := net.Pipe()
	ctx, cancel := context.WithCancel(t.Context())
	doneNode := make(chan struct{})
	go func() {
		defer close(doneNode)
		_ = n.Serve(ctx, c1, c1, nil)
	}()
	hub := rpc.New("hub", c2)
	doneHub := make(chan struct{})
	go func() {
		defer close(doneHub)
		_ = hub.Serve(ctx, c2)
	}()
	cleanup := func() {
		cancel()
		_ = c1.Close()
		_ = c2.Close()
		<-doneNode
		<-doneHub
	}
	return hub, cleanup
}

func TestAgyProfilesRPCRejectsMissingID(t *testing.T) {
	hub, cleanup := startNodePeer(t, t.TempDir())
	defer cleanup()
	for _, method := range []string{
		assistantwire.AgyProfilesAddRPC,
		assistantwire.AgyProfilesPatchRPC,
		assistantwire.AgyProfilesDeleteRPC,
	} {
		var out assistantwire.AgyProfiles
		err := hub.Call(t.Context(), method, map[string]any{}, &out)
		var rpcErr *rpc.Error
		if !errors.As(err, &rpcErr) || rpcErr.Code != "invalid_request" {
			t.Fatalf("%s with empty ID = %v, want invalid_request", method, err)
		}
	}
}

func TestAgyProfileDisablePatchStopsOnlyItsWorkers(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("fixture needs a Unix shell")
	}
	home, err := os.MkdirTemp("", "agyp-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(home) })
	binDir := filepath.Join(home, "bin")
	if err := os.MkdirAll(binDir, 0o755); err != nil {
		t.Fatal(err)
	}
	realAgy := filepath.Join(home, ".gemini", "antigravity-cli")
	if err := os.MkdirAll(realAgy, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(realAgy, "settings.json"), []byte(`{"modelProvider":"oauth"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	gate, err := net.ListenTCP("tcp", &net.TCPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	defer gate.Close()
	testBin, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nexport PERSONA_FAKE_AGY_PROFILE_HELPER=1\nexport FAKE_ACP_GATE_ADDR=%q\nexec %q -test.run=^TestFakeAgyProfileACPHelper$ -- \"$@\"\n", gate.Addr().String(), testBin)
	fakeexe.Write(t, filepath.Join(binDir, "agy"), script)
	rcLine := fmt.Sprintf("export PATH=%q:$PATH\n", binDir)
	for _, rc := range []string{".zshrc", ".bashrc", ".bash_profile"} {
		if err := os.WriteFile(filepath.Join(home, rc), []byte(rcLine), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SHELL", "/bin/sh")

	hub, cleanup := startNodePeer(t, home)
	defer cleanup()

	runModel := func(launcher, prompt string) (proto.ModelRunAnswer, error) {
		var res proto.ModelRunAnswer
		err := hub.Call(t.Context(), "model.run", proto.ModelRunParams{Launcher: launcher, Prompt: prompt}, &res)
		return res, err
	}

	beforePID := map[string]string{}
	for _, id := range []string{"work", "other"} {
		var view assistantwire.AgyProfiles
		if err := hub.Call(t.Context(), assistantwire.AgyProfilesAddRPC, assistantwire.AgyProfileChange{ID: proto.AgyProfileID(id)}, &view); err != nil {
			t.Fatalf("add %s: %v", id, err)
		}
		token := filepath.Join(home, ".persona", "agy-profiles", id, "home", ".gemini", "antigravity-cli", "antigravity-oauth-token")
		if err := os.MkdirAll(filepath.Dir(token), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(token, []byte(`{"refresh_token":"fixture"}`), 0o600); err != nil {
			t.Fatal(err)
		}
		res, err := runModel("agy@"+id, "hello")
		if err != nil || !strings.HasPrefix(res.Text, "acp:pid=") {
			t.Fatalf("initial model.run agy@%s = (%+v, %v)", id, res, err)
		}
		beforePID[id] = res.Text
	}

	finished := make(chan error, 1)
	go func() {
		_, err := runModel("agy@work", "BLOCK_GATE_1")
		finished <- err
	}()
	if err := gate.SetDeadline(time.Now().Add(10 * time.Second)); err != nil {
		t.Fatal(err)
	}
	conn, err := gate.Accept()
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()

	var view assistantwire.AgyProfiles
	if err := hub.Call(t.Context(), assistantwire.AgyProfilesPatchRPC, assistantwire.AgyProfileChange{
		ID:      "work",
		Enabled: proto.BoolFalse,
	}, &view); err != nil {
		t.Fatalf("disable work: %v", err)
	}
	select {
	case err := <-finished:
		if err == nil {
			t.Fatal("active request survived profile disable")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for disabled profile's active request to stop")
	}

	workToken := filepath.Join(home, ".persona", "agy-profiles", "work", "home", ".gemini", "antigravity-cli", "antigravity-oauth-token")
	if _, err := os.Stat(workToken); err != nil {
		t.Fatalf("disabling profile removed credentials: %v", err)
	}
	if _, err := runModel("agy@work", "after-disable"); err == nil {
		t.Fatal("disabled profile still accepts model.run")
	}
	if res, err := runModel("agy@other", "still-warm"); err != nil || res.Text != beforePID["other"] {
		t.Fatalf("other worker changed after disabling work: got (%+v, %v), want %q", res, err, beforePID["other"])
	}

	// Renaming an enabled profile must not stop its warm worker.
	renamed := "Other Renamed"
	if err := hub.Call(t.Context(), assistantwire.AgyProfilesPatchRPC, assistantwire.AgyProfileChange{
		ID:          "other",
		DisplayName: &renamed,
	}, &view); err != nil {
		t.Fatalf("rename other: %v", err)
	}
	if res, err := runModel("agy@other", "after-rename"); err != nil || res.Text != beforePID["other"] {
		t.Fatalf("renaming profile stopped its worker: got (%+v, %v), want %q", res, err, beforePID["other"])
	}

	// Re-enabling work spawns a fresh worker PID, proving the previous worker was stopped on disable.
	if err := hub.Call(t.Context(), assistantwire.AgyProfilesPatchRPC, assistantwire.AgyProfileChange{
		ID:      "work",
		Enabled: proto.BoolTrue,
	}, &view); err != nil {
		t.Fatalf("re-enable work: %v", err)
	}
	if res, err := runModel("agy@work", "after-reenable"); err != nil || !strings.HasPrefix(res.Text, "acp:pid=") || res.Text == beforePID["work"] {
		t.Fatalf("re-enabled work reused old worker %q: got (%+v, %v)", beforePID["work"], res, err)
	}
}
