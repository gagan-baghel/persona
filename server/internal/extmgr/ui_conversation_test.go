package extmgr

import (
	"bytes"
	"encoding/json"
	"fmt"
	"reflect"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

const listIntent = `{"scope":"checklist","object_ref":"obj_7f2a","context_ref":"ctx_91bd","prompt_id":"review-list","presentation":"adaptive"}`
const listPrompts = `[{"id":"review-list","kind":"quick","title":"Review","text":"Review the list."}]`

func listScopes(page wire.WorkspaceUIID) []wire.ConversationScope {
	return []wire.ConversationScope{{
		ID: "checklist", UI: []wire.WorkspaceUIID{page}, Prompts: []wire.WorkspacePromptID{"review-list"},
		Operations: []wire.WorkspaceOperation{wire.WorkspaceOperationRead},
	}}
}

func mixedConversationResults() []string {
	var results []string
	for _, field := range []string{`"pop":true`, `"pop":false`, `"push":{"ui":"home"}`, `"push":null`, `"open_url":"https://example.com/"`, `"open_url":""`} {
		results = append(results, `{"conversation":`+listIntent+`,`+field+`}`)
	}
	return results
}

func TestConversationHTTP(t *testing.T) {
	manager, _ := extensionTestHub(t)
	mux := manager.routes()
	dir := uiPackage(t)
	editManifest(t, dir, func(manifest map[string]any) {
		manifest["conversation_scopes"] = listScopes("list")
		manifest["contributes"].(map[string]any)["prompts"] = json.RawMessage(listPrompts)
	})
	installDir(t, mux, manager.cfg.Token, dir)
	waitLong(t, "UI process ready", func() bool {
		program := manager.extensions.get("example-ui")
		return program != nil && program.proc != nil && program.proc.Ready()
	})
	const path = "/api/v1/extensions/example-ui/-/ui/"
	for _, test := range []struct {
		context string
		want    string
	}{
		{`{"ui_version":17}`, "[]"},
		{`{"conversation_presentations":["future"]}`, "[]"},
		{`{"ui_version":2,"conversation_presentations":["panel","future","page","panel"]}`, "[panel page]"},
	} {
		body := fmt.Sprintf(`{"context":%s,"action":"discuss","state":%q}`, test.context, listIntent)
		status, result := call(t, mux, "POST", path+"list", manager.cfg.Token, body)
		if status != 200 || result["toast"] != test.want || (result["conversation"] == nil) != (test.want == "[]") {
			t.Fatalf("context %s: %d %v", test.context, status, result)
		}
		if result["conversation"] != nil {
			var expected any
			_ = json.Unmarshal([]byte(listIntent), &expected)
			if !reflect.DeepEqual(result["conversation"], expected) {
				t.Fatalf("intent changed: %v", result)
			}
		}
	}
	for _, test := range []struct{ ui, result string }{
		{"home", `{"conversation":` + listIntent + `}`},
		{"list", `{"conversation":{"scope":"other","object_ref":"obj_7f2a"}}`},
		{"list", `{"conversation":{"scope":"checklist","object_ref":"obj_7f2a","prompt_id":"other"}}`},
		{"list", `{"conversation":{"scope":"checklist","object_ref":"obj_7f2a","system_prompt":"no"}}`},
		{"list", `{"conversation":null}`},
	} {
		body := fmt.Sprintf(`{"context":{"conversation_presentations":["page"]},"action":"navigate","state":%q}`, test.result)
		if status, result := call(t, mux, "POST", path+test.ui, manager.cfg.Token, body); status != 502 || result["conversation"] != nil {
			t.Fatalf("%s: unsafe result %s returned %d %v", test.ui, test.result, status, result)
		}
	}
	for _, mixed := range mixedConversationResults() {
		for _, context := range []string{`{}`, `{"conversation_presentations":["page"]}`} {
			body := fmt.Sprintf(`{"context":%s,"action":"navigate","state":%q}`, context, mixed)
			if status, result := call(t, mux, "POST", path+"list", manager.cfg.Token, body); status != 502 || result["conversation"] != nil {
				t.Fatalf("HTTP: %s returned %d %v", mixed, status, result)
			}
		}
	}
}

func TestConversationStream(t *testing.T) {
	manager, process, _ := pageProcessManager(t)
	installed := manager.extensions.reg.Get("example-page")
	installed.Manifest.Contributes["prompts"] = json.RawMessage(listPrompts)
	installed.Manifest.ConversationScopes = listScopes("home")
	result := json.RawMessage(`{"toast":"","conversation":` + listIntent + `}`)
	pageFixture(t, manager, "result", result)
	for _, layout := range []string{"future", "sheet"} {
		tree := pageOpenTest(t, manager, pageWho, layout)
		event := pageEvent(t, tree, "no-ui", randomHex(8))
		for _, requestID := range []string{"press", "retry"} {
			event.RequestID = requestID
			frame, err := pageCall(t, manager, pageWho, event)
			if err != nil || wire.ValidateJSON("UIStreamServerEnvelope", frame) != nil || !bytes.Contains(frame, []byte(`"toast":""`)) {
				t.Fatalf("%s %s: %s, %v", layout, requestID, frame, err)
			}
			var reply wire.UIStreamServerEnvelope
			if err := json.Unmarshal(frame, &reply); err != nil || reply.Receipt == nil || reply.Receipt.Result == nil {
				t.Fatalf("%s %s: %s, %v", layout, requestID, frame, err)
			}
			var expected *wire.ConversationIntent
			if layout == "sheet" && requestID == "press" {
				_ = json.Unmarshal([]byte(listIntent), &expected)
			}
			if !reflect.DeepEqual(reply.Receipt.Result.Conversation, expected) {
				t.Fatalf("%s %s: intent changed: %s", layout, requestID, frame)
			}
		}
		if layout == "sheet" {
			replacement := *installed.Manifest
			installed.Manifest = &replacement
			event = pageEvent(t, pageTree(manager, tree.Session()), "no-ui", randomHex(8))
			frame, err := pageCall(t, manager, pageWho, event)
			if err != nil || !bytes.Contains(frame, []byte(`"status":"ambiguous"`)) || bytes.Contains(frame, []byte(`"result":`)) {
				t.Fatalf("stale page borrowed a new declaration: %s, %v", frame, err)
			}
			installed.Manifest = installed.Full.Without([]string{"prompts/review-list"})
			event = pageEvent(t, pageTree(manager, tree.Session()), "no-ui", randomHex(8))
			frame, err = pageCall(t, manager, pageWho, event)
			if err != nil || !bytes.Contains(frame, []byte(`"status":"ambiguous"`)) || bytes.Contains(frame, []byte(`"result":`)) {
				t.Fatalf("disabled prompt reached the client: %s, %v", frame, err)
			}
		}
	}
	if pageStats(t, process)["writes"] != 4 {
		t.Fatal("receipt replay repeated an action")
	}
}

func TestConversationStreamRejectsMixedNavigationBeforeNegotiation(t *testing.T) {
	manager, process, _ := pageProcessManager(t)
	installed := manager.extensions.reg.Get("example-page")
	installed.Manifest.Contributes["prompts"] = json.RawMessage(listPrompts)
	installed.Manifest.ConversationScopes = listScopes("home")
	for _, layout := range []string{"future", "page"} {
		tree := pageOpenTest(t, manager, pageWho, layout)
		for _, mixed := range mixedConversationResults() {
			pageFixture(t, manager, "result", json.RawMessage(mixed))
			event := pageEvent(t, pageTree(manager, tree.Session()), "no-ui", randomHex(8))
			for _, requestID := range []string{"press", "retry"} {
				event.RequestID = requestID
				frame, err := pageCall(t, manager, pageWho, event)
				if err != nil || !bytes.Contains(frame, []byte(`"status":"ambiguous"`)) || bytes.Contains(frame, []byte(`"result":`)) {
					t.Fatalf("stream: %s returned %s, %v", mixed, frame, err)
				}
			}
		}
	}
	if pageStats(t, process)["writes"] != 2*len(mixedConversationResults()) {
		t.Fatal("mixed navigation replay repeated callback")
	}
}
