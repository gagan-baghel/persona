package wire

import (
	"encoding/json"
	"testing"
)

func TestViewNoCache(t *testing.T) {
	for _, test := range []struct {
		raw     string
		noCache bool
	}{
		{`{"sections":[]}`, false},
		{`{"sections":[],"no_cache":false}`, false},
		{`{"sections":[],"no_cache":true}`, true},
	} {
		view, err := DecodeCheckedViewJSON([]byte(test.raw))
		if err != nil {
			t.Fatalf("%s: %v", test.raw, err)
		}
		if view.NoCache != test.noCache {
			t.Fatalf("%s: NoCache = %t", test.raw, view.NoCache)
		}
		if err := CheckView(&view); err != nil {
			t.Fatal(err)
		}
	}
	for _, invalid := range []string{`"true"`, `1`, `null`} {
		if err := CheckViewJSON([]byte(`{"sections":[],"no_cache":` + invalid + `}`)); err == nil {
			t.Fatalf("accepted no_cache: %s", invalid)
		}
	}
}

func TestCheckViewJSONPreservesRequiredEmptyNativeFields(t *testing.T) {
	raw := []byte(`{"sections":[{"items":[{"type":"code","text":""},{"type":"table","columns":[{"title":""}],"rows":[]},{"type":"comment_thread","comments":[]},{"type":"file_tree","entries":[]}]}]}`)
	if err := CheckViewJSON(raw); err != nil {
		t.Fatal(err)
	}
	var view View
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	if err := CheckView(&view); err == nil {
		t.Fatal("legacy snapshot behavior unexpectedly changed")
	}
	for _, bad := range []string{
		`{"sections":[{"items":[{"type":"code"}]}]}`,
		`{"sections":[{"items":[{"type":"table","columns":[{"title":"A"}],"rows":[[]]}]}]}`,
		`{"sections":[{"items":[{"type":"field","name":"x","kind":"secret","label":"Secret","value":"filled"}]}]}`,
		`{"sections":[{"items":[{"type":"code","text":null}]}]}`,
	} {
		if err := CheckViewJSON([]byte(bad)); err == nil {
			t.Fatalf("accepted invalid source/semantics: %s", bad)
		}
	}
}
