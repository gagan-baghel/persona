package dictationsocket

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/transcribejob"
)

const dictationFrameLimit = 64 << 10
const dictationAudioLimit = 5 * 60 * 16000 * 2

// dictationStopWait is how long a stop waits for the job's last text (a var so tests can compress it). A service that
// transcribes whole utterances (an OpenAI-compatible Whisper server) sends the words spoken just before the stop only
// once the stop reaches it, one HTTP round trip later: a held mic let go mid-sentence lost them at 3 s. A client that
// wants its answer sooner keeps its own, shorter wait (the web's), and a client that falls back to on-device words
// (the iPhone's) loses nothing by waiting.
var dictationStopWait = 8 * time.Second

type dictationMessage struct {
	Type string `json:"type"`
	Lang string `json:"lang,omitempty"`
	Text string `json:"text,omitempty"`
	Code string `json:"code,omitempty"`
}

func dictationCode(code string) string {
	switch code {
	case extwire.TENoUpstream, extwire.TEUpstreamForbidden, extwire.TEUpstreamUnavailable, extwire.TEUpstreamFailed, extwire.TEUpstreamBusy, extwire.TEBadFrame:
		return code
	}
	return extwire.TEUpstreamFailed
}
func dictationWrite(ctx context.Context, c *websocket.Conn, msg dictationMessage) error {
	raw, err := json.Marshal(msg)
	if err != nil {
		return err
	}
	return c.Write(ctx, websocket.MessageText, raw)
}

// Serve serves assistantwire.DictationSocket: one dictation session, from its start frame to its last text.
func (s *Component) Serve(w http.ResponseWriter, r *http.Request) {
	if !requestrole.Full(r) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	for {
		n := s.dictationSessions.Load()
		if n >= 2 {
			http.Error(w, "busy", http.StatusTooManyRequests)
			return
		}
		if s.dictationSessions.CompareAndSwap(n, n+1) {
			break
		}
	}
	defer s.dictationSessions.Add(-1)
	c, err := websocket.Accept(w, r, &websocket.AcceptOptions{InsecureSkipVerify: true})
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(dictationFrameLimit)
	ctx, cancel := context.WithTimeout(r.Context(), 5*time.Minute)
	defer cancel()
	firstCtx, firstCancel := context.WithTimeout(ctx, 5*time.Second)
	typ, raw, err := c.Read(firstCtx)
	firstCancel()
	var start dictationMessage
	if err != nil || typ != websocket.MessageText || json.Unmarshal(raw, &start) != nil || start.Type != "start" {
		return
	}
	// Keep observing disconnects and cancellation while the upstream is starting.
	type incoming struct {
		typ websocket.MessageType
		raw []byte
	}
	frames := make(chan incoming, 16)
	go func() {
		for {
			typ, raw, err := c.Read(ctx)
			if err != nil {
				cancel()
				return
			}
			var msg dictationMessage
			if typ == websocket.MessageText && json.Unmarshal(raw, &msg) == nil && msg.Type == "cancel" {
				cancel()
				return
			}
			select {
			case frames <- incoming{typ: typ, raw: raw}:
			case <-ctx.Done():
				return
			default:
				// A stalled upstream cannot hold an unbounded queue of microphone audio.
				cancel()
				return
			}
		}
	}()
	fail := func(code string) {
		_ = dictationWrite(ctx, c, dictationMessage{Type: "error", Code: dictationCode(code)})
	}
	ref, err := s.host.DictationTarget(ctx)
	if err != nil {
		fail(extwire.TEUpstreamUnavailable)
		return
	}
	readyCtx, readyCancel := context.WithTimeout(ctx, 10*time.Second)
	jc, err := s.host.DialJob(readyCtx, ref)
	if err != nil {
		readyCancel()
		fail(extwire.TEUpstreamUnavailable)
		return
	}
	defer func() { cancel(); jc.Close() }()
	err = jc.Send(readyCtx, extwire.TranscriptionFrame{Type: extwire.TFStart, Mode: extwire.TranscriptionLive, Language: start.Lang, Glossary: s.host.MeetingGlossary(ctx)})
	if err == nil {
		_, err = jc.AwaitReady(readyCtx)
	}
	readyCancel()
	if err != nil {
		var jobErr *transcribejob.Error
		if errors.As(err, &jobErr) {
			fail(jobErr.Code)
		} else {
			fail(extwire.TEUpstreamUnavailable)
		}
		return
	}
	if dictationWrite(ctx, c, dictationMessage{Type: "ready"}) != nil {
		return
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		for {
			f, err := jc.Read(ctx)
			if err != nil {
				if ctx.Err() == nil {
					fail(extwire.TEUpstreamFailed)
				}
				return
			}
			switch f.Type {
			case extwire.TFInterim, extwire.TFSentence:
				if f.Text != nil && dictationWrite(ctx, c, dictationMessage{Type: f.Type, Text: *f.Text}) != nil {
					return
				}
			case extwire.TFError:
				if f.Fatal {
					fail(f.Code)
					return
				}
			case extwire.TFDone:
				_ = dictationWrite(ctx, c, dictationMessage{Type: "done"})
				_ = c.Close(websocket.StatusNormalClosure, "")
				return
			}
		}
	}()
	// A completed job also interrupts the client's reader.
	go func() {
		select {
		case <-done:
			cancel()
		case <-ctx.Done():
		}
	}()
	total := 0
	for {
		var frame incoming
		select {
		case frame = <-frames:
		case <-ctx.Done():
			return
		}
		typ, raw = frame.typ, frame.raw
		if typ == websocket.MessageBinary {
			total += len(raw)
			if len(raw) > dictationFrameLimit || total > dictationAudioLimit || len(raw)%2 != 0 {
				return
			}
			if jc.SendAudio(ctx, raw) != nil {
				return
			}
			continue
		}
		var msg dictationMessage
		if typ != websocket.MessageText || json.Unmarshal(raw, &msg) != nil {
			return
		}
		switch msg.Type {
		case "cancel":
			return
		case "stop":
			stopCtx, stopCancel := context.WithTimeout(ctx, dictationStopWait)
			defer stopCancel()
			if jc.Send(stopCtx, extwire.TranscriptionFrame{Type: extwire.TFEnd}) != nil {
				return
			}
			select {
			case <-done:
			case <-stopCtx.Done():
			}
			return
		default:
			return
		}
	}
}
