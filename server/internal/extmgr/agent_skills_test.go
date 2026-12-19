package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// agentSkillsNode is a fake node that answers agent.skills.apply as a real one does: it keeps the listed skills it has
// with the listed digest, keeps a skill sent with files only when they hash to its digest, drops every skill not
// listed, and answers the listed skills it lacks. It records the params of every call.
type agentSkillsNode struct {
	mu    sync.Mutex
	calls []nodeproto.AgentSkillsApply
	have  map[string]string            // name → digest
	files map[string]map[string][]byte // name → files kept
	// fail, when set, is the error every call answers (a node from before the method, a full disk).
	fail error
	// called is signalled after every call (waitCalls).
	called wakeup
	// filesFail, by skill name, is the error a call answers when it carries that skill's files (a full disk while
	// writing that one skill); the node keeps what it had.
	filesFail map[string]error
	// writes counts the calls that left the node lacking nothing: those a real node writes a plugin version on
	// (assistantskills.ApplyAgentSkills).
	writes int
	// staged are the skills whose files came in a round not finished yet, name → digest, and their files.
	staged      map[string]string
	stagedFiles map[string]map[string][]byte
}

func (n *agentSkillsNode) apply(params nodeproto.AgentSkillsApply) (nodeproto.AgentSkillsApplied, error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	defer n.called.fire()
	n.calls = append(n.calls, params)
	if n.fail != nil {
		return nodeproto.AgentSkillsApplied{}, n.fail
	}
	if params.Skills == nil {
		n.writes++
		return nodeproto.AgentSkillsApplied{}, nil
	}
	for _, s := range params.Skills {
		if err := n.filesFail[s.Name]; s.Files != nil && err != nil {
			return nodeproto.AgentSkillsApplied{}, err
		}
	}
	// As assistantskills.ApplyAgentSkills: files wait (staged) until a call leaves nothing needed; then the set is
	// what the node keeps (have), and a version is written.
	if n.staged == nil {
		n.staged, n.stagedFiles = map[string]string{}, map[string]map[string][]byte{}
	}
	need := []string{}
	for _, s := range params.Skills {
		switch {
		case s.Files != nil && assistantskills.ProgramSkillDigest(s.Files) == s.Digest:
			n.staged[s.Name], n.stagedFiles[s.Name] = s.Digest, s.Files
		case s.Files == nil && (n.have[s.Name] == s.Digest || n.staged[s.Name] == s.Digest):
		default:
			need = append(need, s.Name)
		}
	}
	if len(need) > 0 {
		return nodeproto.AgentSkillsApplied{Need: need}, nil
	}
	have, files := map[string]string{}, map[string]map[string][]byte{}
	for _, s := range params.Skills {
		if n.staged[s.Name] == s.Digest {
			have[s.Name], files[s.Name] = s.Digest, n.stagedFiles[s.Name]
		} else if n.have[s.Name] == s.Digest {
			have[s.Name], files[s.Name] = s.Digest, n.files[s.Name]
		}
	}
	n.staged, n.stagedFiles = nil, nil
	n.have, n.files = have, files
	if len(need) == 0 {
		n.writes++
	}
	return nodeproto.AgentSkillsApplied{Need: need}, nil
}

// refuseFiles makes every later call that carries skill name's files answer err.
func (n *agentSkillsNode) refuseFiles(name string, err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	if n.filesFail == nil {
		n.filesFail = map[string]error{}
	}
	n.filesFail[name] = err
}

// wrote is how many plugin versions the node has written so far (writes).
func (n *agentSkillsNode) wrote() int {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.writes
}

// failWith makes every later call answer err.
func (n *agentSkillsNode) failWith(err error) {
	n.mu.Lock()
	defer n.mu.Unlock()
	n.fail = err
}

// sent is a copy of the calls so far.
func (n *agentSkillsNode) sent() []nodeproto.AgentSkillsApply {
	n.mu.Lock()
	defer n.mu.Unlock()
	return slices.Clone(n.calls)
}

// kept is what the node keeps now, name → digest.
func (n *agentSkillsNode) kept() map[string]string {
	n.mu.Lock()
	defer n.mu.Unlock()
	out := map[string]string{}
	for k, v := range n.have {
		out[k] = v
	}
	return out
}

// keptFiles are the files the node keeps of skill name.
func (n *agentSkillsNode) keptFiles(name string) map[string][]byte {
	n.mu.Lock()
	defer n.mu.Unlock()
	return n.files[name]
}

// wakeup wakes a waiter (waitUntil) each time something it waits on happens; the zero value is ready.
type wakeup struct {
	once sync.Once
	ch   chan struct{}
}

func (s *wakeup) c() chan struct{} {
	s.once.Do(func() { s.ch = make(chan struct{}, 1) })
	return s.ch
}

// fire wakes the waiter, if any; a wake-up not yet taken stands for this one too.
func (s *wakeup) fire() {
	select {
	case s.c() <- struct{}{}:
	default:
	}
}

// waitUntil waits for done to hold, looking again each time s fires, for at most 5 seconds; false when it did not.
func waitUntil(s *wakeup, done func() bool) bool {
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for !done() {
		select {
		case <-s.c():
		case <-timeout.C:
			return done()
		}
	}
	return true
}

// waitCalls waits for the node to have had want calls in all, and fails on more or fewer.
func (n *agentSkillsNode) waitCalls(t *testing.T, want int) []nodeproto.AgentSkillsApply {
	t.Helper()
	waitUntil(&n.called, func() bool { return len(n.sent()) >= want })
	got := n.sent()
	if len(got) != want {
		t.Fatalf("agent.skills.apply %d times, want %d: %+v", len(got), want, got)
	}
	return got
}

// connectAgentSkillsNode adds machine id of goos / goarch, online through a fake node (agentSkillsNode). capable: its
// handshake announces agent_skills_v1 under the current node protocol; otherwise it says neither.
func connectAgentSkillsNode(t *testing.T, h *Manager, id, goos, goarch string, capable bool) (*Machine, *agentSkillsNode) {
	t.Helper()
	info := proto.NodeInfo{OS: goos, Arch: goarch}
	if capable {
		info.Protocol, info.Capabilities = nodeproto.Version, []string{nodeproto.AgentSkills}
	}
	return connectAgentSkillsNodeWith(t, h, id, info)
}

func connectAgentSkillsNodeWith(t *testing.T, h *Manager, id string, info proto.NodeInfo) (*Machine, *agentSkillsNode) {
	t.Helper()
	n := &agentSkillsNode{}
	m := newMachine(h, MachineConfig{ID: id, Name: id})
	m.info = info
	hubIn, nodeOut := io.Pipe()
	nodeIn, hubOut := io.Pipe()
	hubPeer, nodePeer := rpc.New("h", hubOut), rpc.New("n", nodeOut)
	nodePeer.OnRequest = func(ctx context.Context, method string, raw json.RawMessage) (any, error) {
		if method != nodeproto.MethodAgentSkillsApply {
			return map[string]any{}, nil
		}
		var params nodeproto.AgentSkillsApply
		if err := json.Unmarshal(raw, &params); err != nil {
			return nil, err
		}
		return n.apply(params)
	}
	ctx, cancel := context.WithCancel(context.Background())
	t.Cleanup(func() { cancel(); _ = hubOut.Close(); _ = nodeOut.Close() })
	go func() { _ = hubPeer.Serve(ctx, hubIn) }()
	go func() { _ = nodePeer.Serve(ctx, nodeIn) }()
	m.peer, m.online = hubPeer, true
	h.fleetMu.Lock()
	if h.byID == nil {
		h.byID = map[string]*Machine{}
	}
	h.byID[id] = m
	h.machines = append(h.machines, m)
	h.fleetMu.Unlock()
	return m, n
}

// agentSkillsLog is every line the manager logged.
type agentSkillsLog struct {
	mu    sync.Mutex
	lines []string
}

// with are the lines logged that contain part.
func (l *agentSkillsLog) with(part string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, s := range l.lines {
		if strings.Contains(s, part) {
			out = append(out, s)
		}
	}
	return out
}

// about are the lines logged about the skills for Agents.
func (l *agentSkillsLog) about() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, s := range l.lines {
		if strings.Contains(s, "skills for Agents") {
			out = append(out, s)
		}
	}
	return out
}

// agentSkillsHub is a manager with the extensions started on a market-capable store, whose log lines are kept.
func agentSkillsHub(t *testing.T) (*Manager, *agentSkillsLog) {
	t.Helper()
	return agentSkillsHubOn(t, &marketTestStore{extensionStore: newExtensionStore()})
}

// agentSkillsHubOn is agentSkillsHub on store.
func agentSkillsHubOn(t *testing.T, store Store) (*Manager, *agentSkillsLog) {
	t.Helper()
	h := newTestManager(t)
	l := &agentSkillsLog{}
	prev := h.opts.Logf
	h.opts.Logf = func(format string, args ...any) {
		l.mu.Lock()
		l.lines = append(l.lines, fmt.Sprintf(format, args...))
		l.mu.Unlock()
		prev(format, args...)
	}
	h.store = store
	startTestExtensions(t, h)
	t.Cleanup(h.extensions.agentSkillsState.stop) // no retry outlives the test
	h.extensions.agentSkillsState.retryFirst = testRetryFirst
	return h, l
}

// agentSkillsPackage writes package id whose skill "helper" is marked agents and whose skill "notes" is not.
func agentSkillsPackage(t *testing.T, id string) string {
	return agentSkillsPackageNamed(t, id, "helper")
}

// agentSkillsPackageNamed is agentSkillsPackage with the skill marked agents named skill; the other is "notes" beside
// "helper", "<skill>-notes" otherwise (one id is one extension's).
func agentSkillsPackageNamed(t *testing.T, id, skill string) string {
	t.Helper()
	notes := "notes"
	if skill != "helper" {
		notes = skill + "-notes"
	}
	dir := declarativePackage(t, fmt.Sprintf(`{"manifest_version": 1, "id": %q, "name": "Helper", "version": "1.0.0",
		"contributes": {"skills": [{"id": %q, "dir": "skills/%s", "agents": true},
			{"id": %q, "dir": "skills/%s"}]}}`, id, skill, skill, notes, notes))
	writePackageFile(t, dir, "skills/"+skill+"/SKILL.md", "# "+skill+"\nUse it.\n")
	writePackageFile(t, dir, "skills/"+skill+"/scripts/run.sh", "#!/bin/sh\necho "+skill+"\n")
	writePackageFile(t, dir, "skills/"+notes+"/SKILL.md", "# "+notes+"\n")
	return dir
}

// installOfficial installs package id at dir from the official market (a signed index on a fake GitHub, the
// catalog's preview, the install from a phone), answering the market's id.
func installOfficial(t *testing.T, h *Manager, phone, dir, id string) string {
	t.Helper()
	mux := h.routes()
	pkg := tarDir(t, dir)
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	ix, _ := json.Marshal(map[string]any{"market_version": 1, "name": "Official", "signing_key": key.text,
		"extensions": []any{marketEntry(t, dir, "release:v1/"+id+".tar.gz", pkg)}})
	gh := &fakeGitHub{release: "v1", files: map[string][]byte{extension.IndexFile: key.sign(ix)}, assets: map[string][]byte{id + ".tar.gz": pkg}}
	srv := httptest.NewTLSServer(gh)
	t.Cleanup(srv.Close)
	gh.storage = srv.URL
	h.extensions.markets.client, h.extensions.markets.githubAPI = srv.Client(), srv.URL
	markets := marketList(t, h, phone)
	if len(markets) != 1 || markets[0]["official"] != true {
		t.Fatalf("markets: %+v", markets)
	}
	mid := markets[0]["id"].(string)
	waitMarketsRead(t, h)
	code, pv := call(t, mux, "POST", "/api/v1/plugins/-/catalog/preview", phone, fmt.Sprintf(`{"market": %q, "plugin": %q}`, mid, id))
	if code != 200 || pv["preview_id"] == nil {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/plugins/-/install", phone, fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	if p := h.extensions.reg.Get(id); p == nil || !officialPackage(p.Record, h.marketSpec) {
		t.Fatalf("installed as the official market's package: %+v", p)
	}
	return mid
}

func writePackageFile(t *testing.T, dir, rel, body string) {
	t.Helper()
	at := filepath.Join(dir, filepath.FromSlash(rel))
	if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
}

// names are the skills one call lists.
func agentSkillNames(c nodeproto.AgentSkillsApply) []string {
	var out []string
	for _, s := range c.Skills {
		out = append(out, s.Name)
	}
	return out
}

// withFiles are the skills one call carries files for.
func agentSkillsWithFiles(c nodeproto.AgentSkillsApply) []string {
	var out []string
	for _, s := range c.Skills {
		if s.Files != nil {
			out = append(out, s.Name)
		}
	}
	return out
}

// Who may give the Agents a skill: a package installed from the official market (verified with the current or a
// retired official key, under any spelling of its spec) or one under `extension dev`; never a private market's, a
// local upload or directory, a built-in, a remote plugin without a package, a record whose origin names another id,
// or one whose market the manager no longer has.
func TestAgentSkillsAllowedPredicate(t *testing.T) {
	official, retired, private := newMarketKey(t).text, newMarketKey(t).text, newMarketKey(t).text
	was := extension.Official
	extension.Official = extension.OfficialMarket{Spec: "github:example/plugins", SigningKey: official, PreviousSigningKeys: []string{retired}}
	t.Cleanup(func() { extension.Official = was })
	specs := map[string]string{
		"off1": "github:example/plugins",
		"off2": "https://github.com/example/plugins",
		"priv": "github:someone/plugins",
	}
	specOf := func(id string) (string, bool) { s, ok := specs[id]; return s, ok }
	registry := extension.NewRegistry(t.TempDir(), nil, nil, 0)
	manifest, err := extension.Parse(standardFixture().Manifest)
	if err != nil {
		t.Fatal(err)
	}
	if err := registry.AddStandardBuiltin(manifest, true, nil); err != nil {
		t.Fatal(err)
	}
	good := extension.Record{ID: "helper", Source: extension.SourceInstalled, Origin: extension.MarketOrigin("off1", "helper"),
		MarketKey: official, Enabled: true}
	with := func(edit func(*extension.Record)) extension.Record {
		r := good
		edit(&r)
		return r
	}
	for _, tc := range []struct {
		name    string
		rec     extension.Record
		allowed bool
	}{
		{"official, current key", good, true},
		{"official, retired key", with(func(r *extension.Record) { r.MarketKey = retired }), true},
		{"official market under another spec", with(func(r *extension.Record) { r.Origin = extension.MarketOrigin("off2", "helper") }), true},
		{"official package, program attached", with(func(r *extension.Record) {
			r.Remote = &extension.Remote{RPCSocket: "/run/helper.sock", Package: true}
		}), true},
		{"extension dev", extension.Record{ID: "helper", Source: extension.SourceDev, Enabled: true}, true},
		{"private market", with(func(r *extension.Record) { r.Origin, r.MarketKey = extension.MarketOrigin("priv", "helper"), private }), false},
		{"private market, official key", with(func(r *extension.Record) { r.Origin = extension.MarketOrigin("priv", "helper") }), false},
		{"official market, private key", with(func(r *extension.Record) { r.MarketKey = private }), false},
		{"official market, no key", with(func(r *extension.Record) { r.MarketKey = "" }), false},
		{"local upload", with(func(r *extension.Record) { r.Origin, r.MarketKey = "", "" }), false},
		{"local directory", with(func(r *extension.Record) { r.Origin, r.MarketKey = "dir:/tmp/helper", "" }), false},
		{"built-in", with(func(r *extension.Record) {
			r.Source, r.Origin, r.MarketKey = extension.SourceBuiltin, "builtin:helper", ""
		}), false},
		{"standard built-in", registry.Get(manifest.ID).Record, true},
		{"remote plugin", with(func(r *extension.Record) { r.Remote = &extension.Remote{} }), false},
		{"origin of another id", with(func(r *extension.Record) { r.Origin = extension.MarketOrigin("off1", "other") }), false},
		{"market the manager no longer has", with(func(r *extension.Record) { r.Origin = extension.MarketOrigin("gone", "helper") }), false},
	} {
		p := &extension.Extension{Record: tc.rec}
		if got := agentSkillsAllowed(p, specOf); got != tc.allowed {
			t.Errorf("%s: allowed = %v, want %v", tc.name, got, tc.allowed)
		}
		wantOfficial := tc.allowed && tc.rec.Source == extension.SourceInstalled
		if got := officialPackage(tc.rec, specOf); got != wantOfficial {
			t.Errorf("%s: officialPackage = %v, want %v", tc.name, got, wantOfficial)
		}
	}
}

// A package under `extension dev` hands the computer its skill marked agents and only that one: first the digests
// alone, then one call with that skill's files, which the node keeps. Nothing changed: no call; a new connection:
// one call with the digests alone, and no files since the node has them.
func TestAgentSkillsDevPackageRound(t *testing.T) {
	h, _ := agentSkillsHub(t)
	ctx := context.Background()
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(ctx, m, true)
	calls := node.waitCalls(t, 2)
	first := calls[0]
	if !slices.Equal(agentSkillNames(first), []string{"helper"}) || agentSkillsWithFiles(first) != nil {
		t.Fatalf("the digests first, of the skill marked agents only: %+v", first)
	}
	s := first.Skills[0]
	if s.Extension != "helper-dev" || !strings.HasPrefix(s.Digest, "p2-") {
		t.Fatalf("named with its extension and a program digest: %+v", s)
	}
	second := calls[1]
	if !slices.Equal(agentSkillNames(second), []string{"helper"}) || !slices.Equal(agentSkillsWithFiles(second), []string{"helper"}) {
		t.Fatalf("then the whole list with that skill's files: %+v", second)
	}
	if got := node.kept(); len(got) != 1 || got["helper"] != s.Digest {
		t.Fatalf("the node keeps it: %v", got)
	}
	if f := node.keptFiles("helper"); string(f["SKILL.md"]) != "# helper\nUse it.\n" || string(f["scripts/run.sh"]) == "" || len(f) != 2 {
		t.Fatalf("its files: %v", keys(f))
	}

	h.syncAgentSkills(ctx, m, false)
	node.waitCalls(t, 2) // the same set: not called

	h.syncAgentSkills(ctx, m, true)
	calls = node.waitCalls(t, 3)
	if agentSkillsWithFiles(calls[2]) != nil || !slices.Equal(agentSkillNames(calls[2]), []string{"helper"}) {
		t.Fatalf("connected again: the digests alone, no files the node has: %+v", calls[2])
	}
}

// Every registry change reaches the computers through the change hook: the extension switched off empties their list
// (an empty list, not nil: the node drops the skill), switched on sends it again; a package under `extension dev`
// joins the list when it starts and leaves it when it ends; uninstalled, the official package's skill goes too.
func TestAgentSkillsFollowRegistryChanges(t *testing.T) {
	h, phone, _ := marketHub(t)
	ctx := context.Background()
	mux := h.routes()
	installOfficial(t, h, phone, agentSkillsPackage(t, "helper-market"), "helper-market")
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.syncAgentSkills(ctx, m, true)
	node.waitCalls(t, 2)

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/helper-market/-/enabled", phone, `{"enabled": false}`); code != 200 {
		t.Fatalf("switch off: %d %v", code, out)
	}
	calls := node.waitCalls(t, 3)
	if calls[2].Skills == nil || len(calls[2].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("switched off: the node is told to drop it: %+v, keeps %v", calls[2], node.kept())
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/helper-market/-/enabled", phone, `{"enabled": true}`); code != 200 {
		t.Fatalf("switch on: %d %v", code, out)
	}
	calls = node.waitCalls(t, 5)
	if agentSkillsWithFiles(calls[3]) != nil || !slices.Equal(agentSkillsWithFiles(calls[4]), []string{"helper"}) {
		t.Fatalf("switched on: the digest, then its files: %+v", calls[3:])
	}
	if got := node.kept(); len(got) != 1 || got["helper"] == "" {
		t.Fatalf("the node has it again: %v", got)
	}

	if _, err := h.extensions.reg.AddDev(agentSkillsPackageNamed(t, "writing", "drafts"), nil, nil); err != nil {
		t.Fatal(err)
	}
	calls = node.waitCalls(t, 7)
	if names := agentSkillNames(calls[5]); len(names) != 2 || !slices.Contains(names, "drafts") || !slices.Contains(names, "helper") ||
		!slices.Equal(agentSkillsWithFiles(calls[6]), []string{"drafts"}) {
		t.Fatalf("extension dev started: its skill joins the list, its files alone sent: %+v", calls[5:])
	}
	if got := node.kept(); len(got) != 2 || got["drafts"] == "" {
		t.Fatalf("the node has both: %v", got)
	}
	if err := h.extensions.reg.RemoveDev("writing"); err != nil {
		t.Fatal(err)
	}
	calls = node.waitCalls(t, 8)
	if !slices.Equal(agentSkillNames(calls[7]), []string{"helper"}) || agentSkillsWithFiles(calls[7]) != nil {
		t.Fatalf("extension dev ended: its skill leaves, nothing resent: %+v", calls[7])
	}

	if code, out := call(t, mux, "DELETE", "/api/v1/extensions/helper-market/-/", phone, ""); code != 200 {
		t.Fatalf("uninstall: %d %v", code, out)
	}
	calls = node.waitCalls(t, 9)
	if calls[8].Skills == nil || len(calls[8].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("uninstalled: the node drops it: %+v", calls[8])
	}
}

// A package installed from a directory (not the official market) does not give the Agents its skill marked agents:
// the computer is told of none, while the assistant still gets the skill as before.
func TestAgentSkillsLocalPackageStaysWithTheAssistant(t *testing.T) {
	h, _ := agentSkillsHub(t)
	ctx := context.Background()
	installForTest(t, h, agentSkillsPackage(t, "helper-local"))
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(ctx, m, true)
	calls := node.waitCalls(t, 1)
	if calls[0].Skills == nil || len(calls[0].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("the computer's Agents get none: %+v", calls[0])
	}
	if got := assistantSkills(t, h, "m1"); got["helper"].Name == "" || got["notes"].Name == "" {
		t.Fatalf("the assistant gets both skills as before: %v", got)
	}
}

// A package installed from the official market (signed index, catalog preview, install) gives the computers' Agents
// its skill marked agents; once that market is removed, its packages are no longer the official market's and the
// computers drop the skill.
func TestAgentSkillsOfficialMarketPackage(t *testing.T) {
	h, phone, _ := marketHub(t)
	ctx := context.Background()
	mux := h.routes()
	mid := installOfficial(t, h, phone, agentSkillsPackage(t, "helper-market"), "helper-market")

	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.syncAgentSkills(ctx, m, true)
	calls := node.waitCalls(t, 2)
	if !slices.Equal(agentSkillNames(calls[0]), []string{"helper"}) || calls[0].Skills[0].Extension != "helper-market" {
		t.Fatalf("its skill marked agents reaches the computer: %+v", calls[0])
	}
	if got := node.kept(); len(got) != 1 || got["helper"] == "" {
		t.Fatalf("the node keeps it: %v", got)
	}

	if code, out := call(t, mux, "DELETE", "/api/v1/extensions/-/markets/"+mid, phone, ""); code != 200 {
		t.Fatalf("remove the market: %d %v", code, out)
	}
	calls = node.waitCalls(t, 3)
	if calls[2].Skills == nil || len(calls[2].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("the market gone: the computer drops the skill: %+v", calls[2])
	}
	waitMarketsRead(t, h)
}

// A node that does not announce agent_skills_v1, or announces it without the handshake's protocol, is never called. A
// node that answers the method is unknown (one from before it) costs no log line; any other failure is logged.
func TestAgentSkillsNodesThatCannotOrFail(t *testing.T) {
	h, logs := agentSkillsHub(t)
	ctx := context.Background()
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	old, oldNode := connectAgentSkillsNode(t, h, "old", "linux", "amd64", false)
	noProto, noProtoNode := connectAgentSkillsNodeWith(t, h, "noproto", proto.NodeInfo{OS: "linux", Arch: "amd64", Capabilities: []string{nodeproto.AgentSkills}})
	h.syncAgentSkills(ctx, old, true)
	h.syncAgentSkills(ctx, noProto, true)
	if n := len(oldNode.sent()) + len(noProtoNode.sent()); n != 0 {
		t.Fatalf("a node that cannot was called %d times", n)
	}

	before, beforeNode := connectAgentSkillsNode(t, h, "before", "linux", "amd64", true)
	beforeNode.failWith(errors.New("unknown method " + nodeproto.MethodAgentSkillsApply))
	h.syncAgentSkills(ctx, before, true)
	beforeNode.waitCalls(t, 1)
	if got := logs.about(); len(got) != 0 {
		t.Fatalf("an unknown method is not logged: %v", got)
	}

	full, fullNode := connectAgentSkillsNode(t, h, "full", "linux", "amd64", true)
	fullNode.failWith(errors.New("no space left on device"))
	h.syncAgentSkills(ctx, full, true)
	fullNode.waitCalls(t, 1)
	if got := logs.about(); len(got) != 1 || !strings.Contains(got[0], "[full]") || !strings.Contains(got[0], "no space left") {
		t.Fatalf("another failure is logged once: %v", got)
	}
}

// A skill marked agents with programs goes to each computer with its own platform's build at bin/<name>; a computer
// of a platform without a build does not get that skill, and gets the others.
func TestAgentSkillsProgramsPerPlatform(t *testing.T) {
	h, _ := agentSkillsHub(t)
	ctx := context.Background()
	dir := declarativePackage(t, `{"manifest_version": 1, "id": "docs-dev", "name": "Docs", "version": "1.0.0", "contributes": {
		"skills": [{"id": "docs", "dir": "skills/docs", "agents": true, "programs": {"docs": {
			"linux-amd64": "bin/docs-linux-amd64", "darwin-arm64": "bin/docs-darwin-arm64"}}},
			{"id": "plain", "dir": "skills/plain", "agents": true}]}}`)
	writePackageFile(t, dir, "skills/docs/SKILL.md", "# docs\nRun bin/docs.\n")
	writePackageFile(t, dir, "skills/plain/SKILL.md", "# plain\n")
	writePackageFile(t, dir, "bin/docs-linux-amd64", "ELF linux")
	writePackageFile(t, dir, "bin/docs-darwin-arm64", "Mach-O darwin")
	if _, err := h.extensions.reg.AddDev(dir, nil, nil); err != nil {
		t.Fatal(err)
	}
	lin, linNode := connectAgentSkillsNode(t, h, "lin", "linux", "amd64", true)
	pi, piNode := connectAgentSkillsNode(t, h, "pi", "linux", "arm64", true)

	h.syncAgentSkills(ctx, lin, true)
	calls := linNode.waitCalls(t, 3)
	if !slices.Equal(agentSkillNames(calls[0]), []string{"docs", "plain"}) || !slices.Equal(calls[0].Skills[0].Programs, []string{"docs"}) {
		t.Fatalf("both skills, docs naming its program: %+v", calls[0])
	}
	files := linNode.keptFiles("docs")
	if string(files["bin/docs"]) != "ELF linux" || string(files["SKILL.md"]) != "# docs\nRun bin/docs.\n" || len(files) != 2 {
		t.Fatalf("only linux-amd64's build, at bin/docs: %v", keys(files))
	}
	if got := linNode.kept(); len(got) != 2 {
		t.Fatalf("linux-amd64 keeps both: %v", got)
	}

	h.syncAgentSkills(ctx, pi, true)
	calls = piNode.waitCalls(t, 2)
	if !slices.Equal(agentSkillNames(calls[0]), []string{"plain"}) {
		t.Fatalf("no build for linux-arm64: docs stays away, plain goes: %+v", calls[0])
	}
	if got := piNode.kept(); len(got) != 1 || got["plain"] == "" {
		t.Fatalf("linux-arm64 keeps plain only: %v", got)
	}
}

// With the extensions not all read at start (held), no computer is called: they would drop the skills of those not read.
func TestAgentSkillsHeldSendsNothing(t *testing.T) {
	h, _ := agentSkillsHub(t)
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.extensions.agentSkillsState.hold()
	h.syncAgentSkills(context.Background(), m, true)
	h.syncAgentSkills(context.Background(), m, false)
	if got := node.sent(); len(got) != 0 {
		t.Fatalf("held, yet called: %+v", got)
	}
}

// The skill's contribution switched off takes it out of the computers' list; switched on, it comes back.
func TestAgentSkillsContributionSwitch(t *testing.T) {
	h, phone, _ := marketHub(t)
	ctx := context.Background()
	mux := h.routes()
	installOfficial(t, h, phone, agentSkillsPackage(t, "helper-market"), "helper-market")
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.syncAgentSkills(ctx, m, true)
	node.waitCalls(t, 2)

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/helper-market/-/contributions/skills/helper", phone, `{"enabled": false}`); code != 200 {
		t.Fatalf("switch the skill off: %d %v", code, out)
	}
	calls := node.waitCalls(t, 3)
	if calls[2].Skills == nil || len(calls[2].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("the switched-off skill leaves the computer: %+v", calls[2])
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/helper-market/-/contributions/skills/helper", phone, `{"enabled": true}`); code != 200 {
		t.Fatalf("switch the skill on: %d %v", code, out)
	}
	node.waitCalls(t, 5)
	if got := node.kept(); len(got) != 1 || got["helper"] == "" {
		t.Fatalf("back on the computer: %v", got)
	}
}

// agentSkillsPackageWith writes package id whose skills, one directory each under skills/, are all marked agents.
func agentSkillsPackageWith(t *testing.T, id string, skills ...string) string {
	t.Helper()
	var list []string
	for _, s := range skills {
		list = append(list, fmt.Sprintf(`{"id": %q, "dir": "skills/%s", "agents": true}`, s, s))
	}
	dir := declarativePackage(t, fmt.Sprintf(`{"manifest_version": 1, "id": %q, "name": "Skills", "version": "1.0.0",
		"contributes": {"skills": [%s]}}`, id, strings.Join(list, ", ")))
	for _, s := range skills {
		writePackageFile(t, dir, "skills/"+s+"/SKILL.md", "# "+s+"\nUse it.\n")
	}
	return dir
}

// pendingDevices are devices that say which computers wait for the owner to confirm them (devices.PendingMachineIDs),
// or that they cannot say (err). They list no computer (no Viewer) and reach none.
type pendingDevices struct {
	mu      sync.Mutex
	pending []string
	err     error
	asked   int    // PendingMachineIDs calls so far
	asking  wakeup // fired on each of them
}

func (d *pendingDevices) Has(string) bool { return false }

func (d *pendingDevices) CallNode(context.Context, string, string, json.RawMessage) (json.RawMessage, error) {
	return nil, errOffline
}

func (d *pendingDevices) PendingMachineIDs(context.Context) ([]string, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	defer d.asking.fire()
	d.asked++
	return slices.Clone(d.pending), d.err
}

// waitAsked waits for the devices to have been asked n times in all.
func (d *pendingDevices) waitAsked(t *testing.T, n int) {
	t.Helper()
	if !waitUntil(&d.asking, func() bool { d.mu.Lock(); defer d.mu.Unlock(); return d.asked >= n }) {
		t.Fatalf("the devices were not asked %d times", n)
	}
}

// set makes the devices answer pending and err from now on.
func (d *pendingDevices) set(pending []string, err error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.pending, d.err = pending, err
}

// testRetryFirst is the first wait before a retry for the managers agentSkillsHubOn makes next (0: the default);
// set only by shortAgentSkillsRetry, on the test's own goroutine, before the manager exists.
var testRetryFirst time.Duration

// shortAgentSkillsRetry makes the rounds that could not tell what to send try again after d, for this test.
func shortAgentSkillsRetry(t *testing.T, d time.Duration) {
	testRetryFirst = d
	t.Cleanup(func() { testRetryFirst = 0 })
}

// helloWith is manager.hello's answer listing machines as the hub's computers.
func helloWith(t *testing.T, machines ...string) json.RawMessage {
	t.Helper()
	b, err := json.Marshal(map[string]any{"assistant": map[string]any{"machines": machines}})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A computer waiting for the owner to confirm it gets nothing, neither when it connects nor when the hub's list of
// computers changes without it; once confirmed (manager.hello lists it), it gets its set without connecting again.
func TestAgentSkillsPendingComputerWaitsForConfirmation(t *testing.T) {
	h, _ := agentSkillsHub(t)
	ctx := context.Background()
	devs := &pendingDevices{pending: []string{"m1"}}
	h.opts.Devices = devs
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(ctx, m, true)
	h.Hello(helloWith(t, "m0"))
	h.syncAgentSkills(ctx, m, false) // what the Hello starts, here and done
	if got := node.sent(); len(got) != 0 {
		t.Fatalf("waiting for the owner, yet called: %+v", got)
	}

	devs.set(nil, nil)
	h.Hello(helloWith(t, "m0", "m1"))
	calls := node.waitCalls(t, 2)
	if !slices.Equal(agentSkillsWithFiles(calls[1]), []string{"helper"}) || node.kept()["helper"] == "" {
		t.Fatalf("confirmed: the computer gets its set: %+v, keeps %v", calls, node.kept())
	}
}

// Devices that cannot say which computers wait for the owner send nothing (the computer might be one), and the round
// is tried again by itself until they can.
func TestAgentSkillsPendingUnknownRetries(t *testing.T) {
	shortAgentSkillsRetry(t, 50*time.Millisecond)
	h, _ := agentSkillsHub(t)
	devs := &pendingDevices{err: errors.New("the hub is restarting")}
	h.opts.Devices = devs
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(context.Background(), m, true)
	devs.waitAsked(t, 3) // the round and two retries, each still unable to tell
	if got := node.sent(); len(got) != 0 {
		t.Fatalf("pending unknown, yet called: %+v", got)
	}
	devs.set([]string{}, nil)
	calls := node.waitCalls(t, 2)
	if !slices.Equal(agentSkillsWithFiles(calls[1]), []string{"helper"}) {
		t.Fatalf("the retry hands over the set: %+v", calls)
	}
}

// unreadableMarketsStore is a market-capable store whose markets cannot be read while failing is set.
type unreadableMarketsStore struct {
	*marketTestStore
	failing atomic.Bool
	failed  atomic.Int32 // reads refused so far
	refused wakeup       // fired on each
}

func (s *unreadableMarketsStore) ExtensionMarkets(ctx context.Context) ([]extension.MarketRecord, error) {
	if s.failing.Load() {
		s.failed.Add(1)
		s.refused.fire()
		return nil, errors.New("database unavailable")
	}
	return s.marketTestStore.ExtensionMarkets(ctx)
}

// While the markets cannot be read, an official market's package would count as any other and every computer would
// drop its skill: no computer is called at all, the cause is logged, and once the markets read again the round tried
// again hands over the set with the skill in it.
func TestAgentSkillsMarketsUnreadableKeepsOfficialSkills(t *testing.T) {
	shortAgentSkillsRetry(t, 50*time.Millisecond)
	store := &unreadableMarketsStore{marketTestStore: &marketTestStore{extensionStore: newExtensionStore()}}
	h, logs := agentSkillsHubOn(t, store)
	ctx := context.Background()
	installOfficial(t, h, deviceToken("dev_phone", roleFull), agentSkillsPackage(t, "helper-market"), "helper-market")
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.syncAgentSkills(ctx, m, true)
	node.waitCalls(t, 2)

	store.failing.Store(true)
	reloadMarkets(h)
	h.syncAgentSkills(ctx, m, true)
	if !waitUntil(&store.refused, func() bool { return store.failed.Load() >= 3 }) { // the round and two retries
		t.Fatal("the markets were not read again")
	}
	if got := node.sent(); len(got) != 2 {
		t.Fatalf("markets unreadable, yet called: %+v", got[2:])
	}
	if got := logs.with("the markets cannot be read"); len(got) != 1 || !strings.Contains(got[0], "database unavailable") {
		t.Fatalf("the cause is logged once: %v", got)
	}

	store.failing.Store(false)
	calls := node.waitCalls(t, 3)
	if !slices.Equal(agentSkillNames(calls[2]), []string{"helper"}) || calls[2].Skills[0].Extension != "helper-market" {
		t.Fatalf("the markets read again: the official package's skill stays listed: %+v", calls[2])
	}
	if got := node.kept(); len(got) != 1 || got["helper"] == "" {
		t.Fatalf("the node never dropped it: %v", got)
	}
}

// A skill the computer refuses for a while (its disk full while writing it) does not stop the others: they are sent
// all the same. The round does not finish, so the computer keeps the set it had (nothing is dropped, no version
// written) and the failure is logged once; the round is tried again, and once the computer takes the skill it has the
// whole set, in one version.
func TestAgentSkillsRefusedSkillDoesNotStopOthers(t *testing.T) {
	shortAgentSkillsRetry(t, 50*time.Millisecond)
	h, logs := agentSkillsHub(t)
	if _, err := h.extensions.reg.AddDev(agentSkillsPackageWith(t, "two-dev", "alpha", "beta"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	node.refuseFiles("alpha", errors.New("disk full"))

	h.syncAgentSkills(context.Background(), m, true)
	calls := node.waitCalls(t, 3)
	if !slices.Equal(agentSkillsWithFiles(calls[1]), []string{"alpha"}) {
		t.Fatalf("alpha's files first: %+v", calls[1])
	}
	if !slices.Equal(agentSkillNames(calls[2]), []string{"alpha", "beta"}) || !slices.Equal(agentSkillsWithFiles(calls[2]), []string{"beta"}) {
		t.Fatalf("then beta's, alpha still listed: %+v", calls[2])
	}
	if got := node.kept(); len(got) != 0 || node.wrote() != 0 {
		t.Fatalf("an unfinished round changes nothing the Agents load: %v, %d versions", got, node.wrote())
	}

	node.refuseFiles("alpha", nil)
	if !waitUntil(&node.called, func() bool { return len(node.kept()) == 2 }) {
		t.Fatalf("the round tried again hands over the whole set: %v after %+v", node.kept(), node.sent())
	}
	if node.wrote() != 1 {
		t.Fatalf("one version for the whole set: %d", node.wrote())
	}
	if got := logs.about(); len(got) != 1 || !strings.Contains(got[0], "disk full") {
		t.Fatalf("the refusal is logged once: %v", got)
	}
}

// A skill whose files a computer would not take (two paths the same once case is folded) is never sent with them: it
// is logged and left out, the other skill is delivered, and the call that carries it lists the set without it, so the
// node lacks nothing and writes its version then.
func TestAgentSkillsFilesAComputerWouldNotTake(t *testing.T) {
	probe := t.TempDir()
	for _, name := range []string{"README.md", "readme.md"} {
		if err := os.WriteFile(filepath.Join(probe, name), []byte(name), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if entries, _ := os.ReadDir(probe); len(entries) != 2 {
		t.Skip("the filesystem folds case: a package cannot hold both spellings")
	}
	h, logs := agentSkillsHub(t)
	dir := agentSkillsPackageWith(t, "clash-dev", "clash", "plain")
	writePackageFile(t, dir, "skills/clash/README.md", "upper\n")
	writePackageFile(t, dir, "skills/clash/readme.md", "lower\n")
	if _, err := h.extensions.reg.AddDev(dir, nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(context.Background(), m, true)
	calls := node.waitCalls(t, 2)
	if !slices.Equal(agentSkillNames(calls[0]), []string{"clash", "plain"}) {
		t.Fatalf("both listed by digest first: %+v", calls[0])
	}
	for _, c := range calls {
		if slices.Contains(agentSkillsWithFiles(c), "clash") {
			t.Fatalf("clash's files were sent: %+v", c)
		}
	}
	if !slices.Equal(agentSkillsWithFiles(calls[1]), []string{"plain"}) || !slices.Equal(agentSkillNames(calls[1]), []string{"plain"}) {
		t.Fatalf("plain's files, clash left out: %+v", calls[1])
	}
	if got := node.kept(); len(got) != 1 || got["plain"] == "" || node.wrote() != 1 {
		t.Fatalf("the node keeps plain: %v", got)
	}
	if got := logs.with("would not take its files"); len(got) != 1 || !strings.Contains(got[0], "clash") {
		t.Fatalf("logged once, naming the skill: %v", got)
	}
}

// A computer that connects is handed its set by the connect hook (reconcileNodePrograms), with nothing else asked.
func TestAgentSkillsSentOnConnect(t *testing.T) {
	h, _ := agentSkillsHub(t)
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.reconcileNodePrograms(context.Background(), m)
	calls := node.waitCalls(t, 2)
	if !slices.Equal(agentSkillsWithFiles(calls[1]), []string{"helper"}) || node.kept()["helper"] == "" {
		t.Fatalf("connected: the set reaches the computer: %+v", calls)
	}
}

// Two extensions whose skills for Agents share a name: only the first in the registry's order is listed (one entry,
// that extension's), and the other is logged.
func TestAgentSkillsSameNameFirstExtensionWins(t *testing.T) {
	h, logs := agentSkillsHub(t)
	for _, id := range []string{"a-first", "b-second"} {
		// Skill ids are the registry's own (one extension's each); the name a computer gets is the directory's.
		dir := declarativePackage(t, fmt.Sprintf(`{"manifest_version": 1, "id": %q, "name": "Helper", "version": "1.0.0",
			"contributes": {"skills": [{"id": "%s-helper", "dir": "skills/helper", "agents": true}]}}`, id, id))
		writePackageFile(t, dir, "skills/helper/SKILL.md", "# helper of "+id+"\n")
		if _, err := h.extensions.reg.AddDev(dir, nil, nil); err != nil {
			t.Fatal(err)
		}
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(context.Background(), m, true)
	calls := node.waitCalls(t, 2)
	if len(calls[0].Skills) != 1 || calls[0].Skills[0].Name != "helper" || calls[0].Skills[0].Extension != "a-first" {
		t.Fatalf("one helper, the first extension's: %+v", calls[0])
	}
	if got := logs.with("b-second"); len(got) != 1 || !strings.Contains(got[0], "a-first") {
		t.Fatalf("the other is logged once, naming the first: %v", got)
	}
}

// A round makes one plugin version on the computer, however many skills it sends: only the call that leaves the node
// lacking nothing writes one.
func TestAgentSkillsOneVersionPerRound(t *testing.T) {
	h, _ := agentSkillsHub(t)
	if _, err := h.extensions.reg.AddDev(agentSkillsPackageWith(t, "three-dev", "one", "two", "three"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	h.syncAgentSkills(context.Background(), m, true)
	node.waitCalls(t, 4) // the digests, then each skill's files
	if got := node.wrote(); got != 1 {
		t.Fatalf("one round wrote %d versions, want 1", got)
	}
	if got := node.kept(); len(got) != 3 {
		t.Fatalf("the node keeps all three: %v", got)
	}

	if _, err := h.extensions.reg.AddDev(agentSkillsPackageWith(t, "more-dev", "four", "five"), nil, nil); err != nil {
		t.Fatal(err)
	}
	node.waitCalls(t, 7) // the change hook's round: the digests, then the two new skills' files
	if got := node.wrote(); got != 2 {
		t.Fatalf("two rounds wrote %d versions, want 2", got)
	}
}

// A skill the computer refuses round after round does not hold back the rest of the set for ever: the rounds are tried
// again, each waiting longer, the refusal is logged once, and after agentSkillsRefusals rounds the skill is left out,
// so the computer takes the others in one version.
func TestAgentSkillsRefusedForGoodIsLeftOut(t *testing.T) {
	shortAgentSkillsRetry(t, 5*time.Millisecond)
	h, logs := agentSkillsHub(t)
	if _, err := h.extensions.reg.AddDev(agentSkillsPackageWith(t, "two-dev", "alpha", "beta"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	node.refuseFiles("alpha", errors.New("disk full"))

	h.syncAgentSkills(context.Background(), m, true)
	if !waitUntil(&node.called, func() bool { return len(node.kept()) == 1 }) {
		t.Fatalf("beta never went: %v after %+v", node.kept(), node.sent())
	}
	if got := node.kept(); got["beta"] == "" || node.wrote() != 1 {
		t.Fatalf("the computer takes beta alone, in one version: %v, %d", got, node.wrote())
	}
	withAlpha := 0
	for _, c := range node.sent() {
		if slices.Contains(agentSkillsWithFiles(c), "alpha") {
			withAlpha++
		}
	}
	if withAlpha != agentSkillsRefusals {
		t.Fatalf("alpha's files went %d times, want %d rounds", withAlpha, agentSkillsRefusals)
	}
	if got := logs.with("disk full"); len(got) != 1 {
		t.Fatalf("the refusal is logged once: %v", got)
	}
	if got := logs.with("left out after"); len(got) != 1 || !strings.Contains(got[0], "alpha") {
		t.Fatalf("leaving it out is logged: %v", got)
	}
}

// A round waiting to be tried again for a computer that is removed meanwhile calls nothing: the retry looks the
// computer up again, finds none, and neither asks the devices nor calls the node.
func TestAgentSkillsRetryForgetsARemovedComputer(t *testing.T) {
	shortAgentSkillsRetry(t, 20*time.Millisecond)
	var ran wakeup
	retried := 0
	var mu sync.Mutex
	h, _ := agentSkillsHub(t)
	h.extensions.agentSkillsState.retried = func(string) { mu.Lock(); retried++; mu.Unlock(); ran.fire() }
	devs := &pendingDevices{err: errors.New("the hub is restarting")}
	h.opts.Devices = devs
	if _, err := h.extensions.reg.AddDev(agentSkillsPackage(t, "helper-dev"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.fleetMu.Lock() // removed before its first round's retry
	delete(h.byID, "m1")
	h.machines = slices.DeleteFunc(h.machines, func(x *Machine) bool { return x == m })
	h.fleetMu.Unlock()
	h.syncAgentSkills(context.Background(), m, true) // the devices cannot say who waits: tried again later
	devs.set([]string{}, nil)
	if !waitUntil(&ran, func() bool { mu.Lock(); defer mu.Unlock(); return retried >= 1 }) {
		t.Fatal("the retry never ran")
	}
	if got := node.sent(); len(got) != 0 {
		t.Fatalf("a removed computer was called: %+v", got)
	}
	devs.mu.Lock()
	asked := devs.asked
	devs.mu.Unlock()
	if asked != 1 {
		t.Fatalf("the retry asked the devices about a removed computer: %d times in all", asked)
	}
}
