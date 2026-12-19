package integration_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type extStubHub struct {
	hello   assistant.Hello
	appCall func(ctx context.Context, p assistant.AppCall) (json.RawMessage, error)
}

func (h *extStubHub) Hello(context.Context) (assistant.Hello, error) { return h.hello, nil }
func (h *extStubHub) DeviceCall(context.Context, assistant.DeviceCall) (json.RawMessage, error) {
	return json.Marshal(struct {
		OK bool `json:"ok"`
	}{OK: true})
}
func (h *extStubHub) CredentialRevoked(context.Context, string) (bool, error) { return false, nil }
func (h *extStubHub) AppCall(ctx context.Context, p assistant.AppCall) (json.RawMessage, error) {
	if h.appCall != nil {
		return h.appCall(ctx, p)
	}
	return nil, errors.New("app call not mocked")
}
func (h *extStubHub) NotifyRequest(context.Context, assistant.NotifyRequest) (assistant.NotifyResult, error) {
	return assistant.NotifyResult{}, nil
}
func (h *extStubHub) Broadcast(context.Context, assistant.Broadcast) {}
func (h *extStubHub) Snapshot(context.Context, assistant.Snapshot) (assistant.SnapshotResult, error) {
	return assistant.SnapshotResult{}, nil
}
func (h *extStubHub) InboxChanged(context.Context, assistantwire.InboxChanged) {}
func (h *extStubHub) Tell(string, any) error                                   { return nil }

func TestExtensionInstructionsModeHTTPAndSelfCheckIntegration(t *testing.T) {
	st := &platformtest.MemStore{}
	sentinel := "EXT_BODY_SAMPLE_MARKER"
	largeBody := sentinel + "\n" + strings.Repeat("Detailed extension workflow instructions line.\n", 500) // ~23 KiB
	largeContent := "\n\n<!-- plugin big-suite -->\n" + largeBody + "\n"

	hub := &extStubHub{
		hello: assistant.Hello{
			Owner:     "owner",
			Locale:    "en",
			Assistant: assistantwire.Placement{MachineID: "m1"},
		},
		appCall: func(_ context.Context, p assistant.AppCall) (json.RawMessage, error) {
			if p.AppID == assistantwire.AppPlugins && p.Method == assistantwire.PluginsAssistant {
				return json.Marshal(struct {
					Instructions      string                                    `json:"instructions"`
					InstructionBlocks []assistantwire.ExtensionInstructionBlock `json:"instruction_blocks"`
				}{
					Instructions: largeContent,
					InstructionBlocks: []assistantwire.ExtensionInstructionBlock{
						{
							Extension:   "big-suite",
							DisplayName: "Big Suite",
							Summary:     "Manage large workflow tasks",
							Content:     largeContent,
							Body:        largeBody,
						},
					},
				})
			}
			return nil, errors.New("unexpected app call")
		},
	}

	svc := assistant.New(assistant.Options{
		Hub:   hub,
		Store: func() assistant.Store { return st },
		Logf:  func(string, ...any) {},
	})

	getMode := func() string {
		t.Helper()
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/assistant", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/assistant = %d: %s", w.Code, w.Body.String())
		}
		var out struct {
			ExtensionInstructionsMode string `json:"extension_instructions_mode"`
		}
		if err := json.Unmarshal(w.Body.Bytes(), &out); err != nil {
			t.Fatal(err)
		}
		return out.ExtensionInstructionsMode
	}

	putMode := func(val string) *httptest.ResponseRecorder {
		t.Helper()
		body, _ := json.Marshal(struct {
			ExtensionInstructionsMode string `json:"extension_instructions_mode"`
		}{ExtensionInstructionsMode: val})
		req := httptest.NewRequest("PUT", "/api/v1/assistant?manager=assistant", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, req)
		return w
	}

	readSelfCheck := func() (assistantwire.SelfCheckReport, string) {
		t.Helper()
		w := httptest.NewRecorder()
		svc.ServeHTTP(w, httptest.NewRequest("GET", "/api/v1/assistant/self-check?hours=24&lang=en", nil))
		if w.Code != http.StatusOK {
			t.Fatalf("GET /api/v1/assistant/self-check = %d: %s", w.Code, w.Body.String())
		}
		var rep assistantwire.SelfCheckReport
		if err := json.Unmarshal(w.Body.Bytes(), &rep); err != nil {
			t.Fatal(err)
		}
		return rep, w.Body.String()
	}

	// Default mode is inline.
	if got := getMode(); got != "inline" {
		t.Fatalf("default mode = %q, want inline", got)
	}

	// Self-check in inline mode reports full >19 KiB extension_instructions without leaking content or flipping Actionable().
	repInline, rawInline := readSelfCheck()
	if repInline.Actionable() {
		t.Fatalf("inline self-check must not be Actionable")
	}
	if strings.Contains(rawInline, sentinel) {
		t.Fatalf("self-check leaked extension body content")
	}
	if repInline.InstructionBloat == nil || len(repInline.InstructionBloat.Items) == 0 {
		t.Fatalf("expected extension_instructions item in InstructionBloat")
	}
	inlineItem := repInline.InstructionBloat.Items[0]
	if inlineItem.Kind != assistantwire.SelfCheckBloatExtensionInstructions || inlineItem.Severity != assistantwire.SelfCheckBloatCritical {
		t.Fatalf("unexpected inline bloat item: %+v", inlineItem)
	}

	// Reject invalid mode value.
	if w := putMode("invalid-mode"); w.Code != http.StatusBadRequest {
		t.Fatalf("PUT invalid mode = %d, want 400", w.Code)
	}

	// Opt into indexed mode.
	if w := putMode("indexed"); w.Code != http.StatusOK {
		t.Fatalf("PUT indexed = %d: %s", w.Code, w.Body.String())
	}
	if got := getMode(); got != "indexed" {
		t.Fatalf("mode after PUT indexed = %q, want indexed", got)
	}

	// Self-check in indexed mode drops extension_instructions from >19 KiB critical down to compact ok!
	repIndexed, rawIndexed := readSelfCheck()
	if repIndexed.Actionable() {
		t.Fatalf("indexed self-check must not be Actionable")
	}
	if strings.Contains(rawIndexed, sentinel) {
		t.Fatalf("indexed self-check leaked extension body content")
	}
	if repIndexed.InstructionBloat == nil || len(repIndexed.InstructionBloat.Items) == 0 {
		t.Fatalf("expected extension_instructions item in indexed InstructionBloat")
	}
	indexedItem := repIndexed.InstructionBloat.Items[0]
	if indexedItem.Kind != assistantwire.SelfCheckBloatExtensionInstructions || indexedItem.Severity != assistantwire.SelfCheckBloatOK {
		t.Fatalf("unexpected indexed bloat item: %+v", indexedItem)
	}
	if indexedItem.Bytes*6 >= inlineItem.Bytes {
		t.Fatalf("expected >=85%% reduction in self-check bytes: inline=%d indexed=%d", inlineItem.Bytes, indexedItem.Bytes)
	}

	// Revert to inline using empty string (normalized to inline).
	if w := putMode(""); w.Code != http.StatusOK {
		t.Fatalf("PUT empty mode = %d: %s", w.Code, w.Body.String())
	}
	if got := getMode(); got != "inline" {
		t.Fatalf("mode after PUT empty = %q, want inline", got)
	}
}
