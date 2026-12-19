package settingshape

import (
	"encoding/json"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

type sample struct {
	Name    string         `json:"name"`
	Counts  map[string]int `json:"counts,omitempty"`
	Seen    time.Time      `json:"seen"`
	Skipped string         `json:"-"`
	Inner
	Hidden  string `json:"-,"`
	private int
}

type Inner struct {
	Enabled bool `json:"enabled"`
}

func TestUnknownMembersSurviveReadModifyWrite(t *testing.T) {
	in := `{"name":"a","enabled":true,"future":{"nested":[1,{"x":"y"}]},"seen":"2026-12-01T09:00:00Z","new_flag":false}`
	var p Preserving[sample]
	if err := json.Unmarshal([]byte(in), &p); err != nil {
		t.Fatal(err)
	}
	if p.Value().Name != "a" || !p.Value().Enabled {
		t.Fatalf("declared members: %+v", p.Value())
	}
	if got := p.UnknownNames(); !slices.Equal(got, []string{"future", "new_flag"}) {
		t.Fatalf("unknown = %v", got)
	}
	// A plain edit of the declared value keeps the unknown members through With.
	p = p.With(sample{Name: "b", Enabled: true})
	out, err := json.Marshal(p)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatal(err)
	}
	if got["name"] != "b" || got["future"] == nil || got["new_flag"] != false {
		t.Fatalf("unknown members lost: %s", out)
	}
	var plain sample
	if err := json.Unmarshal(out, &plain); err != nil || plain.Name != "b" {
		t.Fatalf("plain type cannot read the encoding: %v %+v", err, plain)
	}
}

func TestDeclaredMemberWinsOverCaseVariant(t *testing.T) {
	var p Preserving[sample]
	if err := json.Unmarshal([]byte(`{"NAME":"x","name":"y"}`), &p); err != nil {
		t.Fatal(err)
	}
	if len(p.UnknownNames()) != 0 {
		t.Fatalf("case variants of a declared member are not unknown: %v", p.UnknownNames())
	}
}

func TestNonObjectCarriesNothing(t *testing.T) {
	var p Preserving[map[string]int]
	if err := json.Unmarshal([]byte(`null`), &p); err != nil {
		t.Fatal(err)
	}
	out, err := json.Marshal(p)
	if err != nil || string(out) != "null" {
		t.Fatalf("null: %s %v", out, err)
	}
}

func TestEmbeddedAndTaggedFieldsAreDeclared(t *testing.T) {
	names := declaredNames(reflect.TypeFor[sample]())
	for _, want := range []string{"name", "counts", "seen", "enabled", "-"} {
		if !slices.Contains(names, want) {
			t.Fatalf("declared names %v lack %q", names, want)
		}
	}
	if slices.Contains(names, "Skipped") || slices.Contains(names, "private") {
		t.Fatalf("skipped or unexported fields declared: %v", names)
	}
}

func TestCheckRoundTripRejectsNonCanonicalFixture(t *testing.T) {
	// The fixture must carry every declared member: an encoding that adds one is a changed value.
	if err := CheckRoundTrip[sample]([]byte(`{"name":"a"}`)); err == nil || !strings.Contains(err.Error(), "round trip changed") {
		t.Fatalf("want a changed-value failure, got %v", err)
	}
}

func TestCheckRoundTripAcceptsCanonicalFixture(t *testing.T) {
	// Every declared member is present: "-" is the member named "-" (tag "-,"), encoded as an empty string.
	fixture := `{"name":"a","seen":"2026-12-01T09:00:00Z","enabled":true,"-":""}`
	if err := CheckRoundTrip[sample]([]byte(fixture)); err != nil {
		t.Fatal(err)
	}
}
