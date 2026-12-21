package extmgr

import (
	"bufio"
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/egress"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/extension/sandbox"
	"github.com/nwverse/persona/server/internal/extwire"
)

// The program a sandboxed test package carries (a sandbox sees its package only): testdata/sandboxprogram, built once
// per test run. The test binary itself, built with -race, is larger than a package may be (extension.PackageMost).
var sandboxProgramBuild struct {
	once sync.Once
	dir  string
	bin  []byte
	err  error
}

// sandboxProgram is testdata/sandboxprogram built for this machine; PERSONA_TEST_PLUGIN says which of its programs runs.
func sandboxProgram(t *testing.T) []byte {
	t.Helper()
	b := &sandboxProgramBuild
	b.once.Do(func() {
		if b.dir, b.err = os.MkdirTemp("", "extmgr-sandboxprogram-"); b.err != nil {
			return
		}
		out := filepath.Join(b.dir, "sandboxprogram")
		ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
		defer cancel()
		build := exec.CommandContext(ctx, "go", "build", "-o", out, "./testdata/sandboxprogram")
		build.Env = append(os.Environ(), "GOWORK=off", "GOPROXY=off")
		if output, err := build.CombinedOutput(); err != nil {
			b.err = fmt.Errorf("%v: %s", err, output)
			return
		}
		b.bin, b.err = os.ReadFile(out)
	})
	if b.err != nil {
		t.Fatalf("building testdata/sandboxprogram: %v", b.err)
	}
	return b.bin
}

// removeSandboxProgram removes what sandboxProgram built (TestMain, once the tests ran).
func removeSandboxProgram() {
	if dir := sandboxProgramBuild.dir; dir != "" {
		_ = os.RemoveAll(dir)
	}
}

// boxedPackage is a package with the boxed program of sandboxProgram in it (a sandbox sees its package only).
func boxedPackage(t *testing.T) string {
	return boxedPackageWith(t, `"hub": ["kb.read"], "network": ["allowed.example.org"]`)
}

// boxedPackageWith is boxedPackage with these permissions (the inside of the manifest's "permissions").
func boxedPackageWith(t *testing.T, permissions string) string {
	dir := t.TempDir()
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bin", "self"), sandboxProgram(t), 0o755)
	_ = os.WriteFile(filepath.Join(dir, "bin", "boxed"), []byte("#!/bin/sh\nPERSONA_TEST_PLUGIN=boxed exec \"$(dirname \"$0\")/self\" \"$@\"\n"), 0o755)
	manifest := fmt.Sprintf(`{"manifest_version": 1, "id": "boxed", "name": "Boxed", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {%q: "bin/boxed"}, "http": true, "resources": {"memory_mb": 256}},
		"activation_events": ["on_startup"], "contributes": {"api": [{"id": "x", "prefix": "boxedx"}]},
		"permissions": {%s}}`, runtime.GOOS+"-"+runtime.GOARCH, permissions)
	_ = os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644)
	return dir
}

// An extension installed from a directory runs in a sandbox by default: the hub's API through the proxy under
// egress.HubHost, nothing else but its permissions.network; the owner can switch it off and back to the default, and
// the choice goes with the extension.
func TestExtensionSandbox(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the sandbox for real is Linux's here")
	}
	if sup := sandbox.Probe(); !sup.Available() {
		t.Skip("no sandbox here: " + sup.Why)
	}
	h, store := extensionTestHub(t)
	h.extensions.sandboxes.noDefault = false
	mux := h.routes()
	// The hub's own listener, which egress.HubHost stands for: it asks the manager whose an extension's token is and
	// whether it opens the route (extensions.authorize), as the hub does.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		tok := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		a := h.authorize(extwire.Authorize{Hash: hashToken(tok), Pattern: "GET /api/v1/kb-search", Method: r.Method, Path: r.URL.Path})
		switch {
		case a.Extension == "":
			w.WriteHeader(http.StatusUnauthorized)
		case !a.OK:
			w.WriteHeader(http.StatusForbidden)
		default:
			w.WriteHeader(http.StatusOK)
		}
	}))
	defer srv.Close()
	h.cfg.Listen = strings.TrimPrefix(srv.URL, "http://")
	master := h.cfg.Token

	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	code, d := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"]))
	if code != 200 {
		t.Fatalf("install: %d %v", code, d)
	}
	sb, _ := d["sandbox"].(map[string]any)
	if sb["enabled"] != true || sb["default"] != true || sb["active"] != true || sb["chosen"] != false {
		t.Fatalf("a directory's extension is sandboxed by default: %v", d["sandbox"])
	}
	probe := func() map[string]any {
		var out map[string]any
		waitLong(t, "the extension answering", func() bool {
			hp := h.extensions.get("boxed")
			if hp == nil || hp.proc == nil || !hp.proc.Ready() {
				return false
			}
			var code int
			code, out = call(t, mux, "GET", "/api/v1/extensions/boxed/probe", master, "")
			return code == 200 && out["hub"] != nil
		})
		return out
	}
	got := probe()
	data := h.extensions.reg.DataDir("boxed")
	if got["hub_url"] != "http://"+egress.HubHost || got["init_url"] != "http://"+egress.HubHost {
		t.Fatalf("the hub's API through the proxy: %v", got)
	}
	if hub, _ := got["hub"].(string); hub == "error" || hub == "502" || hub == "401" || hub == "403" || hub == "407" {
		t.Fatalf("the hub's API from the sandbox (its token, through the proxy): %v", got)
	}
	if got["denied"] != "403" || got["dial"] != false || got["home"] != data ||
		got["proxy"] != "http://127.0.0.1:3128" {
		t.Fatalf("inside the sandbox: %v", got)
	}
	if !strings.HasPrefix(h.extensions.get("boxed").socket, filepath.Join(h.extensions.root, "run", "boxed")) {
		t.Fatalf("its HTTP socket is in its run directory: %s", h.extensions.get("boxed").socket)
	}
	if st := h.extensions.sandboxes.proxyIfStarted().Stats("boxed"); st.Allowed < 1 || st.Denied < 1 {
		t.Fatalf("proxy counts %+v", st)
	}

	// Off: it runs as before sandboxes, outside and not pointed at the proxy. The switch is a request: the program it
	// restarts outlives it.
	code, d = callCanceled(t, mux, "PUT", "/api/v1/extensions/boxed/-/sandbox", master, `{"enabled": false}`)
	if sb, _ := d["sandbox"].(map[string]any); code != 200 || sb["enabled"] != false || sb["chosen"] != true {
		t.Fatalf("off: %d %v", code, d)
	}
	got = probe()
	if got["proxy"] != "" || got["hub_url"] == "http://"+egress.HubHost || got["home"] == data {
		t.Fatalf("outside the sandbox: %v", got)
	}
	// Only the hub's machine (or the admin UI) changes it.
	req := httptest.NewRequest("PUT", "/api/v1/extensions/boxed/-/sandbox", strings.NewReader(`{"enabled": true}`))
	req.RemoteAddr = "192.0.2.50:4000"
	req.Header.Set("Authorization", "Bearer "+master)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, req)
	if w.Code != http.StatusForbidden {
		t.Fatalf("from elsewhere: %d %s", w.Code, w.Body)
	}
	// Back to the default: on again.
	code, d = call(t, mux, "PUT", "/api/v1/extensions/boxed/-/sandbox", master, `{"enabled": null}`)
	if sb, _ := d["sandbox"].(map[string]any); code != 200 || sb["enabled"] != true || sb["chosen"] != false {
		t.Fatalf("default: %d %v", code, d)
	}
	if got = probe(); got["proxy"] != "http://127.0.0.1:3128" {
		t.Fatalf("back in the sandbox: %v", got)
	}

	// Removed: the choice goes too.
	if code, out := call(t, mux, "PUT", "/api/v1/extensions/boxed/-/sandbox", master, `{"enabled": false}`); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	if code, out := call(t, mux, "DELETE", "/api/v1/extensions/boxed/-/", master, ""); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	var s sandboxSettings
	if _, err := store.Setting(context.Background(), extensionSandboxKey, &s); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.On["boxed"]; ok {
		t.Fatalf("an uninstalled extension's choice stays: %+v", s)
	}
	if _, err := os.Stat(filepath.Join(h.extensions.root, "run", "boxed")); !os.IsNotExist(err) {
		t.Fatalf("an uninstalled extension's run directory stays: %v", err)
	}
}

// An agent runtime in a sandbox (permissions.agent_runtimes, #5413) reaches this machine's node through its own
// socket, which leads to the node's runtime.sock and nowhere else: the node's own path stays out of sight, a node
// that made its socket anew is still reached, and an extension without the permission has no such socket.
func TestExtensionSandboxAgentRuntime(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the sandbox for real is Linux's here")
	}
	if sup := sandbox.Probe(); !sup.Available() {
		t.Skip("no sandbox here: " + sup.Why)
	}
	// The node: answers each line with "node <n>", n its listener's (so a socket made anew shows).
	nodeSock := filepath.Join(t.TempDir(), "runtime.sock")
	listen := func(n int) net.Listener {
		_ = os.Remove(nodeSock)
		ln, err := net.Listen("unix", nodeSock)
		if err != nil {
			t.Fatal(err)
		}
		go func() {
			for {
				c, err := ln.Accept()
				if err != nil {
					return
				}
				go func() {
					defer c.Close()
					if _, err := bufio.NewReader(c).ReadString('\n'); err == nil {
						fmt.Fprintf(c, "node %d\n", n)
					}
				}()
			}
		}()
		return ln
	}
	ln := listen(1)
	old := nodeRuntimeSocket
	nodeRuntimeSocket = func() string { return nodeSock }
	t.Cleanup(func() { nodeRuntimeSocket = old })

	h, _ := extensionTestHub(t)
	h.extensions.sandboxes.noDefault = false
	mux := h.routes()
	master := h.cfg.Token
	install := func(perms string) {
		t.Helper()
		code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackageWith(t, perms)+`"}`)
		if code != 200 {
			t.Fatalf("preview: %d %v", code, pv)
		}
		code, d := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
			fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"]))
		if code != 200 {
			t.Fatalf("install: %d %v", code, d)
		}
	}
	probe := func() map[string]any {
		t.Helper()
		var out map[string]any
		waitLong(t, "the extension answering", func() bool {
			hp := h.extensions.get("boxed")
			if hp == nil || hp.proc == nil || !hp.proc.Ready() {
				return false
			}
			var code int
			code, out = call(t, mux, "GET", "/api/v1/extensions/boxed/probe?node="+nodeSock, master, "")
			return code == 200 && out["dial"] != nil
		})
		return out
	}

	install(`"agent_runtimes": true`)
	got := probe()
	sock := filepath.Join(h.extensions.root, "run", "boxed", "runtime.sock")
	if got["runtime"] != "node 1" {
		t.Fatalf("the node through its socket: %v", got)
	}
	if got["node_direct"] != "error" {
		t.Fatalf("the node's own path is seen from the sandbox: %v", got)
	}
	if fi, err := os.Stat(sock); err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("its socket in its run directory, this user's only: %v %v", fi, err)
	}
	// The node made its socket anew (it restarted): the next connection reaches the new one.
	_ = ln.Close()
	ln = listen(2)
	defer ln.Close()
	if got := probe(); got["runtime"] != "node 2" {
		t.Fatalf("after the node restarted: %v", got)
	}

	// Without the permission: no socket, nothing set.
	if code, out := call(t, mux, "DELETE", "/api/v1/extensions/boxed/-/", master, ""); code != 200 {
		t.Fatalf("%d %v", code, out)
	}
	install(`"network": ["allowed.example.org"]`)
	if got := probe(); got["runtime"] != nil {
		t.Fatalf("a runtime socket without the permission: %v", got)
	}
	if _, err := os.Stat(sock); !os.IsNotExist(err) {
		t.Fatalf("its socket without the permission: %v", err)
	}
}

// callCanceled is call with the request's context canceled once it is answered, as a real server does.
func callCanceled(t *testing.T, h http.Handler, method, path, token, body string) (int, map[string]any) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	req := httptest.NewRequest(method, path, strings.NewReader(body)).WithContext(ctx)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+token)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, req)
	cancel()
	out := map[string]any{}
	_ = json.Unmarshal(w.Body.Bytes(), &out)
	return w.Code, out
}

// What decides the default: where it came from, and whether the hub trusts that market's signing key; the extensions
// installed before sandboxes keep running without one.
func TestExtensionSandboxDefault(t *testing.T) {
	h, store := extensionTestHub(t)
	ps := h.extensions
	ps.sandboxes.noDefault = false
	pub, _, _ := ed25519.GenerateKey(rand.Reader)
	key := "ed25519:" + base64.StdEncoding.EncodeToString(pub)
	ms := h.marketsState()
	ms.mu.Lock()
	ms.loaded = true
	ms.byID = map[string]*marketState{
		"mine":    {rec: extension.MarketRecord{ID: "mine", SigningKey: key}},
		"nokey":   {rec: extension.MarketRecord{ID: "nokey"}},
		"another": {rec: extension.MarketRecord{ID: "another", SigningKey: "ed25519:" + base64.StdEncoding.EncodeToString(make([]byte, 32))}},
	}
	ms.mu.Unlock()
	ext := func(id, source, origin string) *extension.Extension {
		return &extension.Extension{Record: extension.Record{ID: id, Source: source, Origin: origin},
			Manifest: &extension.Manifest{ID: id, Runtime: &extension.Runtime{}}}
	}
	ctx := context.Background()
	for _, c := range []struct {
		p       *extension.Extension
		applies bool
		on      bool
	}{
		{ext("a", extension.SourceInstalled, "dir:/x"), true, true},
		{ext("b", extension.SourceInstalled, "file:/x.tar.gz"), true, true},
		{ext("c", extension.SourceInstalled, "market:mine/c"), true, true}, // not trusted yet
		{ext("d", extension.SourceInstalled, "market:nokey/d"), true, true},
		{ext("e", extension.SourceBuiltin, ""), false, false},
		{ext("f", extension.SourceHubJSON, ""), false, false},
	} {
		st := ps.sandboxOf(ctx, c.p)
		if st.applies != c.applies || st.Enabled != c.on || st.Default != c.on {
			t.Errorf("%s (%s %s): %+v", c.p.Record.ID, c.p.Record.Source, c.p.Record.Origin, st)
		}
	}
	h.cfg.TrustedExtensionMarkets = []string{key}
	if st := ps.sandboxOf(ctx, ext("c", extension.SourceInstalled, "market:mine/c")); !st.Enabled || st.Trusted {
		t.Errorf("a legacy nonofficial pin must not grant a sandbox exemption (key): %+v", st)
	}
	h.cfg.TrustedExtensionMarkets = []string{keyIDOf(key)}
	if st := ps.sandboxOf(ctx, ext("c", extension.SourceInstalled, "market:mine/c")); !st.Enabled || st.Trusted {
		t.Errorf("a legacy nonofficial pin must not grant a sandbox exemption (key id): %+v", st)
	}
	if st := ps.sandboxOf(ctx, ext("x", extension.SourceInstalled, "market:another/x")); !st.Enabled {
		t.Errorf("a market signed by a key nobody trusts: %+v", st)
	}
	for _, id := range officialMarketKeys {
		if len(id) != 16 {
			t.Errorf("official key id %q", id)
		}
	}
	remote := ext("r", extension.SourceInstalled, "remote:rpc=/x.sock")
	remote.Record.Remote = &extension.Remote{RPCSocket: "/x.sock"}
	if st := ps.sandboxOf(ctx, remote); st.applies {
		t.Errorf("an extension running elsewhere: %+v", st)
	}

	// The first start with sandboxes: what is installed is recorded off, once.
	ps.sandboxes.noDefault = true
	mux := h.routes()
	master := h.cfg.Token
	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	ps.sandboxes.noDefault = false
	ps.sandboxes.settings = sandboxSettings{}
	if err := store.PutSetting(ctx, extensionSandboxKey, sandboxSettings{}); err != nil {
		t.Fatal(err)
	}
	ps.loadSandboxes(ctx)
	if on, ok := ps.sandboxes.settings.On["boxed"]; !ok || on || !ps.sandboxes.settings.Seeded {
		t.Errorf("installed before sandboxes: %+v", ps.sandboxes.settings)
	}
	var saved sandboxSettings
	_, _ = store.Setting(ctx, extensionSandboxKey, &saved)
	if !saved.Seeded || saved.On["boxed"] {
		t.Errorf("not saved: %+v", saved)
	}
	// Seeded once: an extension installed after it follows the default.
	ps.loadSandboxes(ctx)
	if st := ps.sandboxOf(ctx, ext("later", extension.SourceInstalled, "dir:/x")); !st.Enabled {
		t.Errorf("installed after: %+v", st)
	}
}

// Missing binaries and denied namespace/mount probes must stop the program, not merely set proxy variables.
func TestExtensionSandboxMissing(t *testing.T) {
	for _, why := range []string{"This machine has no bwrap (bubblewrap)", "bwrap cannot set up the sandbox mounts: operation not permitted"} {
		t.Run(why, func(t *testing.T) {
			old := sandboxProbe
			sandboxProbe = func() sandbox.Support { return sandbox.Support{OS: "linux", Why: why} }
			t.Cleanup(func() { sandboxProbe = old })
			h, _ := extensionTestHub(t)
			ps := h.extensions
			ps.sandboxes.noDefault = false
			mux := h.routes()
			master := h.cfg.Token
			code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
			if code != 200 {
				t.Fatalf("preview: %d %v", code, pv)
			}
			code, d := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
				fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"]))
			if code != 200 {
				t.Fatalf("install: %d %v", code, d)
			}
			hp := ps.get("boxed")
			if hp == nil || hp.proc != nil || hp.status != host.StateError || !strings.Contains(hp.err, "bwrap") {
				t.Fatalf("required isolation did not prevent process creation: %+v", hp)
			}
			if ps.sandboxes.proxyIfStarted() != nil {
				t.Fatal("an unavailable sandbox started a proxy")
			}
			// The details endpoint is shared by the extension page and personad extension show.
			code, d = call(t, mux, "GET", "/api/v1/extensions/boxed/-/", master, "")
			sb, _ := d["sandbox"].(map[string]any)
			if code != 200 || d["status"] != host.StateError || d["error"] == "" ||
				sb["enabled"] != true || sb["default"] != true || sb["active"] != false ||
				!strings.Contains(fmt.Sprint(sb["why"]), "bwrap") || !strings.Contains(fmt.Sprint(d["warnings"]), "bwrap") {
				t.Fatalf("the refusal and its cause must be visible: %d %v", code, d)
			}
			// Retrying apply must not create an unsandboxed process either.
			ps.apply(t.Context(), "boxed")
			if hp := ps.get("boxed"); hp == nil || hp.proc != nil || hp.status != host.StateError {
				t.Fatalf("retry bypassed isolation: %+v", hp)
			}
		})
	}
}

func TestExtensionSandboxMissingOfficialExemption(t *testing.T) {
	h, _ := extensionTestHub(t)
	// TestMain disables the public market; use a locally verified official-key fixture.
	key := newMarketKey(t)
	useOfficialMarket(t, "github:example/plugins", key.text)
	oldKeys := officialMarketKeys
	officialMarketKeys = []string{keyIDOf(key.text)}
	t.Cleanup(func() { officialMarketKeys = oldKeys })
	old := sandboxProbe
	sandboxProbe = func() sandbox.Support {
		t.Fatal("an exempt extension must not depend on sandbox support")
		return sandbox.Support{}
	}
	t.Cleanup(func() { sandboxProbe = old })
	ps := h.extensions
	ps.sandboxes.noDefault = false
	ms := h.marketsState()
	ms.mu.Lock()
	ms.loaded = true
	ms.byID = map[string]*marketState{"official": {rec: extension.MarketRecord{
		ID: "official", Spec: extension.Official.Spec,
		Signature: extension.MarketSignature{State: extension.SigSigned, KeyID: keyIDOf(extension.Official.SigningKey)},
	}}}
	ms.mu.Unlock()
	p := &extension.Extension{Record: extension.Record{ID: "notes", Source: extension.SourceInstalled,
		Origin: "market:official/notes", MarketKey: extension.Official.SigningKey},
		Manifest: &extension.Manifest{ID: "notes", Runtime: &extension.Runtime{}}}
	st := ps.sandboxOf(t.Context(), p)
	if st.Enabled || st.Default || !st.Trusted {
		t.Fatalf("verified official extension lost its exemption: %+v", st)
	}
	spec := host.Spec{}
	if err := ps.confine(t.Context(), p, &hubExtension{}, &spec); err != nil || spec.Wrap != nil {
		t.Fatalf("official program was blocked or wrapped: %v", err)
	}
	// An owner who explicitly requires isolation for official code still gets fail-closed behavior.
	sandboxProbe = func() sandbox.Support { return sandbox.Support{OS: "linux", Why: "no bwrap"} }
	ps.sandboxes.settings.On = map[string]bool{"notes": true}
	if err := ps.confine(t.Context(), p, &hubExtension{}, &spec); err == nil {
		t.Fatal("an explicit sandbox choice was bypassed for official code")
	}
}

// Choices set and forgotten from several goroutines at once: each saves a copy made under the lock (go test -race),
// and the choices saved last are the ones in memory.
func TestExtensionSandboxConcurrentChoices(t *testing.T) {
	h, store := extensionTestHub(t)
	ps := h.extensions
	ctx := context.Background()
	on := true
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for j := range 20 {
				id := fmt.Sprintf("x%d-%d", i, j)
				p := &extension.Extension{Record: extension.Record{ID: id, Source: extension.SourceInstalled, Origin: "dir:/x"},
					Manifest: &extension.Manifest{ID: id, Runtime: &extension.Runtime{}}}
				// Not in the registry: setSandbox's restart forgets the choice again (forgetSandbox).
				if err := ps.setSandbox(ctx, p, &on, "test"); err != nil {
					t.Error(err)
				}
			}
		})
	}
	wg.Wait()
	var saved sandboxSettings
	if _, err := store.Setting(ctx, extensionSandboxKey, &saved); err != nil {
		t.Fatal(err)
	}
	ps.sandboxes.mu.Lock()
	want, _ := json.Marshal(ps.sandboxes.settings)
	ps.sandboxes.mu.Unlock()
	if got, _ := json.Marshal(saved); string(got) != string(want) {
		t.Fatalf("saved %s\nwant %s", got, want)
	}
}

// loopbackManifest is p's manifest with a format uri setting that defaults to a loopback address.
func loopbackManifest(id string) *extension.Manifest {
	return &extension.Manifest{ID: id, Runtime: &extension.Runtime{},
		Configuration: json.RawMessage(`{"type":"object","properties":{"base_url":{"type":"string","format":"uri","default":"http://127.0.0.1:8080/v1"}}}`)}
}

// A permitted loopback address in a sandboxed extension's settings is LocalHost for its program, both in the environment
// and in what initialize carries (#13540). An address its permissions do not permit stays as it is.
func TestExtensionSandboxLoopbackRewrite(t *testing.T) {
	h, _ := extensionTestHub(t)
	ps := h.extensions
	old := sandboxProbe
	sandboxProbe = func() sandbox.Support { return sandbox.Support{OS: "linux", Bwrap: "/usr/bin/bwrap"} }
	t.Cleanup(func() { sandboxProbe = old })
	check := func(id, network, config string, want string) {
		t.Helper()
		p := &extension.Extension{Record: extension.Record{ID: id, Source: extension.SourceInstalled, Config: json.RawMessage(config),
			Granted: extension.Permissions{Network: []string{network}}}, Manifest: loopbackManifest(id), Full: loopbackManifest(id)}
		p.Dir = t.TempDir()
		if err := os.MkdirAll(ps.reg.DataDir(id), 0o700); err != nil {
			t.Fatal(err)
		}
		ps.sandboxes.mu.Lock()
		if ps.sandboxes.settings.On == nil {
			ps.sandboxes.settings.On = map[string]bool{}
		}
		ps.sandboxes.settings.On[id] = true
		ps.sandboxes.mu.Unlock()
		s := &host.Spec{HTTP: true, Env: []string{"PERSONA_PLUGIN_CONFIG=" + config},
			Init: func(context.Context) (extension.InitializeParams, error) {
				return extension.InitializeParams{Config: json.RawMessage(config)}, nil
			}}
		if err := ps.confine(t.Context(), p, &hubExtension{id: id}, s); err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		env := ""
		for _, kv := range s.Env {
			if v, ok := strings.CutPrefix(kv, "PERSONA_PLUGIN_CONFIG="); ok {
				env = v
			}
		}
		if !strings.Contains(env, `"base_url":"`+want+`"`) {
			t.Fatalf("%s: the environment still says %s", id, env)
		}
		params, err := s.Init(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if got := string(params.Config); !strings.Contains(got, `"base_url":"`+want+`"`) {
			t.Fatalf("%s: initialize still says %s", id, got)
		}
	}
	check("lb", "127.0.0.1", `{"base_url":"http://127.0.0.1:8080/v1"}`, "http://host.persona.internal:8080/v1")
	check("lb2", "notes.example.com", `{"base_url":"http://127.0.0.1:8080/v1"}`, "http://127.0.0.1:8080/v1")
	// A schema default is rewritten too when the user set nothing.
	check("lb3", "127.0.0.1", `{}`, "http://host.persona.internal:8080/v1")
}

func TestSetSandboxPersistFailureKeepsMemoryConsistent(t *testing.T) {
	h, store := extensionTestHubWithFailStore(t)
	ps := h.extensions
	mux := h.routes()
	master := h.cfg.Token

	code, pv := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, `{"source": "dir:`+boxedPackage(t)+`"}`)
	if code != 200 {
		t.Fatalf("preview: %d %v", code, pv)
	}
	if code, out := call(t, mux, "POST", "/api/v1/extensions/-/install", master,
		fmt.Sprintf(`{"preview_id": %q, "permissions_digest": %q}`, pv["preview_id"], pv["permissions_digest"])); code != 200 {
		t.Fatalf("install: %d %v", code, out)
	}
	p := ps.reg.Get("boxed")
	ctx := context.Background()
	admin := adminRoutes(h)

	// Start unseeded with no explicit choice.
	ps.sandboxes.mu.Lock()
	ps.sandboxes.settings = sandboxSettings{}
	ps.sandboxes.mu.Unlock()

	store.setFail(extensionSandboxKey, errors.New("disk full"))
	if code, _ := adminCall(t, admin, "PUT", "/api/v1/admin/extensions/boxed/sandbox", `{"enabled": true}`); code == 200 {
		t.Fatal("setSandbox succeeded despite PutSetting failure")
	}
	if st := ps.sandboxOf(ctx, p); st.Chosen || st.Enabled {
		t.Fatalf("failed setSandbox(true) mutated sandbox state: %+v", st)
	}
	ps.sandboxes.mu.Lock()
	seeded := ps.sandboxes.settings.Seeded
	ps.sandboxes.mu.Unlock()
	if seeded {
		t.Fatal("failed setSandbox flipped Seeded in memory")
	}

	// Succeed once store recovers.
	store.setFail("", nil)
	if code, out := adminCall(t, admin, "PUT", "/api/v1/admin/extensions/boxed/sandbox", `{"enabled": true}`); code != 200 {
		t.Fatalf("retry setSandbox(true): %d %v", code, out)
	}
	if st := ps.sandboxOf(ctx, p); !st.Chosen || !st.Enabled {
		t.Fatalf("after retry setSandbox(true): %+v", st)
	}

	// Failing update to false or reset to default (null) must leave in-memory choice intact.
	store.setFail(extensionSandboxKey, errors.New("db locked"))
	if code, _ := adminCall(t, admin, "PUT", "/api/v1/admin/extensions/boxed/sandbox", `{"enabled": false}`); code == 200 {
		t.Fatal("setSandbox(false) succeeded despite PutSetting failure")
	}
	if st := ps.sandboxOf(ctx, p); !st.Chosen || !st.Enabled {
		t.Fatalf("failed setSandbox(false) mutated sandbox state: %+v", st)
	}
	if code, _ := adminCall(t, admin, "PUT", "/api/v1/admin/extensions/boxed/sandbox", `{"enabled": null}`); code == 200 {
		t.Fatal("setSandbox(null) succeeded despite PutSetting failure")
	}
	if st := ps.sandboxOf(ctx, p); !st.Chosen || !st.Enabled {
		t.Fatalf("failed setSandbox(null) mutated sandbox state: %+v", st)
	}
}
