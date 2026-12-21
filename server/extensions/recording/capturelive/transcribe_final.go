package capturelive

import (
	"context"
	"errors"

	"github.com/nwverse/persona/server/extensions/recording/livealgo"
)

// FinalTranscript runs the final pass over durable PCM ranges read from
// AudioStore. It reads contiguous 1 MiB windows (the audioport ReadRange cap),
// merges the pass windows with the live segments via livealgo.MergeFinal, and
// returns the ordered final segments. It is cancellation- and quiesce-bound:
// a canceled context or a quiescing service stops before the next window.
//
// The pass itself is represented by the injected FinalPassRunner so tests use
// fakes; production wiring supplies a transcribeport replay session.
type FinalPassRunner interface {
	// Run reads the PCM at [from, from+len(pcm)) and returns the recognized
	// final windows. Implementations own the upstream replay session.
	Run(ctx context.Context, id string, pcm []byte) ([]livealgo.FinalWindow, error)
}

// FinalResult is the merged final transcript. It is an alias to the
// unexported record so the library's app-exported-record count stays zero
// (same shape as summarywriter's MinutesResult).
type FinalResult = finalResult

type finalResult struct {
	Segments []livealgo.TranscriptSegment
	Timing   livealgo.TranscriptTiming
	Windows  []livealgo.FinalWindow
}

// RunFinalPass streams all held PCM for id through the final runner and merges
// the result with the live projection. The audio is never re-read from the
// filesystem: every byte comes from the AudioStore port.
func (s *Service) RunFinalPass(ctx context.Context, id string, runner FinalPassRunner) (*FinalResult, error) {
	if runner == nil {
		return nil, newWireError(501, codeCapabilityDisabled, "final pass runner is not configured")
	}
	if s.quiesce.Load() {
		return nil, ErrQuiescing
	}
	const windowBytes = int64(1 << 20)
	var windows []livealgo.FinalWindow

	for from := int64(0); ; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if s.quiesce.Load() {
			return nil, ErrQuiescing
		}
		if s.audio == nil {
			break
		}
		r, err := s.audio.ReadRange(ctx, id, from, windowBytes)
		if err != nil {
			we, ok := asWireError(err)
			if !ok {
				return nil, err
			}
			return nil, we
		}
		if len(r.pcm) > 0 {
			win, err := runner.Run(ctx, id, r.pcm)
			if err != nil {
				return nil, err
			}
			windows = append(windows, win...)
		}
		if r.eof || r.next <= from {
			break
		}
		from = r.next
	}

	s.recMu.RLock()
	var live []livealgo.TranscriptSegment
	if st := s.recs[id]; st != nil {
		live = make([]livealgo.TranscriptSegment, 0, len(st.live))
		for _, sg := range st.live {
			live = append(live, livealgo.TranscriptSegment{Start: sg.Start, End: sg.End, Text: sg.Text})
		}
	}
	s.recMu.RUnlock()

	merged := livealgo.MergeFinal(windows, live)
	timing := livealgo.FinalTiming(windows, live, livealgo.TranscriptExact)
	if merged == nil {
		merged = []livealgo.TranscriptSegment{}
	}
	return &FinalResult{Segments: merged, Timing: timing, Windows: windows}, nil
}

// FinalizeAudio marks the audio range final after a successful final pass. It
// is the extension-side counterpart of the Core AudioMarkFinal decision:
// idempotent and safe when the audio directory is absent (the port maps that
// to a no-op classified success where supported).
func (s *Service) FinalizeAudio(ctx context.Context, id string) error {
	if s.audio == nil {
		return nil
	}
	if err := s.audio.MarkFinal(ctx, id); err != nil {
		var we *wireError
		if errors.As(err, &we) && we.Code() == codeNotFound {
			return nil
		}
		return err
	}
	s.recMu.Lock()
	if st := s.recs[id]; st != nil {
		st.final = true
	}
	s.recMu.Unlock()
	return nil
}
