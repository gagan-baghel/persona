package extmgr

import (
	"encoding/json"
	"fmt"
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

func objectListAPIPackage(t *testing.T) string {
	t.Helper()
	dir := notesPackage(t, "1.0.0")
	raw, err := os.ReadFile(extension.ManifestPath(dir))
	if err != nil {
		t.Fatal(err)
	}
	var manifest map[string]any
	if err := json.Unmarshal(raw, &manifest); err != nil {
		t.Fatal(err)
	}
	manifest["configuration"] = json.RawMessage(`{"type":"object","properties":{
	  "enabled_flag":{"type":"boolean","default":false},
	  "top_launcher":{"type":"string","format":"launcher"},
	  "top_model":{"type":"string","format":"model","x-launcher-field":"top_launcher"},
	  "top_effort":{"type":"string","format":"effort","x-model-field":"top_model"},
	  "aliases":{"type":"array","title":"Model aliases","maxItems":16,
	    "x-from-kv":{"head":"prefix"},
	    "default":[{"prefix":"/alpha","launcher":"synth-gw","model":"synth-m1","effort":"high"}],
	    "items":{"type":"object","properties":{
	      "prefix":{"type":"string","title":"Prefix"},
	      "launcher":{"type":"string","format":"launcher"},
	      "model":{"type":"string","format":"model","x-launcher-field":"launcher","x-machine-field":"machine"},
	      "effort":{"type":"string","format":"effort","x-model-field":"model"},
	      "machine":{"type":"string","format":"machine"}
	    },"required":["prefix"]}}
	}}`)
	manifest["secrets"] = []any{}
	manifest["settings_check"] = false
	manifest["permissions"] = map[string]any{}
	out, _ := json.Marshal(manifest)
	if err := os.WriteFile(extension.ManifestPath(dir), out, 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestExtensionObjectListAPICompatibilityAndFallback(t *testing.T) {
	h, _ := extensionTestHub(t)
	mux := h.routes()
	master := h.cfg.Token
	pkg := objectListAPIPackage(t)

	code, preview := call(t, mux, "POST", "/api/v1/extensions/-/preview", master, fmt.Sprintf(`{"source":%q}`, "dir:"+pkg))
	if code != 200 {
		t.Fatalf("preview: %d %v", code, preview)
	}
	code, installed := call(t, mux, "POST", "/api/v1/extensions/-/install", master, fmt.Sprintf(`{"preview_id":%q,"permissions_digest":%q}`, preview["preview_id"], preview["permissions_digest"]))
	if code != 200 {
		t.Fatalf("install: %d %v", code, installed)
	}

	// Client opting into object_lists=1 receives plain object lists and model/effort metadata.
	code, detail := call(t, mux, "GET", "/api/v1/extensions/example-notes/-/?entry_lists=1&object_lists=1", master, "")
	if code != 200 {
		t.Fatalf("GET object_lists=1: %d %v", code, detail)
	}
	fields := arrayAt(t, objectAt(t, detail, "form"), "fields")
	names := map[string]map[string]any{}
	for _, rawField := range fields {
		f := objectAt(t, rawField)
		names[fmt.Sprint(f["name"])] = f
	}
	if _, ok := names["aliases"]; !ok {
		t.Fatalf("aliases missing when object_lists=1: %v", names)
	}
	if names["top_model"]["launcher_field"] != "top_launcher" || names["top_effort"]["model_field"] != "top_model" {
		t.Fatalf("top_model / top_effort wire fields missing: %v %v", names["top_model"], names["top_effort"])
	}

	// Save custom structured aliases with object_lists=1.
	code, detail = putTestExtensionConfig(t, mux, "/api/v1/extensions/example-notes/-/config?entry_lists=1&object_lists=1", master,
		`{"config":{"enabled_flag":false,"top_launcher":"synth-gw","top_model":"synth-m2","top_effort":"high","aliases":[{"prefix":"/beta","launcher":"synth-gw","model":"synth-m2","effort":"high"}]}}`)
	if code != 200 {
		t.Fatalf("save object list: %d %v", code, detail)
	}

	// Older client (entry_lists=1 ONLY, without object_lists=1) does NOT see aliases, still sees string fields
	// top_model/top_effort (plain text box fallback), and saving does NOT clobber aliases.
	code, legacyDetail := call(t, mux, "GET", "/api/v1/extensions/example-notes/-/?entry_lists=1", master, "")
	if code != 200 {
		t.Fatalf("GET entry_lists=1 only: %d %v", code, legacyDetail)
	}
	legacyFields := arrayAt(t, objectAt(t, legacyDetail, "form"), "fields")
	legacyNames := map[string]map[string]any{}
	for _, rawField := range legacyFields {
		f := objectAt(t, rawField)
		legacyNames[fmt.Sprint(f["name"])] = f
	}
	if _, ok := legacyNames["aliases"]; ok {
		t.Fatalf("aliases leaked to client without object_lists=1")
	}
	if legacyNames["top_model"]["type"] != "string" || legacyNames["top_effort"]["type"] != "string" {
		t.Fatalf("top_model/top_effort must fall back as plain string fields: %v %v", legacyNames["top_model"], legacyNames["top_effort"])
	}

	code, savedLegacy := putTestExtensionConfig(t, mux, "/api/v1/extensions/example-notes/-/config?entry_lists=1", master,
		`{"config":{"enabled_flag":true,"top_launcher":"synth-gw","top_model":"synth-m2","top_effort":"high"}}`)
	if code != 200 {
		t.Fatalf("legacy client save: %d %v", code, savedLegacy)
	}

	// Verify saved aliases survived the older client's save untouched.
	code, after := call(t, mux, "GET", "/api/v1/extensions/example-notes/-/?entry_lists=1&object_lists=1", master, "")
	if code != 200 {
		t.Fatalf("GET after legacy save: %d %v", code, after)
	}
	savedAliases := arrayAt(t, objectAt(t, after, "config"), "aliases")
	if len(savedAliases) != 1 || objectAt(t, savedAliases[0])["prefix"] != "/beta" {
		t.Fatalf("saved aliases clobbered by older client: %#v", savedAliases)
	}

	// Explicit empty array clears aliases ("clear to disable").
	code, cleared := putTestExtensionConfig(t, mux, "/api/v1/extensions/example-notes/-/config?entry_lists=1&object_lists=1", master,
		`{"config":{"enabled_flag":true,"aliases":[]}}`)
	if code != 200 {
		t.Fatalf("save empty aliases: %d %v", code, cleared)
	}
	if got := arrayAt(t, objectAt(t, cleared, "config"), "aliases"); got == nil || len(got) != 0 {
		t.Fatalf("expected explicit empty aliases [], got %#v", got)
	}
}
