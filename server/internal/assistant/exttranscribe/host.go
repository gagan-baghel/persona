// Package exttranscribe is the assistant's transcription for extensions (#8485, docs/extensions/extensions.md
// "Transcription for extensions"): an extension granted the transcription scope hands its own audio, a piece at a
// time, to the transcription the owner chose for meetings, on the contribution's replay mode, and gets the sentences
// back; and the job dial a meeting's passes and dictation use too. It moved out of the root package as one component
// (docs/server/architecture.md "The assistant root package"): it reaches the rest of the assistant only through its
// Host, and the root reaches it only through its exported names.
//
//persona:layer application
package exttranscribe

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
)

// Host is what the transcription takes from the rest of the assistant: the platform's base, and what it asks of the
// other parts in its own words (docs/server/architecture.md "The assistant root package"). The root's
// exttranscribe_wire.go implements it.
type Host interface {
	platform.Base

	// Jobs are the extensions' jobs running now, which the assistant holds across the component's uses.
	Jobs() *Jobs
	// Transcribers reaches the transcription contributions; nil when the assistant has none.
	Transcribers() Transcribers
	// TranscriptionTarget is the contribution a job dials now (the owner's choice for meetings), or why it may not
	// transcribe.
	TranscriptionTarget(ctx context.Context) (string, error)
}

// Component is the transcription for extensions. It holds no state of its own (its jobs are the Host's), so the root
// makes one on each use.
type Component struct {
	host Host
	// infoTimeout is how long a contribution's info may take to answer.
	infoTimeout time.Duration
}

// New is the transcription on h; infoTimeout bounds each ask of a contribution's info.
func New(h Host, infoTimeout time.Duration) *Component {
	return &Component{host: h, infoTimeout: infoTimeout}
}
