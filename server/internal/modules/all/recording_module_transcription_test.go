//go:build !persona_without_recording && !persona_core_only

package all

import (
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/recordingwire"
	"github.com/nwverse/persona/server/internal/transcribejob"
)

type replayLine struct {
	start, end float64
	text       string
}
type replayWindow struct {
	from, to float64
	kept     bool
	lines    []replayLine
}
type transcriptionScript struct {
	features        []string
	windows         []replayWindow
	voices          map[string]string
	refuse          string
	failAt          float64
	endGate         chan struct{}
	stalled, closed chan struct{} // omit replay acks, signal the send limit and connection close
}

// A scripted transcription contribution. Each replay connection gets the
// next attempt's windows. The recording layer owns retries and speaker IDs.
type recordingReplay struct {
	srv     *httptest.Server
	done    <-chan struct{}
	mu      sync.Mutex
	info    []string
	live    transcriptionScript
	replays []transcriptionScript
	asked   []bool
	ended   chan struct{}
}

func (m *recordingModule) TranscriptionTarget(context.Context) (string, string, error) {
	return "test/transcribe", "test/transcribe", nil
}

func (m *recordingModule) TranscriptionInfo(context.Context, string) (extwire.TranscriptionInfo, error) {
	return extwire.TranscriptionInfo{Protocol: extwire.TranscriptionProtocol, Features: m.tr.info}, nil
}

func (m *recordingModule) DialJob(ctx context.Context, _ string) (*transcribejob.Conn, error) {
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(m.tr.srv.URL, "http"), nil)
	if err != nil {
		return nil, err
	}
	return transcribejob.New(c, nil), nil
}

func (f *recordingReplay) serve(w http.ResponseWriter, r *http.Request) {
	c, err := websocket.Accept(w, r, nil)
	if err != nil {
		return
	}
	defer c.CloseNow()
	c.SetReadLimit(1 << 20)
	ctx := r.Context()
	var start extwire.TranscriptionFrame
	if wsjson.Read(ctx, c, &start) != nil || start.Type != extwire.TFStart {
		return
	}
	send := func(fr extwire.TranscriptionFrame) { _ = wsjson.Write(ctx, c, fr) }
	script := f.live
	replay := start.Mode == extwire.TranscriptionReplay
	if replay {
		f.mu.Lock()
		index := len(f.asked)
		f.asked = append(f.asked, start.Speakers)
		f.mu.Unlock()
		if index >= len(f.replays) {
			return
		}
		script = f.replays[index]
		if script.closed != nil {
			defer close(script.closed)
		}
	}
	if script.refuse != "" {
		send(extwire.TranscriptionFrame{Type: extwire.TFError, Code: script.refuse, Fatal: true})
		return
	}
	send(extwire.TranscriptionFrame{Type: extwire.TFReady, Features: script.features})
	at := *start.At
	for {
		typ, raw, err := c.Read(ctx)
		if err != nil {
			return
		}
		var frame extwire.TranscriptionFrame
		if typ == websocket.MessageBinary {
			at += float64(len(raw)/2) / recordingwire.AudioRate
			if script.failAt > 0 && at >= script.failAt {
				send(extwire.TranscriptionFrame{Type: extwire.TFError, Code: extwire.TEUpstreamFailed, Fatal: true})
				return
			}
			if script.closed != nil {
				if at > 1 && script.stalled != nil {
					close(script.stalled)
					script.stalled = nil
				}
				continue
			}
			send(extwire.TranscriptionFrame{Type: extwire.TFAck, At: &at})
		} else {
			if json.Unmarshal(raw, &frame) != nil {
				return
			}
			if frame.Type == extwire.TFSeek {
				at = *frame.At
			}
		}
		for len(script.windows) > 0 && (script.windows[0].to <= at || frame.Type == extwire.TFEnd) {
			win := script.windows[0]
			script.windows = script.windows[1:]
			for _, l := range win.lines {
				send(extwire.TranscriptionFrame{Type: extwire.TFSentence, Start: &l.start, End: &l.end, Text: &l.text, Speaker: script.voices[l.text]})
			}
			if replay {
				send(extwire.TranscriptionFrame{Type: extwire.TFWindow, From: &win.from, To: &win.to, Kept: win.kept})
			}
		}
		switch frame.Type {
		case extwire.TFFlush:
			send(extwire.TranscriptionFrame{Type: extwire.TFFlushed, At: &at})
		case extwire.TFEnd:
			if script.endGate != nil {
				close(f.ended)
				select {
				case <-script.endGate:
				case <-f.done:
					return
				}
			}
			send(extwire.TranscriptionFrame{Type: extwire.TFDone})
			return
		}
	}
}

func newRecordingHub(t *testing.T) *recordingModule {
	h := newRecordingModule(t)
	h.tr = &recordingReplay{done: t.Context().Done(), info: replaySpeakerFeatures, live: transcriptionScript{features: replayExactFeatures}, ended: make(chan struct{})}
	h.tr.srv = httptest.NewServer(http.HandlerFunc(h.tr.serve))
	t.Cleanup(h.tr.srv.Close)
	return h
}

func (h *recordingModule) hubUpload(id string, rev int, fields map[string]any) {
	h.t.Helper()
	body := map[string]any{"transcription": "hub", "attendance": "listener"}
	maps.Copy(body, fields)
	h.upload(id, rev, body)
}

func (h *recordingModule) phone(id string) (*websocket.Conn, map[string]any) {
	h.t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/recordings/{id}/audio", h.layer.AudioSocket)
	srv := httptest.NewServer(mux)
	h.t.Cleanup(srv.Close)
	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/recordings/"+id+"/audio", nil)
	if err != nil {
		h.t.Fatal(err)
	}
	h.t.Cleanup(func() { c.CloseNow() })
	if err := wsjson.Write(ctx, c, map[string]any{"type": "start", "at": 0}); err != nil {
		h.t.Fatal(err)
	}
	var ready map[string]any
	if err := wsjson.Read(ctx, c, &ready); err != nil || ready["type"] != "ready" {
		h.t.Fatalf("ready: %v %v", ready, err)
	}
	return c, ready
}

// Upload two spans of live audio, with a gap from second 2 to second 4.
func (h *recordingModule) meetingAudio(exact bool) {
	h.t.Helper()
	features := replayExactFeatures
	if !exact {
		features = []string{extwire.TranscriptionLive, extwire.TranscriptionReplay, extwire.TranscriptionInterim}
	}
	h.tr.live = transcriptionScript{features: features, windows: []replayWindow{
		{0, 2, false, []replayLine{{0.5, 1.5, "Live one."}}}, {4, 6, false, []replayLine{{4.2, 5, "Live two."}}},
	}}
	h.hubUpload(moduleMeetingID, 1, nil)
	c, _ := h.phone(moduleMeetingID)
	ctx, cancel := context.WithTimeout(h.ctx, 5*time.Second)
	defer cancel()
	for _, frame := range []map[string]any{{"type": "seek", "at": 4}, {"type": "end", "at": 6}} {
		if err := c.Write(ctx, websocket.MessageBinary, make([]byte, 4*recordingwire.AudioRate)); err != nil {
			h.t.Fatal(err)
		}
		if err := wsjson.Write(ctx, c, frame); err != nil {
			h.t.Fatal(err)
		}
	}
	waitPhoneClosed(h.t, ctx, c)
	waitForRecording(h.t, "live sentences", func() bool { return len(h.hubTexts(moduleMeetingID)) == 2 })
	h.hubUpload(moduleMeetingID, 2, map[string]any{"complete": true, "duration": 6, "ended_at": time.Now().UTC(), "segments": recordingPhoneSegments()})
}

func recordingPhoneSegments() []map[string]any {
	return []map[string]any{
		{"start": 0.4, "end": 1.6, "text": "Phone one."}, {"start": 2.1, "end": 2.9, "text": "Phone in the gap."},
	}
}

func (h *recordingModule) startPasses(scripts ...transcriptionScript) {
	h.tr.replays = scripts
	ctx, cancel := context.WithCancel(h.ctx)
	done := make(chan struct{})
	go func() { defer close(done); h.layer.FinalPasses(ctx) }()
	h.t.Cleanup(func() { cancel(); <-done })
}

func (h *recordingModule) waitFinal() {
	h.t.Helper()
	waitForRecording(h.t, "final", func() bool {
		out := h.do("GET", meetingLivePath(moduleMeetingID)+"?parts=transcription", "", nil, http.StatusOK)
		return out["transcription"].(map[string]any)["state"] == "final"
	})
}

func (h *recordingModule) asked() []bool {
	h.tr.mu.Lock()
	defer h.tr.mu.Unlock()
	return slices.Clone(h.tr.asked)
}

func (h *recordingModule) hubTexts(id string) []string {
	h.t.Helper()
	ht, err := h.engine().HubTranscript(id)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, sg := range ht.Segments {
		out = append(out, sg.Text)
	}
	return out
}

// hubEcho are the echo marks of recording id's hub transcript, in its order.
func (h *recordingModule) hubEcho(id string) []bool {
	h.t.Helper()
	ht, err := h.engine().HubTranscript(id)
	if err != nil {
		h.t.Fatal(err)
	}
	var out []bool
	for _, sg := range ht.Segments {
		out = append(out, sg.Echo)
	}
	return out
}

func waitPhoneClosed(t *testing.T, ctx context.Context, c *websocket.Conn) {
	t.Helper()
	for {
		if _, _, err := c.Read(ctx); err != nil {
			if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
				t.Fatal(err)
			}
			return
		}
	}
}

func readPhoneFrame(t *testing.T, ctx context.Context, c *websocket.Conn, kind string) map[string]any {
	t.Helper()
	for {
		var f map[string]any
		if err := wsjson.Read(ctx, c, &f); err != nil {
			t.Fatal(err)
		}
		if f["type"] == kind {
			return f
		}
	}
}

// The first second survives a read-only reopen and a refused stop.
func TestAudioResumeAfterReadOnlyStop(t *testing.T) {
	h := newRecordingHub(t)
	h.hubUpload(moduleMeetingID, 1, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, _ := h.phone(moduleMeetingID)
	audio := make([]byte, 2*recordingwire.AudioRate)
	if err := c.Write(ctx, websocket.MessageBinary, audio); err != nil {
		t.Fatal(err)
	}
	if got := readPhoneFrame(t, ctx, c, "ack"); got["at"] != 1.0 {
		t.Fatalf("ack: %v", got)
	}
	if err := h.layer.Wait(ctx); err != nil {
		t.Fatal(err)
	}
	h.reopen(true)
	wantRecordingCode(t, h.do("POST", "/api/v1/recordings/"+moduleOtherID+"/stop", "", nil, http.StatusNotFound), "recording_not_found")
	wantRecordingCode(t, h.do("POST", "/api/v1/recordings/"+moduleMeetingID+"/stop", "", nil, http.StatusForbidden), "kb_read_only")
	h.reopen(false)
	again, ready := h.phone(moduleMeetingID)
	if ready["from"] != 1.0 || len(ready["gaps"].([]any)) != 0 {
		t.Fatalf("resumed audio: %v", ready)
	}
	if err := again.Write(ctx, websocket.MessageBinary, audio); err != nil {
		t.Fatal(err)
	}
	if err := wsjson.Write(ctx, again, map[string]any{"type": "end", "at": 2}); err != nil {
		t.Fatal(err)
	}
	waitPhoneClosed(t, ctx, again)
	if held, err := h.writers().AudioHeld(moduleMeetingID); err != nil || len(held) != 1 || held[0] != [2]float64{0, 2} {
		t.Fatalf("held after reconnect: %v, %v", held, err)
	}
}

// Exercise the retention-to-sweep boundary with both an open socket and a
// replay waiting for acknowledgments. No provider is available after reopen.
func TestRecordingRetentionStopsTranscription(t *testing.T) {
	h := newRecordingHub(t)
	h.meetingAudio(true)
	h.hubUpload(moduleOtherID, 1, nil)
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	c, _ := h.phone(moduleOtherID)
	if err := c.Write(ctx, websocket.MessageBinary, make([]byte, 2*recordingwire.AudioRate)); err != nil {
		t.Fatal(err)
	}
	readPhoneFrame(t, ctx, c, "ack")
	stalled, closed := make(chan struct{}), make(chan struct{})
	h.startPasses(transcriptionScript{features: replayExactFeatures, stalled: stalled, closed: closed})
	select {
	case <-stalled:
	case <-ctx.Done():
		t.Fatal("replay never reached its acknowledgment limit")
	}
	h.engine().PruneRecordings(time.Now().AddDate(0, 0, 40))
	h.reopen(true)
	h.layer.HubSweep(h.engine().RecordingCore())
	if f := readPhoneFrame(t, ctx, c, "error"); f["code"] != "recording_deleted" {
		t.Fatalf("gone with retention: %v", f)
	}
	select {
	case <-closed:
	case <-ctx.Done():
		t.Fatal("replay outlived the recording")
	}
}
