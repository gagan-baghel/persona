package node

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/imessagewire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// handoffPackage is testPackage built under the imessage id: testPackage fixes the package id to "notes", while the
// hand-off takes the built-in program's id (#16271). The tarball's embedded manifest id is not what the node starts
// (the start names id and command), so only the program id changes.
func handoffPackage(t *testing.T, version string) (proto.PluginNodeProgram, []byte) {
	t.Helper()
	prog, pkg := testPackage(t, version)
	prog.ID = imessagewire.ID
	return prog, pkg
}

// handoffStart is startParams for the imessage id running the fake connector mode (runTestPlugin's "imessage").
func handoffStart(version, mode string) proto.PluginNodeStart {
	s := startParams(version, mode)
	s.ID = imessagewire.ID
	s.Name = "Messages"
	return s
}

// handoffCall invokes plugin.node.call {id: imessage, method} and returns the answer's raw JSON.
func handoffCall(t *testing.T, n *Node, method string, params json.RawMessage) (json.RawMessage, error) {
	t.Helper()
	res, err := pluginCall(t, n, "plugin.node.call", proto.PluginNodeCall{
		ID:     imessagewire.ID,
		Method: method,
		Params: proto.PluginNodeCallParams(params),
	})
	if err != nil {
		return nil, err
	}
	raw, ok := res.(json.RawMessage)
	if !ok {
		b, _ := json.Marshal(res)
		return b, nil
	}
	return raw, nil
}

// packageConnectorList is the fake package's connector.list answer (plugins_test.go's runTestPlugin "imessage" mode).
func packageConnectorList(t *testing.T, raw json.RawMessage) map[string]any {
	t.Helper()
	var got struct {
		Connectors []map[string]any `json:"connectors"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("package connector.list answer %s: %v", raw, err)
	}
	if len(got.Connectors) != 1 {
		t.Fatalf("package connector.list %s", raw)
	}
	c := got.Connectors[0]
	if c["id"] != imessagewire.ID || c["status"] != "ok" || c["via"] != "launchd" {
		t.Fatalf("package connector row %v", c)
	}
	return c
}

// TestPluginIMessageHandoff covers T16271-3: an installed package of id imessage takes over the built-in program while
// its lease is live; the built-in answers otherwise; RPC codes pass through; the legacy connector.* names route too.
func TestPluginIMessageHandoff(t *testing.T) {
	n, events := pluginTestNode(t)
	ph := n.plugins()
	t.Cleanup(func() { ph.stop(imessagewire.ID) })

	// A trimmed node can accept a lease without advertising a local reader.
	info := n.info(context.Background())
	if !slices.Equal(info.BuiltinHandoffs, []string{imessagewire.ID}) {
		t.Fatalf("builtin_handoffs %v", info.BuiltinHandoffs)
	}
	if !slices.Equal(info.BuiltinPrograms, builtinProgramsInfo()) {
		t.Fatalf("builtin_programs %v != builtinProgramsInfo() %v", info.BuiltinPrograms, builtinProgramsInfo())
	}
	res, err := pluginCall(t, n, "node.info", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	infoJSON, _ := json.Marshal(res)
	var infoMap map[string]any
	if err := json.Unmarshal(infoJSON, &infoMap); err != nil {
		t.Fatal(err)
	}
	if got, _ := infoMap["builtin_handoffs"].([]any); !slices.Equal(got, []any{imessagewire.ID}) {
		t.Fatalf("node.info JSON builtin_handoffs %v (%s)", infoMap["builtin_handoffs"], infoJSON)
	}
	if _, ok := infoMap["builtin_programs"].([]any); !ok {
		t.Fatalf("builtin_programs absent from node.info JSON: %s", infoJSON)
	}

	// (b) the hand-off id can be started as a package; the other built-in ids stay refused.
	for _, id := range []string{"cua", "ego", "iphone"} {
		s := proto.PluginNodeStart{ID: proto.PluginNodeExtensionID(id), Version: "1.0.0", Command: "x", RPC: true, Keep: extension.KeepLease}
		if _, err := pluginCall(t, n, "plugin.node.start", s); err == nil || !strings.Contains(err.Error(), "built into personad") {
			t.Errorf("start %s: %v", id, err)
		}
	}
	prog, pkg := handoffPackage(t, "1.0.0")
	if err := put(t, n, prog, pkg); err != nil {
		t.Fatal(err)
	}
	startRes, err := pluginCall(t, n, "plugin.node.start", handoffStart("1.0.0", "imessage"))
	if err != nil {
		t.Fatal(err)
	}
	if st := startRes.(proto.PluginNodeState); st.State != "running" {
		t.Fatalf("imessage package start: %+v", st)
	}
	waitFor(t, "the hand-off package's ready event", func() bool {
		return strings.Contains(events(), `plugin.node.event {"id":"imessage","event":"imessage.ready"`)
	})

	// (c) plugin.node.call {id: imessage, connector.list} answers from the running package.
	raw, err := handoffCall(t, n, "connector.list", nil)
	if err != nil {
		t.Fatal(err)
	}
	packageConnectorList(t, raw)

	// (e) a coded RPC error from the package reaches the caller as the same *rpc.Error code.
	_, err = handoffCall(t, n, "connector.older", json.RawMessage(`{"id":"imessage"}`))
	var rpcErr *rpc.Error
	if !errors.As(err, &rpcErr) || rpcErr.Code != "no_permission" {
		t.Fatalf("connector.older error: %T %v", err, err)
	}

	// (f) the legacy direct connector.list follows the same routing, inside the existing connector.* branch.
	legacyRes, err := pluginCall(t, n, "connector.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	legacyRaw, _ := json.Marshal(legacyRes)
	packageConnectorList(t, legacyRaw)
	_, err = pluginCall(t, n, "connector.older", map[string]any{"id": imessagewire.ID})
	if !errors.As(err, &rpcErr) || rpcErr.Code != "no_permission" {
		t.Fatalf("legacy connector.older error: %T %v", err, err)
	}

	// (d1) plugin.node.sync without the package stops it; the built-in answers again. On this Linux test build the
	// built-in reader (when linked) reports no Mac connectors, exactly like a build without the module.
	if _, err := pluginCall(t, n, "plugin.node.sync", proto.PluginNodeSync{Programs: []proto.PluginNodeProgram{}, Installed: []string{}}); err != nil {
		t.Fatal(err)
	}
	raw, err = handoffCall(t, n, "connector.list", nil)
	if err != nil {
		t.Fatalf("built-in after sync: %v", err)
	}
	if strings.Contains(string(raw), `"via":"launchd"`) {
		t.Fatalf("the package still answers after sync: %s", raw)
	}
	if string(raw) != `{"connectors":[]}` {
		t.Fatalf("built-in answer after sync: %s", raw)
	}
	legacyRes, err = pluginCall(t, n, "connector.list", map[string]any{})
	if err != nil {
		t.Fatal(err)
	}
	legacyRaw, _ = json.Marshal(legacyRes)
	if string(legacyRaw) != `{"connectors":[]}` {
		t.Fatalf("legacy built-in answer after sync: %s", legacyRaw)
	}

	// The hub sends the package again and starts it; lease expiry then hands back to the built-in as well. The
	// empty sync above removed the package directory (the id was not in Installed), so the package is put again.
	if err := put(t, n, prog, pkg); err != nil {
		t.Fatal(err)
	}
	if startRes, err := pluginCall(t, n, "plugin.node.start", handoffStart("1.0.0", "imessage")); err != nil {
		t.Fatal(err)
	} else if st := startRes.(proto.PluginNodeState); st.State != "running" {
		t.Fatalf("imessage package restart: %+v", st)
	}
	if raw, err := handoffCall(t, n, "connector.list", nil); err != nil {
		t.Fatal(err)
	} else {
		packageConnectorList(t, raw)
	}
	ph.now = func() time.Time { return time.Now().Add(2 * time.Hour) }
	ph.expireLeases()
	ph.now = time.Now
	if st := ph.status().Programs; len(st) != 1 || st[0].State != pluginLeaseExpired {
		t.Fatalf("lease expiry status: %+v", st)
	}
	raw, err = handoffCall(t, n, "connector.list", nil)
	if err != nil {
		t.Fatalf("built-in after lease expiry: %v", err)
	}
	if string(raw) != `{"connectors":[]}` {
		t.Fatalf("built-in answer after lease expiry: %s", raw)
	}
}

// TestNodePrivacyEnv is the pure table behind the node programs' macOS privacy attribution (#16271).
func TestNodePrivacyEnv(t *testing.T) {
	for _, c := range []struct {
		name               string
		goos, via, program string
		want               []string
	}{
		{name: "linux nothing", goos: "linux", via: "launchd", program: "/usr/local/bin/persona-node", want: nil},
		{name: "windows nothing", goos: "windows", via: "", program: `C:\persona\persona-node.exe`, want: nil},
		{name: "darwin ssh both", goos: "darwin", via: "ssh", program: "/usr/local/bin/persona-node",
			want: []string{"PERSONA_NODE_VIA=ssh", "PERSONA_NODE_PRIVACY_PROGRAM=/usr/local/bin/persona-node"}},
		{name: "darwin launchd both", goos: "darwin", via: "launchd", program: "/Users/me/Library/LaunchAgents/com.persona.node.plist",
			want: []string{"PERSONA_NODE_VIA=launchd", "PERSONA_NODE_PRIVACY_PROGRAM=/Users/me/Library/LaunchAgents/com.persona.node.plist"}},
		{name: "darwin unknown via program only", goos: "darwin", via: "", program: "/usr/local/bin/persona-node",
			want: []string{"PERSONA_NODE_PRIVACY_PROGRAM=/usr/local/bin/persona-node"}},
		{name: "darwin known via empty program", goos: "darwin", via: "ssh", program: "",
			want: []string{"PERSONA_NODE_VIA=ssh"}},
		{name: "darwin both unknown", goos: "darwin", via: "", program: "", want: nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := nodePrivacyEnv(c.goos, c.via, c.program)
			if !slices.Equal(got, c.want) {
				t.Fatalf("nodePrivacyEnv(%q, %q, %q) = %v, want %v", c.goos, c.via, c.program, got, c.want)
			}
		})
	}
}

// TestPluginHandoffCallHandoffLockedExpiry is the regression for the data race found after #22643 (Refs #16271):
// callHandoff read pluginRun.expired without ph.mu while expireLeases writes it under ph.mu, so a stale read could
// call a package that is being stopped instead of falling back to the built-in reader. The run and the flag must be
// snapshotted under ph.mu. Run with `go test -race`: readers call callHandoff in a tight loop while the expirer
// re-arms the flag under ph.mu and runs the real expireLeases writer. On the unlocked code the race detector reports
// the read at plugins_run.go's callHandoff against the locked expiry writes; the locked snapshot is clean.
func TestPluginHandoffCallHandoffLockedExpiry(t *testing.T) {
	n, events := pluginTestNode(t)
	ph := n.plugins()
	t.Cleanup(func() { ph.stop(imessagewire.ID) })

	prog, pkg := handoffPackage(t, "1.0.0")
	if err := put(t, n, prog, pkg); err != nil {
		t.Fatal(err)
	}
	st, err := ph.start(context.Background(), handoffStart("1.0.0", "imessage"))
	if err != nil {
		t.Fatal(err)
	}
	if st.State != "running" {
		t.Fatalf("imessage package start: %+v", st)
	}
	waitWithin(t, 30*time.Second, "the hand-off package's ready event", func() bool {
		return strings.Contains(events(), `plugin.node.event {"id":"imessage","event":"imessage.ready"`)
	})

	const readers = 8
	const expiryRounds = 1000
	stop := make(chan struct{})
	rctx, rcancel := context.WithCancel(context.Background())
	defer rcancel()
	var readerWG sync.WaitGroup
	for range readers {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				// Errors are expected while the lease expires and the package is stopped; the race is the target.
				_, _, _ = ph.callHandoff(rctx, proto.PluginNodeCall{ID: proto.PluginNodeExtensionID(imessagewire.ID), Method: "connector.list"})
			}
		}()
	}

	expirerDone := make(chan struct{})
	go func() {
		defer close(expirerDone)
		// A clock two hours ahead makes the run due on every expireLeases pass; the flag is re-armed under ph.mu so
		// the production writer performs the locked expired=true write repeatedly against the readers.
		future := time.Now().Add(2 * time.Hour)
		ph.now = func() time.Time { return future }
		for range expiryRounds {
			ph.mu.Lock()
			if r := ph.running[imessagewire.ID]; r != nil {
				r.expired = false
			}
			ph.mu.Unlock()
			ph.expireLeases()
		}
		ph.now = time.Now
		close(stop)
	}()
	<-expirerDone
	rcancel()
	readerWG.Wait()
}
