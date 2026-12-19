package conformance_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

func TestDayAudioSDK(t *testing.T) {
	const id = "55555555-5555-4555-8555-555555555555"
	for _, scope := range []string{"kb.read_recording_audio", "kb.ack_recording_audio"} {
		t.Run(scope, func(t *testing.T) {
			manifest := []byte(`{"manifest_version":1,"id":"example","name":"Example","version":"1.0.0","permissions":{"hub":["` + scope + `"]}}`)
			ready := make(chan *ext.Hub, 1)
			program := ext.Program{ID: "example", Version: "1.0.0", Init: func(_ context.Context, _ *ext.Init, h *ext.Hub) (map[string]any, error) {
				ready <- h
				return nil, nil
			}}
			host := exttest.Start(t, manifest, exttest.Serve(t, program))
			host.Answer("kb.ack_recording_audio", func(raw json.RawMessage) (any, error) {
				var p wire.KBAckRecordingAudioParams
				if err := json.Unmarshal(raw, &p); err != nil {
					return nil, err
				}
				if p.ID != id || len(p.Held) != 1 || len(p.Held[0]) != 2 || p.Held[0][0] != 86399 || p.Held[0][1] != 86400 {
					return nil, errors.New("unexpected snapshot")
				}
				return wire.KBAckRecordingAudioResult{ID: p.ID}, nil
			})
			hub := <-ready
			got, err := hub.KBAckRecordingAudio(context.Background(), wire.KBAckRecordingAudioParams{ID: id, Held: [][]float64{{86399, 86400}}})
			if scope == "kb.read_recording_audio" {
				var denied *ext.Error
				if !errors.As(err, &denied) || denied.Code != wire.ErrorCodePermissionDenied {
					t.Fatalf("read grant: %v", err)
				}
			} else if err != nil || got.ID != id {
				t.Fatalf("acknowledgement: %+v %v", got, err)
			}
		})
	}
}
