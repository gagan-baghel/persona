package extension

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func checklistExtension(t *testing.T) *Extension {
	t.Helper()
	manifest, err := Parse([]byte(`{
		"manifest_version":1,"id":"qa-lists","name":"Lists","version":"1.0.0",
		"runtime":{"command":"bin/lists"},"engines":{"extension_protocol":1},
		"contributes":{
			"ui":[{"id":"lists","title":"Lists","placement":"extension_page"}],
			"prompts":[{"id":"review-list","kind":"quick","title":"Review","text":"Review this list."},
				{"id":"other","kind":"quick","title":"Other","text":"Start another list."},
				{"id":"about","kind":"instructions","file":"about.md"}],
			"memory_sources":[{"id":"memory","name":"Preferences"}]
		}}`))
	if err != nil {
		t.Fatal(err)
	}
	return &Extension{Record: Record{ID: manifest.ID, Enabled: true}, Full: manifest, Manifest: manifest}
}

func checklistExample(t *testing.T, definition string) []byte {
	t.Helper()
	return readExample(t, "../../../schema/extension/examples/plugin/"+definition+".checklist.json")
}

func checklistScope(t *testing.T) ConversationScope {
	t.Helper()
	scope, err := checklistExtension(t).ParseConversationScope(checklistExample(t, "ConversationScope"))
	if err != nil {
		t.Fatal(err)
	}
	return scope
}

func workspaceJSON(t *testing.T, value any) []byte {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestWorkspaceScope(t *testing.T) {
	installed := checklistExtension(t)
	declaration := checklistExample(t, "ConversationScope")
	for _, disabled := range []string{"ui/lists", "prompts/review-list"} {
		installed.Manifest = installed.Full.Without([]string{disabled})
		if _, err := installed.ParseConversationScope(declaration); err == nil {
			t.Errorf("accepted disabled %s", disabled)
		}
	}
	installed.Manifest = installed.Full
	for _, invalid := range []string{
		`{"id":"checklist","ui":["foreign"],"operations":["read"]}`,
		`{"id":"checklist","ui":["lists"],"prompts":["about"],"operations":["read"]}`,
		`{"id":"checklist","ui":["lists"],"prompts":["missing"],"operations":["read"]}`,
		`{"id":"checklist","ui":["lists"],"operations":["read","read"]}`,
		`{"id":"checklist","ui":["lists"],"operations":["execute"]}`,
		`{"id":"checklist","ui":["lists"],"operations":["read"],"tools":["*"]}`,
	} {
		if _, err := installed.ParseConversationScope([]byte(invalid)); err == nil {
			t.Errorf("accepted %s", invalid)
		}
	}
	readOnly, err := installed.ParseConversationScope([]byte(`{"id":"checklist","ui":["lists"],"operations":["read"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readOnly.CheckTarget("checklist", "obj_7f2a", wire.WorkspaceOperationProposeUpdate); err == nil {
		t.Error("accepted a write outside the declared operations")
	}
	installed.Record.Enabled = false
	if _, err := installed.ParseConversationScope(declaration); err == nil {
		t.Error("accepted a disabled installation")
	}
}

func TestManifestConversationScopes(t *testing.T) {
	raw := string(readExample(t, "../../../schema/extension/examples/Manifest.checklist.json"))
	manifest, err := Parse([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	packaged, err := Parse(workspaceJSON(t, manifest))
	if err != nil || len(packaged.ConversationScopes) != 1 || packaged.ConversationScopes[0].ID != "checklist" {
		t.Fatalf("packaged declaration: %v", err)
	}
	prefix, _, _ := strings.Cut(raw, `"conversation_scopes":`)
	for _, replacement := range []string{
		`null`, `[]`,
		`[{"id":"checklist","ui":["lists"],"operations":["read"]},{"id":"checklist","ui":["lists"],"operations":["propose_update"]}]`,
		`[{"id":"checklist","ui":["foreign"],"operations":["read"]}]`,
		`[{"id":"checklist","ui":["lists"],"prompts":["foreign"],"operations":["read"]}]`,
		`[{"id":"checklist","ui":["lists"],"prompts":[],"operations":["read"]}]`,
		`[{"id":"checklist","ui":["lists"],"operations":["write"]}]`,
		`[{"id":"checklist","ui":["lists"],"operations":["read"],"tools":[]}]`,
		`[{"id":"other","id":"checklist","ui":["lists"],"operations":["read"]}]`,
	} {
		if _, err := Parse([]byte(prefix + `"conversation_scopes":` + replacement + `}`)); err == nil {
			t.Errorf("accepted %s", replacement)
		}
	}
}

func TestWorkspaceActionRequiresEffectiveDeclaration(t *testing.T) {
	manifest, err := Parse(readExample(t, "../../../schema/extension/examples/Manifest.checklist.json"))
	if err != nil {
		t.Fatal(err)
	}
	installed := &Extension{Record: Record{Enabled: true}, Manifest: manifest}
	const minimal = `{"scope":"checklist","object_ref":"obj_7f2a"}`
	raw := []byte(`{"conversation":` + minimal + `}`)
	if intent, err := installed.ParseConversationAction("lists", raw); err != nil || intent.Presentation != "" {
		t.Fatalf("host chooses presentation: %+v, %v", intent, err)
	}
	for _, invalid := range []string{
		`{"conversation":` + minimal + `,"conversation":` + minimal + `}`,
		`{"Conversation":` + minimal + `}`,
		`{"conversation":` + minimal + `,"Open_URL":"https://example.com/"}`,
		`{"conversation":` + minimal + `,"pop":false}`,
		`{"conversation":` + minimal + `,"Push":{}}`,
	} {
		if _, err := installed.ParseConversationAction("lists", []byte(invalid)); err == nil {
			t.Errorf("accepted ambiguous result: %s", invalid)
		}
	}
	for _, disabled := range []string{"ui/lists", "prompts/review-list"} {
		installed.Manifest = manifest.Without([]string{disabled})
		if _, err := installed.ParseConversationAction("lists", raw); err == nil {
			t.Errorf("accepted disabled %s", disabled)
		}
	}
}

func TestWorkspaceIntent(t *testing.T) {
	scope := checklistScope(t)
	for _, presentation := range []string{"adaptive", "sheet", "panel", "page"} {
		raw := fmt.Appendf(nil, `{"scope":"checklist","object_ref":"obj_7f2a","presentation":%q}`, presentation)
		intent, err := scope.ParseIntent("lists", raw)
		if err != nil || intent.ContextRef != "" || intent.PromptID != "" || string(intent.Presentation) != presentation {
			t.Fatalf("minimal %s intent: %+v, %v", presentation, intent, err)
		}
	}
	if _, err := scope.ParseIntent("other", checklistExample(t, "ConversationIntent")); err == nil {
		t.Error("accepted another originating UI")
	}
	for _, field := range []string{
		"session_id", "machine_id", "assistant_id", "permission_mode", "system_prompt", "send_now",
		"prompt", "prompt_text", "tools", "allowed_tools", "account_id", "owner_id", "Object_Ref",
	} {
		raw := fmt.Appendf(nil, `{"scope":"checklist","object_ref":"obj_7f2a","presentation":"page",%q:true}`, field)
		if _, err := scope.ParseIntent("lists", raw); err == nil {
			t.Errorf("accepted %s", field)
		}
	}
	for _, invalid := range []struct{ field, value string }{
		{"scope", `"foreign"`}, {"object_ref", `"some private text"`}, {"object_ref", `"ctx_91bd"`},
		{"context_ref", `null`}, {"context_ref", `"ctx_` + strings.Repeat("a", 65) + `"`},
		{"prompt_id", `"other"`}, {"presentation", `"popup"`},
	} {
		fields := map[string]any{"scope": "checklist", "object_ref": "obj_7f2a", "presentation": "panel"}
		fields[invalid.field] = json.RawMessage(invalid.value)
		if _, err := scope.ParseIntent("lists", workspaceJSON(t, fields)); err == nil {
			t.Errorf("accepted %s: %s", invalid.field, invalid.value)
		}
	}
	duplicate := []byte(`{"scope":"checklist","object_ref":"obj_0001","object_ref":"obj_7f2a","presentation":"panel"}`)
	if _, err := scope.ParseIntent("lists", duplicate); err == nil {
		t.Error("accepted an ambiguous object reference")
	}
}

func TestWorkspaceProjection(t *testing.T) {
	scope := checklistScope(t)
	if _, err := scope.CheckTarget("other", "obj_7f2a", wire.WorkspaceOperationRead); err == nil {
		t.Error("accepted an unrelated host scope")
	}
	target, err := scope.CheckTarget("checklist", "obj_7f2a", wire.WorkspaceOperationRead)
	if err != nil {
		t.Fatal(err)
	}
	raw := checklistExample(t, "WorkspaceProjection")
	if _, err := (WorkspaceTarget{}).ParseProjection("ctx_91bd", raw); err == nil {
		t.Error("accepted a projection without a host target")
	}
	projection, err := target.ParseProjection("ctx_91bd", raw)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.ParseProjection("", raw); err == nil {
		t.Error("accepted unsolicited focus")
	}
	if _, err := target.ParseProjection("ctx_0001", raw); err == nil {
		t.Error("accepted a different focus on the same object")
	}
	if _, err := target.ParseApplyRequest("req_38ca", 18, checklistExample(t, "WorkspaceApplyRequest")); err == nil {
		t.Error("read access permitted a proposal")
	}
	for name, change := range map[string]func(*wire.WorkspaceProjection){
		"different object":   func(value *wire.WorkspaceProjection) { value.ObjectRef = "obj_1234" },
		"different scope":    func(value *wire.WorkspaceProjection) { value.Scope = "notes" },
		"instruction":        func(value *wire.WorkspaceProjection) { value.Provenance = "user" },
		"hidden source":      func(value *wire.WorkspaceProjection) { value.Attached = []wire.WorkspaceSourceLabel{} },
		"missing exclusions": func(value *wire.WorkspaceProjection) { value.NotAttached = nil },
		"excluded source":    func(value *wire.WorkspaceProjection) { value.NotAttached = value.Attached },
		"duplicate entry":    func(value *wire.WorkspaceProjection) { value.Entries = append(value.Entries, value.Entries[0]) },
	} {
		invalid := projection
		change(&invalid)
		if _, err := target.ParseProjection("ctx_91bd", workspaceJSON(t, invalid)); err == nil {
			t.Error("accepted " + name)
		}
	}
	for index := range 32 {
		entry := projection.Entries[0]
		entry.EntryID = wire.WorkspaceEntryID(fmt.Sprintf("extra_%d", index))
		projection.Entries = append(projection.Entries, entry)
	}
	if _, err := target.ParseProjection("ctx_91bd", workspaceJSON(t, projection)); err == nil {
		t.Error("accepted 33 distinct entries")
	}
	projection.Entries = projection.Entries[:32]
	for index := range projection.Entries {
		projection.Entries[index].Text = strings.Repeat("é", 440)
	}
	projection.Entries[0].Text += strings.Repeat("x", 32768-len(workspaceJSON(t, projection)))
	if _, err := target.ParseProjection("ctx_91bd", workspaceJSON(t, projection)); err != nil {
		t.Fatalf("32 entries in exactly 32 KiB: %v", err)
	}
	projection.Entries[0].Text += "x"
	if _, err := target.ParseProjection("ctx_91bd", workspaceJSON(t, projection)); err == nil {
		t.Fatal("accepted 32769 bytes of reference material")
	}
}

func TestWorkspaceApply(t *testing.T) {
	target, err := checklistScope(t).CheckTarget("checklist", "obj_7f2a", wire.WorkspaceOperationProposeUpdate)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.ParseProjection("ctx_91bd", checklistExample(t, "WorkspaceProjection")); err == nil {
		t.Error("a proposal granted read access")
	}
	raw := checklistExample(t, "WorkspaceApplyRequest")
	request, err := target.ParseApplyRequest("req_38ca", 18, raw)
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*wire.WorkspaceApplyRequest){
		"other scope":     func(value *wire.WorkspaceApplyRequest) { value.Scope = "other" },
		"other object":    func(value *wire.WorkspaceApplyRequest) { value.ObjectRef = "obj_aaaa" },
		"stale revision":  func(value *wire.WorkspaceApplyRequest) { value.BaseRevision-- },
		"foreign key":     func(value *wire.WorkspaceApplyRequest) { value.RequestID = "other" },
		"tool name":       func(value *wire.WorkspaceApplyRequest) { value.ApprovalSummary = "workspace_apply" },
		"empty summary":   func(value *wire.WorkspaceApplyRequest) { value.ApprovalSummary = " " },
		"unknown change":  func(value *wire.WorkspaceApplyRequest) { value.Operations[0].Op = "replace_all" },
		"duplicate entry": func(value *wire.WorkspaceApplyRequest) { value.Operations[1].EntryID = value.Operations[0].EntryID },
		"empty change":    func(value *wire.WorkspaceApplyRequest) { value.Operations = value.Operations[:0] },
		"too many changes": func(value *wire.WorkspaceApplyRequest) {
			for index := range 15 {
				value.Operations = append(value.Operations, wire.WorkspaceChange{
					Op: wire.WorkspaceChangeKindAddEntry, EntryID: wire.WorkspaceEntryID(fmt.Sprintf("new_%d", index)), Text: "Added",
				})
			}
		},
	} {
		invalid := request
		invalid.Operations = slices.Clone(request.Operations)
		change(&invalid)
		if _, err := target.ParseApplyRequest("req_38ca", 18, workspaceJSON(t, invalid)); err == nil {
			t.Error("accepted " + name)
		}
	}
	for _, field := range []string{`"object_ref":"obj_1234"`, `"tool":"external"`, `"approved":true`} {
		invalid := strings.Replace(string(raw), `"op":`, field+`,"op":`, 1)
		if _, err := target.ParseApplyRequest("req_38ca", 18, []byte(invalid)); err == nil {
			t.Errorf("accepted nested selector %s", field)
		}
	}
	result, err := ParseWorkspaceApplyResult(request, checklistExample(t, "WorkspaceApplyResult"))
	if err != nil {
		t.Fatal(err)
	}
	for name, change := range map[string]func(*wire.WorkspaceApplyResult){
		"other object":       func(value *wire.WorkspaceApplyResult) { value.ObjectRef = "obj_aaaa" },
		"other scope":        func(value *wire.WorkspaceApplyResult) { value.Scope = "other" },
		"other request":      func(value *wire.WorkspaceApplyResult) { value.RequestID = "other" },
		"unchanged revision": func(value *wire.WorkspaceApplyResult) { value.Revision = 18 },
		"partial change":     func(value *wire.WorkspaceApplyResult) { value.Changed = value.Changed[:1] },
		"unrequested change": func(value *wire.WorkspaceApplyResult) { value.Changed = []wire.WorkspaceEntryID{"entry_03", "extra"} },
	} {
		invalid := result
		change(&invalid)
		if _, err := ParseWorkspaceApplyResult(request, workspaceJSON(t, invalid)); err == nil {
			t.Error("accepted " + name)
		}
	}
}
