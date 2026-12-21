package extension

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

const objectListSchema = `{"type":"object","properties":{
  "default_launcher":{"type":"string","format":"launcher"},
  "default_model":{"type":"string","format":"model","x-launcher-field":"default_launcher"},
  "default_effort":{"type":"string","format":"effort","x-model-field":"default_model"},
  "aliases":{"type":"array","title":"Model aliases","maxItems":32,
    "x-from-kv":{"head":"prefix","aliases":{"machine_id":"machine"},"ignore":{"target":"conversation"}},
    "default":[{"prefix":"/alpha","launcher":"synth-gw","model":"synth-m1","effort":"high"}],
    "items":{"type":"object","properties":{
      "prefix":{"type":"string","title":"Prefix"},
      "launcher":{"type":"string","title":"Launcher","format":"launcher"},
      "model":{"type":"string","title":"Model","format":"model","x-launcher-field":"launcher","x-machine-field":"machine"},
      "effort":{"type":"string","title":"Effort","format":"effort","x-model-field":"model"},
      "machine":{"type":"string","title":"Machine","format":"machine"},
      "permission_mode":{"type":"string","oneOf":[{"const":"default","title":"Default"},{"const":"bypassPermissions","title":"Full access"}]}
    },"required":["prefix"]}},
  "routes":{"type":"array","title":"Prefix routes","maxItems":32,
    "x-from-kv":{"head":"prefix","bare":"target","aliases":{"machine_id":"machine","cwd":"dir"}},
    "default":[],
    "items":{"type":"object","properties":{
      "prefix":{"type":"string"},
      "target":{"type":"string","oneOf":[{"const":"main","title":"Main"},{"const":"conversation","title":"Conversation"},{"const":"session","title":"Session"}]},
      "launcher":{"type":"string","format":"launcher"},
      "model":{"type":"string","format":"model","x-launcher-field":"launcher","x-machine-field":"machine"},
      "effort":{"type":"string","format":"effort","x-model-field":"model"},
      "machine":{"type":"string","format":"machine"},
      "permission_mode":{"type":"string","oneOf":[{"const":"default","title":"Default"},{"const":"bypassPermissions","title":"Full access"}]},
      "host":{"type":"string"},
      "dir":{"type":"string"}
    },"required":["prefix","target"]}}
}}`

func TestSchemaObjectListAndModelEffortFormats(t *testing.T) {
	s, err := ParseSchema(json.RawMessage(objectListSchema))
	if err != nil {
		t.Fatal(err)
	}
	if len(s.EntryListFields()) != 0 {
		t.Fatalf("plain object lists must not register as secret entry lists: %+v", s.EntryListFields())
	}
	objLists := s.ObjectListFields()
	if len(objLists) != 2 || objLists[0].Name != "aliases" || objLists[1].Name != "routes" {
		t.Fatalf("ObjectListFields = %+v", objLists)
	}
	raw, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	wire := string(raw)
	for _, want := range []string{
		`"format":"model","launcher_field":"default_launcher"`,
		`"format":"effort","model_field":"default_model"`,
		`"format":"model","launcher_field":"launcher","machine_field":"machine"`,
		`"format":"effort","model_field":"model"`,
	} {
		if !strings.Contains(wire, want) {
			t.Fatalf("wire schema missing %s:\n%s", want, wire)
		}
	}
	if strings.Contains(wire, `"from_kv"`) || strings.Contains(wire, `"x-from-kv"`) {
		t.Fatalf("x-from-kv leaked into wire schema: %s", wire)
	}

	// Valid structured config passes without host-minted _id.
	good := `{"default_launcher":"synth-gw","default_model":"synth/model-1","default_effort":"xhigh","aliases":[{"prefix":"/beta","launcher":"synth-gw","model":"synth-m2","effort":"max","machine":"box-1","permission_mode":"default"}],"routes":[{"prefix":"/work","target":"session","launcher":"synth-codex","dir":"/tmp/project"}]}`
	if err := s.Check(json.RawMessage(good)); err != nil {
		t.Fatalf("valid config rejected: %v", err)
	}

	// Explicit empty array disables default aliases; absent key restores default.
	effEmpty := string(s.Effective(json.RawMessage(`{"aliases":[]}`)))
	if !strings.Contains(effEmpty, `"aliases":[]`) {
		t.Fatalf("explicit empty array was overwritten by default: %s", effEmpty)
	}
	effDefault := string(s.Effective(json.RawMessage(`{}`)))
	if !strings.Contains(effDefault, `"/alpha"`) {
		t.Fatalf("absent key did not fill default: %s", effDefault)
	}

	// Indexed field errors on invalid values.
	for bad, wantPath := range map[string]string{
		`{"default_model":"bad model"}`:                         "default_model",
		`{"default_effort":"turbo"}`:                            "default_effort",
		`{"aliases":[{"launcher":"synth-gw"}]}`:                 "aliases[0].prefix",
		`{"aliases":[{"prefix":"/x","model":"bad model"}]}`:     "aliases[0].model",
		`{"aliases":[{"prefix":"/x","effort":"super"}]}`:        "aliases[0].effort",
		`{"aliases":[{"_id":"entry_1","prefix":"/x"}]}`:         "aliases[0]._id",
		`{"routes":[{"prefix":"/x","target":"unknown"}]}`:       "routes[0].target",
		`{"aliases":[{"prefix":"/x","launcher":"  spaced  "}]}`: "aliases[0].launcher",
		`{"aliases":[{"prefix":"/x","effort":" high "}]}`:       "aliases[0].effort",
	} {
		err := s.Check(json.RawMessage(bad))
		var fe *FieldError
		if !errors.As(err, &fe) || fe.Path != wantPath {
			t.Errorf("%s: got %v, want FieldError path %s", bad, err, wantPath)
		}
	}
}

func TestSchemaModelEffortLinkValidation(t *testing.T) {
	for name, props := range map[string]string{
		"model missing launcher field": `{"model":{"type":"string","format":"model"}}`,
		"model refs unknown launcher":  `{"model":{"type":"string","format":"model","x-launcher-field":"missing"}}`,
		"model refs non-launcher":      `{"name":{"type":"string"},"model":{"type":"string","format":"model","x-launcher-field":"name"}}`,
		"model refs non-machine":       `{"launcher":{"type":"string","format":"launcher"},"host":{"type":"string"},"model":{"type":"string","format":"model","x-launcher-field":"launcher","x-machine-field":"host"}}`,
		"effort missing model field":   `{"effort":{"type":"string","format":"effort"}}`,
		"effort refs non-model":        `{"launcher":{"type":"string","format":"launcher"},"effort":{"type":"string","format":"effort","x-model-field":"launcher"}}`,
		"launcher-field on plain str":  `{"launcher":{"type":"string","format":"launcher"},"note":{"type":"string","x-launcher-field":"launcher"}}`,
		"model-field on plain str":     `{"launcher":{"type":"string","format":"launcher"},"model":{"type":"string","format":"model","x-launcher-field":"launcher"},"note":{"type":"string","x-model-field":"model"}}`,
		"model with enum":              `{"launcher":{"type":"string","format":"launcher"},"model":{"type":"string","format":"model","x-launcher-field":"launcher","enum":["a"]}}`,
		"effort with enum":             `{"launcher":{"type":"string","format":"launcher"},"model":{"type":"string","format":"model","x-launcher-field":"launcher"},"effort":{"type":"string","format":"effort","x-model-field":"model","enum":["high"]}}`,
		"object list missing bound":    `{"rows":{"type":"array","items":{"type":"object","properties":{"prefix":{"type":"string"}}}}}`,
		"object list nested object":    `{"rows":{"type":"array","maxItems":4,"items":{"type":"object","properties":{"nested":{"type":"object","properties":{"a":{"type":"string"}}}}}}}`,
		"object list bad kv head":      `{"rows":{"type":"array","maxItems":4,"x-from-kv":{"head":"missing"},"items":{"type":"object","properties":{"prefix":{"type":"string"}}}}}`,
		"object list bad kv alias":     `{"rows":{"type":"array","maxItems":4,"x-from-kv":{"head":"prefix","aliases":{"prefix":"name"}},"items":{"type":"object","properties":{"prefix":{"type":"string"},"name":{"type":"string"}}}}}`,
		"kv on string array":           `{"rows":{"type":"array","maxItems":4,"x-from-kv":{"head":"prefix"},"items":{"type":"string"}}}`,
	} {
		t.Run(name, func(t *testing.T) {
			raw := `{"type":"object","properties":` + props + `}`
			if _, err := ParseSchema(json.RawMessage(raw)); err == nil {
				t.Fatalf("invalid schema parsed: %s", raw)
			}
		})
	}
}

func TestKVStringListMigrationAndRollback(t *testing.T) {
	oldManifest := &Manifest{
		ID: "example-routes",
		Configuration: json.RawMessage(`{"type":"object","properties":{
			"aliases":{"type":"array","items":{"type":"string"}},
			"routes":{"type":"array","items":{"type":"string"}}
		}}`),
	}
	nextManifest := &Manifest{
		ID:            "example-routes",
		Configuration: json.RawMessage(objectListSchema),
	}

	legacy := json.RawMessage(`{
		"aliases":[
			"/fast=launcher=synth-gw,model=synth-m1,effort=HIGH,machine_id=mac-1,permission_mode=default",
			"/conv=conversation,launcher=synth-gw,model=synth-m2"
		],
		"routes":[
			"/main=main",
			"/work=target=session,launcher=synth-codex,model=synth-c1,effort=max,cwd=/tmp/repo,host=herdr,machine_id=mac-2,permission_mode=bypassPermissions"
		]
	}`)
	migrated, declared, err := migrateFixedSlots(oldManifest, nextManifest, legacy, nil)
	if err != nil || !declared {
		t.Fatalf("migrateFixedSlots: declared=%v err=%v", declared, err)
	}
	nextSchema, err := ParseSchema(nextManifest.Configuration)
	if err != nil {
		t.Fatal(err)
	}
	if err := nextSchema.CheckSaved(migrated); err != nil {
		t.Fatalf("migrated config failed new schema check: %v\n%s", err, migrated)
	}
	var decoded struct {
		Aliases []map[string]string `json:"aliases"`
		Routes  []map[string]string `json:"routes"`
	}
	if err := json.Unmarshal(migrated, &decoded); err != nil {
		t.Fatal(err)
	}
	if len(decoded.Aliases) != 2 || decoded.Aliases[0]["prefix"] != "/fast" || decoded.Aliases[0]["effort"] != "high" || decoded.Aliases[0]["machine"] != "mac-1" || decoded.Aliases[1]["prefix"] != "/conv" {
		t.Fatalf("migrated aliases = %+v", decoded.Aliases)
	}
	if len(decoded.Routes) != 2 || decoded.Routes[0]["prefix"] != "/main" || decoded.Routes[0]["target"] != "main" || decoded.Routes[1]["dir"] != "/tmp/repo" || decoded.Routes[1]["machine"] != "mac-2" {
		t.Fatalf("migrated routes = %+v", decoded.Routes)
	}

	// Empty array stays empty (preserves "clear to disable").
	emptyMigrated, declared, err := migrateFixedSlots(oldManifest, nextManifest, json.RawMessage(`{"aliases":[]}`), nil)
	if err != nil || !declared || !strings.Contains(string(emptyMigrated), `"aliases":[]`) {
		t.Fatalf("empty array migration: declared=%v err=%v out=%s", declared, err, emptyMigrated)
	}

	// Rollback converts structured objects back to key=value strings cleanly.
	rolledBack, err := rollbackFixedSlots(nextManifest, oldManifest, migrated)
	if err != nil {
		t.Fatalf("rollbackFixedSlots: %v", err)
	}
	var prev struct {
		Aliases []string `json:"aliases"`
		Routes  []string `json:"routes"`
	}
	if err := json.Unmarshal(rolledBack, &prev); err != nil {
		t.Fatal(err)
	}
	if len(prev.Aliases) != 2 || !strings.HasPrefix(prev.Aliases[0], "/fast=launcher=synth-gw,model=synth-m1,effort=high,machine=mac-1,permission_mode=default") {
		t.Fatalf("rolled back aliases = %+v", prev.Aliases)
	}
	if len(prev.Routes) != 2 || prev.Routes[0] != "/main=target=main" {
		t.Fatalf("rolled back routes = %+v", prev.Routes)
	}

	// Rollback refuses values containing "," or "=" so rollback cannot silently corrupt data.
	lossy := json.RawMessage(`{"routes":[{"prefix":"/work","target":"session","dir":"/tmp/a,b"}]}`)
	if _, err := rollbackFixedSlots(nextManifest, oldManifest, lossy); err == nil {
		t.Fatal("expected rollback refusal for dir containing comma")
	}
}

func TestObjectListSecretWarning(t *testing.T) {
	m := Manifest{Configuration: json.RawMessage(`{"type":"object","properties":{"rows":{"type":"array","maxItems":2,"items":{"type":"object","properties":{"password":{"type":"string"}}}}}}`)}
	if !strings.Contains(strings.Join(m.Lint(), " "), "rows[].password") {
		t.Fatal("missing plaintext warning")
	}
}
