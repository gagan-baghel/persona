package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	w "github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
)

// catalogGuardHub records app.call traffic. A manager-bound key is answered inside the assistant and never reaches
// the hub; a catalog key with no ownSetting binding falls through to the hub's settings app (app.tool), which is the
// exact signature of the catalog-only omission fixed for assistant.rework_escalation (#32539/#32547) and
// assistant.model_terminal_cooldown.
type catalogGuardHub struct {
	*visualAnswersTestHub
	mu    sync.Mutex
	calls []string
	owner w.UIPlacementOwnerRef
}

func newCatalogGuardHub() *catalogGuardHub {
	return &catalogGuardHub{visualAnswersTestHub: &visualAnswersTestHub{}}
}

func (h *catalogGuardHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{UIPlacementsOwner: h.owner, Owner: "owner", Locale: "en", Assistant: assistant.Placement{MachineID: "server"}}, nil
}

func (h *catalogGuardHub) AppCall(_ context.Context, p assistant.AppCall) (json.RawMessage, error) {
	h.mu.Lock()
	h.calls = append(h.calls, p.AppID+"/"+p.Method)
	h.mu.Unlock()
	if p.AppID == "settings" && p.Method == "app.tool" {
		// Mirror the real hub's self_settings.go miss so a fall-through is unmistakable.
		return nil, errors.New(`no setting "catalog-key" (action list shows them)`)
	}
	return json.RawMessage(`{}`), nil
}

func (h *catalogGuardHub) snapshotCalls() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.calls...)
}

func (h *catalogGuardHub) resetCalls() {
	h.mu.Lock()
	h.calls = nil
	h.mu.Unlock()
}

// catalogListHiddenWhenModulesOff lists catalog keys that are intentionally absent from persona_settings list/get in
// a manager started with no modules enabled. Each is still bound through settings.bindModuleSetting: the module's
// ModuleValues hides the key while its module is off and get returns an "is not available: its module is off" error;
// once the module is enabled the same binding lists and reads it. A new catalog key that should be tool-managed must
// not be added here — bind it instead.
var catalogListExemptWhenModulesOff = map[string]string{
	settings.BriefingWaitsKey:         "briefing module off: bindModuleSetting hides it and get reports the module unavailable until enabled",
	settings.WeeklyReviewKey:          "weekly review module off: ModuleValues.Hidden hides it until the weekly review module is enabled",
	modapi.OwnerWordsProgressAwayKey:  "owner-words module off: its progress/away setting is module-gated and hidden until the module loads",
	modapi.OwnerWordsTriageEnabledKey: "owner-words module off: triage enable is module-gated and hidden until the module loads",
	modapi.OwnerWordsTriageEveryKey:   "owner-words module off: triage interval is module-gated and hidden until the module loads",
}

// TestManagerCatalogKeysAreBoundToPersonaSettings is the regression guard for catalog-only switches: every key the
// manager settings catalog describes must be handled by persona_settings. A key with no ownSetting binding falls
// through to the hub and the get returns the hub's "no setting" error; that fails the test. Keys intentionally
// gated behind a module are listed with a reason in catalogListExemptWhenModulesOff.
func TestManagerCatalogKeysAreBoundToPersonaSettings(t *testing.T) {
	hub := newCatalogGuardHub()
	hub.owner = w.UIPlacementOwnerRef{Kind: w.UIPlacementOwnerKindHubPublic, HubScope: "example", ManagerID: w.AssistantID}
	store := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf})
	ctx := context.Background()

	keys := settings.CatalogKeys()
	if len(keys) == 0 {
		t.Fatal("settings catalog reported no keys")
	}
	for _, key := range keys {
		hub.resetCalls()
		getArgs, _ := json.Marshal(map[string]any{"action": "get", "key": key})
		getRes := s.Tool(ctx, assistant.ToolCall{Name: "persona_settings", Arguments: getArgs, MachineID: "server", SessionID: "guard"})
		if calls := hub.snapshotCalls(); len(calls) > 0 {
			t.Errorf("catalog key %q is not bound to persona_settings and fell through to the hub app calls %v", key, calls)
		}
		getText := toolText(getRes)
		if strings.Contains(getText, "no setting") {
			t.Errorf("catalog key %q get returned the hub miss: %s", key, getText)
		}

		listArgs, _ := json.Marshal(map[string]any{"action": "list", "query": key})
		listRes := s.Tool(ctx, assistant.ToolCall{Name: "persona_settings", Arguments: listArgs, MachineID: "server", SessionID: "guard"})
		listText := toolText(listRes)
		if reason, exempt := catalogListExemptWhenModulesOff[key]; exempt {
			if !strings.Contains(getText, "module is off") && !strings.Contains(getText, "unavailable") {
				t.Errorf("exempt module-gated key %q get = %q; want a module-off/unavailable answer (reason: %s)", key, getText, reason)
			}
			continue
		}
		if !strings.Contains(listText, key) {
			t.Errorf("catalog key %q is absent from persona_settings list; bind it or add it to catalogListExemptWhenModulesOff with a reason. list: %s", key, listText)
		}
	}
}

// TestTerminalCooldownSettingListGet is the end-to-end binding check for the key fixed here: it appears in list and
// get returns the effective defaults enabled=true / match=strict / notify=true.
func TestTerminalCooldownSettingListGet(t *testing.T) {
	hub := newCatalogGuardHub()
	store := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf})
	ctx := context.Background()
	const key = "assistant.model_terminal_cooldown"

	listArgs, _ := json.Marshal(map[string]any{"action": "list", "query": "terminal cooldown"})
	if res := s.Tool(ctx, assistant.ToolCall{Name: "persona_settings", Arguments: listArgs, MachineID: "server", SessionID: "guard"}); !strings.Contains(toolText(res), key) {
		t.Fatalf("terminal cooldown missing from list: %s", toolText(res))
	}

	// list always also merges the hub's own catalog (settings.list_filtered); only a get that misses the manager
	// binding falls through to the hub's app.tool, which is the omission this guard pins.
	hub.resetCalls()
	getArgs, _ := json.Marshal(map[string]any{"action": "get", "key": key})
	res := s.Tool(ctx, assistant.ToolCall{Name: "persona_settings", Arguments: getArgs, MachineID: "server", SessionID: "guard"})
	if res.IsError {
		t.Fatalf("get errored: %s", toolText(res))
	}
	var got struct {
		Enabled bool   `json:"enabled"`
		Match   string `json:"match"`
		Notify  bool   `json:"notify"`
	}
	if err := json.Unmarshal([]byte(toolText(res)), &got); err != nil {
		t.Fatalf("get body %q is not the cooldown document: %v", toolText(res), err)
	}
	if !got.Enabled || got.Match != "strict" || !got.Notify {
		t.Fatalf("default cooldown = %+v, want enabled=true match=strict notify=true", got)
	}
	for _, call := range hub.snapshotCalls() {
		if call == "settings/app.tool" {
			t.Fatalf("bound key get fell through to hub app.tool: %v", hub.snapshotCalls())
		}
	}
}

// TestTerminalCooldownSettingSetValidation proves the persona_settings set path reaches the models validator before
// any approval card: an invalid duration/match is rejected synchronously instead of falling through to the hub.
func TestTerminalCooldownSettingSetValidation(t *testing.T) {
	hub := newCatalogGuardHub()
	store := &platformtest.MemStore{}
	s := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return store }, Modules: []modapi.Module{}, Logf: t.Logf})
	ctx := context.Background()
	for _, value := range []string{`{"cooldown":"10s"}`, `{"match":"bogus"}`, `{"unknown":1}`} {
		args, _ := json.Marshal(map[string]any{"action": "set", "key": "assistant.model_terminal_cooldown", "value": json.RawMessage(value)})
		res := s.Tool(ctx, assistant.ToolCall{Name: "persona_settings", Arguments: args, MachineID: "server", SessionID: "guard"})
		if !res.IsError {
			t.Fatalf("set %s accepted invalid value: %s", value, toolText(res))
		}
		if strings.Contains(toolText(res), "no setting") {
			t.Fatalf("set %s missed the manager binding and fell through: %s", value, toolText(res))
		}
	}
}
