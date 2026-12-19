package extmgr

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const listForm = `{"type":"object","properties":{
 "entries":{"type":"array","maxItems":3,"x-secret":{"name":"entry_value","title":"Value"},"items":{"type":"object","properties":{"name":{"type":"string"}}}},
 "webhooks":{"type":"array","maxItems":3,"items":{"type":"object","properties":{"name":{"type":"string"}}}},
 "hidden":{"type":"array","maxItems":3,"items":{"type":"object","properties":{"cookie":{"type":"string"}}}},
 "mode":{"type":"string","enum":["a","b"]},
 "rows":{"type":"array","title":"Rows","maxItems":3,"uniqueItems":true,"x-confirm":"Review additions","default":[{"name":"default"}],
 "x-from-kv":{"head":"name","bare":"text"},"items":{"type":"object","required":["name"],"properties":{
 "name":{"type":"string","title":"Name","maxLength":12},"text":{"type":"string"},"size":{"type":"integer"},
 "style":{"type":"string","oneOf":[{"const":"a","title":"Plain"},{"const":"b","title":"Bold"}]},
 "device":{"type":"string","format":"machine"},"runner":{"type":"string","format":"launcher"},
 "model":{"type":"string","format":"model","x-launcher-field":"runner","x-machine-field":"device"},
 "effort":{"type":"string","format":"effort","x-model-field":"model"}
 }}}
}}`

func listManager(t *testing.T, raw string) *Manager {
	t.Helper()
	h := extensionSettingsHub(t)
	p := h.extensions.reg.Get("example-chat")
	s, err := extension.ParseSchema(json.RawMessage(listForm))
	if err != nil {
		t.Fatal(err)
	}
	p.Schema = s
	p.Manifest.Configuration = json.RawMessage(listForm)
	p.Record.Config = json.RawMessage(raw)
	return h
}

func proposeRows(t *testing.T, h *Manager, value string) *selfChange {
	t.Helper()
	c, err := h.setExtensionSettings("example-chat", "Settings", json.RawMessage(`{"rows":`+value+`}`))
	if err != nil || c == nil || c.apply == nil || c.runtime != nil {
		t.Fatalf("expected approval: %v %+v", err, c)
	}
	return c
}

func TestAssistantListIsolation(t *testing.T) {
	h := listManager(t, `{}`)
	r := h.extensions.reg
	p := r.Get("example-chat")
	if err := r.SetConfig(t.Context(), p.Record.ID, json.RawMessage(`{"entries":[{"name":"private-row"}],"webhooks":[{"name":"hidden-row"}],"hidden":[{"cookie":"hidden-value"}]}`), "test"); err != nil {
		t.Fatal(err)
	}
	original := savedSettings(r.SavedConfig(p))
	for _, f := range p.Schema.Fields {
		if f.Name == "entries" || f.Name == "webhooks" {
			f.Items.Fields = append(f.Items.Fields, extension.Field{Name: "later", Type: "string", Required: true})
		}
	}
	got, err := h.extensionSettingsText(p.Record.ID)
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"private-row", "hidden-row", "hidden-value", "entries", "webhooks", "hidden", "_id"} {
		if strings.Contains(got, s) {
			t.Fatal(s)
		}
	}
	for _, name := range []string{"entries", "hidden", "webhooks"} {
		for _, v := range []string{"null", "[]", `[{"name":"x"}]`} {
			c, err := h.setExtensionSettings(p.Record.ID, "Settings", json.RawMessage(`{"`+name+`":`+v+`}`))
			if c != nil || err == nil || !strings.Contains(err.Error(), "there is no setting") {
				t.Fatalf("%s: %v", name, err)
			}
		}
	}
	for _, v := range []string{`[{"name":"a"}]`, `[{"name":"a","size":2}]`, "[]", "null"} {
		out, err := proposeRows(t, h, v).apply(t.Context(), nil)
		if err != nil || strings.Contains(out, "deleted") {
			t.Fatalf("%v %s", err, out)
		}
		saved := savedSettings(r.SavedConfig(p))
		for name, old := range original {
			if !sameValue(saved[name], old) {
				t.Fatal(name)
			}
		}
		if !sameValue(saved["rows"], json.RawMessage(v)) {
			t.Fatal(string(saved["rows"]))
		}
	}
	p.Schema.Fields = p.Schema.EntryListFields()
	for _, s := range h.extensionSettings() {
		if s.key == "extension.example-chat" {
			t.Fatal("entry-only form")
		}
	}
}

func TestAssistantListWhitelist(t *testing.T) {
	maxItems := 2
	valid := func() extension.Field {
		return extension.Field{Name: "rows", Type: "array", MaxItems: &maxItems, Items: &extension.Field{Type: "object", Fields: []extension.Field{{Name: "name", Type: "string"}}}}
	}
	for _, name := range []string{"credentials", "webhooks", "api_tokens", "api_key", "token", "cookie", "password", "dsn", "webhook_url", "auth", "_id"} {
		f := valid()
		f.Items.Fields[0].Name = name
		if isAssistantEditableObjectList(f) {
			t.Fatal(name)
		}
		if name != "_id" {
			f = valid()
			f.Name = name
			if isAssistantEditableObjectList(f) {
				t.Fatal(name)
			}
		}
	}
	for _, typ := range []string{"object", "array", "unknown", "string", "integer", "number", "boolean"} {
		f := valid()
		f.Items.Fields[0].Type = typ
		if isAssistantEditableObjectList(f) != (typ != "object" && typ != "array" && typ != "unknown") {
			t.Fatal(typ)
		}
	}
	for i, mutate := range []func(*extension.Field){
		func(f *extension.Field) { f.Items = nil }, func(f *extension.Field) { f.Items.Entry = true }, func(f *extension.Field) { f.Items.Fields = nil },
		func(f *extension.Field) { f.MaxItems = nil }, func(f *extension.Field) { f.MaxItems = new(int) },
		func(f *extension.Field) { f.Secret = &extension.SecretSpec{} }, func(f *extension.Field) { f.ClearsSecret = true },
		func(f *extension.Field) { f.Items.Fields[0].Secret = &extension.SecretSpec{} }, func(f *extension.Field) { f.Items.Fields[0].ClearsSecret = true },
	} {
		f := valid()
		mutate(&f)
		if isAssistantEditableObjectList(f) {
			t.Fatal(i)
		}
	}
}

func TestAssistantListRisk(t *testing.T) {
	h := listManager(t, `{}`)
	p := h.extensions.reg.Get("example-chat")
	fieldNamed(p.Schema.Fields, "rows").Confirm = ""
	for _, raw := range []string{`{"rows":[]}`, `{"mode":"a","rows":[]}`} {
		if AssessExtensionPatch(p, savedSettings(json.RawMessage(raw))).Tier() != autonomy.Tier3HardRedLine {
			t.Fatal(raw)
		}
		c, err := h.setExtensionSettings(p.Record.ID, "Settings", json.RawMessage(raw))
		if err != nil || c.runtime != nil || c.preview.diff == nil {
			t.Fatal(err)
		}
	}
}

func TestAssistantListDescription(t *testing.T) {
	h := listManager(t, `{}`)
	f := fieldNamed(h.extensions.reg.Get("example-chat").Schema.Fields, "rows")
	f.MinItems = new(int)
	got, err := h.extensionSettingsText("example-chat")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"maxItems 3", "minItems 0", "uniqueItems true", "[] clears", "null restores", `"Name"`, "(required)", "Plain", "machine id", "launcher name", "model id for runner on device", "reasoning effort for model", `"default"`, "(the default)"} {
		if !strings.Contains(got, want) {
			t.Fatalf("missing %s: %s", want, got)
		}
	}
}

func TestAssistantListApproval(t *testing.T) {
	h := listManager(t, `{}`)
	r := h.extensions.reg
	p := r.Get("example-chat")
	allow := false
	hubOf(h).answer = func(proto.Interaction) proto.Resolution { return proto.Resolution{Allow: &allow} }
	for _, v := range []string{"[]", "[]", "null"} {
		out, err := h.toolPersonaSettings(t.Context(), "server", "s1", json.RawMessage(`{"action":"set","key":"extension.example-chat","value":{"rows":`+v+`}}`))
		if err != nil {
			t.Fatal(err)
		}
		saved := savedSettings(r.SavedConfig(p))["rows"]
		effective := savedSettings(r.Config(p))["rows"]
		if allow && v == "[]" {
			if string(saved) != "[]" || string(effective) != "[]" {
				t.Fatal(out)
			}
		} else if saved != nil || !strings.Contains(string(effective), "default") {
			t.Fatal(out)
		}
		allow = true
	}
	if len(hubOf(h).asked()) != 3 {
		t.Fatal("missing confirmation")
	}
}

func TestAssistantListInvalid(t *testing.T) {
	h := listManager(t, `{}`)
	f := fieldNamed(h.extensions.reg.Get("example-chat").Schema.Fields, "rows")
	minItems := 1
	f.MinItems = &minItems
	for _, v := range []string{"[]", "true", "{}", `"a"`, "[null]", "[1]", "[{}]", `[{"name":"a"},{"name":"a"}]`,
		`[{"name":"a","other":1}]`, `[{"name":"a","_id":"x"}]`, `[{"name":"a","size":"1"}]`, `[{"name":"abcdefghijklmn"}]`,
		`[{"name":"a","style":"c"}]`, `[{"name":"a","model":" " }]`, `[{"name":"a","effort":"bad"}]`, `[{"name":"a","runner":""}]`,
		"[" + strings.Repeat(`{"name":"a"},`, 64) + `{"name":"b"}]`, `[{"name":"a","text":"` + strings.Repeat("x", extension.ConfigMost) + `"}]`} {
		c, err := h.setExtensionSettings("example-chat", "Settings", json.RawMessage(`{"rows":`+v+`}`))
		if err == nil || c != nil {
			t.Fatalf("accepted %.60s", v)
		}
	}
}

func TestAssistantListLegacy(t *testing.T) {
	h := listManager(t, `{"rows":["a=one"]}`)
	got, err := h.extensionSettingsText("example-chat")
	if err != nil || !strings.Contains(got, `"text":"one"`) || strings.Contains(got, "a=one") {
		t.Fatalf("%s %v", got, err)
	}
	const value = `[{"name":"a","text":"one"},{"name":"b"}]`
	if _, err := proposeRows(t, h, value).apply(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	if !sameValue(savedSettings(h.extensions.reg.Get("example-chat").Record.Config)["rows"], json.RawMessage(value)) {
		t.Fatal("migration lost rows")
	}
}

func TestAssistantListConcurrent(t *testing.T) {
	h := listManager(t, `{"rows":[{"name":"a"},{"name":"b"}]}`)
	r := h.extensions.reg
	p := r.Get("example-chat")
	c := proposeRows(t, h, "[]")
	if err := r.SetConfig(t.Context(), p.Record.ID, json.RawMessage(`{"rows":[{"name":"b"},{"name":"a"}]}`), "test"); err != nil {
		t.Fatal(err)
	}
	if _, err := c.apply(t.Context(), nil); err == nil || !strings.Contains(err.Error(), "changed since") {
		t.Fatal(err)
	}
	c = proposeRows(t, h, "[]")
	if err := r.SetConfig(t.Context(), p.Record.ID, json.RawMessage(`{"rows":[{"name":"b"},{"name":"a"}],"mode":"a"}`), "test"); err != nil {
		t.Fatal(err)
	}
	_, rev := r.ConfigSnapshot(p)
	if _, err := c.apply(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	raw, next := r.ConfigSnapshot(p)
	if next == rev || !sameValue(raw, json.RawMessage(`{"rows":[],"mode":"a"}`)) {
		t.Fatal(string(raw))
	}
}

func TestAssistantListCard(t *testing.T) {
	h := listManager(t, `{"rows":[{"name":"a","size":1,"style":"a"},{"name":"b"}]}`)
	c := proposeRows(t, h, `[{"name":"a","size":2,"style":"a"},{"name":"c","text":"`+strings.Repeat("x", 100)+`"}]`)
	var card struct {
		Diff          assistantwire.CardDiff `json:"settings_diff"`
		Before, After string
	}
	raw := settingCardToolInput("extension.example-chat", "Settings", "set", nil, c.preview, false)
	if err := json.Unmarshal(raw, &card); err != nil || card.Diff.Version != 1 || len(card.Diff.Groups) != 1 || !strings.Contains(card.Before, "\n") || !strings.Contains(card.After, strings.Repeat("x", 100)) || len(c.proposalDigest) != 64 {
		t.Fatalf("%v %s", err, raw)
	}
	g := card.Diff.Groups[0]
	if g.Note != "Review additions" || len(g.Fields) != 3 || g.Fields[0].Before != "size=1" || g.Fields[0].After == nil || *g.Fields[0].After != "size=2" || strings.Contains(c.summary, `[{`) {
		t.Fatal(c.summary, g)
	}
	for _, s := range []string{"+", "-", "~", "Review additions"} {
		if !strings.Contains(c.summary, s) {
			t.Fatal(c.summary)
		}
	}
	order := proposeRows(t, h, `[{"name":"b"},{"name":"a","size":1,"style":"a"}]`).preview.diff.Groups[0]
	if len(order.Fields) != 1 || order.Fields[0].Before != "a → b" || *order.Fields[0].After != "b → a" || order.Note != "" {
		t.Fatal(order)
	}
	f := *fieldNamed(h.extensions.reg.Get("example-chat").Schema.Fields, "rows")
	for _, pair := range [][2]string{{"null", "[]"}, {"[]", "null"}} {
		review := h.reviewList(i18n.En, f, "Rows", json.RawMessage(pair[0]), json.RawMessage(pair[1]))
		if len(review.fields) != 2 || !strings.Contains(review.summary[0], "Empty list") || !strings.Contains(review.summary[0], "Default") {
			t.Fatal(review)
		}
	}
}

func TestAssistantListLargeCard(t *testing.T) {
	h := listManager(t, `{}`)
	makeChange := func(last string) *selfChange {
		return proposeRows(t, h, `[{"name":"a","text":"`+strings.Repeat("x", extension.ConfigMost-50)+last+`"}]`)
	}
	a, b := makeChange("a"), makeChange("b")
	raw := settingCardToolInput("extension.example-chat", "Settings", "set", nil, a.preview, false)
	if !strings.Contains(string(raw), `"truncated":true`) || !strings.Contains(string(raw), `"settings_diff":`) || a.proposalDigest == b.proposalDigest {
		t.Fatal("large list lost diff or digest suffix")
	}
}

func TestAssistantListDuplicateKeys(t *testing.T) {
	h := listManager(t, `{}`)
	f := *fieldNamed(h.extensions.reg.Get("example-chat").Schema.Fields, "rows")
	r := h.reviewList(i18n.En, f, "Rows", json.RawMessage(`[{"name":"a","size":1},{"name":"a","size":2}]`), json.RawMessage(`[{"size":2,"name":"a"},{"name":"a","size":3}]`))
	if len(r.fields) != 2 || r.fields[0].After != nil || r.fields[1].After != nil {
		t.Fatal(r)
	}
}

func TestAssistantListExactInteger(t *testing.T) {
	const before = `{"rows":[{"name":"a","size":9007199254740992}]}`
	const after = `[{"name":"a","size":9007199254740993}]`
	h := listManager(t, before)
	c := proposeRows(t, h, after)
	if _, err := c.apply(t.Context(), nil); err != nil {
		t.Fatal(err)
	}
	got, err := h.extensionSettingsText("example-chat")
	if err != nil || !strings.Contains(got, "9007199254740993") {
		t.Fatalf("%s %v", got, err)
	}
}

func TestAssistantListUndeclaredColumn(t *testing.T) {
	h := listManager(t, `{"rows":[{"name":"a","token":"hidden-value"}]}`)
	if got, err := h.extensionSettingsText("example-chat"); err == nil || got != "" || strings.Contains(err.Error(), "hidden-value") {
		t.Fatal("undeclared data exposed")
	}
	if c, err := h.setExtensionSettings("example-chat", "Settings", json.RawMessage(`{"rows":[]}`)); err == nil || c != nil {
		t.Fatal("undeclared column reached approval")
	}
}
