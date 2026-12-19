package integration_test

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/convswitch"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// webSwitchBody is the body the web client's prepareConversationSwitch posts (web/src/lib/conversation-switch.ts),
// every key it can send: the switch route decodes it with DisallowUnknownFields, so a key the hub does not know turns
// the whole switch into a 400.
const webSwitchBody = `{"operation_id":"op-contract","expected_epoch":3,"source_machine_id":"server","machine_id":"server",` +
	`"runtime":"codex","channel":"example-channel","launcher":"codex","model":"example-model","effort":"high","permission_mode":"acceptEdits"}`

func TestLogicalSwitchRouteTakesTheWebContract(t *testing.T) {
	s, _, _ := newHandoffFixture(t, false, assistantwire.ModelBinding{})
	post := func(body string) (int, string) {
		t.Helper()
		rec := httptest.NewRecorder()
		s.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/assistant/conversations/chat/switch", strings.NewReader(body)))
		return rec.Code, rec.Body.String()
	}

	// The full web body passes the strict decoder: whatever the service then says about this fixture, it is not the
	// decoder's 400.
	if code, raw := post(webSwitchBody); code == http.StatusBadRequest || strings.Contains(raw, "unknown field") {
		t.Fatalf("the web client's switch body was refused by the decoder: %d %s", code, raw)
	}
	// A key outside the contract still is.
	bogus := strings.TrimSuffix(webSwitchBody, "}") + `,"bogus":true}`
	if code, raw := post(bogus); code != http.StatusBadRequest || !strings.Contains(raw, "unknown field") || !strings.Contains(raw, "bogus") {
		t.Fatalf("an unknown key was not refused: %d %s", code, raw)
	}

	guard := strings.TrimSuffix(webSwitchBody, "}") + `,"expected_pick_revision":1}`
	if code, _ := post(guard); code != http.StatusBadRequest {
		t.Fatalf("a client supplied a manager-only pick guard: %d", code)
	}

	// And the four dimensions arrive in the request the switch runs with.
	var p struct {
		convswitch.LogicalSwitchRequest
		SourceMachine string `json:"source_machine_id"`
	}
	dec := json.NewDecoder(bytes.NewReader([]byte(webSwitchBody)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		t.Fatal(err)
	}
	want := convswitch.LogicalSwitchRequest{OperationID: "op-contract", ExpectedEpoch: 3, MachineID: "server", Runtime: "codex", Channel: "example-channel",
		Launcher: "codex", Model: "example-model", Effort: "high", PermissionMode: "acceptEdits"}
	if p.LogicalSwitchRequest != want || p.SourceMachine != "server" {
		t.Fatalf("decoded %+v source %q, want %+v", p.LogicalSwitchRequest, p.SourceMachine, want)
	}
}
