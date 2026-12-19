package integration_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/assistant/visualanswers"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/prompts"
)

type visualAnswersTestHub struct {
	assistant.Hub
	mu     sync.Mutex
	events []string
}

func (h *visualAnswersTestHub) Hello(context.Context) (assistant.Hello, error) {
	return assistant.Hello{Locale: "en"}, nil
}

func (h *visualAnswersTestHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (h *visualAnswersTestHub) AppCall(context.Context, assistant.AppCall) (json.RawMessage, error) {
	return json.RawMessage(`{}`), nil
}

func (h *visualAnswersTestHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}

func (h *visualAnswersTestHub) Broadcast(_ context.Context, b assistant.Broadcast) {
	h.mu.Lock()
	defer h.mu.Unlock()
	var header struct {
		Type string `json:"type"`
	}
	if len(b.Message) > 0 && json.Unmarshal(b.Message, &header) == nil && header.Type != "" {
		h.events = append(h.events, header.Type)
	}
}

func (h *visualAnswersTestHub) Tell(string, any) error { return nil }

func (h *visualAnswersTestHub) recordedEvents() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.events...)
}

func TestVisualAnswersAndIntelligentUISettingsLifecycle(t *testing.T) {
	store := &platformtest.MemStore{}
	hub := &visualAnswersTestHub{}
	s := assistant.New(assistant.Options{
		Hub:     hub,
		Store:   func() assistant.Store { return store },
		Modules: []modapi.Module{},
		Logf:    t.Logf,
	})
	type profileState struct {
		VisualAnswersDensity string `json:"visual_answers_density"`
		IntelligentUIV1      bool   `json:"intelligent_ui_v1"`
		VisualAnswersLane2B  bool   `json:"visual_answers_lane2b"`
	}
	req := func(method, manager, role, body string) (*httptest.ResponseRecorder, profileState) {
		t.Helper()
		url := "/api/v1/assistant"
		if manager != "" {
			url += "?manager=" + manager
		}
		r := httptest.NewRequest(method, url, strings.NewReader(body)).WithContext(t.Context())
		if role != "" {
			r.Header.Set(assistant.RoleHeader, role)
		}
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var state profileState
		_ = json.Unmarshal(w.Body.Bytes(), &state)
		return w, state
	}
	put := func(manager, role, body string, status int) string {
		t.Helper()
		w, _ := req(http.MethodPut, manager, role, body)
		if w.Code != status {
			t.Fatalf("PUT %s (manager=%q role=%q): got %d, want %d: %s", body, manager, role, w.Code, status, w.Body.String())
		}
		return w.Body.String()
	}

	// Verify defaults: density is "auto", Labs flags default off (false).
	w, state := req(http.MethodGet, "assistant", "full", "")
	if w.Code != http.StatusOK {
		t.Fatalf("GET default: code=%d", w.Code)
	}
	if state.VisualAnswersDensity != settings.VisualAnswersDensityAuto || state.IntelligentUIV1 || state.VisualAnswersLane2B {
		t.Fatalf("unexpected defaults: density=%q intelligent_ui_v1=%t lane2b=%t",
			state.VisualAnswersDensity, state.IntelligentUIV1, state.VisualAnswersLane2B)
	}

	// Access control: cross-manager, missing manager, read-only role, and invalid density are rejected.
	put("another", "full", `{"intelligent_ui_v1":true}`, http.StatusForbidden)
	put("", "full", `{"visual_answers_density":"compact"}`, http.StatusBadRequest)
	put("assistant", "read", `{"visual_answers_lane2b":true}`, http.StatusForbidden)
	put("assistant", "full", `{"visual_answers_density":"verbose"}`, http.StatusBadRequest)

	// Update all three with matching optimistic locks.
	put("assistant", "full", `{
		"visual_answers_density": "compact",
		"expected_visual_answers_density": "auto",
		"intelligent_ui_v1": true,
		"expected_intelligent_ui_v1": false,
		"visual_answers_lane2b": true,
		"expected_visual_answers_lane2b": false
	}`, http.StatusOK)
	w, state = req(http.MethodGet, "assistant", "full", "")
	if w.Code != http.StatusOK || state.VisualAnswersDensity != settings.VisualAnswersDensityCompact || !state.IntelligentUIV1 || !state.VisualAnswersLane2B {
		t.Fatalf("GET after update: code=%d density=%q intelligent_ui_v1=%t lane2b=%t",
			w.Code, state.VisualAnswersDensity, state.IntelligentUIV1, state.VisualAnswersLane2B)
	}
	if evs := hub.recordedEvents(); !slices.Contains(evs, string(assistantwire.SettingsChangedEventType)) {
		t.Fatalf("expected %s broadcast, got %+v", assistantwire.SettingsChangedEventType, evs)
	}

	// Stale expected_* returns 409 configuration_conflict.
	for _, body := range []string{
		`{"visual_answers_density":"text_only","expected_visual_answers_density":"auto"}`,
		`{"intelligent_ui_v1":false,"expected_intelligent_ui_v1":false}`,
		`{"visual_answers_lane2b":false,"expected_visual_answers_lane2b":false}`,
	} {
		conflictBody := put("assistant", "full", body, http.StatusConflict)
		var errResp struct {
			Code string `json:"code"`
		}
		if err := json.Unmarshal([]byte(conflictBody), &errResp); err != nil || errResp.Code != "configuration_conflict" {
			t.Fatalf("expected configuration_conflict for %s, got %s", body, conflictBody)
		}
	}

	// Switch density to text_only and roll Labs flags back off.
	put("assistant", "full", `{
		"visual_answers_density": "text_only",
		"expected_visual_answers_density": "compact",
		"intelligent_ui_v1": false,
		"expected_intelligent_ui_v1": true,
		"visual_answers_lane2b": false,
		"expected_visual_answers_lane2b": true
	}`, http.StatusOK)
	w, state = req(http.MethodGet, "assistant", "full", "")
	if w.Code != http.StatusOK || state.VisualAnswersDensity != settings.VisualAnswersDensityTextOnly || state.IntelligentUIV1 || state.VisualAnswersLane2B {
		t.Fatalf("GET after rollback: code=%d density=%q intelligent_ui_v1=%t lane2b=%t",
			w.Code, state.VisualAnswersDensity, state.IntelligentUIV1, state.VisualAnswersLane2B)
	}
}

func TestAssistantClaudeMDVisualAnswersDensity(t *testing.T) {
	for _, locale := range []struct{ name, language string }{
		{"en", "English"}, {"zh-Hans", ""}, {"ja", "日本語"},
	} {
		t.Run(locale.name, func(t *testing.T) {
			render := func(density string, full bool) string {
				return prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{
					Language: locale.language, VisualAnswersDensity: density, FullViewGuide: full,
				})
			}
			auto := render(settings.VisualAnswersDensityAuto, true)
			if auto != render(settings.VisualAnswersDensityMode(""), true) {
				t.Error("explicit auto density diverged from unset default")
			}
			compact := render(settings.VisualAnswersDensityCompact, true)
			if compact == auto {
				t.Error("compact density did not change the guide")
			}
			if autoCards, compactCards := len(wire.AssistantViewBlocks(auto)), len(wire.AssistantViewBlocks(compact)); autoCards != 1 || compactCards != 1 {
				t.Errorf("full guides have %d auto and %d compact examples, want one each", autoCards, compactCards)
			}
			textOnly := render(settings.VisualAnswersDensityTextOnly, false)
			if full := render(settings.VisualAnswersDensityTextOnly, true); full != textOnly {
				t.Error("text-only guidance depends on full guide availability")
			}
			if blocks := wire.AssistantViewBlocks(textOnly); len(blocks) != 0 {
				t.Errorf("text-only guidance emitted %d card examples", len(blocks))
			}
		})
	}
}

func TestMergeActionValueFieldsV14Bindings(t *testing.T) {
	raw := []byte(`{
		"fallback": "Batch size explorer",
		"model": {"batch": 32},
		"sections": [{
			"items": [
				{"type": "control_bar", "kind": "pills", "bind": "batch", "options": [{"label": "32", "value": 32}, {"label": "256", "value": 256}]},
				{"type": "button", "title": "Reset", "action": {"id": "reset", "set": {"batch": 32}}},
				{"type": "button", "title": "Apply", "action": {"id": "apply", "reply": "Use batch size", "values": {"selected_batch": {"$expr": ["fmt", "{}", ["get", "batch"]]}, "mode": "fast"}}}
			]
		}]
	}`)
	v, err := wire.ParseAssistantView(raw)
	if err != nil {
		t.Fatalf("ParseAssistantView: %v", err)
	}
	resetAct := v.Sections[0].Items[1].Action
	if resetAct == nil || resetAct.Reply != "" || resetAct.Set == nil {
		t.Fatalf("expected local set action, got %+v", resetAct)
	}
	applyAct := v.Sections[0].Items[2].Action
	if applyAct == nil {
		t.Fatal("missing apply action")
	}
	fields := map[string]wire.Component{}
	visualanswers.MergeActionValueFields(fields, applyAct)
	if _, ok := fields["selected_batch"]; !ok {
		t.Fatalf("expected bound value key selected_batch in fields, got %+v", fields)
	}
	if _, ok := fields["mode"]; !ok {
		t.Fatalf("expected literal value key mode in fields, got %+v", fields)
	}
	if _, ok := fields["extra"]; ok {
		t.Fatalf("unexpected undeclared key in fields: %+v", fields)
	}
}
