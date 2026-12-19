package recordingwire

import (
	"context"
	"time"
)

// Hooks are the provider and callbacks the host installs when it opens a writable knowledge base.
type Hooks struct {
	Provider         Provider
	MeetingChanged   func(id string, parts []string)
	DayRecordingName func(day string) string
}

// OtherDayRecaps reads the other parts of a day's recap when a push is due.
type OtherDayRecaps func(day string, except ID) []DayRecap

// Provider is the write side of recordings as the knowledge base reaches it (docs/plans/plan-kb-recording-port.md,
// section 3.1): the background rounds and the audio writers' two touch points with retention and delete. It is the
// recording module's; the knowledge base holds NoProvider when the module is left out of the build or switched off.
// Reading never goes through it: listing, opening and searching what is stored are the knowledge base's own, module
// or not (docs/architecture/core-and-modules.md "A module that is off keeps what the user has").
type Provider interface {
	// The minutes, day-recap and title rounds, each at most max recordings a call, returning how many it wrote.
	WriteMinutes(ctx context.Context, max int) int
	WriteDayRecaps(ctx context.Context, max int) int
	TitleRecordings(ctx context.Context, max int) int
	// AfterPrune is the module's part of the retention round, after the knowledge base's own: the sweep of hub
	// transcripts (it mends what a crash left of one, makes minutes again after a final pass, drops audio).
	AfterPrune(now time.Time)
	// AudioDropped notes that recording id's audio directory is being removed, why; the caller holds the store's
	// recording files lock for writing. AudioClosed closes the audio file id has open for writing; the caller holds no
	// lock of the store.
	AudioDropped(id ID, why error)
	AudioClosed(id ID)
	WritersInCore
}

// WritersInCore is the part of Provider whose code is the knowledge base's own (kb.RecordingWriters): the summary
// round, which is the knowledge base's summarise, tag and link-to-projects of any entry applied to a recording. It
// stays there (docs/plans/plan-kb-recording-port.md, "PR 5 has landed"); the module's provider carries it, so that it
// runs only with the module.
type WritersInCore interface {
	// The summary round, at most max recordings a call, returning how many it wrote.
	SummarizeRecordings(ctx context.Context, max int) int
}

// AudioStagingMeta is the optional upload state of an active day-audio staging window. Until is zero for a meeting
// recording or when no active day window exists; the other fields are then omitted by the RPC layer.
type AudioStagingMeta struct {
	UploadComplete bool
	SealedAt       time.Time
	Until          time.Time
}

// EnhancementProvider is the optional write/read side behind the explicitly scoped extension RPCs. *writers.Writers
// implements it; NoProvider and other module-off providers do not, so the assistant answers recording_unavailable
// instead of silently doing nothing. The methods take an already validated recording id and own all path handling.
type EnhancementProvider interface {
	// ImportSpeakerTurns imports one raw timeline under the existing idempotency and recording-kind rules.
	ImportSpeakerTurns(rawID string, req SpeakerTurnsImportRequest, now time.Time) (changed bool, err error)
	// AudioHeld lists the audio spans currently stored for rawID.
	AudioHeld(rawID string) ([][2]float64, error)
	// AudioStaging reports the day-only completion state and deadline while its staging window is active.
	AudioStaging(rawID string) (AudioStagingMeta, error)
	// AudioRead reads at most len(p) bytes of contiguous held PCM from fromSeconds.
	AudioRead(rawID string, fromSeconds float64, p []byte) (int, error)
	// AckRecordingAudio closes a day recording only if the consumer saw every held span.
	AckRecordingAudio(rawID string, held [][2]float64) error
	// AskMinutes asks the existing asynchronous minutes/day-recap round to regenerate the recording's text.
	AskMinutes(rawID string) error
	// AskMinutesSilent asks for the same regeneration, without arming a new historical/next-day push when silent.
	AskMinutesSilent(rawID string, silent bool) error
}

// NoProvider is the Provider of a knowledge base without the recording module: every round writes nothing and
// answers 0 (no model call, no file touched), and there is no audio writer to tell.
type NoProvider struct{}

func (NoProvider) WriteMinutes(context.Context, int) int        { return 0 }
func (NoProvider) TitleRecordings(context.Context, int) int     { return 0 }
func (NoProvider) WriteDayRecaps(context.Context, int) int      { return 0 }
func (NoProvider) SummarizeRecordings(context.Context, int) int { return 0 }
func (NoProvider) AfterPrune(time.Time)                         {}
func (NoProvider) AudioDropped(ID, error)                       {}
func (NoProvider) AudioClosed(ID)                               {}
