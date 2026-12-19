package assistantwire_test

import (
	"encoding/json"
	"go/ast"
	"go/parser"
	"go/token"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestAssistantWireHeaderConstantsCanonical(t *testing.T) {
	explicit := map[string]string{
		"RoleHeader":                 assistantwire.RoleHeader,
		"ExtensionHeader":            assistantwire.ExtensionHeader,
		"AdminHeader":                assistantwire.AdminHeader,
		"DeviceNameHeader":           assistantwire.DeviceNameHeader,
		"DeviceIDHeader":             assistantwire.DeviceIDHeader,
		"ClientHeader":               assistantwire.ClientHeader,
		"PersonHeader":               assistantwire.PersonHeader,
		"TodoRevisionHeader":         assistantwire.TodoRevisionHeader,
		"TodoWriteSeqHeader":         assistantwire.TodoWriteSeqHeader,
		"ElicitationHeader":          assistantwire.ElicitationHeader,
		"InteractionCreatedAtHeader": assistantwire.InteractionCreatedAtHeader,
		"ManagerHeader":              assistantwire.ManagerHeader,
		"SettingsCopyProofHeader":    assistantwire.SettingsCopyProofHeader,
		"TaskRevisionHeader":         assistantwire.TaskRevisionHeader,
	}
	for name, value := range explicit {
		if got := http.CanonicalHeaderKey(value); got != value {
			t.Errorf("%s = %q is not canonical (http.CanonicalHeaderKey = %q)", name, value, got)
		}
	}

	// Walk every non-test Go source file in assistantwire so no future *Header constant
	// can introduce a non-canonical spelling unnoticed.
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	fset := token.NewFileSet()
	found := map[string]string{}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(fset, filepath.Join(".", name), nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		for _, decl := range file.Decls {
			gd, ok := decl.(*ast.GenDecl)
			if !ok || gd.Tok != token.CONST {
				continue
			}
			for _, spec := range gd.Specs {
				vs, ok := spec.(*ast.ValueSpec)
				if !ok {
					continue
				}
				for i, ident := range vs.Names {
					if (!strings.HasSuffix(ident.Name, "Header") && !strings.HasPrefix(ident.Name, "Header")) || i >= len(vs.Values) {
						continue
					}
					lit, ok := vs.Values[i].(*ast.BasicLit)
					if !ok || lit.Kind != token.STRING {
						continue
					}
					val, err := strconv.Unquote(lit.Value)
					if err != nil {
						t.Fatalf("%s: unquote %s: %v", name, ident.Name, err)
					}
					found[ident.Name] = val
					if canon := http.CanonicalHeaderKey(val); canon != val {
						t.Errorf("%s: const %s = %q is not canonical (want %q)", name, ident.Name, val, canon)
					}
				}
			}
		}
	}
	for name, value := range explicit {
		if got, ok := found[name]; !ok || got != value {
			t.Errorf("AST scan mismatch for %s: found=%q ok=%v want=%q", name, got, ok, value)
		}
	}
}

func TestCanonicalizeHeaderBasicsAndCloning(t *testing.T) {
	if got := assistantwire.CanonicalizeHeader(nil); got == nil || len(got) != 0 {
		t.Fatalf("CanonicalizeHeader(nil) = %#v, want empty non-nil http.Header", got)
	}
	if got := assistantwire.CanonicalizeHeader(map[string][]string{}); got == nil || len(got) != 0 {
		t.Fatalf("CanonicalizeHeader(empty) = %#v, want empty non-nil http.Header", got)
	}

	raw := map[string][]string{
		"X-Persona-Device-ID": {"dev_legacy_1"},
		"x-persona-role":      {"full"},
		"content-type":        {"application/json"},
		"etag":                {`"v1"`},
		"x-empty":             {},
		"x-nil":               nil,
	}
	got := assistantwire.CanonicalizeHeader(raw)
	if got.Get(assistantwire.DeviceIDHeader) != "dev_legacy_1" {
		t.Fatalf("DeviceIDHeader = %q, want dev_legacy_1", got.Get(assistantwire.DeviceIDHeader))
	}
	if got.Get(assistantwire.RoleHeader) != "full" {
		t.Fatalf("RoleHeader = %q, want full", got.Get(assistantwire.RoleHeader))
	}
	if got.Get("Content-Type") != "application/json" || got.Get("ETag") != `"v1"` {
		t.Fatalf("unexpected headers: %v", got)
	}
	if _, ok := got["X-Empty"]; ok {
		t.Fatalf("empty value slice should be omitted: %v", got)
	}
	if _, ok := got["X-Nil"]; ok {
		t.Fatalf("nil value slice should be omitted: %v", got)
	}
	for k := range got {
		if http.CanonicalHeaderKey(k) != k {
			t.Fatalf("non-canonical key %q in output", k)
		}
	}

	// Mutating the original map or the returned header must not bleed across.
	raw["X-Persona-Device-ID"][0] = "mutated-raw"
	if got.Get(assistantwire.DeviceIDHeader) != "dev_legacy_1" {
		t.Fatalf("output aliased source slice: got %q", got.Get(assistantwire.DeviceIDHeader))
	}
	got.Set(assistantwire.DeviceIDHeader, "mutated-out")
	if raw["X-Persona-Device-ID"][0] != "mutated-raw" {
		t.Fatalf("source slice mutated via output: %v", raw["X-Persona-Device-ID"])
	}
}

func TestCanonicalizeHeaderCollisionDeterminism(t *testing.T) {
	// Even though "X-Persona-Device-ID" sorts before "X-Persona-Device-Id" in ASCII ('D' < 'd'),
	// an exact canonical key must deterministically precede non-canonical variants.
	src := map[string][]string{
		"X-Persona-Device-ID": {"dev_legacy"},
		"x-persona-device-id": {"dev_lower"},
		"X-Persona-Device-Id": {"dev_canon"},
		"x-custom":            {"lower"},
		"X-CUSTOM":            {"upper"},
		"X-Only-Empty":        {},
		"x-only-empty":        {"kept"},
	}
	wantDevice := []string{"dev_canon", "dev_legacy", "dev_lower"}
	wantCustom := []string{"upper", "lower"}
	for i := range 100 {
		got := assistantwire.CanonicalizeHeader(src)
		if !slices.Equal(got.Values(assistantwire.DeviceIDHeader), wantDevice) {
			t.Fatalf("iter %d: DeviceIDHeader values = %v, want %v", i, got.Values(assistantwire.DeviceIDHeader), wantDevice)
		}
		if got.Get(assistantwire.DeviceIDHeader) != "dev_canon" {
			t.Fatalf("iter %d: DeviceIDHeader.Get = %q, want dev_canon", i, got.Get(assistantwire.DeviceIDHeader))
		}
		if !slices.Equal(got.Values("X-Custom"), wantCustom) {
			t.Fatalf("iter %d: X-Custom values = %v, want %v", i, got.Values("X-Custom"), wantCustom)
		}
		if !slices.Equal(got.Values("X-Only-Empty"), []string{"kept"}) {
			t.Fatalf("iter %d: X-Only-Empty values = %v, want [kept]", i, got.Values("X-Only-Empty"))
		}
		for k := range got {
			if http.CanonicalHeaderKey(k) != k {
				t.Fatalf("iter %d: non-canonical key %q", i, k)
			}
		}
	}

	// Verify slice write isolation on the collision fallback path too (both merged
	// and non-colliding entries in a map that triggered collision fallback).
	isolatedSrc := map[string][]string{
		"X-Persona-Device-ID": {"dev_legacy"},
		"X-Persona-Device-Id": {"dev_canon"},
		"X-Single":            {"one"},
	}
	isolatedGot := assistantwire.CanonicalizeHeader(isolatedSrc)
	isolatedSrc["X-Persona-Device-Id"][0] = "mutated-canon"
	isolatedSrc["X-Persona-Device-ID"][0] = "mutated-legacy"
	isolatedSrc["X-Single"][0] = "mutated-single"
	if !slices.Equal(isolatedGot.Values(assistantwire.DeviceIDHeader), []string{"dev_canon", "dev_legacy"}) ||
		!slices.Equal(isolatedGot.Values("X-Single"), []string{"one"}) {
		t.Fatalf("collision fallback aliased source slices: %v", isolatedGot)
	}
	isolatedGot["X-Persona-Device-Id"][0] = "mutated-out"
	isolatedGot["X-Single"][0] = "mutated-out-single"
	if isolatedSrc["X-Persona-Device-Id"][0] != "mutated-canon" || isolatedSrc["X-Single"][0] != "mutated-single" {
		t.Fatalf("source slices mutated via collision fallback output: %v", isolatedSrc)
	}
}

func TestHTTPRequestAndResponseCanonicalHeaderJSONRoundTrip(t *testing.T) {
	// Simulate an older hub sending non-canonical "X-Persona-Device-ID" on the wire.
	const legacyReqJSON = `{"method":"GET","path":"/api/v1/inbox/x/senders","header":{"X-Persona-Device-ID":["dev_legacy_hub"],"x-persona-role":["full"]}}`
	var req assistantwire.HTTPRequest
	if err := json.Unmarshal([]byte(legacyReqJSON), &req); err != nil {
		t.Fatal(err)
	}
	h := req.CanonicalHeader()
	if h.Get(assistantwire.DeviceIDHeader) != "dev_legacy_hub" || h.Get(assistantwire.RoleHeader) != "full" {
		t.Fatalf("req.CanonicalHeader() = %v", h)
	}

	const legacyResJSON = `{"status":200,"header":{"content-encoding":["gzip"],"etag":["\"v1\""]}}`
	var res assistantwire.HTTPResponse
	if err := json.Unmarshal([]byte(legacyResJSON), &res); err != nil {
		t.Fatal(err)
	}
	rh := res.CanonicalHeader()
	if rh.Get("Content-Encoding") != "gzip" || rh.Get("ETag") != `"v1"` {
		t.Fatalf("res.CanonicalHeader() = %v", rh)
	}
}
