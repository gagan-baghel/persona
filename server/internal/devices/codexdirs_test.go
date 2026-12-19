package devices

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

const (
	codexHomeDir   = "/home/me"
	codexDefault   = "/home/me/.codex"
	codexWork      = "/home/me/.codex-work"
	codexEphemeral = "/home/me/multica_workspaces_1/ws1/issue-10/codex-home"
)

// codexDirsNode answers node.configure and codex.dirs.list like a node that blocks the Codex homes it is told to.
type codexDirsNode struct {
	mu        sync.Mutex
	blocked   []string
	configure []map[string]json.RawMessage
}

func (f *codexDirsNode) handle(_ context.Context, method string, params json.RawMessage) (any, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	switch method {
	case "node.configure":
		var c map[string]json.RawMessage
		_ = json.Unmarshal(params, &c)
		f.configure = append(f.configure, c)
		var p struct {
			Blocked *[]string `json:"codex_dirs_blocked"`
		}
		_ = json.Unmarshal(params, &p)
		if p.Blocked != nil {
			f.blocked = *p.Blocked
		}
		return map[string]any{}, nil
	case "codex.dirs.list":
		dirs := []proto.CodexDir{{Path: codexDefault, Default: true, Source: "default"}}
		for _, d := range []string{codexWork, codexEphemeral} {
			dirs = append(dirs, proto.CodexDir{Path: d, Source: "found", Blocked: proto.CodexDirBlocked(d, codexHomeDir, f.blocked)})
		}
		return map[string]any{"dirs": dirs}, nil
	}
	return map[string]any{}, nil
}

// lastConfigure is the last node.configure the node had, and how many it had.
func (f *codexDirsNode) lastConfigure() (map[string]json.RawMessage, int) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.configure) == 0 {
		return nil, 0
	}
	return f.configure[len(f.configure)-1], len(f.configure)
}

func connectCodexDirsNode(t *testing.T, m *Machine) *codexDirsNode {
	t.Helper()
	f := &codexDirsNode{}
	toNode, nodeIn := io.Pipe()
	toHub, hubIn := io.Pipe()
	hubPeer := rpc.New("h", nodeIn)
	nodePeer := rpc.New("n", hubIn)
	nodePeer.OnRequest = f.handle
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); toNode.Close(); toHub.Close() })
	go hubPeer.Serve(ctx, toHub)
	go nodePeer.Serve(ctx, toNode)
	m.mu.Lock()
	m.peer, m.online = hubPeer, true
	m.info.Home = codexHomeDir
	m.mu.Unlock()
	return f
}

func codexDirsHub(t *testing.T) (*settingsStore, *Machine, http.Handler) {
	t.Helper()
	h := newTestDevices(t)
	st := &settingsStore{vals: map[string][]byte{}}
	h.opts.Store = dirsStore{st}
	m := newMachine(h, MachineConfig{ID: "m1", Name: "box", CodexHomes: []string{"~/.codex-config"}})
	h.addEntry(m)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/machines/{mid}/codex-dirs", h.withMachine(h.getCodexDirs))
	mux.HandleFunc("PUT /api/v1/machines/{mid}/codex-dirs/blocked", h.withMachine(h.putCodexDirsBlocked))
	return st, m, mux
}

func codexDirsGet(t *testing.T, mux http.Handler, role string) (int, codexDirsState) {
	t.Helper()
	req := httptest.NewRequest(http.MethodGet, "/api/v1/machines/m1/codex-dirs", nil)
	if role != "" {
		req.Header.Set(assistantwire.RoleHeader, role)
	}
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	var st codexDirsState
	_ = json.Unmarshal(w.Body.Bytes(), &st)
	return w.Code, st
}

// The manager keeps a machine's blocked Codex homes (#24650) and hands them to its node at once; the answer marks the
// blocked homes, never the default one.
func TestBlockCodexDirsHandsThePatternsToTheNode(t *testing.T) {
	st, m, mux := codexDirsHub(t)
	ctx := context.Background()
	f := connectCodexDirsNode(t, m)

	if code, state := codexDirsGet(t, mux, ""); code != http.StatusOK || state.Blocked == nil || len(state.Blocked) != 0 {
		t.Fatalf("GET before = %d %+v, want blocked []", code, state)
	}
	code, out := put(t, mux, "/api/v1/machines/m1/codex-dirs/blocked", `{"blocked":[" ~/multica_workspaces_*/**/codex-home/ ","","~/.codex"]}`)
	if code != http.StatusOK {
		t.Fatalf("PUT = %d %v", code, out)
	}
	want := []string{"~/multica_workspaces_*/**/codex-home", "~/.codex"}
	var kept []string
	_, _ = st.Setting(ctx, codexDirsBlockedKey("m1"), &kept)
	if !slices.Equal(kept, want) {
		t.Fatalf("kept %v, want %v", kept, want)
	}
	last, n := f.lastConfigure()
	if n != 1 || string(last["codex_dirs_blocked"]) != `["~/multica_workspaces_*/**/codex-home","~/.codex"]` {
		t.Fatalf("node.configure calls %d, last %v: want one with the patterns", n, last)
	}
	_, state := codexDirsGet(t, mux, "full")
	if !state.Live || !slices.Equal(state.Blocked, want) {
		t.Fatalf("state %+v", state)
	}
	for _, d := range state.Dirs {
		switch d.Path {
		case codexDefault:
			if !d.Default || d.Blocked {
				t.Fatalf("default home %+v: never blocked", d)
			}
		case codexEphemeral:
			if !d.Blocked || d.BlockedBy != "~/multica_workspaces_*/**/codex-home" {
				t.Fatalf("ephemeral home %+v: want blocked by its pattern", d)
			}
		case codexWork:
			if d.Blocked {
				t.Fatalf("work home %+v blocked", d)
			}
		}
	}
	if !slices.ContainsFunc(state.Dirs, func(d proto.CodexDir) bool { return d.Path == "~/.codex-config" && d.Source == "config" }) {
		t.Fatalf("configured home missing: %+v", state.Dirs)
	}

	// A new connection hands the node the patterns too.
	if err := m.configureNode(ctx, m.peer, nil, true); err != nil {
		t.Fatal(err)
	}
	if last, _ := f.lastConfigure(); string(last["codex_dirs_blocked"]) != `["~/multica_workspaces_*/**/codex-home","~/.codex"]` {
		t.Fatalf("configure on connect: codex_dirs_blocked %s", last["codex_dirs_blocked"])
	}

	// Lifting the last pattern tells the node [] (null would leave it blocking), now and on the next connection.
	if code, out := put(t, mux, "/api/v1/machines/m1/codex-dirs/blocked", `{"blocked":[]}`); code != http.StatusOK {
		t.Fatalf("unblock = %d %v", code, out)
	}
	if last, _ := f.lastConfigure(); string(last["codex_dirs_blocked"]) != `[]` {
		t.Fatalf("unblock told the node %s, want []", last["codex_dirs_blocked"])
	}
	if err := m.configureNode(ctx, m.peer, nil, true); err != nil {
		t.Fatal(err)
	}
	if last, _ := f.lastConfigure(); string(last["codex_dirs_blocked"]) != `[]` {
		t.Fatalf("configure on connect after unblock: %s, want []", last["codex_dirs_blocked"])
	}
}

// Bad patterns and bodies are refused with 400 and change nothing; a device without full credentials may neither read
// nor change the list.
func TestCodexDirsRefusesBadPatternsAndReadOnlyDevices(t *testing.T) {
	st, m, mux := codexDirsHub(t)
	f := connectCodexDirsNode(t, m)
	for _, bad := range []string{`{"blocked":["relative/dir"]}`, `{"blocked":["~/["]}`, `not-json`} {
		if code, _ := put(t, mux, "/api/v1/machines/m1/codex-dirs/blocked", bad); code != http.StatusBadRequest {
			t.Fatalf("PUT %s = %d, want 400", bad, code)
		}
	}
	if code, _ := codexDirsGet(t, mux, "answer"); code != http.StatusForbidden {
		t.Fatalf("answer-only GET = %d, want 403", code)
	}
	req := httptest.NewRequest(http.MethodPut, "/api/v1/machines/m1/codex-dirs/blocked", strings.NewReader(`{"blocked":["~/x/*"]}`))
	req.Header.Set(assistantwire.RoleHeader, "answer")
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("answer-only PUT = %d, want 403", w.Code)
	}
	if _, ok := st.vals[codexDirsBlockedKey("m1")]; ok {
		t.Fatalf("a refused PUT kept patterns: %s", st.vals[codexDirsBlockedKey("m1")])
	}
	if _, n := f.lastConfigure(); n != 0 {
		t.Fatalf("a refused PUT configured the node %d times", n)
	}
}

// While the node is offline the list is the homes the hub's inventory last kept and the configured ones, blocked ones
// marked; a pattern set then reaches the node on its next connection.
func TestCodexDirsOffline(t *testing.T) {
	st, m, mux := codexDirsHub(t)
	ctx := context.Background()
	m.mu.Lock()
	m.info.Home = codexHomeDir
	m.mu.Unlock()
	_ = st.PutSetting(ctx, codexInventoryKey("m1"), proto.CodexConfig{LegacyHome: codexDefault, Homes: []string{codexDefault, codexWork, codexEphemeral}})
	if code, out := put(t, mux, "/api/v1/machines/m1/codex-dirs/blocked", `{"blocked":["~/multica_workspaces_*/**/codex-home"]}`); code != http.StatusOK {
		t.Fatalf("PUT offline = %d %v", code, out)
	}
	_, state := codexDirsGet(t, mux, "")
	if state.Live {
		t.Fatalf("offline state reads live: %+v", state)
	}
	got := map[string]proto.CodexDir{}
	for _, d := range state.Dirs {
		got[d.Path] = d
	}
	if d := got[codexDefault]; !d.Default || d.Blocked {
		t.Fatalf("default home %+v", d)
	}
	if d := got[codexEphemeral]; !d.Blocked || d.Source != "found" {
		t.Fatalf("ephemeral home %+v", d)
	}
	if d := got[codexWork]; d.Blocked || d.Source != "found" {
		t.Fatalf("work home %+v", d)
	}
	f := connectCodexDirsNode(t, m)
	if err := m.configureNode(ctx, m.peer, nil, true); err != nil {
		t.Fatal(err)
	}
	if last, _ := f.lastConfigure(); string(last["codex_dirs_blocked"]) != `["~/multica_workspaces_*/**/codex-home"]` {
		t.Fatalf("configure on connect: %s", last["codex_dirs_blocked"])
	}
}

type failingBlockedCodexStore struct {
	dirsStore
	fail *bool
}

func (s failingBlockedCodexStore) Setting(ctx context.Context, key string, out any) (bool, error) {
	if *s.fail && strings.HasPrefix(key, "codex_dirs_blocked/") {
		return false, errors.New("database away")
	}
	return s.dirsStore.Setting(ctx, key, out)
}

func TestBlockedCodexDirsReadFailureKeepsTheNodesBlocks(t *testing.T) {
	st, m, _ := codexDirsHub(t)
	fail := true
	m.d.opts.Store = failingBlockedCodexStore{dirsStore{st}, &fail}
	f := connectCodexDirsNode(t, m)
	f.mu.Lock()
	f.blocked = []string{"~/.codex-work"}
	f.mu.Unlock()
	ctx := context.Background()
	if err := m.configureNode(ctx, m.peer, nil, true); err != nil {
		t.Fatal(err)
	}
	last, count := f.lastConfigure()
	f.mu.Lock()
	blocked := slices.Clone(f.blocked)
	f.mu.Unlock()
	if string(last["codex_dirs_blocked"]) != "null" || !slices.Equal(blocked, []string{"~/.codex-work"}) {
		t.Fatalf("configureNode on failed read sent codex_dirs_blocked=%s blocked=%v, want null and preserved blocklist", last["codex_dirs_blocked"], blocked)
	}
	m.reconfigureCodexDirs(ctx)
	_, afterReconf := f.lastConfigure()
	f.mu.Lock()
	blocked = slices.Clone(f.blocked)
	f.mu.Unlock()
	if afterReconf != count || !slices.Equal(blocked, []string{"~/.codex-work"}) {
		t.Fatalf("reconfigureCodexDirs on failed read sent %d->%d configures blocked=%v, want no extra configure and preserved blocklist", count, afterReconf, blocked)
	}
	fail = false
	if err := m.configureNode(ctx, m.peer, nil, true); err != nil {
		t.Fatal(err)
	}
	last, _ = f.lastConfigure()
	f.mu.Lock()
	blocked = slices.Clone(f.blocked)
	f.mu.Unlock()
	if string(last["codex_dirs_blocked"]) != "[]" || len(blocked) != 0 {
		t.Fatalf("configureNode on successful empty read sent codex_dirs_blocked=%s blocked=%v, want [] and cleared blocklist", last["codex_dirs_blocked"], blocked)
	}
}
