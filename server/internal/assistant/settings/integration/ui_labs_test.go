package integration_test

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

func testSharedUILab(t *testing.T, field string) {
	t.Helper()
	store := &platformtest.MemStore{}
	hub := &visualAnswersTestHub{}
	opts := assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf}
	s := assistant.New(opts)
	const manager = "assistant"
	other := "focused_directions"
	if field == other {
		other = "task_detail_tabs"
	}
	request := func(method, target, body string, status int, want string, changed bool) {
		t.Helper()
		body = strings.NewReplacer("$lab", field, "$other", other).Replace(body)
		before := len(hub.recordedEvents())
		w := assistantHTTPRequest(t, s, method, "/api/v1/assistant", target, "full", body)
		if w.Code != status {
			t.Fatalf("%s %s returned %d, want %d: %s", method, body, w.Code, status, w.Body)
		}
		var view map[string]json.RawMessage
		if err := json.Unmarshal(w.Body.Bytes(), &view); err != nil {
			t.Fatal(err)
		}
		if status == http.StatusOK && string(view[field]) != want {
			t.Fatalf("%s %s returned %s=%q, want %q", method, body, field, string(view[field]), want)
		}
		if status == http.StatusConflict && string(view["code"]) != `"configuration_conflict"` {
			t.Fatalf("unexpected conflict: %s", w.Body)
		}
		events := hub.recordedEvents()[before:]
		if slices.Contains(events, string(assistantwire.SettingsChangedEventType)) != changed {
			t.Fatalf("%s %s emitted %v, want settings change=%t", method, body, events, changed)
		}
	}

	const enable = `{"$lab":true,"expected_ui_labs":{"$lab":null}}`
	const disable = `{"$lab":false,"expected_ui_labs":{"$lab":true}}`
	const stayOff = `{"$lab":false,"expected_ui_labs":{"$lab":false}}`
	request(http.MethodGet, manager, "", http.StatusOK, "null", false)
	request(http.MethodPut, "", enable, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, `{"$lab":"true"}`, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, `{"$lab":true,"expected_ui_labs":{"$lab":0}}`, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, stayOff, http.StatusConflict, "", false)
	request(http.MethodPut, manager, enable, http.StatusOK, "true", true)
	s = assistant.New(opts)
	request(http.MethodGet, manager, "", http.StatusOK, "true", false)
	request(http.MethodPut, manager, stayOff, http.StatusConflict, "", false)
	// Updating another shared Lab leaves the saved choice alone.
	request(http.MethodPut, manager, `{"$other":true,"expected_ui_labs":{"$other":null}}`, http.StatusOK, "true", true)
	request(http.MethodPut, manager, `{"$other":false,"$lab":false,"expected_ui_labs":{"$other":true,"$lab":null}}`, http.StatusConflict, "", false)
	request(http.MethodPut, manager, disable, http.StatusOK, "false", true)
	request(http.MethodPut, manager, enable, http.StatusConflict, "", false)
	request(http.MethodPut, manager, stayOff, http.StatusOK, "false", false)
	request(http.MethodPut, manager, `{"$other":false,"expected_ui_labs":{"$other":true}}`, http.StatusOK, "false", true)
	request(http.MethodPut, manager, `{"notes":"Updated notes"}`, http.StatusOK, "false", false)
	s = assistant.New(opts)
	request(http.MethodGet, manager, "", http.StatusOK, "false", false)
	const reset = `{"$lab":null,"expected_ui_labs":{"$lab":false}}`
	request(http.MethodPut, manager, `{"$lab":null}`, http.StatusOK, "false", false)
	request(http.MethodPut, manager, `{"expected_ui_labs":{"$lab":false}}`, http.StatusOK, "false", false)
	request(http.MethodPut, "", reset, http.StatusBadRequest, "", false)
	request(http.MethodPut, manager, reset, http.StatusOK, "null", true)
	request(http.MethodPut, manager, reset, http.StatusConflict, "", false)
}
