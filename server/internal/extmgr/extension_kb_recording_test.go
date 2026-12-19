package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extension/host"
	"github.com/nwverse/persona/server/internal/rpc"
)

// The recording enhancement methods are denied without their exact named scope, including to kb.read, kb.write and a
// legacy full-hub grant, and each scope opens only its own method.
func TestExtensionKBRecordingEnhancementScopes(t *testing.T) {
	h := newTestManager(t)
	a := withAssistant(h)
	const recordingID = "55555555-5555-4555-8555-555555555555"

	a.on(assistantwire.MethodKBExtensionPutSpeakerTurns, func(raw json.RawMessage) (any, error) {
		var env assistantwire.KBExtensionUpdate
		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, err
		}
		return assistantwire.KBPutSpeakerTurnsResult{ID: recordingID, Changed: true}, nil
	})
	a.on(assistantwire.MethodKBReadRecordingAudio, func(raw json.RawMessage) (any, error) {
		return assistantwire.KBReadRecordingAudioResult{ID: recordingID, Format: "pcm_s16le", SampleRate: 16000,
			Channels: 1, Held: [][2]float64{{0, 1}}}, nil
	})
	a.on(assistantwire.MethodKBExtensionAckRecordingAudio, func(raw json.RawMessage) (any, error) {
		return assistantwire.KBAckRecordingAudioResult{ID: recordingID}, nil
	})
	a.on(assistantwire.MethodKBExtensionRegenerateRecap, func(raw json.RawMessage) (any, error) {
		return assistantwire.KBRegenerateRecapResult{ID: recordingID, State: "pending"}, nil
	})

	speaker := kbExtensionSpec(t, h, "example-speaker", extension.Permissions{Hub: []string{extension.ScopeKBPutSpeakerTurns}})
	audio := kbExtensionSpec(t, h, "example-audio", extension.Permissions{Hub: []string{extension.ScopeKBReadRecordingAudio}})
	ack := kbExtensionSpec(t, h, "example-ack", extension.Permissions{Hub: []string{extension.ScopeKBAckRecordingAudio}})
	recap := kbExtensionSpec(t, h, "example-recap", extension.Permissions{Hub: []string{extension.ScopeKBRegenerateRecap}})
	read := kbExtensionSpec(t, h, "example-kb-read", extension.Permissions{Hub: []string{extension.ScopeKBRead}})
	write := kbExtensionSpec(t, h, "example-kb-write", extension.Permissions{Hub: []string{extension.ScopeKBWrite}})
	full := kbExtensionSpec(t, h, "example-legacy-full", extension.Permissions{HubAPI: true})

	call := func(spec host.Spec, method, params string) (string, error) {
		out, err := spec.Handle(context.Background(), method, json.RawMessage(params))
		if err != nil {
			return "", err
		}
		raw, err := json.Marshal(out)
		return string(raw), err
	}
	denied := func(spec host.Spec, method, scope string) {
		t.Helper()
		_, err := call(spec, method, `{}`)
		var re *rpc.Error
		if !errors.As(err, &re) || re.Code != extension.CodePermissionDenied || !strings.Contains(string(re.Data), scope) {
			t.Fatalf("%s without %s: %v", method, scope, err)
		}
	}

	methodScopes := map[string]string{
		assistantwire.MethodKBPutSpeakerTurns:    extension.ScopeKBPutSpeakerTurns,
		assistantwire.MethodKBReadRecordingAudio: extension.ScopeKBReadRecordingAudio,
		assistantwire.MethodKBAckRecordingAudio:  extension.ScopeKBAckRecordingAudio,
		assistantwire.MethodKBRegenerateRecap:    extension.ScopeKBRegenerateRecap,
	}
	for method, scope := range methodScopes {
		for _, spec := range []struct {
			name string
			spec host.Spec
		}{{"kb.read", read}, {"kb.write", write}, {"legacy full", full}} {
			denied(spec.spec, method, scope)
		}
	}
	denied(audio, assistantwire.MethodKBAckRecordingAudio, extension.ScopeKBAckRecordingAudio)
	denied(ack, assistantwire.MethodKBReadRecordingAudio, extension.ScopeKBReadRecordingAudio)
	denied(audio, assistantwire.MethodKBPutSpeakerTurns, extension.ScopeKBPutSpeakerTurns)
	denied(audio, assistantwire.MethodKBRegenerateRecap, extension.ScopeKBRegenerateRecap)
	denied(speaker, assistantwire.MethodKBReadRecordingAudio, extension.ScopeKBReadRecordingAudio)
	denied(recap, assistantwire.MethodKBReadRecordingAudio, extension.ScopeKBReadRecordingAudio)

	params := `{"id":"` + recordingID + `"}`
	if out, err := call(speaker, assistantwire.MethodKBPutSpeakerTurns, params); err != nil || !strings.Contains(out, `"changed":true`) {
		t.Fatalf("granted speaker import: %s %v", out, err)
	}
	if out, err := call(audio, assistantwire.MethodKBReadRecordingAudio, params); err != nil || !strings.Contains(out, `"sample_rate":16000`) {
		t.Fatalf("granted audio read: %s %v", out, err)
	}
	if _, err := call(ack, assistantwire.MethodKBAckRecordingAudio, params); err != nil {
		t.Fatal(err)
	}
	if got := a.got(assistantwire.MethodKBExtensionAckRecordingAudio); len(got) != 1 || !strings.Contains(string(got[0]), `"extension":"example-ack"`) {
		t.Fatalf("unattributed acknowledgement: %s", got)
	}
	if out, err := call(recap, assistantwire.MethodKBRegenerateRecap, params); err != nil || !strings.Contains(out, `"state":"pending"`) {
		t.Fatalf("granted recap regeneration: %s %v", out, err)
	}

	if got := a.got(assistantwire.MethodKBExtensionPutSpeakerTurns); len(got) != 1 ||
		!strings.Contains(string(got[0]), `"extension":"example-speaker"`) {
		t.Fatalf("speaker call was not attributed: %s", got)
	}
	if got := a.got(assistantwire.MethodKBExtensionRegenerateRecap); len(got) != 1 ||
		!strings.Contains(string(got[0]), `"extension":"example-recap"`) {
		t.Fatalf("recap call was not attributed: %s", got)
	}
	if got := a.got(assistantwire.MethodKBReadRecordingAudio); len(got) != 1 {
		t.Fatalf("audio did not reach the assistant as a read: %d calls", len(got))
	}

	// The enveloped manager methods stay off the public allowlist even for a legacy full grant.
	for _, method := range []string{assistantwire.MethodKBExtensionPutSpeakerTurns, assistantwire.MethodKBExtensionAckRecordingAudio, assistantwire.MethodKBExtensionRegenerateRecap} {
		if _, err := call(full, method, `{}`); err == nil || !strings.Contains(err.Error(), "unknown method") {
			t.Fatalf("%s must not be public: %v", method, err)
		}
	}

	for _, scope := range []string{extension.ScopeKBPutSpeakerTurns, extension.ScopeKBReadRecordingAudio, extension.ScopeKBAckRecordingAudio, extension.ScopeKBRegenerateRecap} {
		if extension.InEveryScope(scope) {
			t.Fatalf("%s must require a name in every-scope grants", scope)
		}
	}
}
