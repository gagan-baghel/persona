package extmgr

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
)

func TestVolcMeetingTranscriptionChoiceBusWire(t *testing.T) {
	program := needsVolcModule(t)
	h := newTestManager(t)
	ctx := withPrincipal(t.Context(), principal{Role: roleFull})
	registry := extension.NewRegistry(t.TempDir(), newExtensionStore(), nil, 0)
	if err := h.addStandardBuiltin(registry, program); err != nil {
		t.Fatal(err)
	}
	if err := registry.SetEnabled(ctx, volcSpeechID, true, "owner"); err != nil {
		t.Fatal(err)
	}
	provider := registry.SnapshotExact(volcSpeechID)
	h.extensions = &extensions{reg: registry, h: h}

	const (
		device = `{"extension":"","default":"device"}`
		hub    = `{"extension":"volc/volc","default":"hub"}`
	)
	calls := []struct{ params, reply string }{
		{`{}`, device},
		{`{"set":true,"use":true,"extension":"volc/volc"}`, hub},
		{`{}`, hub},
		{`{"set":true,"extension":"volc/volc"}`, device},
		{`{}`, device},
	}
	h.opts.Assistant = func(_ context.Context, method string, params json.RawMessage) (json.RawMessage, error) {
		if len(calls) == 0 {
			t.Fatalf("unexpected assistant call: %s %s", method, params)
		}
		want := calls[0]
		calls = calls[1:]
		if method != "meeting.transcription_choice" || string(params) != want.params {
			t.Fatalf("assistant call = %s %s, want meeting.transcription_choice %s", method, params, want.params)
		}
		return json.RawMessage(want.reply), nil
	}

	for _, want := range []bool{true, false} {
		if on, err := h.extensions.meetingTranscription(ctx, provider, &want); err != nil || on != want {
			t.Fatalf("save %v: on = %v, error = %v", want, on, err)
		}
	}
	if on, err := h.extensions.meetingTranscription(ctx, provider, nil); on || err != nil {
		t.Fatalf("after turning off: on = %v, error = %v", on, err)
	}
	if len(calls) != 0 {
		t.Fatalf("missing assistant calls: %+v", calls)
	}
}
