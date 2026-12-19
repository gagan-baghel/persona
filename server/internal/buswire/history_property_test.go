package buswire_test

import (
	"context"
	"encoding/json"
	"errors"
	"math/rand/v2"
	"reflect"
	"strconv"
	"testing"

	"github.com/nwverse/persona/server/internal/buswire"
	"github.com/nwverse/persona/server/internal/extwire"
)

// c4048302c9bd6c344b9abe07a551bcfe63cafa05 (#16651) introduced these seven
// typed extension calls. Their legacy names, parameter projections and acknowledgments are wire contracts.
func TestTypedMethodHistory(t *testing.T) {
	r := rand.New(rand.NewPCG(0x6d0cc91854adff36, 0x4e45542d41554431))
	for trace := range 128 {
		source := "ref" + strconv.Itoa(r.IntN(4))
		if trace == 0 {
			source = ""
		}
		ref := map[string]any{"source": source}
		bundle := map[string]any{"source": source, "kind": "mail", "data": map[string]any{"value": source}}
		query := map[string]any{"hash": source, "method": "GET", "path": "/", "pattern": ""}
		auth := map[string]any{"ok": r.IntN(2) == 0}
		call := map[string]any{"method": "example.read"}
		who := map[string]any{"hub": "h", "principal": "p", "connection": source, "role": "full"}
		if trace > 0 && r.IntN(2) == 0 {
			auth["owner"] = r.IntN(2) == 0
			auth["scopes"] = []string{"read"}
			call["params"] = map[string]any{"source": source}
			who["paired"] = true
		}
		var fault error
		if trace > 0 && r.IntN(3) == 0 {
			fault = errors.New("refused")
		}
		checkCall(t, extwire.AuthorizeMethod, "extensions.authorize", query, auth, fault)
		checkCall(t, extwire.HubCallMethod, "extensions.hub_call", call, bundle, fault)
		checkCall(t, extwire.SourceExportMethod, "extensions.source_export", ref, bundle, fault)
		checkCall(t, extwire.SourceImportMethod, "extensions.source_import", bundle, ref, fault)
		checkCall(t, extwire.SourceReleaseMethod, "extensions.source_release", ref, nil, fault)
		checkCall(t, extwire.UIStreamMethod, "extensions.ui_stream", map[string]any{"who": who, "envelope": nil}, nil, fault)
		checkCall(t, extwire.AcceptMethod, "extensions.accept", map[string]any{"id": source}, nil, fault)
	}
}

func checkCall[P, R any](t *testing.T, m buswire.Method[P, R], name string, params, reply map[string]any, fault error) {
	t.Helper()
	request, _ := json.Marshal(params)
	raw, _ := json.Marshal(reply)
	var p P
	var want R
	if err := json.Unmarshal(request, &p); err != nil {
		t.Fatal(err)
	}
	if reply != nil && fault == nil {
		if err := json.Unmarshal(raw, &want); err != nil {
			t.Fatal(err)
		}
	}
	var expected any
	if err := json.Unmarshal(request, &expected); err != nil {
		t.Fatal(err)
	}
	ctx := t.Context()
	calls := 0
	got, err := buswire.Call(ctx, callerFunc(func(c context.Context, method string, wire, out any) error {
		calls++
		b, e := json.Marshal(wire)
		var actual any
		if e != nil || json.Unmarshal(b, &actual) != nil || !reflect.DeepEqual(actual, expected) || c != ctx || method != name || (out == nil) != (reply == nil) {
			t.Fatalf("%s: sent %s %s, expected %s; destination %T", name, method, b, request, out)
		}
		if fault != nil || out == nil {
			return fault
		}
		// Typed replies ignore an unknown field. A raw nested result carries it through unchanged.
		if name != "extensions.hub_call" {
			b = append(append([]byte{}, raw[:len(raw)-1]...), []byte(`,"future":true}`)...)
		} else {
			b = raw
		}
		return json.Unmarshal(b, out)
	}), m, p)
	if calls != 1 || err != fault || !reflect.DeepEqual(got, want) {
		t.Fatalf("%s: calls=%d result=%+v error=%v; want %+v/%v", name, calls, got, err, want, fault)
	}
}
