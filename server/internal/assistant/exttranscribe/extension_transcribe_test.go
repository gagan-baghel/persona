package exttranscribe

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/bus"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The transcription's own tests, which need no contribution: the calls' envelope and params, and the log's label. The
// root's tests run the jobs through a whole Service, on a fake contribution (extension_transcribe_test.go there).

// call is one of extension ext's transcription calls as the manager hands it over.
func call(t *testing.T, c *Component, ext, method string, params any) error {
	t.Helper()
	raw, _ := json.Marshal(params)
	env, _ := json.Marshal(assistantwire.ExtensionTranscription{Extension: ext, Method: method, Params: raw})
	_, ok, err := c.Request(context.Background(), assistantwire.MethodTranscriptionExtension, env)
	if !ok {
		t.Fatalf("%s: not answered", method)
	}
	return err
}

func TestExtensionTranscriptionRequestValidation(t *testing.T) {
	c := newFakeHost(t).transcription()
	for _, tc := range []struct {
		name, params, message string
	}{
		{"malformed envelope", `{"method":`, `: no extension`},
		{"missing extension", `{"method":"transcription.start"}`, `transcription.start: no extension`},
		{"invalid extension type", `{"extension":12,"method":"transcription.start"}`, `transcription.start: no extension`},
		{"unknown method", `{"extension":"example","method":"transcription.extension"}`, `transcription.extension: no such method`},
		{"unknown envelope field", `{"extension":"example","method":"transcription.audio","future":true,"params":{"data":"!"}}`,
			`transcription.audio: data is not base64`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out, handled, err := c.Request(context.Background(), assistantwire.MethodTranscriptionExtension, json.RawMessage(tc.params))
			var re *rpc.Error
			if !handled || out != nil || !errors.As(err, &re) || re.Code != bus.CodeInvalidParams || re.Message != tc.message {
				t.Fatalf("handled %t, reply %v, error %v, want %q", handled, out, err, tc.message)
			}
		})
	}
	for _, method := range []string{assistantwire.MethodTranscriptionStart, assistantwire.MethodTranscriptionAudio,
		assistantwire.MethodTranscriptionFinish, assistantwire.MethodTranscriptionCancel} {
		t.Run(method, func(t *testing.T) {
			err := call(t, c, "example", method, json.RawMessage(`{"unsupported":true}`))
			var re *rpc.Error
			if !errors.As(err, &re) || re.Code != bus.CodeInvalidParams || re.Message != method+`: json: unknown field "unsupported"` {
				t.Fatalf("unexpected validation error: %v", err)
			}
		})
	}
}

// A label is kept as one line, cut short.
func TestTranscriptionLabel(t *testing.T) {
	if transcriptionLabel("clip n-1\nsecond line") != "clip n-1" || transcriptionLabel(strings.Repeat("字", 50)) != strings.Repeat("字", 40)+"…" {
		t.Fatal("labels")
	}
}
