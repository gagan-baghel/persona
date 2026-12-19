package exttools

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestCatalogDigest(t *testing.T) {
	tools := []proto.Tool{{Name: "direct"}, {Name: "folded", DeferLoading: true}}
	digest := func() string {
		t.Helper()
		d, err := CatalogDigest(tools)
		if err != nil || d == "" {
			t.Fatalf("digest %q: %v", d, err)
		}
		return d
	}
	for i := range tools {
		tools[i].InputSchema = json.RawMessage(`{"type":"integer","minimum":9007199254740992}`)
		before := digest()
		tools[i].InputSchema = json.RawMessage(`{ "minimum":9007199254740992, "type":"integer" }`)
		slices.Reverse(tools)
		if digest() != before {
			t.Fatal("ordering changed the digest")
		}
		slices.Reverse(tools)
		tools[i].InputSchema = json.RawMessage(`{"minimum":9007199254740993,"type":"integer"}`)
		if digest() == before {
			t.Fatalf("schema change missed for %s", tools[i].Name)
		}
	}
}

func TestCatalogDigestIsolatesInvalidSchema(t *testing.T) {
	tools := []proto.Tool{{Name: "ok", InputSchema: json.RawMessage(`{"type":"object"}`)}, {Name: "blank"}, {Name: "invalid", InputSchema: json.RawMessage(`{}trailing`)}}
	digest := func() string {
		d, err := CatalogDigest(tools)
		if err != nil || d == "" {
			t.Fatalf("digest %q: %v", d, err)
		}
		return d
	}
	first := digest()
	tools[1].InputSchema = json.RawMessage(" \t\n")
	if digest() != first {
		t.Fatal("blank differs from absent")
	}
	tools[2].InputSchema = json.RawMessage(`{bad`)
	if digest() == first {
		t.Fatal("malformed bytes were ignored")
	}
	wire := WireTools(tools)
	if _, err := json.Marshal(wire); err != nil || len(wire) != 2 || wire[0].Name != "ok" || wire[1].InputSchema != nil || tools[1].InputSchema == nil {
		t.Fatalf("wire tools: %+v (%v)", wire, err)
	}
}

// A kept digest is the digest the list has now: every field of every tool changed, and changed back, answers what a
// fresh digest of the list answers (#34657).
func TestCatalogDigestKeptFollowsEveryField(t *testing.T) {
	tools := []proto.Tool{{Name: "find", Description: "Finds.", InputSchema: json.RawMessage(`{"type":"object"}`)}, {Name: "send"}}
	check := func(step string) string {
		t.Helper()
		got, err := CatalogDigest(tools)
		want, err2 := catalogDigest(tools)
		if err != nil || err2 != nil || got != want {
			t.Fatalf("%s: kept digest %q (%v), fresh %q (%v)", step, got, err, want, err2)
		}
		again, _ := CatalogDigest(tools)
		if again != got {
			t.Fatalf("%s: a second read answered %q, want %q", step, again, got)
		}
		return got
	}
	first := check("first")
	changes := []struct {
		name string
		do   func(*proto.Tool)
	}{
		{"name", func(x *proto.Tool) { x.Name += "_v2" }},
		{"description", func(x *proto.Tool) { x.Description += " Now faster." }},
		{"schema", func(x *proto.Tool) {
			x.InputSchema = json.RawMessage(`{"type":"object","properties":{"q":{"type":"string"}}}`)
		}},
		{"schema bytes in place", func(x *proto.Tool) {
			if len(x.InputSchema) > 0 {
				x.InputSchema[len(x.InputSchema)-1] = ' '
			}
		}},
		{"shell", func(x *proto.Tool) { x.Shell = append(x.Shell, "notes") }},
		{"defer", func(x *proto.Tool) { x.DeferLoading = !x.DeferLoading }},
		{"pinned", func(x *proto.Tool) { x.PinnedLoading = !x.PinnedLoading }},
		{"work guide", func(x *proto.Tool) { x.WorkGuideTool = !x.WorkGuideTool }},
	}
	for _, c := range changes {
		for i := range tools {
			before := slices.Clone(tools)
			before[i].InputSchema = slices.Clone(tools[i].InputSchema)
			was := check(c.name + " before")
			c.do(&tools[i])
			if now := check(c.name); now == was && c.name != "schema bytes in place" {
				t.Fatalf("%s of %s: the digest did not change", c.name, tools[i].Name)
			}
			tools = before
			if check(c.name+" undone") != was {
				t.Fatalf("%s of %s undone: not the digest before", c.name, before[i].Name)
			}
		}
	}
	tools = append(tools, proto.Tool{Name: "third"})
	if check("a tool added") == first {
		t.Fatal("a tool added: the digest did not change")
	}
	tools = tools[:2]
	if check("the tool removed") != first {
		t.Fatal("the tool removed: not the first digest")
	}
}

// catalogKey reads every field of proto.Tool: a new field must join the key, or a kept digest would miss it.
func TestCatalogKeyCoversEveryToolField(t *testing.T) {
	var fields []string
	for f := range reflect.TypeFor[proto.Tool]().Fields() {
		fields = append(fields, f.Name)
	}
	want := []string{"Name", "Description", "InputSchema", "Shell", "DeferLoading", "PinnedLoading", "WorkGuideTool"}
	if !slices.Equal(fields, want) {
		t.Fatalf("proto.Tool has fields %v; catalogKey hashes %v: add the new field to catalogKey and here", fields, want)
	}
	if catalogKey([]proto.Tool{{Name: "ab"}, {Name: "c"}}) == catalogKey([]proto.Tool{{Name: "a"}, {Name: "bc"}}) {
		t.Fatal("two lists share a key")
	}
	if catalogKey([]proto.Tool{{Shell: []string{"a", "b"}}}) == catalogKey([]proto.Tool{{Shell: []string{"ab"}}}) {
		t.Fatal("two shells share a key")
	}
}
