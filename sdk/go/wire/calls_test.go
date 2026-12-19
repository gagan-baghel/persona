package wire

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// The plugin-side schemas' examples (examples/plugin: connector, kb) read into their types and write back the same,
// hold to their definitions, and those under invalid/ do not.
func TestPluginExamples(t *testing.T) {
	dir := filepath.Join("..", "..", "..", "schema", "extension", "examples", "plugin")
	if _, err := os.Stat(dir); err != nil {
		t.Skip("not in the main repository:", err) // an extension repository's copy of the SDK has no schema/
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*.json"))
	if len(files) == 0 {
		t.Fatal("no plugin examples")
	}
	for _, f := range files {
		def := strings.SplitN(filepath.Base(f), ".", 2)[0]
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateJSON(def, raw); err != nil {
			t.Errorf("%s: %v", filepath.Base(f), err)
		}
		mk, ok := newDef[def]
		if !ok {
			t.Errorf("%s: no type %s", filepath.Base(f), def)
			continue
		}
		v := mk()
		if err := json.Unmarshal(raw, v); err != nil {
			t.Fatalf("%s: %v", filepath.Base(f), err)
		}
		out, _ := json.Marshal(v)
		var want, got any
		_ = json.Unmarshal(raw, &want)
		_ = json.Unmarshal(out, &got)
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: round trip differs\nwant %s\n got %s", filepath.Base(f), raw, out)
		}
	}
	invalid, _ := filepath.Glob(filepath.Join(dir, "invalid", "*.json"))
	if len(invalid) == 0 {
		t.Fatal("no invalid plugin examples")
	}
	for _, f := range invalid {
		raw, _ := os.ReadFile(f)
		if ValidateJSON(strings.SplitN(filepath.Base(f), ".", 2)[0], raw) == nil {
			t.Errorf("%s: holds, but should not", filepath.Base(f))
		}
	}
}

func TestCallsNameTheirDefinitions(t *testing.T) {
	for name, c := range Calls {
		if c.Name != name || (c.From != "hub" && c.From != "program") {
			t.Errorf("%s: %+v", name, c)
		}
		for _, def := range []string{c.Params, c.Result} {
			if _, ok := newDef[def]; def != "" && !ok {
				t.Errorf("%s: no definition %s", name, def)
			}
		}
	}
}

func TestValidateCalls(t *testing.T) {
	// A null is absent: Go writes a nil list as null.
	if err := ValidateResult("connector.thread.page", json.RawMessage(`{"chat":{"id":"c","name":"C","kind":"dm","labels":null},"messages":[]}`)); err != nil {
		t.Errorf("null list: %v", err)
	}
	if err := ValidateParams("connector.status", json.RawMessage(`{}`)); err == nil {
		t.Error("params without the contribution hold")
	}
	if err := ValidateParams("connector.status", json.RawMessage(`{"contribution":"example"}`)); err != nil {
		t.Error(err)
	}
	if err := ValidateResult("connector.logout", json.RawMessage(`{"extra":1}`)); err == nil {
		t.Error("an empty answer with a field holds")
	}
	if err := ValidateResult("connector.group.tool", json.RawMessage(`[1,2]`)); err != nil {
		t.Errorf("group.tool answers any JSON: %v", err)
	}
	if err := ValidateResult("connector.changed", json.RawMessage(`{}`)); err == nil {
		t.Error("an event's answer")
	}
	if err := ValidateParams("connector.nonexistent", json.RawMessage(`{}`)); err == nil {
		t.Error("an unknown call")
	}
}

// What the hub sends and reads holds, nulls included: Go writes a nil list, map or pointer as null, and the hub
// reads null as empty (a list, an object) or absent; a null answer is {}.
func TestValidateReadsNullsAsTheHub(t *testing.T) {
	holds := []struct{ name, raw string }{
		// a new event: meta null, the hub's own call
		{"connector.group.append", `{"contribution":"x","thread":"t","event":"","meta":null,"messages":["m"]}`},
		{"connector.group.fallback", `{"contribution":"x","thread":"t","batch":"b","events":[{"id":"e","meta":null,"done":false}]}`},
	}
	for _, c := range holds[:2] {
		if err := ValidateParams(c.name, json.RawMessage(c.raw)); err != nil {
			t.Errorf("%s %s: %v", c.name, c.raw, err)
		}
	}
	answers := []struct{ name, raw string }{
		{"connector.thread.page", `{"chat":{"id":"c","name":"C","kind":"dm"},"messages":null}`},
		{"connector.manifest", `{"protocol":2,"id":"x","name":"X","capabilities":null}`},
		{"kb.list", `{"items":null,"tags":null,"total":0}`},
		{"connector.group.fallback", `{"assign":null,"new":null}`},
		{"channel.typing", `null`},
		{"kb.owner", `{"name":"","aliases":null,"handles":null}`},
		{"connector.secrets.delete", `null`},
		// a nil pointer to an optional object: absent, even when the object has required fields
		{"connector.thread.page", `{"chat":{"id":"c","name":"C","kind":"pr","author":null,"branch":null},"messages":[{"id":"1","at":"2026-11-04T08:00:00Z","sender":{"name":"A"},"reply_to":null,"code":null}],"before":null}`},
		{"connector.login.step", `{"step":"scan","kind":"qr","qr":null}`},
		{"connector.snapshot.get", `{"chats":null,"meetings":null}`},
		// a nil map is an empty one
		{"connector.inbox.settle", `{"settled":null}`},
	}
	for _, c := range answers {
		if err := ValidateResult(c.name, json.RawMessage(c.raw)); err != nil {
			t.Errorf("%s %s: %v", c.name, c.raw, err)
		}
	}
	// A null where a string or a struct with required fields is wanted is still wrong.
	for _, c := range []struct{ name, raw string }{
		{"connector.status", `{"state":null}`},
		{"connector.status", `null`},
		{"connector.thread.page", `{"chat":null,"messages":[]}`},
	} {
		if err := ValidateResult(c.name, json.RawMessage(c.raw)); err == nil {
			t.Errorf("%s %s holds", c.name, c.raw)
		}
	}
}

func TestValidateChannelReceiveDefaults(t *testing.T) {
	examples := []struct {
		name, fields string
		valid        bool
	}{
		{"legacy", "", true},
		{"direct", `,"chat_id":"oc_dm","chat_kind":"direct"`, true},
		{"group", `,"chat_id":"oc_group","chat_kind":"group"`, true},
		{"topic", `,"chat_id":"oc_group","chat_kind":"topic","topic_id":"omt_1"`, true},
		{"invalid chat kind", `,"chat_kind":"channel"`, false},
		{"defaults", `,"default_tags":[" work ","","work"],"tier":"@fast"`, true},
		{"empty defaults", `,"default_tags":[],"tier":""`, true},
		{"tag limits", `,"default_tags":["` + strings.Repeat("界", 32) + `"` + strings.Repeat(`,"tag"`, 9) + `]`, true},
		{"tags not an array", `,"default_tags":"work"`, false},
		{"tag not a string", `,"default_tags":[1]`, false},
		{"tag too long", `,"default_tags":["` + strings.Repeat("界", 33) + `"]`, false},
		{"too many tags", `,"default_tags":["tag"` + strings.Repeat(`,"tag"`, 10) + `]`, false},
		{"tier not a string", `,"tier":1`, false},
		{"single computer", `,"machine_id":"worker-a"`, true},
		{"candidate computers", `,"candidate_machines":["worker-a","worker-b"]`, true},
		{"both computer hints", `,"machine_id":"worker-a","candidate_machines":[]`, true},
		{"computer not a string", `,"machine_id":42`, false},
		{"candidates not an array", `,"candidate_machines":"worker-a"`, false},
		{"candidate not a string", `,"candidate_machines":[42]`, false},
		{"candidate limit", `,"candidate_machines":["box"` + strings.Repeat(`,"box"`, 31) + `]`, true},
		{"too many candidates", `,"candidate_machines":["box"` + strings.Repeat(`,"box"`, 32) + `]`, false},
	}
	for _, example := range examples {
		t.Run(example.name, func(t *testing.T) {
			raw := json.RawMessage(`{"contribution":"chat","message":{"id":"1","text":"hello","thread":"topic"` + example.fields + `}}`)
			if err := ValidateParams("channel.receive", raw); (err == nil) != example.valid {
				t.Fatalf("ValidateParams = %v, want valid = %t", err, example.valid)
			}
		})
	}
}

// assistant.event's params are strict and bounded, as the hub holds them.
func TestValidateAssistantEvent(t *testing.T) {
	for _, ok := range []string{
		`{"key":"k","title":"t"}`,
		`{"key":"k","title":"t","severity":"critical","body":"b","action_hint":"a","state":"firing","replace":false}`,
	} {
		if err := ValidateParams("assistant.event", json.RawMessage(ok)); err != nil {
			t.Errorf("%s: %v", ok, err)
		}
	}
	for _, bad := range []string{
		`{"title":"t"}`,                          // no key
		`{"key":"k"}`,                            // no title
		`{"key":"","title":"t"}`,                 // empty key
		`{"key":"k","title":"t","severity":"x"}`, // unknown severity
		`{"key":"k","title":"t","extra":1}`,      // strict
		`{"key":"k","title":"` + strings.Repeat("x", 201) + `"}`,
		`{"key":"k","title":"t","body":"` + strings.Repeat("x", 4001) + `"}`,
	} {
		if err := ValidateParams("assistant.event", json.RawMessage(bad)); err == nil {
			t.Errorf("%.60s: holds, but should not", bad)
		}
	}
	if err := ValidateResult("assistant.event", json.RawMessage(`{"delivery":"replaced"}`)); err != nil {
		t.Error(err)
	}
	if err := ValidateResult("assistant.event", json.RawMessage(`{"delivery":"sent"}`)); err == nil {
		t.Error("an unknown delivery holds")
	}
}
