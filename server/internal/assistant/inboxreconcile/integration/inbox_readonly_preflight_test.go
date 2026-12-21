package integration_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/inboxreconcile"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/modapi"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestFormatAgentConfirmFailureReasonReadonlyAndLaunchRefusals(t *testing.T) {
	t.Run("readonly_unsupported renders launcher and alternatives across locales", func(t *testing.T) {
		reBoth := &rpc.Error{
			Code:    "readonly_unsupported",
			Message: "agy on server cannot enforce read-only",
			Data:    json.RawMessage(`{"launcher":"agy","launchers":"claude, codex","delivered":"none"}`),
		}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			got := inboxreconcile.FormatAgentConfirmFailureReason(lang, false, fmt.Errorf("%w; no agent was started", reBoth))
			wantDetail := i18n.T(lang, "assistant-inbox_chain.failed_agent_readonly_launcher_alternatives", i18n.Args{
				"launcher": "agy", "launchers": "claude, codex",
			})
			if !strings.Contains(got, wantDetail) || !strings.Contains(got, "agy") || !strings.Contains(got, "claude, codex") {
				t.Fatalf("lang=%s: got=%q, want detail %q", lang, got, wantDetail)
			}
		}

		for _, rawData := range []string{`{"launcher":"agy","launchers":""}`, `{"launcher":"agy","launchers":"—"}`} {
			reOnly := &rpc.Error{Code: "readonly_unsupported", Data: json.RawMessage(rawData)}
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				got := inboxreconcile.FormatAgentConfirmFailureReason(lang, false, reOnly)
				wantDetail := i18n.T(lang, "assistant-inbox_chain.failed_agent_readonly_launcher", i18n.Args{"launcher": "agy"})
				if !strings.Contains(got, wantDetail) {
					t.Fatalf("lang=%s data=%s: got=%q, want detail %q", lang, rawData, got, wantDetail)
				}
			}
		}
	})

	t.Run("poisoned readonly_unsupported data falls back cleanly to generic rpc-errors.readonly_unsupported", func(t *testing.T) {
		poisoned := []string{
			`{"launcher":"/home/alice/secret","launchers":"claude"}`,
			`{"launcher":"agy","launchers":"/opt/bin token=sk-123"}`,
			`{"launcher":"agy\nstderr","launchers":"claude"}`,
			`{"launcher":"token=secret","launchers":""}`,
			`{"launcher":"","launchers":"claude"}`,
			`not-json`,
		}
		for _, rawData := range poisoned {
			re := &rpc.Error{Code: "readonly_unsupported", Data: json.RawMessage(rawData)}
			for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
				got := inboxreconcile.FormatAgentConfirmFailureReason(lang, false, re)
				wantFallback := i18n.T(lang, "rpc-errors.readonly_unsupported")
				if !strings.Contains(got, wantFallback) {
					t.Fatalf("lang=%s data=%s: got=%q, want fallback %q", lang, rawData, got, wantFallback)
				}
				if strings.Contains(got, "/home/alice") || strings.Contains(got, "/opt/bin") || strings.Contains(got, "sk-123") || strings.Contains(got, "stderr") {
					t.Fatalf("lang=%s data=%s: poisoned payload leaked into %q", lang, rawData, got)
				}
			}
		}
	})

	t.Run("LaunchRefusalError surfaces safe controlled diagnostics and sanitizes unsafe messages", func(t *testing.T) {
		modelErr := &assistantwire.LaunchRefusalError{
			Code:    assistantwire.LaunchFailModelNotFound,
			Message: `Model "openai/gpt-unknown" is not offered. Try: claude / native:claude.`,
		}
		got := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, fmt.Errorf("%w; no agent was started", modelErr))
		if !strings.Contains(got, "openai/gpt-unknown") || !strings.Contains(got, "claude / native:claude") {
			t.Fatalf("safe LaunchRefusalError was dropped: %q", got)
		}

		effortErr := &assistantwire.LaunchRefusalError{
			Code:    assistantwire.LaunchFailEffortUnsupported,
			Message: `native:codex / example-model does not support effort "max" (supported: low, medium).`,
		}
		if gotEffort := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, effortErr); !strings.Contains(gotEffort, `effort "max"`) {
			t.Fatalf("effort LaunchRefusalError was dropped: %q", gotEffort)
		}

		speedCause := i18n.ErrEnglish("assistant-execution.refusal_speed_unsupported", i18n.Args{"runtime": "codex", "speed": "fast"})
		speedErr := &assistantwire.LaunchRefusalError{
			Code:    assistantwire.LaunchFailSpeedUnsupported,
			Message: speedCause.Error(),
			Cause:   speedCause,
		}
		wantZhSpeed := i18n.T(i18n.ZhHans, "assistant-execution.refusal_speed_unsupported", i18n.Args{"runtime": "codex", "speed": "fast"})
		if gotZh := inboxreconcile.FormatAgentConfirmFailureReason(i18n.ZhHans, false, speedErr); !strings.Contains(gotZh, wantZhSpeed) {
			t.Fatalf("Cause i18n localization lost: %q", gotZh)
		}

		offlineCauseErr := &assistantwire.LaunchRefusalError{
			Code:    assistantwire.LaunchFailMachineUnavailable,
			Message: "machine box is offline",
			Cause:   apierr.ErrOffline,
		}
		if gotOff := inboxreconcile.FormatAgentConfirmFailureReason(i18n.ZhHans, false, offlineCauseErr); !strings.Contains(gotOff, i18n.T(i18n.ZhHans, "rpc-errors.offline")) {
			t.Fatalf("offline Cause should render rpc-errors.offline, got %q", gotOff)
		}

		baseEn := i18n.T(i18n.En, "assistant-inbox_chain.failed_agent")
		// Safe names containing "sk-" inside normal words (desk-mac, disk-node, task-agy, task-claude, kiosk-1)
		// and provider/model identifiers must NOT be falsely rejected.
		for _, safeName := range []string{"desk-mac", "disk-node", "task-agy", "task-claude", "kiosk-1"} {
			reSafe := &rpc.Error{
				Code: "readonly_unsupported",
				Data: json.RawMessage(fmt.Sprintf(`{"launcher":"%s","launchers":"task-claude, desk-mac"}`, safeName)),
			}
			gotSafe := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, reSafe)
			if !strings.Contains(gotSafe, safeName) {
				t.Fatalf("safe name %q was falsely rejected as sensitive token: got %q", safeName, gotSafe)
			}
		}
		for _, safeMsg := range []string{
			`Model "anthropic/claude-opus-4" is not offered on desk-mac. Try: claude / native:claude.`,
			`task-agy cannot run on disk-node (kiosk-1); try task-claude.`,
		} {
			gotSafe := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, &assistantwire.LaunchRefusalError{
				Code: assistantwire.LaunchFailModelNotFound, Message: safeMsg,
			})
			if gotSafe == baseEn || !strings.Contains(gotSafe, safeMsg) {
				t.Fatalf("safe LaunchRefusalError %q was falsely rejected: got %q", safeMsg, gotSafe)
			}
		}

		// LaunchFailSpeedUnsupported without Cause is also allowlisted and surfaced safely.
		speedPlain := &assistantwire.LaunchRefusalError{
			Code:    assistantwire.LaunchFailSpeedUnsupported,
			Message: "fast speed is not supported on codex",
		}
		if gotSpeed := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, speedPlain); !strings.Contains(gotSpeed, "fast speed is not supported on codex") {
			t.Fatalf("LaunchFailSpeedUnsupported without Cause was dropped: %q", gotSpeed)
		}

		// Transport sentinels take precedence over wrapped LaunchRefusalError so they localize cleanly.
		for _, tc := range []struct {
			name     string
			sentinel error
			wantKey  string
		}{
			{"offline", apierr.ErrOffline, "rpc-errors.offline"},
			{"no_device", assistantwire.ErrNoDevice, "rpc-errors.offline"},
			{"reconnecting", apierr.ErrReconnecting, "rpc-errors.reconnecting"},
			{"suspended", rpc.ErrSuspended, "rpc-errors.reconnecting"},
		} {
			wrapped := fmt.Errorf("%w: %w", tc.sentinel, &assistantwire.LaunchRefusalError{
				Code:    assistantwire.LaunchFailRuntimeUnavailable,
				Message: "raw runtime detail",
			})
			got := inboxreconcile.FormatAgentConfirmFailureReason(i18n.ZhHans, false, wrapped)
			want := i18n.T(i18n.ZhHans, tc.wantKey)
			if !strings.Contains(got, want) || strings.Contains(got, "raw runtime detail") {
				t.Fatalf("sentinel %s did not take precedence over LaunchRefusalError: got %q, want %q", tc.name, got, want)
			}
		}

		unsafeRefusals := []error{
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "failed reading /home/alice/keys"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "missing ~/private/config"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "missing /Volumes/Secret/db"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "missing ../etc/shadow"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "bad path //internal-host/share"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: `bad path C:\Users\alice\token`},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "bad path c:/Users/alice/token"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "auth failed token=sk-secret-999"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "key sk-proj-123456 rejected"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "desk-mac sk-proj-123456 rejected"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "token:abc123"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "x-api-key header rejected"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "AIzaSyDummyKey12345"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "AKIAIOSFODNN7EXAMPLE"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "xoxb-12345-secret"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "glpat-12345"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "cookie:session=abc"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "bidi \u202e override"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "line sep \u2028 text"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "para sep \u2029 text"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: strings.Repeat("a", 2049)},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "stderr: panic: crash"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailModelNotFound, Message: "line1\nline2"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailInvalid, Message: "invalid internal detail"},
			&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailureCode("unknown_code"), Message: "unlisted code"},
			&rpc.Error{Code: "agent_target_unavailable", Message: "bidi \u202e spoofed target"},
		}
		for _, err := range unsafeRefusals {
			if got := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, err); got != baseEn {
				t.Fatalf("unsafe LaunchRefusalError %v leaked: got %q, want generic %q", err, got, baseEn)
			}
		}
		// Unicode BiDi/separator in readonly_unsupported data must also fall back to rpc-errors.readonly_unsupported.
		for _, badRune := range []string{"\u202e", "\u2028", "\u2029"} {
			reBidi := &rpc.Error{Code: "readonly_unsupported", Data: json.RawMessage(fmt.Sprintf(`{"launcher":"agy%s","launchers":"claude"}`, badRune))}
			if got := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, reBidi); !strings.Contains(got, i18n.T(i18n.En, "rpc-errors.readonly_unsupported")) {
				t.Fatalf("BiDi/separator rune %U in readonly_unsupported data was not rejected: %q", []rune(badRune)[0], got)
			}
		}
	})

	t.Run("allowlisted hub launch i18n messages pass safely and raw or poisoned messages collapse to generic", func(t *testing.T) {
		safeMessages := []struct {
			msg  error
			want string
		}{
			{i18n.Err("assistant-tasks.launcher_not_on_machine", i18n.Args{"machine": "box", "launcher": "custom", "launchers": "claude, codex"}), "custom"},
			{i18n.Err("assistant-tasks.launcher_kind_missing", i18n.Args{"engine": "Engine", "machine": "box", "launcher": "agy", "kind": "Antigravity", "launchers": "claude"}), "Antigravity"},
			{i18n.Err("assistant-tasks.launcher_companion_none", i18n.Args{"machine": "box"}), "box"},
			{i18n.Err("assistant-tasks.launcher_companion_several", i18n.Args{"machine": "box", "launchers": "agy, agy-alt"}), "agy, agy-alt"},
			{i18n.ErrEnglish("assistant-model_profiles.err_tier_not_found", i18n.Args{"profile": "Economy", "tier": "fast", "tiers": "deep, light"}), "Economy"},
			{i18n.ErrEnglish("assistant-model_profiles.err_live_role_not_found", i18n.Args{"tier": "fast", "tiers": "dev, review"}), "dev, review"},
			{i18n.ErrEnglish("assistant-model_profiles.err_no_active_profile"), "model profile"},
			{i18n.Err("assistant-model_profiles.err_role_readonly_write", i18n.Args{"tier": i18n.Verbatim("audit"), "request": i18n.Verbatim("workspace")}), "audit"},
			{i18n.Err("assistant-model_profiles.err_role_readonly_permission", i18n.Args{"tier": "audit", "mode": "acceptEdits"}), "acceptEdits"},
			{i18n.Err("apierr-apierr.launcher_missing", i18n.Args{"machine": "box", "launcher": "claude-alt"}), "claude-alt"},
		}
		for _, tc := range safeMessages {
			got := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, fmt.Errorf("%w; no agent was started", tc.msg))
			if !strings.Contains(got, tc.want) {
				t.Fatalf("safe i18n error %v dropped: got %q, want substring %q", tc.msg, got, tc.want)
			}
		}

		baseEn := i18n.T(i18n.En, "assistant-inbox_chain.failed_agent")
		blocked := []error{
			i18n.Err("assistant-tasks.launcher_not_on_machine", i18n.Args{"machine": "box", "launcher": "custom", "launchers": "/etc/passwd"}),
			errors.New("uncontrolled system error"),
			&rpc.Error{Code: "unlisted_code", Message: "raw rpc failure"},
		}
		for _, err := range blocked {
			if got := inboxreconcile.FormatAgentConfirmFailureReason(i18n.En, false, err); got != baseEn {
				t.Fatalf("blocked error %v leaked: got %q, want generic %q", err, got, baseEn)
			}
		}
	})
}

func TestClassifyAndWriteSuggestionRouteErrorLaunchRefusals(t *testing.T) {
	deterministic := []assistantwire.LaunchFailureCode{
		assistantwire.LaunchFailModelNotFound,
		assistantwire.LaunchFailModelAmbiguous,
		assistantwire.LaunchFailEffortConflict,
		assistantwire.LaunchFailEffortUnsupported,
		assistantwire.LaunchFailCapabilityExceeded,
		assistantwire.LaunchFailSpeedUnsupported,
		assistantwire.LaunchFailPresetUnknown,
		assistantwire.LaunchFailLauncherUnknown,
		assistantwire.LaunchFailRuntimeUnavailable,
		assistantwire.LaunchFailChannelUnavailable,
	}
	for _, wantCode := range deterministic {
		lre := &assistantwire.LaunchRefusalError{Code: wantCode, Message: "controlled refusal for " + string(wantCode)}
		wrapped := fmt.Errorf("%w; no agent was started", lre)
		status, code, key, withItem, structured := inboxreconcile.ClassifySuggestionRouteError(
			wrapped, nil, nil, nil, nil, nil, nil, nil, nil, nil, false,
		)
		if status != http.StatusConflict || code != string(wantCode) || key != "" || !withItem || !structured {
			t.Fatalf("code=%s: got (%d, %q, %q, %v, %v), want 409 structured", wantCode, status, code, key, withItem, structured)
		}
	}

	// Safe LaunchRefusalError writes sanitized message without trailing wrapper noise; poisoned message collapses cleanly.
	rec := httptest.NewRecorder()
	safeErr := fmt.Errorf("%w; no agent was started", &assistantwire.LaunchRefusalError{
		Code:    assistantwire.LaunchFailModelNotFound,
		Message: `Model "bad-model" is not offered on claude / native:claude.`,
	})
	if !inboxreconcile.WriteSuggestionRouteError(rec, safeErr, map[string]any{"id": "it-1"}, true,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, false) {
		t.Fatal("expected WriteSuggestionRouteError to handle deterministic LaunchRefusalError")
	}
	if rec.Code != http.StatusConflict {
		t.Fatalf("got HTTP %d, want 409", rec.Code)
	}
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatal(err)
	}
	if body["code"] != string(assistantwire.LaunchFailModelNotFound) || body["retryable"] != false || body["delivered"] != "none" || body["item"] == nil {
		t.Fatalf("unexpected 409 payload: %v", body)
	}
	if errText, _ := body["error"].(string); !strings.Contains(errText, "bad-model") || strings.Contains(errText, "no agent was started") {
		t.Fatalf("unexpected error text in 409 body: %q", errText)
	}

	recUnsafe := httptest.NewRecorder()
	unsafeErr := &assistantwire.LaunchRefusalError{
		Code:    assistantwire.LaunchFailModelNotFound,
		Message: "failed reading /home/alice/secret token=sk-999",
	}
	if !inboxreconcile.WriteSuggestionRouteError(recUnsafe, unsafeErr, map[string]any{"id": "it-1"}, true,
		nil, nil, nil, nil, nil, nil, nil, nil, nil, false) {
		t.Fatal("expected WriteSuggestionRouteError to handle deterministic LaunchRefusalError")
	}
	if strings.Contains(recUnsafe.Body.String(), "/home/alice") || strings.Contains(recUnsafe.Body.String(), "sk-999") {
		t.Fatalf("WriteSuggestionRouteError leaked unsafe LaunchRefusalError text: %s", recUnsafe.Body.String())
	}

	// Offline, reconnecting, suspended, no-device, and machine-unavailable LaunchRefusalError remain unclassified so NodeSendError returns 503 retryable.
	for _, err := range []error{
		&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailMachineUnavailable, Message: "box is offline"},
		fmt.Errorf("%w: %w", apierr.ErrOffline, &assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailRuntimeUnavailable, Message: "offline"}),
		fmt.Errorf("%w: %w", apierr.ErrReconnecting, &assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailRuntimeUnavailable, Message: "reconnecting"}),
		fmt.Errorf("%w: %w", rpc.ErrSuspended, &assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailChannelUnavailable, Message: "suspended"}),
		fmt.Errorf("%w: %w", assistantwire.ErrNoDevice, &assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailRuntimeUnavailable, Message: "no device"}),
		&assistantwire.LaunchRefusalError{Code: assistantwire.LaunchFailInvalid, Message: "invalid"},
		errors.New("unclassified error"),
	} {
		if status, _, _, _, _ := inboxreconcile.ClassifySuggestionRouteError(err, nil, nil, nil, nil, nil, nil, nil, nil, nil, false); status != 0 {
			t.Fatalf("err=%v should remain unclassified (status 0), got %d", err, status)
		}
	}
}

type readonlyPreflightHub struct {
	*cwdTestHub
	roMu            sync.Mutex
	launchersByDev  map[string][]proto.Launcher
	launcherListErr map[string]error
	modelCatalogs   map[string]proto.LauncherModels
}

func newReadonlyPreflightHub(devices []assistant.Device, launchersByDev map[string][]proto.Launcher, sessions ...proto.Session) *readonlyPreflightHub {
	return &readonlyPreflightHub{
		cwdTestHub:      newCwdTestHub(devices, sessions...),
		launchersByDev:  launchersByDev,
		launcherListErr: map[string]error{},
		modelCatalogs:   map[string]proto.LauncherModels{},
	}
}

func (h *readonlyPreflightHub) DeviceCall(ctx context.Context, call assistant.DeviceCall) (json.RawMessage, error) {
	switch call.Method {
	case assistant.DeviceLaunchersList:
		h.roMu.Lock()
		listErr := h.launcherListErr[call.Device]
		list, hasDev := h.launchersByDev[call.Device]
		h.roMu.Unlock()
		if listErr != nil {
			return nil, listErr
		}
		if hasDev {
			return json.Marshal(map[string]any{"launchers": list})
		}
	case assistantwire.DeviceLaunchersModels:
		var p struct {
			Name string `json:"name"`
		}
		_ = json.Unmarshal(call.Params, &p)
		h.roMu.Lock()
		cat, ok := h.modelCatalogs[call.Device+"\x00"+p.Name]
		h.roMu.Unlock()
		if ok {
			return json.Marshal(cat)
		}
	}
	return h.cwdTestHub.DeviceCall(ctx, call)
}

func seedProfile(t *testing.T, ctx context.Context, st *failingReconcileStore, p models.ModelProfile) {
	t.Helper()
	if err := st.PutSetting(ctx, models.ModelProfilesKey, map[string]any{"profiles": []models.ModelProfile{p}}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, models.ModelProfileStateKey, map[string]any{"active": p.ID}); err != nil {
		t.Fatal(err)
	}
}

func seedAgentNewDefault(t *testing.T, ctx context.Context, st *failingReconcileStore, launcher string) {
	t.Helper()
	if err := st.PutSetting(ctx, "model_config.agent.new", models.ModelRecord{
		Binding: assistantwire.ModelBinding{Provider: "launcher." + launcher},
	}); err != nil {
		t.Fatal(err)
	}
}

func TestServiceInboxReadonlyPreflightAndConfirmPropagation(t *testing.T) {
	ctx := t.Context()
	onlineServer := assistant.Device{ID: "server", Name: "Server", Home: "/home/tester", Online: true, Reachable: true}
	offlineWorker := assistant.Device{ID: "worker", Name: "Worker", Home: "/home/worker", Online: false, Reachable: false}
	engineWorker := assistant.Device{ID: "engine-box", Name: "EngineBox", Home: "/home/engine", Online: true, Reachable: true, Engine: proto.EnginePaseo}

	t.Run("incompatible readonly tier fails immediately with compatible tiers and persists no card", func(t *testing.T) {
		st := &failingReconcileStore{}
		seedProfile(t, ctx, st, models.ModelProfile{
			ID:   "main",
			Name: "Main",
			Tiers: map[string]models.ModelTier{
				"light": {Launcher: "agy", Model: "gemini-2.5-flash"},
				"deep":  {Launcher: "claude", Model: "claude-sonnet-4-6"},
			},
		})
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemID = "lark:ro:bad-tier"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", nil)
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		raw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "light",
			"readonly":        true,
			"text":            "Read logs and summarize the issue",
			"processing_turn": "turn-1",
		})
		res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: raw})
		if !res.IsError || len(res.Content) == 0 {
			t.Fatalf("expected immediate readonly preflight refusal, got %+v", res)
		}
		reply := res.Content[0].Text
		for _, want := range []string{`tier "light"`, `launcher "agy"`, "cannot enforce read-only mode", "deep (claude)", "claude"} {
			if !strings.Contains(reply, want) {
				t.Fatalf("refusal missing %q: %s", want, reply)
			}
		}
		if stored := readStoredInboxItem(t, st, itemID); stored.Suggestion != nil {
			t.Fatalf("rejected readonly suggestion must not persist a card: %+v", stored.Suggestion)
		}

		// Same tier with readonly=false passes cleanly.
		writableRaw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "light",
			"readonly":        false,
			"text":            "Fix build script",
			"processing_turn": "turn-1",
		})
		if resOK := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: writableRaw}); resOK.IsError {
			t.Fatalf("writable light tier should pass: %+v", resOK)
		}

		// Compatible readonly tier deep (claude) passes cleanly and confirms on claude.
		deepRaw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "deep",
			"readonly":        true,
			"text":            "Inspect logs read-only",
			"processing_turn": "turn-1",
		})
		if resDeep := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: deepRaw}); resDeep.IsError {
			t.Fatalf("compatible readonly tier deep should pass: %+v", resDeep)
		}
		stored := readStoredInboxItem(t, st, itemID)
		if stored.Suggestion == nil || stored.Suggestion.Tier != "deep" || !stored.Suggestion.Readonly {
			t.Fatalf("unexpected stored deep suggestion: %+v", stored.Suggestion)
		}
	})

	t.Run("empty tier/model default routing passes when auto-routable and fails when only agy or pinned default role", func(t *testing.T) {
		// (a) agent.new=agy with claude ready on target (non-pinned): succeeds matching agent_start auto-route.
		st := &failingReconcileStore{}
		seedAgentNewDefault(t, ctx, st, "agy")
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemAuto = "lark:ro:default-auto"
		seedOpenInboxItemForCwdTest(t, st, itemAuto, "turn-1", nil)
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		raw, _ := json.Marshal(map[string]any{"kind": "agent", "readonly": true, "text": "Audit repository state", "processing_turn": "turn-1"})
		if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: raw}); res.IsError {
			t.Fatalf("auto-routable default agent.new=agy with claude available should pass: %+v", res)
		}
		if stored := readStoredInboxItem(t, st, itemAuto); stored.Suggestion == nil || stored.Suggestion.Tier != "" || !stored.Suggestion.Readonly {
			t.Fatalf("omitted tier must stay empty on stored suggestion: %+v", stored.Suggestion)
		}

		// (b1) Only agy available on target -> fails immediately.
		stOnlyAgy := &failingReconcileStore{}
		seedAgentNewDefault(t, ctx, stOnlyAgy, "agy")
		hubOnlyAgy := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{"server": {{Name: "agy", Agent: "agy", Source: "zshrc"}}},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemOnlyAgy = "lark:ro:only-agy"
		seedOpenInboxItemForCwdTest(t, stOnlyAgy, itemOnlyAgy, "turn-1", nil)
		svcOnlyAgy := assistant.New(assistant.Options{Hub: hubOnlyAgy, Store: func() assistant.Store { return stOnlyAgy }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		resOnlyAgy := svcOnlyAgy.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: raw})
		if !resOnlyAgy.IsError || !strings.Contains(resOnlyAgy.Content[0].Text, "cannot enforce read-only mode") {
			t.Fatalf("only-agy target must refuse readonly suggestion, got %+v", resOnlyAgy)
		}
		if stored := readStoredInboxItem(t, stOnlyAgy, itemOnlyAgy); stored.Suggestion != nil {
			t.Fatalf("rejected only-agy suggestion must not persist card: %+v", stored.Suggestion)
		}

		// (b2) Collaboration roles enabled with default role pinned to agy (even with claude present) -> fails immediately.
		stRoles := &failingReconcileStore{}
		if err := stRoles.PutSetting(ctx, "assistant", map[string]any{"collaboration_roles": true}); err != nil {
			t.Fatal(err)
		}
		seedProfile(t, ctx, stRoles, models.ModelProfile{
			ID:          "roles",
			Name:        "Roles",
			DefaultRole: "dev",
			Tiers: map[string]models.ModelTier{
				"dev":    {Launcher: "agy"},
				"review": {Launcher: "claude"},
			},
		})
		hubRoles := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemRole = "lark:ro:pinned-role"
		seedOpenInboxItemForCwdTest(t, stRoles, itemRole, "turn-1", nil)
		svcRoles := assistant.New(assistant.Options{Hub: hubRoles, Store: func() assistant.Store { return stRoles }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		resRole := svcRoles.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: raw})
		if !resRole.IsError || !strings.Contains(resRole.Content[0].Text, "cannot enforce read-only mode") || !strings.Contains(resRole.Content[0].Text, "review (claude)") {
			t.Fatalf("default collaboration role pinned to agy must fail with review (claude) suggestion, got %+v", resRole)
		}
		if strings.Contains(resRole.Content[0].Text, "supervise") {
			t.Fatalf("supervise system role must not be listed as compatible dispatch tier: %s", resRole.Content[0].Text)
		}
		if stored := readStoredInboxItem(t, stRoles, itemRole); stored.Suggestion != nil {
			t.Fatalf("rejected pinned-role suggestion must not persist card: %+v", stored.Suggestion)
		}

		// (b3) Collaboration roles enabled with tier="" and unsupported explicit model on fixed-catalog default role:
		// the failing default role ("dev") must NOT be recommended back in Compatible read-only tiers.
		stRoleModel := &failingReconcileStore{}
		if err := stRoleModel.PutSetting(ctx, "assistant", map[string]any{"collaboration_roles": true}); err != nil {
			t.Fatal(err)
		}
		if err := stRoleModel.PutSetting(ctx, models.LaunchersManagedKey, []models.StoredLauncher{{
			ManagedLauncher: proto.ManagedLauncher{
				Name:    "gw-claude",
				Kind:    "launcher",
				Agent:   "claude",
				BaseURL: "https://api.example.com",
				Model:   "claude-sonnet-4-6",
				Models:  []proto.ProviderModel{{ID: "claude-sonnet-4-6"}},
			},
		}}); err != nil {
			t.Fatal(err)
		}
		seedProfile(t, ctx, stRoleModel, models.ModelProfile{
			ID:          "roles-fixed",
			Name:        "RolesFixed",
			DefaultRole: "dev",
			Tiers: map[string]models.ModelTier{
				"dev":    {Launcher: "gw-claude", Model: "claude-sonnet-4-6"},
				"review": {Launcher: "claude", Model: "claude-sonnet-4-6"},
			},
		})
		hubRoleModel := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "gw-claude", Agent: "claude", Source: "persona"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemRoleModel = "lark:ro:default-role-bad-model"
		seedOpenInboxItemForCwdTest(t, stRoleModel, itemRoleModel, "turn-1", nil)
		svcRoleModel := assistant.New(assistant.Options{Hub: hubRoleModel, Store: func() assistant.Store { return stRoleModel }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		badDefaultModelRaw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"model":           "unsupported-model",
			"readonly":        true,
			"text":            "Inspect code read-only",
			"processing_turn": "turn-1",
		})
		resRoleModel := svcRoleModel.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: badDefaultModelRaw})
		if !resRoleModel.IsError || !strings.Contains(resRoleModel.Content[0].Text, "review (claude)") {
			t.Fatalf("expected refusal listing review (claude), got %+v", resRoleModel)
		}
		if strings.Contains(resRoleModel.Content[0].Text, "dev (gw-claude)") {
			t.Fatalf("failing default role dev (gw-claude) must not be recommended back: %s", resRoleModel.Content[0].Text)
		}

		// (b4) Read-only collaboration role bound to agy fails preflight even when readonly=false is passed.
		stReadonlyRole := &failingReconcileStore{}
		if err := stReadonlyRole.PutSetting(ctx, "assistant", map[string]any{"collaboration_roles": true}); err != nil {
			t.Fatal(err)
		}
		seedProfile(t, ctx, stReadonlyRole, models.ModelProfile{
			ID:   "roles-ro",
			Name: "RolesRO",
			Tiers: map[string]models.ModelTier{
				"audit":  {Launcher: "agy", Readonly: true, PermissionMode: "plan"},
				"review": {Launcher: "claude", Readonly: true, PermissionMode: "plan"},
			},
		})
		hubReadonlyRole := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemReadonlyRole = "lark:ro:readonly-role-flag-false"
		seedOpenInboxItemForCwdTest(t, stReadonlyRole, itemReadonlyRole, "turn-1", nil)
		svcReadonlyRole := assistant.New(assistant.Options{Hub: hubReadonlyRole, Store: func() assistant.Store { return stReadonlyRole }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		roRoleRaw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "audit",
			"readonly":        false,
			"text":            "Audit logs via read-only role",
			"processing_turn": "turn-1",
		})
		resRORole := svcReadonlyRole.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: roRoleRaw})
		if !resRORole.IsError || !strings.Contains(resRORole.Content[0].Text, `tier "audit"`) || !strings.Contains(resRORole.Content[0].Text, "review (claude)") {
			t.Fatalf("readonly role bound to agy must fail preflight even with readonly=false, got %+v", resRORole)
		}
		if stored := readStoredInboxItem(t, stReadonlyRole, itemReadonlyRole); stored.Suggestion != nil {
			t.Fatalf("rejected readonly-role suggestion must not persist card: %+v", stored.Suggestion)
		}
	})

	t.Run("incompatible explicit model on fixed-catalog readonly launcher fails immediately", func(t *testing.T) {
		st := &failingReconcileStore{}
		if err := st.PutSetting(ctx, models.LaunchersManagedKey, []models.StoredLauncher{{
			ManagedLauncher: proto.ManagedLauncher{
				Name:    "gw-claude",
				Kind:    "launcher",
				Agent:   "claude",
				BaseURL: "https://api.example.com",
				Model:   "claude-sonnet-4-6",
				Models:  []proto.ProviderModel{{ID: "claude-sonnet-4-6"}},
			},
		}}); err != nil {
			t.Fatal(err)
		}
		seedProfile(t, ctx, st, models.ModelProfile{
			ID:   "fixed",
			Name: "Fixed",
			Tiers: map[string]models.ModelTier{
				"deep": {Launcher: "gw-claude", Model: "claude-sonnet-4-6"},
			},
		})
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "gw-claude", Agent: "claude", Source: "persona"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemID = "lark:ro:bad-model"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", nil)
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		badModelRaw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "deep",
			"model":           "gemini-2.5-flash",
			"readonly":        true,
			"text":            "Inspect code read-only",
			"processing_turn": "turn-1",
		})
		res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: badModelRaw})
		if !res.IsError || !strings.Contains(res.Content[0].Text, "gemini-2.5-flash") || !strings.Contains(res.Content[0].Text, "claude-sonnet-4-6") {
			t.Fatalf("incompatible model on fixed-catalog readonly launcher should fail immediately, got %+v", res)
		}
		if stored := readStoredInboxItem(t, st, itemID); stored.Suggestion != nil {
			t.Fatalf("rejected bad-model suggestion must not persist card: %+v", stored.Suggestion)
		}

		goodModelRaw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "deep",
			"model":           "claude-sonnet-4-6",
			"readonly":        true,
			"text":            "Inspect code read-only",
			"processing_turn": "turn-1",
		})
		if resOK := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: goodModelRaw}); resOK.IsError {
			t.Fatalf("supported model on fixed-catalog readonly launcher should pass: %+v", resOK)
		}
	})

	t.Run("multi-candidate tier [agy, claude] passes readonly suggest and launches on claude at confirm", func(t *testing.T) {
		st := &failingReconcileStore{}
		tier := models.ModelTier{
			CandidatePolicy: models.CandidatePolicyOrdered,
			Candidates: []models.TierCandidate{
				{Launcher: "agy", Model: "gemini-2.5-flash"},
				{Launcher: "claude", Model: "claude-sonnet-4-6"},
			},
		}
		tier.Normalize()
		seedProfile(t, ctx, st, models.ModelProfile{
			ID:    "multi",
			Name:  "Multi",
			Tiers: map[string]models.ModelTier{"light": tier},
		})
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemID = "lark:ro:multi-tier"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", nil)
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		raw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"tier":            "light",
			"readonly":        true,
			"text":            "Inspect build failures read-only",
			"processing_turn": "turn-1",
		})
		if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: raw}); res.IsError {
			t.Fatalf("multi-candidate [agy, claude] tier should pass readonly suggest, got %+v", res)
		}
		stored := readStoredInboxItem(t, st, itemID)
		code, out := postInboxSuggestionHTTP(t, svc, itemID, map[string]any{"version": stored.Suggestion.Version, "action": "confirm"})
		if code != http.StatusOK {
			t.Fatalf("confirm multi-candidate readonly suggestion failed: code=%d out=%v", code, out)
		}
		starts := hub.callsOf(assistant.DeviceSessionStart)
		if len(starts) != 1 || starts[0].params["launcher"] != "claude" || starts[0].params["enforce_readonly"] != true {
			t.Fatalf("expected confirm to start on claude with enforce_readonly=true, got %+v", starts)
		}
	})

	t.Run("continuing existing session is not blocked by readonly preflight", func(t *testing.T) {
		st := &failingReconcileStore{}
		seedAgentNewDefault(t, ctx, st, "agy")
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{"server": {{Name: "agy", Agent: "agy", Source: "zshrc"}}},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
			proto.Session{MachineID: "server", SessionID: "ag-linked", Title: "Build helper", Cwd: "/work/app", Agent: "claude", Status: proto.StatusIdle, StartedByPersona: true, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemID = "lark:ro:continue"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", nil)
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		raw, _ := json.Marshal(map[string]any{
			"kind":            "agent",
			"machine":         "server",
			"session":         "ag-linked",
			"text":            "Continue inspecting build logs",
			"processing_turn": "turn-1",
		})
		if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: raw}); res.IsError {
			t.Fatalf("continuing existing session must not be blocked: %+v", res)
		}
	})

	t.Run("offline target machine and ReadinessUnknown fail open", func(t *testing.T) {
		st := &failingReconcileStore{}
		seedProfile(t, ctx, st, models.ModelProfile{
			ID:   "main",
			Name: "Main",
			Tiers: map[string]models.ModelTier{
				"light": {Launcher: "agy"},
			},
		})
		seedAgentNewDefault(t, ctx, st, "agy")
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer, offlineWorker, engineWorker},
			map[string][]proto.Launcher{},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		hub.roMu.Lock()
		hub.launcherListErr["server"] = errors.New("temporary listing timeout")
		hub.launcherListErr["engine-box"] = errors.New("temporary listing timeout")
		hub.roMu.Unlock()
		const itemID = "lark:ro:failopen"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", nil)
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		// Offline machine fails open even with agy tier.
		offRaw, _ := json.Marshal(map[string]any{
			"kind": "agent", "machine": "worker", "tier": "light", "readonly": true,
			"text": "Inspect when worker is back", "processing_turn": "turn-1",
		})
		if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: offRaw}); res.IsError {
			t.Fatalf("offline target must fail open, got %+v", res)
		}

		// Runtime engine host with ReadinessUnknown (listing error) fails open.
		engRaw, _ := json.Marshal(map[string]any{
			"kind": "agent", "machine": "engine-box", "tier": "light", "readonly": true,
			"text": "Inspect via runtime engine", "processing_turn": "turn-1",
		})
		if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: engRaw}); res.IsError {
			t.Fatalf("runtime engine host with ReadinessUnknown must fail open, got %+v", res)
		}

		// Terminal host with ReadinessUnknown and default launcher (no tier) fails open.
		unkRaw, _ := json.Marshal(map[string]any{
			"kind": "agent", "machine": "server", "readonly": true,
			"text": "Inspect with unknown readiness", "processing_turn": "turn-1",
		})
		if res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-proc", Name: "inbox_suggest", Arguments: unkRaw}); res.IsError {
			t.Fatalf("ReadinessUnknown default launcher must fail open, got %+v", res)
		}
	})

	t.Run("handoff session shares the exact same readonly preflight rejection", func(t *testing.T) {
		st := &failingReconcileStore{}
		seedProfile(t, ctx, st, models.ModelProfile{
			ID:   "main",
			Name: "Main",
			Tiers: map[string]models.ModelTier{
				"light": {Launcher: "agy"},
				"deep":  {Launcher: "claude"},
			},
		})
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
			proto.Session{MachineID: "server", SessionID: "s-handed", Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemID = "lark:ro:handoff"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", map[string]any{
			"handoffs": []map[string]any{
				{"machine_id": "server", "session_id": "s-handed", "at": time.Now().UTC()},
			},
		})
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		raw, _ := json.Marshal(map[string]any{
			"item":     itemID,
			"kind":     "agent",
			"tier":     "light",
			"readonly": true,
			"text":     "Read logs from handoff session",
		})
		res := svc.Tool(ctx, assistant.ToolCall{MachineID: "server", SessionID: "s-handed", Name: "inbox_suggest", Arguments: raw})
		if !res.IsError || !strings.Contains(res.Content[0].Text, `tier "light"`) || !strings.Contains(res.Content[0].Text, "deep (claude)") {
			t.Fatalf("handoff session must share readonly preflight rejection, got %+v", res)
		}
		if stored := readStoredInboxItem(t, st, itemID); stored.Suggestion != nil {
			t.Fatalf("rejected handoff suggestion must not persist card: %+v", stored.Suggestion)
		}
	})

	t.Run("pre-existing incompatible readonly card propagates launcher and alternatives into Handling.Error, Agent.Error, ChainFailed.Detail, and retry prompt", func(t *testing.T) {
		st := &failingReconcileStore{}
		seedProfile(t, ctx, st, models.ModelProfile{
			ID:   "main",
			Name: "Main",
			Tiers: map[string]models.ModelTier{
				"light": {Launcher: "agy"},
			},
		})
		hub := newReadonlyPreflightHub(
			[]assistant.Device{onlineServer},
			map[string][]proto.Launcher{
				"server": {
					{Name: "agy", Agent: "agy", Source: "zshrc"},
					{Name: "claude", Agent: "claude", Source: "zshrc"},
					{Name: "codex", Agent: "codex", Source: "zshrc"},
				},
			},
			proto.Session{MachineID: "server", SessionID: "s-proc", Assistant: true, Status: proto.StatusIdle, Capabilities: &proto.SessionCapabilities{Read: true, Send: true}},
		)
		const itemID = "lark:ro:legacy-confirm-fail"
		seedOpenInboxItemForCwdTest(t, st, itemID, "turn-1", map[string]any{
			"chain":       []map[string]any{},
			"suggest_seq": 1,
			"suggestion": map[string]any{
				"version":  1,
				"kind":     assistant.SuggestAgent,
				"tier":     "light",
				"readonly": true,
				"text":     "Inspect logs read-only from pre-existing card",
				"at":       time.Now().UTC(),
			},
		})
		svc := assistant.New(assistant.Options{Hub: hub, Store: func() assistant.Store { return st }, Modules: []modapi.Module{}, Logf: safeTestLogf(t)})

		code, out := postInboxSuggestionHTTP(t, svc, itemID, map[string]any{"version": 1, "action": "confirm"})
		if code != http.StatusConflict || out["code"] != "readonly_unsupported" {
			t.Fatalf("expected 409 readonly_unsupported on pre-existing incompatible card, got code=%d out=%v", code, out)
		}
		if starts := hub.callsOf(assistant.DeviceSessionStart); len(starts) != 0 {
			t.Fatalf("incompatible readonly card must not start any session: %+v", starts)
		}
		stored := readStoredInboxItem(t, st, itemID)
		wantDetail := i18n.T(i18n.En, "assistant-inbox_chain.failed_agent_readonly_launcher_alternatives", i18n.Args{
			"launcher": "agy", "launchers": "claude, codex",
		})
		if stored.Handling == nil || stored.Handling.State != assistant.HandlingFailed || !strings.Contains(stored.Handling.Error, wantDetail) {
			t.Fatalf("Handling.Error missing concrete readonly reason: got %+v, want %q", stored.Handling, wantDetail)
		}
		if stored.Agent == nil || !strings.Contains(stored.Agent.Error, wantDetail) {
			t.Fatalf("Agent.Error missing concrete readonly reason: got %+v, want %q", stored.Agent, wantDetail)
		}
		last := stored.Chain[len(stored.Chain)-1]
		if last.Kind != assistant.ChainFailed || !strings.Contains(last.Detail, wantDetail) {
			t.Fatalf("ChainFailed.Detail missing concrete readonly reason: %+v, want %q", last, wantDetail)
		}

		// User retries -> AI twin receives the concrete readonly launcher + alternatives in its retry prompt.
		retryCode, retryOut := postInboxRetryHTTP(t, svc, itemID)
		if retryCode != http.StatusOK {
			t.Fatalf("retry failed: code=%d out=%v", retryCode, retryOut)
		}
		waitUntil(t, 5*time.Second, "retry prompt delivered with readonly launcher and alternatives", func() bool {
			hub.mu.Lock()
			defer hub.mu.Unlock()
			for _, text := range hub.sentTexts {
				if strings.Contains(text, wantDetail) {
					return true
				}
			}
			return false
		})
	})
}
