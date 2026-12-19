package main

// The wire corpus: one message of each wire type below as a release's code writes it, recorded from that release and
// replayed against today's code by wire_replay_test.go (docs/protocol/rolling-upgrade-compatibility.md "Wire corpus").
//
// This file is also copied into a release's checkout to record its corpus, so it builds against that release too: it
// names only the types that release has, uses no helper of this package, and changes to wireFill mean recording the
// corpus again. To record a release's (after tagging it, from the repository root):
//
//	mkdir /tmp/persona-<tag> && git archive <tag> server sdk/go | tar -x -C /tmp/persona-<tag>
//	cp server/internal/compatprobe/wire_corpus_test.go /tmp/persona-<tag>/server/internal/compatprobe/
//	out=$PWD/server/internal/compatprobe/testdata/wire-corpus-<tag>.json
//	(cd /tmp/persona-<tag>/server && PERSONA_WIRE_CORPUS_OUT=$out go test -count=1 -run '^TestRecordWireCorpus$' ./internal/compatprobe)
//	rm -rf /tmp/persona-<tag>
//
// For a release with app captures, also set PERSONA_WIRE_APP_IN to the scrubbed JSON object from the
// release's Web client_hello, Hub WS hello, PUT read-settings and POST hub/update (409 with no candidate).

import (
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/proto"
)

// wireCorpus are the wire types whose messages cross versions (a hub, manager, node or app of one release with one of
// another), by name. A type added here is recorded with the next release. proto.Session is not here: its messages
// carry a pre-rename key, which only registered compatibility carriers may hold (scripts/compatibility-identifiers.json),
// and proto's compatibility tests check it.
func wireCorpus() map[string]any {
	return map[string]any{
		"proto.Item":                 proto.Item{},                 // a conversation's items: node → hub → apps
		"proto.Machine":              proto.Machine{},              // /api/v1/machines and machine events: hub → apps
		"proto.NodeInfo":             proto.NodeInfo{},             // node.info's answer, the node handshake: node → manager
		"proto.Interaction":          proto.Interaction{},          // questions, plans, permissions: node, manager → hub → apps
		"proto.Resolution":           proto.Resolution{},           // their answers: apps → hub → manager, node
		"assistantwire.Hello":        assistantwire.Hello{},        // manager.hello's answer: hub → manager
		"assistantwire.HTTPRequest":  assistantwire.HTTPRequest{},  // the apps' requests the hub relays to a manager
		"assistantwire.HTTPResponse": assistantwire.HTTPResponse{}, // a manager's answers to them
	}
}

// wireHandshakeName is the corpus's entry for the node handshake's constants: not a message, the terms a release's
// node and manager accept each other on (nodeproto's package doc).
const wireHandshakeName = "nodeproto.handshake"

// wireHandshake is that entry: the node protocol a build speaks (Version), the oldest node protocol its manager drives
// (MinVersion), the oldest manager protocol its node answers (MinManagerVersion), the capabilities its manager requires
// of a node and those its node announces.
type wireHandshake struct {
	Version           int      `json:"version"`
	MinVersion        int      `json:"min_version"`
	MinManagerVersion int      `json:"min_manager_version"`
	Required          []string `json:"required"`
	Announced         []string `json:"announced"`
}

// currentHandshake is this build's handshake.
func currentHandshake() wireHandshake {
	return wireHandshake{Version: nodeproto.Version, MinVersion: nodeproto.MinVersion, MinManagerVersion: nodeproto.MinManagerVersion,
		Required: nodeproto.Required, Announced: nodeproto.Announced}
}

// wireCorpusTime is every time in the corpus.
var wireCorpusTime = time.Date(2026, 11, 18, 9, 0, 0, 0, time.UTC)

// wireFill sets every exported field v reaches (to wireDepth) to a value made from its JSON path, so each field of the
// type is in the message, under its own key, with a value no other field has: a string is its path, a number the
// path's length, a bool true, a list and a map one element (the key "k").
func wireFill(v reflect.Value, path string, depth int) {
	const wireDepth = 7
	if depth > wireDepth {
		return
	}
	switch v.Type() {
	case reflect.TypeOf(time.Time{}):
		v.Set(reflect.ValueOf(wireCorpusTime))
		return
	case reflect.TypeOf(json.Number("")):
		v.SetString(fmt.Sprint(len(path)))
		return
	}
	// Raw JSON, json.RawMessage or a type over it that writes its bytes as they are (wire.ContextViewJSON), is a JSON
	// string: one byte would not be JSON. A plain []byte has no MarshalJSON and stays a list (base64).
	if raw := reflect.TypeOf(json.RawMessage{}); v.Kind() == reflect.Slice && v.Type().ConvertibleTo(raw) && v.Type().Implements(reflect.TypeOf((*json.Marshaler)(nil)).Elem()) {
		v.Set(reflect.ValueOf(json.RawMessage(`"raw` + path + `"`)).Convert(v.Type()))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString(path)
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		wireNumber(v, len(path))
	case reflect.Float32, reflect.Float64:
		v.SetFloat(float64(len(path)) + 0.5)
	case reflect.Pointer:
		p := reflect.New(v.Type().Elem())
		wireFill(p.Elem(), path, depth)
		v.Set(p)
	case reflect.Slice:
		s := reflect.MakeSlice(v.Type(), 1, 1)
		wireFill(s.Index(0), path+"[0]", depth+1)
		v.Set(s)
	case reflect.Array:
		for i := range v.Len() {
			wireFill(v.Index(i), fmt.Sprintf("%s[%d]", path, i), depth+1)
		}
	case reflect.Map:
		m := reflect.MakeMap(v.Type())
		key, elem := reflect.New(v.Type().Key()).Elem(), reflect.New(v.Type().Elem()).Elem()
		wireFill(key, "k", depth+1)
		wireFill(elem, path+".k", depth+1)
		m.SetMapIndex(key, elem)
		v.Set(m)
	case reflect.Interface:
		if v.NumMethod() == 0 {
			v.Set(reflect.ValueOf(path))
		}
	case reflect.Struct:
		for i := range v.NumField() {
			f := v.Type().Field(i)
			name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
			if !f.IsExported() || name == "-" {
				continue
			}
			if name == "" {
				name = f.Name
			}
			wireFill(v.Field(i), path+"."+name, depth+1)
		}
	}
}

// wireNumber sets the number v to n. A closed set over a number (wire.SectionFoldFlag) writes only its own values, so
// where its MarshalJSON refuses n, v is the largest value below n it writes; a plain number takes n as it is.
func wireNumber(v reflect.Value, n int) {
	for ; ; n-- {
		if v.CanInt() {
			v.SetInt(int64(n))
		} else {
			v.SetUint(uint64(n))
		}
		if _, err := json.Marshal(v.Addr().Interface()); err == nil || n == 0 {
			return
		}
	}
}

// wireMessage is value's type filled by wireFill, as this build writes it.
func wireMessage(value any) ([]byte, error) {
	v := reflect.New(reflect.TypeOf(value))
	wireFill(v.Elem(), "", 0)
	return json.Marshal(v.Interface())
}

// recordWireCorpus is the corpus as this build writes it: a JSON object of the messages by type name and the
// handshake, one per line. Each message must read back into its own type.
func recordWireCorpus() ([]byte, error) {
	corpus := wireCorpus()
	entries := map[string][]byte{}
	for name, value := range corpus {
		b, err := wireMessage(value)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		if err := json.Unmarshal(b, reflect.New(reflect.TypeOf(value)).Interface()); err != nil {
			return nil, fmt.Errorf("%s does not read its own message: %w", name, err)
		}
		entries[name] = b
	}
	handshake, err := json.Marshal(currentHandshake())
	if err != nil {
		return nil, err
	}
	entries[wireHandshakeName] = handshake
	if path := os.Getenv("PERSONA_WIRE_APP_IN"); path != "" {
		raw, err := os.ReadFile(path)
		if err != nil {
			return nil, err
		}
		var frames map[string]json.RawMessage
		if err := json.Unmarshal(raw, &frames); err != nil {
			return nil, err
		}
		for _, name := range []string{"app.client_hello", "app.hello", "app.read_settings", "app.update_conflict"} {
			if len(frames[name]) == 0 {
				return nil, fmt.Errorf("missing capture: %s", name)
			}
			entries[name] = frames[name]
		}
	}
	names := make([]string, 0, len(entries))
	for name := range entries {
		names = append(names, name)
	}
	sort.Strings(names)
	var out strings.Builder
	out.WriteString("{\n")
	for i, name := range names {
		key, _ := json.Marshal(name)
		fmt.Fprintf(&out, "%s: %s", key, entries[name])
		if i < len(names)-1 {
			out.WriteString(",")
		}
		out.WriteString("\n")
	}
	out.WriteString("}\n")
	return []byte(out.String()), nil
}

// TestRecordWireCorpus writes this build's corpus to $PERSONA_WIRE_CORPUS_OUT (the commands above); without it, it
// only checks the corpus can be made.
func TestRecordWireCorpus(t *testing.T) {
	b, err := recordWireCorpus()
	if err != nil {
		t.Fatal(err)
	}
	if out := os.Getenv("PERSONA_WIRE_CORPUS_OUT"); out != "" {
		if err := os.WriteFile(out, b, 0o644); err != nil {
			t.Fatal(err)
		}
	}
}
