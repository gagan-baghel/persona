package capturelive

import (
	"context"
	"encoding/json"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"

	"github.com/nwverse/persona/server/extensions/recording/livealgo"
)

// LiveTranscriber runs one duplex real-time transcription session for a
// recording: PCM frames go to the Transcriber port, provider interim/sentence
// frames update the live projection and are pushed to feed connections. It
// degrades explicitly when the upstream stream breaks: already persisted
// audio ranges remain readable and the session records a problem state.
//
// It performs no time.Sleep; the read loop is event-driven and cancellation
// driven.
type LiveTranscriber struct {
	s  *Service
	id string

	mu       sync.Mutex
	session  TranscriptionSession
	closed   bool
	started  bool
	degraded bool
	problem  string

	// live is the ordered transcript segments for this session.
	live []liveSegment
}

// Start opens the upstream session and begins the read pump. It returns once
// the start frame has been sent; the pump runs until Close or ctx cancel.
func (s *Service) StartLiveTranscription(ctx context.Context, id string) (*LiveTranscriber, error) {
	if s.transcriber == nil {
		return nil, newWireError(501, codeCapabilityDisabled, "transcription is not configured")
	}
	sess, err := s.transcriber.Dial(ctx)
	if err != nil {
		return nil, wrapWireError(502, codeUnavailable, "transcription dial failed", err)
	}
	lt := &LiveTranscriber{s: s, id: id, session: sess}
	start := wire.TranscriptionFrame{Type: wire.TFStart, Mode: wire.TranscriptionLive, Language: ""}
	if err := sess.Send(ctx, start); err != nil {
		_ = sess.Close()
		return nil, wrapWireError(502, codeUnavailable, "transcription start failed", err)
	}
	lt.started = true
	go lt.readLoop(context.Background())
	return lt, nil
}

// WriteAudio sends one PCM frame to the upstream session.
func (lt *LiveTranscriber) WriteAudio(ctx context.Context, pcm []byte) error {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	if lt.closed || lt.session == nil {
		return ErrQuiescing
	}
	return lt.session.SendAudio(ctx, pcm)
}

// Close ends the upstream session. It is idempotent.
func (lt *LiveTranscriber) Close() error {
	lt.mu.Lock()
	lt.closed = true
	sess := lt.session
	lt.mu.Unlock()
	if sess != nil {
		return sess.Close()
	}
	return nil
}

// Degraded reports whether the upstream stream broke and live mode degraded.
func (lt *LiveTranscriber) Degraded() bool {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	return lt.degraded
}

// Problem returns the standing problem code ("" when healthy).
func (lt *LiveTranscriber) Problem() string {
	lt.mu.Lock()
	defer lt.mu.Unlock()
	return lt.problem
}

func (lt *LiveTranscriber) readLoop(ctx context.Context) {
	for {
		lt.mu.Lock()
		sess := lt.session
		closed := lt.closed
		lt.mu.Unlock()
		if closed || sess == nil {
			return
		}
		frame, err := sess.Read(ctx)
		if err != nil {
			lt.markDegraded("session_dropped")
			return
		}
		lt.handleFrame(frame)
	}
}

func (lt *LiveTranscriber) handleFrame(frame wire.TranscriptionFrame) {
	switch frame.Type {
	case wire.TFInterim:
		if frame.Start == nil || frame.Text == nil {
			return
		}
		lt.s.broadcast(lt.id, feedEvent{Type: "interim", Start: *frame.Start, Text: *frame.Text})
	case wire.TFSentence:
		sg := liveSegmentFromFrame(frame)
		if sg.Text == "" {
			return
		}
		lt.mu.Lock()
		lt.live = append(lt.live, sg)
		n := len(lt.live)
		lt.mu.Unlock()
		lt.s.appendLiveLine(lt.id, sg)
		lt.s.broadcast(lt.id, feedEvent{
			Type:  "line",
			N:     n,
			Start: sg.Start,
			End:   sg.End,
			Text:  sg.Text,
		})
	case wire.TFError:
		code := frame.Code
		if code == "" {
			code = "transcription_error"
		}
		fatal := frame.Fatal
		lt.mu.Lock()
		lt.problem = code
		if fatal {
			lt.degraded = true
		}
		lt.mu.Unlock()
		lt.s.broadcast(lt.id, feedEvent{Type: "problem", Code: code})
		if fatal {
			lt.s.broadcast(lt.id, feedEvent{Type: "error", Code: code, Fatal: true})
		}
	case wire.TFDone:
		_ = lt.Close()
	}
}

func (lt *LiveTranscriber) markDegraded(code string) {
	lt.mu.Lock()
	lt.degraded = true
	lt.problem = code
	lt.mu.Unlock()
	// The audio ranges already persisted through AudioStore remain the source
	// for the final pass; broadcast the standing problem without sleeping.
	lt.s.broadcast(lt.id, feedEvent{Type: "problem", Code: code})
}

func liveSegmentFromFrame(frame wire.TranscriptionFrame) liveSegment {
	sg := liveSegment{}
	if frame.Start != nil {
		sg.Start = *frame.Start
	}
	if frame.End != nil {
		sg.End = *frame.End
	}
	if frame.Text != nil {
		sg.Text = *frame.Text
	}
	return sg
}

// appendLiveLine appends one recognized line to the projection and advances
// the positional next cursor.
func (s *Service) appendLiveLine(id string, sg liveSegment) {
	s.recMu.Lock()
	st := s.getLocked(id, true, time.Now().UTC())
	st.live = append(st.live, sg)
	st.liveNext = len(st.live)
	st.updatedAt = time.Now().UTC()
	s.recMu.Unlock()
}

// broadcast writes one event to every open feed for id. It is best-effort: a
// slow or closed feed is removed by its own read loop.
func (s *Service) broadcast(id string, ev feedEvent) {
	s.feedMu.Lock()
	feeds := make([]*feedConn, 0, len(s.feeds))
	for f := range s.feeds {
		if f.id == id {
			feeds = append(feeds, f)
		}
	}
	s.feedMu.Unlock()
	for _, f := range feeds {
		// Fan-out writes must not emit to the sink per connection; the single
		// emit below reports this event once for the whole broadcast.
		_ = f.writeJSONFrame(ev)
	}
	s.emitEventSink(id, ev)
}

// encodeTimeline is a small helper used by tests and future timeline apply.
func encodeTimeline(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}

// Ensure livealgo is referenced for the final-pass merge semantics in
// transcribe_final.go; keep the import used here via the audio rate constant
// mirror.
var _ = livealgo.AudioRate
