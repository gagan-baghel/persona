package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// wireCorpusFiles are the recorded corpora, one per release (wire_corpus_test.go says how to record one).
const wireCorpusFiles = "testdata/wire-corpus-*.json"

// retiredWireFields are the fields of a release's message that today's code no longer reads or writes on purpose, by
// type and JSON path, each with the docs/protocol/rolling-upgrade-compatibility.md row that says what an older peer
// gets instead.
var retiredWireFields = map[string]map[string]string{
	"assistantwire.Hello": {".web_bundle_review_selection": "Custom Web page authorization (#31301)"},
}

// wireLeaves are a JSON value's leaves by path (".a.b[0]"), each as its JSON text: scalars, and empty objects and
// lists.
func wireLeaves(t *testing.T, raw []byte) map[string]string {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	out := map[string]string{}
	var walk func(string, any)
	walk = func(path string, v any) {
		switch x := v.(type) {
		case map[string]any:
			if len(x) == 0 {
				out[path] = "{}"
			}
			for k, e := range x {
				walk(path+"."+k, e)
			}
		case []any:
			if len(x) == 0 {
				out[path] = "[]"
			}
			for i, e := range x {
				walk(fmt.Sprintf("%s[%d]", path, i), e)
			}
		default:
			b, _ := json.Marshal(x)
			out[path] = string(b)
		}
	}
	walk("", v)
	return out
}

// Messages of the previous release meet today's code both ways, for every type in the corpus (wire_corpus_test.go),
// without a build of that release: its recorded messages (testdata) are what its hub, manager, node or app sends, with
// every field the type had.
//
//   - Today's code reads each one, and what it writes back has every field the release sent, under the same key, at
//     the same value: an older peer's message is understood (nothing renamed, retyped or refused), and a peer that
//     passes it on (the hub relaying a node's sessions to the apps) loses nothing an older reader needs. A zero
//     value ("", 0, false, null, {}, []) may be left out, which a reader takes the same way.
//   - Where today's code writes a field of its own messages that the release reads, it is of the JSON type the
//     release reads.
//   - Today's node and manager accept the release's manager and node in the handshake (replayHandshake).
//
// A field taken out on purpose is listed in retiredWireFields with the compatibility row that covers it. A type taken
// out of the corpus fails: the release still sends it.
func TestWireCorpusReplay(t *testing.T) {
	files, err := filepath.Glob(wireCorpusFiles)
	if err != nil || len(files) == 0 {
		t.Fatalf("no recorded wire corpus (%s): %v", wireCorpusFiles, err)
	}
	today := wireCorpus()
	for _, release := range []string{"v0.9.1", "v0.16.0"} {
		if !slices.Contains(files, "testdata/wire-corpus-"+release+".json") {
			t.Fatalf("missing %s wire corpus", release)
		}
	}
	for _, file := range files {
		release := strings.TrimSuffix(strings.TrimPrefix(filepath.Base(file), "wire-corpus-"), ".json")
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var recorded map[string]json.RawMessage
		if err := json.Unmarshal(raw, &recorded); err != nil {
			t.Fatalf("%s: %v", file, err)
		}
		if release == "v0.16.0" {
			t.Run(release+"/app", func(t *testing.T) { replayApp(t, recorded) })
		}
		names := make([]string, 0, len(recorded))
		for name := range recorded {
			names = append(names, name)
		}
		sort.Strings(names)
		if _, ok := recorded[wireHandshakeName]; !ok {
			t.Errorf("%s has no %s", file, wireHandshakeName)
		}
		for _, name := range names {
			t.Run(release+"/"+name, func(t *testing.T) {
				if name == wireHandshakeName {
					replayHandshake(t, release, recorded[name])
					return
				}
				value, ok := today[name]
				if !ok {
					t.Fatalf("%s's %s is no longer in the corpus (wireCorpus): its peers still send it", release, name)
				}
				replayWireMessage(t, release, name, value, recorded[name])
			})
		}
	}
}

func replayApp(t *testing.T, frames map[string]json.RawMessage) {
	t.Helper()
	var client struct {
		Type, Platform, Version string
		Features                []string
		Protocol                int `json:"client_protocol"`
	}
	var hello struct {
		Type     string
		Protocol int
		Features []string
		Version  string `json:"server_version"`
		Minimum  int    `json:"min_client_protocol"`
	}
	var conflict struct{ Code, Error string }
	decode := func(name string, value any) {
		if err := json.Unmarshal(frames[name], value); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		delete(frames, name)
	}
	decode("app.client_hello", &client)
	decode("app.hello", &hello)
	if client.Type != "client_hello" || client.Platform != "web" || client.Version == "" || client.Protocol != 0 ||
		hello.Type != "hello" || hello.Version != "v0.16.0" || hello.Protocol != 1 || hello.Minimum != 0 ||
		!slices.Contains(client.Features, "managers") || !slices.Contains(hello.Features, "locale") {
		t.Fatalf("incompatible legacy handshake: %+v / %+v", client, hello)
	}
	var settings proto.ReadSettingsResponse
	decode("app.read_settings", &settings)
	if !settings.Manual || !settings.CanWrite {
		t.Fatalf("lost read settings from the release's PUT: %+v", settings)
	}
	decode("app.update_conflict", &conflict)
	current := apierr.LocalizedBody(http.StatusConflict, "", i18n.Err("hub-selfupdate.err_no_update"), i18n.En)
	if conflict.Code != current["code"] || conflict.Error != current["error"] {
		t.Fatalf("update refusal changed: %+v -> %v", conflict, current)
	}
}

func replayWireMessage(t *testing.T, release, name string, value any, old []byte) {
	retired := retiredWireFields[name]
	sent := wireLeaves(t, old)
	paths := make([]string, 0, len(sent))
	for path := range sent {
		if _, ok := retired[path]; !ok {
			paths = append(paths, path)
		}
	}
	sort.Strings(paths)

	read := reflect.New(reflect.TypeOf(value))
	if err := json.Unmarshal(old, read.Interface()); err != nil {
		t.Fatalf("today's %s does not read %s's: %v", name, release, err)
	}
	passed, err := json.Marshal(read.Interface())
	if err != nil {
		t.Fatal(err)
	}
	again := wireLeaves(t, passed)
	for _, path := range paths {
		got, ok := again[path]
		if ok && got == sent[path] || !ok && zeroLeaf(sent[path]) {
			continue
		}
		t.Errorf("%s's %s%s = %s: today's code reads it and writes %s", release, name, path, sent[path], shown(got, ok))
	}

	current, err := wireMessage(value)
	if err != nil {
		t.Fatal(err)
	}
	writes := wireLeaves(t, current)
	for _, path := range paths {
		if got, ok := writes[path]; ok && jsonKind(got) != jsonKind(sent[path]) && jsonKind(got) != "null" {
			t.Errorf("%s reads %s%s as a %s: today's code writes %s", release, name, path, jsonKind(sent[path]), got)
		}
	}
}

// replayHandshake holds today's node handshake to the release's, by the terms nodeproto states: a node and a manager
// work together while their protocol ranges overlap and the node announces what the manager requires; a capability's
// name is never dropped without a protocol bump.
func replayHandshake(t *testing.T, release string, raw []byte) {
	var old wireHandshake
	if err := json.Unmarshal(raw, &old); err != nil {
		t.Fatal(err)
	}
	now := currentHandshake()
	if old.Version < now.MinVersion || now.Version < old.MinManagerVersion {
		t.Errorf("today's manager (protocol %d, drives nodes from %d) and %s's node (protocol %d, answers managers from %d) do not overlap",
			now.Version, now.MinVersion, release, old.Version, old.MinManagerVersion)
	}
	if now.Version < old.MinVersion || old.Version < now.MinManagerVersion {
		t.Errorf("%s's manager (protocol %d, drives nodes from %d) and today's node (protocol %d, answers managers from %d) do not overlap",
			release, old.Version, old.MinVersion, now.Version, now.MinManagerVersion)
	}
	for _, c := range now.Required {
		if !slices.Contains(old.Announced, c) {
			t.Errorf("today's manager requires %q, which %s's node does not announce", c, release)
		}
	}
	for _, c := range old.Required {
		if !slices.Contains(now.Announced, c) {
			t.Errorf("%s's manager requires %q, which today's node does not announce", release, c)
		}
	}
	if now.Version == old.Version {
		for _, c := range old.Announced {
			if !slices.Contains(now.Announced, c) {
				t.Errorf("%s's node announces %q and today's does not, at the same protocol %d", release, c, now.Version)
			}
		}
	}
}

// zeroLeaf: a leaf a reader takes the same way as no key at all.
func zeroLeaf(leaf string) bool {
	switch leaf {
	case `""`, "0", "false", "null", "{}", "[]":
		return true
	}
	return false
}

// jsonKind is a JSON leaf's type: string, number, bool, null, object or list.
func jsonKind(leaf string) string {
	switch {
	case leaf == "null":
		return "null"
	case leaf == "true" || leaf == "false":
		return "bool"
	case strings.HasPrefix(leaf, `"`):
		return "string"
	case leaf == "{}":
		return "object"
	case leaf == "[]":
		return "list"
	default:
		return "number"
	}
}

func shown(leaf string, ok bool) string {
	if !ok {
		return "nothing there"
	}
	return leaf
}
