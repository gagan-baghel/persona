package convpins

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDirectionFileNodeArgs(t *testing.T) {
	for _, tc := range []struct {
		params, mid, sid, errText string
		target                    *string
	}{
		{params: `{"session_id":"s1","direction":"d1"}`, mid: "node", sid: "s1", target: ptr("d1")},
		{params: `{"machine_id":" box ","session_id":"s1","direction":""}`, mid: "box", sid: "s1", target: ptr("")},
		{params: `{"session_id":"s1","direction":null}`, mid: "node", sid: "s1"},
		{params: `{"session_id":"s1"}`, errText: "direction is required (string or null)"},
		{params: `{"session_id":"s1","direction":5}`, errText: "direction: "},
		{params: `not json`, errText: "arguments: "},
	} {
		mid, sid, target, err := DirectionFileNodeArgs(json.RawMessage(tc.params), "node")
		if tc.errText != "" {
			if err == nil || !strings.HasPrefix(err.Error(), tc.errText) {
				t.Fatalf("%s: error %v, want it to start with %q", tc.params, err, tc.errText)
			}
			continue
		}
		if err != nil || mid != tc.mid || sid != tc.sid || (target == nil) != (tc.target == nil) || target != nil && *target != *tc.target {
			t.Fatalf("%s: %q %q %v %v", tc.params, mid, sid, target, err)
		}
	}
}

func TestDirectionFilingNode(t *testing.T) {
	book := map[[2]string]string{{"mac", "filed"}: "lead_a", {"mac", "own"}: ""}
	var asked [][2]string
	read := func(params string, bookErr error) assistantwire.DirectionFilingReply {
		return DirectionFilingNode(json.RawMessage(params), "old-mac",
			func(m string) string { return strings.TrimPrefix(m, "old-") },
			func(sid string) bool { return sid != "" && !strings.Contains(sid, "/") },
			func(k [2]string) (string, bool, error) {
				asked = append(asked, k)
				dir, ok := book[k]
				return dir, ok, bookErr
			},
			func(id string) string { return map[string]string{"lead_a": "release"}[id] })
	}
	direction := func(r assistantwire.DirectionFilingReply) any {
		if r.Direction == nil {
			return nil
		}
		return *r.Direction
	}

	if r := read(`{"session_id":" filed "}`, nil); r.Status != assistantwire.DirectionFileOK || direction(r) != "lead_a" || r.Project != "release" {
		t.Fatalf("filed, calling node's computer: %+v", r)
	}
	if r := read(`{"machine_id":"old-mac","session_id":"own"}`, nil); direction(r) != "" || r.Project != "" {
		t.Fatalf("on its own: %+v", r)
	}
	if r := read(`{"machine_id":"other","session_id":"filed"}`, nil); r.Status != assistantwire.DirectionFileOK || r.Direction != nil {
		t.Fatalf("another computer's session is not filed: %+v", r)
	}
	if want := [][2]string{{"mac", "filed"}, {"mac", "own"}, {"other", "filed"}}; len(asked) != 3 || asked[0] != want[0] || asked[1] != want[1] || asked[2] != want[2] {
		t.Fatalf("book keys %v, want %v", asked, want)
	}
	if r := read(`{"session_id":"filed"}`, errors.New("book unreadable")); r.Status != assistantwire.DirectionFileUnavailable || r.Message != "book unreadable" {
		t.Fatalf("unreadable book: %+v", r)
	}
	asked = nil
	for _, params := range []string{`{"session_id":""}`, `{"session_id":"a/b"}`, `{}`, `not json`} {
		if r := read(params, nil); r.Status != assistantwire.DirectionFileInvalid || r.Message == "" {
			t.Fatalf("%s: %+v, want invalid", params, r)
		}
	}
	if len(asked) != 0 {
		t.Fatalf("invalid arguments read the book: %v", asked)
	}
	wire, _ := json.Marshal(read(`{"session_id":"nobody"}`, nil))
	if string(wire) != `{"status":"ok","direction":null}` {
		t.Fatalf("not filed on the wire: %s", wire)
	}
}

func ptr(s string) *string { return &s }
