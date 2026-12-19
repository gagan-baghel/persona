package exttranscribe

import (
	"context"

	"github.com/nwverse/persona/server/internal/transcribejob"
)

// DialJob opens a job of transcription contribution ref (internal/transcribejob): a meeting's live and final passes
// (the recording module, through its host) and an extension's own audio (extension_transcribe.go).
func (c *Component) DialJob(ctx context.Context, ref string) (*transcribejob.Conn, error) {
	trans := c.host.Transcribers()
	if trans == nil {
		return nil, transcribejob.ErrNoTranscribers
	}
	conn, done, err := trans.TranscriptionDial(ctx, ref)
	if err != nil {
		return nil, err
	}
	return transcribejob.New(conn, done), nil
}
