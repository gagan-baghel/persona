package assistant

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/assistant/exttranscribe"
	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/transcribejob"
)

// The transcription for extensions' side of the root package (internal/assistant/exttranscribe): the component and
// its Host, the types of the Service's two fields it uses, and the root's names for what bus.go, sockets.go (the
// dictation socket's Host) and recording_host.go call.

// The Service's extTr and trans keep their names and their types (service.go, extensions.go): the extensions' jobs
// running now, and the transcription contributions.
type (
	extTranscriptions = exttranscribe.Jobs
	transcribers      = exttranscribe.Transcribers
)

// extTranscribe is the Service's transcription for extensions (internal/assistant/exttranscribe). It holds no state
// (its jobs are the Service's extTr, which the Host hands over), so each use makes it on the Service, a Service a test
// builds as a literal too.
func (s *Service) extTranscribe() *exttranscribe.Component {
	return exttranscribe.New(extTranscribeHost{s, s}, transcriptionInfoTimeout)
}

// extTranscribeHost is the transcription's Host: the Service it forwards to, held in a field (platform_host.go says
// why).
type extTranscribeHost struct {
	platform.Base
	s *Service
}

var _ exttranscribe.Host = extTranscribeHost{}

func (h extTranscribeHost) Jobs() *exttranscribe.Jobs { return &h.s.extTr }

func (h extTranscribeHost) Transcribers() exttranscribe.Transcribers { return h.s.trans }

// TranscriptionTarget is transcriptionTarget's ref (meeting_transcription_settings.go), or why it may not transcribe.
func (h extTranscribeHost) TranscriptionTarget(ctx context.Context) (string, error) {
	ref, _, err := h.s.transcriptionTarget(ctx)
	return ref, err
}

// transcriptionRequest answers the manager's transcription.extension (bus.go); false for any other method.
func (s *Service) transcriptionRequest(ctx context.Context, method string, params json.RawMessage) (any, bool, error) {
	return s.extTranscribe().Request(ctx, method, params)
}

// dialJob opens a job of transcription contribution ref (the dictation socket through its Host in sockets.go, and the
// recording module through recording_host.go).
func (s *Service) dialJob(ctx context.Context, ref string) (*transcribejob.Conn, error) {
	return s.extTranscribe().DialJob(ctx, ref)
}
