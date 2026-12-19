package extmgr

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/extension"
	pserve "github.com/nwverse/persona/server/internal/extension/serve"
	"github.com/nwverse/persona/server/internal/rpc"
)

// serveCodeIntelExtensionForTest is a tiny code_intelligence provider. The path a question names picks the answer:
// a path holding "forbidden", "missing", "unsupported", "stale", "offline", "gone", "hang" or "boom" fails that way;
// "many" answers 250 places with long previews; anything else one place. CODEINTEL_OUT gets the last params.
func serveCodeIntelExtensionForTest() {
	_ = pserve.Serve(context.Background(), os.Stdin, os.Stdout, pserve.Program{ID: os.Getenv("CODEINTEL_ID"), Version: "1.0.0",
		Namespaces: map[string]pserve.Handler{
			"code_intel": func(ctx context.Context, method string, params json.RawMessage) (any, error) {
				if out := os.Getenv("CODEINTEL_OUT"); out != "" {
					_ = os.WriteFile(out, append([]byte(method+" "), params...), 0o600)
				}
				if method == "status" {
					if os.Getenv("CODEINTEL_STATUS") == "fail" {
						return nil, &rpc.Error{Message: "the provider is down"}
					}
					return wire.CodeIntelStatusResult{Available: true, Roots: []string{"/src"},
						Languages: []wire.CodeIntelLanguage{{Lang: "go", Status: wire.CodeIntelLanguageStatusOk, Binary: "gopls"}}}, nil
				}
				var p struct {
					Path string `json:"path"`
				}
				_ = json.Unmarshal(params, &p)
				fail := func(code wire.CodeIntelErrorCode, data string) error {
					return &rpc.Error{Message: string(code) + " here", Code: string(code), Data: json.RawMessage(data)}
				}
				switch {
				case strings.Contains(p.Path, "forbidden"):
					return nil, fail(wire.CodeIntelErrorCodeForbidden, "")
				case strings.Contains(p.Path, "missing"):
					return nil, fail(wire.CodeIntelErrorCodeNotFound, "")
				case strings.Contains(p.Path, "unsupported"):
					return nil, fail(wire.CodeIntelErrorCodeUnsupported, "")
				case strings.Contains(p.Path, "stale"):
					return nil, fail(wire.CodeIntelErrorCodeStale, `{"revision":"2a-17"}`)
				case strings.Contains(p.Path, "offline"):
					return nil, fail(wire.CodeIntelErrorCodeMachineOffline, "")
				case strings.Contains(p.Path, "gone"):
					return nil, fail(wire.CodeIntelErrorCodeUnavailable, "")
				case strings.Contains(p.Path, "hang"):
					<-ctx.Done()
					return nil, ctx.Err()
				case strings.Contains(p.Path, "boom"):
					return nil, &rpc.Error{Message: "something broke"}
				}
				switch method {
				case "definition", "implementation", "references":
					res := wire.CodeIntelLocationsResult{Word: "Serve"}
					n := 1
					if strings.Contains(p.Path, "many") {
						n = 250
					}
					for i := 0; i < n; i++ {
						res.Locations = append(res.Locations, wire.CodeIntelLocation{Path: "/src/app/server.go", Repo: "/src/app",
							Rel: "server.go", Line: i + 1, Col: 6, Preview: strings.Repeat("é", 400)})
					}
					return res, nil
				case "hover":
					return wire.CodeIntelHoverResult{Text: strings.Repeat("x", 20000), Markdown: true, Word: "Serve"}, nil
				case "symbols":
					return wire.CodeIntelSymbolsResult{Warming: true}, nil
				}
				return nil, pserve.UnknownMethod(method)
			}}})
}

// codeIntelPackage is a provider package. capabilities is its manifest's list; withNode adds a program on the
// computers picked by its "computers" setting.
func codeIntelPackage(t *testing.T, id string, capabilities string, withNode bool, env map[string]string) string {
	dir := t.TempDir()
	self, _ := os.Executable()
	_ = os.MkdirAll(filepath.Join(dir, "bin"), 0o755)
	env["PERSONA_TEST_PLUGIN"] = "codeintel"
	env["CODEINTEL_ID"] = id
	var sets []string
	for k, v := range env {
		sets = append(sets, k+"="+v)
	}
	script := "#!/bin/sh\n" + strings.Join(sets, " ") + " exec " + self + " \"$@\"\n"
	_ = os.WriteFile(filepath.Join(dir, "bin", "nav"), []byte(script), 0o755)
	node := ""
	if withNode {
		_ = os.MkdirAll(filepath.Join(dir, "node"), 0o755)
		_ = os.WriteFile(filepath.Join(dir, "node", "nav-linux"), []byte("#!/bin/sh\n"), 0o755)
		node = `"node": {"command": {"linux-amd64": "node/nav-linux"}, "machines": "computers"},
		"configuration": {"type": "object", "properties": {"computers": {"type": "array", "title": "Computers",
			"items": {"type": "string", "format": "machine", "x-os": ["linux"]}}}},`
	}
	manifest := fmt.Sprintf(`{"manifest_version": 1, "id": %q, "name": "Example Navigation", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {%q: "bin/nav"}},
		"activation_events": ["on_startup"], %s
		"contributes": {"code_intelligence": [{"id": "lsp", "name": "Example LSP", "capabilities": %s}]}}`,
		id, runtime.GOOS+"-"+runtime.GOARCH, node, capabilities)
	_ = os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644)
	return dir
}

func waitCodeIntelUp(t *testing.T, h *Manager, id string) {
	waitLong(t, "the provider up", func() bool {
		hp := h.extensions.get(id)
		return hp != nil && hp.proc != nil && hp.proc.Ready()
	})
}

// codeIntelMachine adds a computer to the manager that is connected but runs nothing.
func codeIntelMachine(h *Manager, id string) *Machine {
	m := newMachine(h, MachineConfig{ID: id, Name: id})
	m.online = true
	h.fleetMu.Lock()
	h.machines, h.byID[id] = append(h.machines, m), m
	h.fleetMu.Unlock()
	return m
}

func TestCodeIntel(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	codeIntelMachine(h, "m1")
	q := `{"path": "/src/app/main.go", "line": 3, "col": 7, "revision": "1a-16"}`

	// No provider: status says so with 200, a question is 404 code_intel_unavailable.
	code, body := call(t, mux, "GET", "/api/v1/machines/m1/code-intel/status", master, "")
	if code != 200 || body["available"] != false || body["reason"] != "no_provider" {
		t.Fatalf("none installed: %d %v", code, body)
	}
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/definition", master, q)
	if code != 404 || body["code"] != "code_intel_unavailable" {
		t.Fatalf("none installed: %d %v", code, body)
	}
	if code, _ = call(t, mux, "GET", "/api/v1/machines/nope/code-intel/status", master, ""); code != 404 {
		t.Fatalf("unknown machine: %d", code)
	}

	out := filepath.Join(t.TempDir(), "params")
	installTextLookup(t, mux, master, codeIntelPackage(t, "example-nav", `["definition", "references", "hover", "symbols"]`, false,
		map[string]string{"CODEINTEL_OUT": out}))
	waitCodeIntelUp(t, h, "example-nav")

	code, body = call(t, mux, "GET", "/api/v1/machines/m1/code-intel/status", master, "")
	if code != 200 || body["available"] != true || body["extension"] != "example-nav" || body["contribution"] != "lsp" ||
		fmt.Sprint(body["capabilities"]) != "[definition references hover symbols]" || fmt.Sprint(body["roots"]) != "[/src]" {
		t.Fatalf("status: %d %v", code, body)
	}

	// A question reaches the program with the contribution, the computer and the place, and comes back as is.
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/definition", master, q)
	locs, _ := body["locations"].([]any)
	if code != 200 || len(locs) != 1 || body["word"] != "Serve" {
		t.Fatalf("definition: %d %v", code, body)
	}
	raw, _ := os.ReadFile(out)
	method, params, _ := strings.Cut(string(raw), " ")
	var sent wire.CodeIntelPositionParams
	_ = json.Unmarshal([]byte(params), &sent)
	if method != "definition" || sent.Contribution != "lsp" || sent.Machine != "m1" || sent.Path != "/src/app/main.go" ||
		sent.Line != 3 || sent.Col != 7 || sent.Revision != "1a-16" {
		t.Fatalf("sent %s %+v", method, sent)
	}

	// Answers are bounded: 200 places, 300-character previews, 16 000-character hovers, never a null list.
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/references", master,
		`{"path": "/src/many.go", "line": 1, "col": 1}`)
	locs, _ = body["locations"].([]any)
	if code != 200 || len(locs) != 200 {
		t.Fatalf("references: %d %d", code, len(locs))
	}
	if p := locs[0].(map[string]any)["preview"].(string); len([]rune(p)) != 300 {
		t.Fatalf("preview %d runes", len([]rune(p)))
	}
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/hover", master, q)
	if text, _ := body["text"].(string); code != 200 || len(text) != 16000 || body["markdown"] != true {
		t.Fatalf("hover: %d %d", code, len(text))
	}
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/symbols", master, `{"path": "/src/app/main.go"}`)
	if syms, ok := body["symbols"].([]any); code != 200 || !ok || len(syms) != 0 || body["warming"] != true {
		t.Fatalf("symbols: %d %v", code, body)
	}

	// A capability the manifest does not declare is not asked.
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/implementation", master, q)
	if code != 422 || body["code"] != "code_intel_unsupported" {
		t.Fatalf("implementation undeclared: %d %v", code, body)
	}

	// Malformed questions are refused before the program hears of them.
	for name, b := range map[string]string{
		"not JSON":      `{`,
		"relative path": `{"path": "src/main.go", "line": 1, "col": 1}`,
		"no path":       `{"line": 1, "col": 1}`,
		"col 0":         `{"path": "/a.go", "line": 1, "col": 0}`,
		"line 0":        `{"path": "/a.go", "line": 0, "col": 1}`,
		"relative repo": `{"path": "/a.go", "repo": "src", "line": 1, "col": 1}`,
		"long revision": `{"path": "/a.go", "line": 1, "col": 1, "revision": "` + strings.Repeat("r", 65) + `"}`,
		"a NUL":         `{"path": "/a\u0000.go", "line": 1, "col": 1}`,
	} {
		if code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/hover", master, b); code != 400 || body["code"] != "invalid" {
			t.Errorf("%s: %d %v", name, code, body)
		}
	}
	if code, _ = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/hover", master,
		`{"path": "/`+strings.Repeat("a", 17<<10)+`", "line": 1, "col": 1}`); code != 413 {
		t.Errorf("a large body: %d", code)
	}
	if code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/hover", master,
		`{"path": "C:\\src\\main.go", "line": 1, "col": 1}`); code != 200 {
		t.Errorf("a Windows path: %d %v", code, body)
	}

	// The provider's own codes, mapped.
	for path, want := range map[string]struct {
		status int
		code   string
	}{
		"/src/forbidden.go":   {403, "code_intel_forbidden"},
		"/src/missing.go":     {404, "code_intel_not_found"},
		"/src/unsupported.x":  {422, "code_intel_unsupported"},
		"/src/stale.go":       {409, "code_intel_stale"},
		"/src/offline.go":     {409, "code_intel_machine_offline"},
		"/src/gone.go":        {404, "code_intel_unavailable"},
		"/src/boom.go":        {502, "code_intel_failed"},
		"/src/forbidden/../x": {403, "code_intel_forbidden"},
	} {
		code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/definition", master,
			fmt.Sprintf(`{"path": %q, "line": 1, "col": 1}`, path))
		if code != want.status || body["code"] != want.code {
			t.Errorf("%s: %d %v, want %d %s", path, code, body, want.status, want.code)
		}
		if want.code == "code_intel_stale" && body["revision"] != "2a-17" {
			t.Errorf("stale: revision %v", body["revision"])
		}
	}

	// A question that takes too long is 504.
	saved := codeIntelQueryTimeout
	codeIntelQueryTimeout = 300 * time.Millisecond
	code, body = call(t, mux, "POST", "/api/v1/machines/m1/code-intel/definition", master, `{"path": "/src/hang.go", "line": 1, "col": 1}`)
	codeIntelQueryTimeout = saved
	if code != 504 || body["code"] != "code_intel_timeout" {
		t.Fatalf("timeout: %d %v", code, body)
	}

	// Only a device with full credentials, and never an extension, may ask.
	watch := deviceToken("dev_watch", roleAnswer)
	for _, route := range []string{"GET status", "POST definition", "POST implementation", "POST references", "POST hover", "POST symbols"} {
		m, r, _ := strings.Cut(route, " ")
		if code, _ := call(t, mux, m, "/api/v1/machines/m1/code-intel/"+r, watch, q); code != 403 {
			t.Errorf("an answer-only device, %s: %d", route, code)
		}
	}
	if code, _ := call(t, mux, "POST", "/api/v1/machines/m1/code-intel/definition", deviceToken("dev_phone", roleFull), q); code != 200 {
		t.Errorf("a full device: %d", code)
	}
}

// A provider whose program on the computers is not picked for this one is not asked; one picked for a computer that
// is not connected says so.
func TestCodeIntelOnMachines(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	box, _ := extensionNodeMachine(t, h, "box", "linux", "amd64", false)
	installTextLookup(t, mux, master, codeIntelPackage(t, "example-nav", `["definition"]`, true, map[string]string{}))
	waitCodeIntelUp(t, h, "example-nav")
	q := `{"path": "/src/main.go", "line": 1, "col": 1}`

	code, body := call(t, mux, "GET", "/api/v1/machines/box/code-intel/status", master, "")
	if code != 200 || body["available"] != false || body["reason"] != "not_on_machine" {
		t.Fatalf("not picked: %d %v", code, body)
	}
	code, body = call(t, mux, "POST", "/api/v1/machines/box/code-intel/definition", master, q)
	if code != 404 || body["code"] != "code_intel_not_on_machine" {
		t.Fatalf("not picked: %d %v", code, body)
	}

	if err := h.extensions.reg.SetConfig(t.Context(), "example-nav", json.RawMessage(`{"computers": ["box"]}`), "test"); err != nil {
		t.Fatal(err)
	}
	// A setting change restarts the program: wait for it to answer for box.
	waitLong(t, "the provider on box", func() bool {
		code, body = call(t, mux, "GET", "/api/v1/machines/box/code-intel/status", master, "")
		return code == 200 && body["available"] == true
	})
	box.mu.Lock()
	box.online = false
	box.mu.Unlock()
	code, body = call(t, mux, "POST", "/api/v1/machines/box/code-intel/definition", master, q)
	if code != 409 || body["code"] != "code_intel_machine_offline" {
		t.Fatalf("offline: %d %v", code, body)
	}
	code, body = call(t, mux, "GET", "/api/v1/machines/box/code-intel/status", master, "")
	if code != 200 || body["available"] != false || body["reason"] != "offline" {
		t.Fatalf("offline status: %d %v", code, body)
	}
}
