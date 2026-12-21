package dictationsocket

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/transcribejob"
)

// The dictation socket on a fake Host whose jobs are fake contributions' job sockets. The root's dictation tests run
// it through a whole Service with the root's fake transcription contributions.

// A job's fatal error reaches the app only as one of the codes the app knows; any other is upstream_failed.
func TestDictationCodeKeepsTheKnownCodes(t *testing.T) {
	for _, code := range []string{extwire.TENoUpstream, extwire.TEUpstreamForbidden, extwire.TEUpstreamUnavailable,
		extwire.TEUpstreamFailed, extwire.TEUpstreamBusy, extwire.TEBadFrame} {
		if got := dictationCode(code); got != code {
			t.Errorf("%q became %q", code, got)
		}
	}
	for _, code := range []string{"", extwire.TWBehind, "quota_gone"} {
		if got := dictationCode(code); got != extwire.TEUpstreamFailed {
			t.Errorf("%q became %q, want %q", code, got, extwire.TEUpstreamFailed)
		}
	}
}

// Only a device that may do everything dictates: an answer-only one is refused before the upgrade.
func TestServeRefusesAnAnswerOnlyDevice(t *testing.T) {
	h := &fakeHost{}
	r := httptest.NewRequest("GET", "/api/v1/assistant/dictation", nil)
	r.Header.Set(assistantwire.RoleHeader, "answer")
	w := httptest.NewRecorder()
	New(h).Serve(w, r)
	if w.Code != http.StatusForbidden || h.dials() != nil {
		t.Fatalf("answer-only device: %d %q, dialled %v", w.Code, w.Body, h.dials())
	}
}

// Two sessions run at a time, on one component; a third is refused until one ends.
func TestServeAllowsTwoSessionsAtATime(t *testing.T) {
	c := New(&fakeHost{})
	url := serve(t, c)
	ctx := testContext(t)
	a := dial(t, ctx, url)
	defer a.CloseNow()
	b := dial(t, ctx, url)
	defer b.CloseNow()
	third, resp, err := websocket.Dial(ctx, url, nil)
	if err == nil || resp == nil || resp.StatusCode != http.StatusTooManyRequests {
		if third != nil {
			third.CloseNow()
		}
		t.Fatalf("third session: %v %v", resp, err)
	}
	a.CloseNow()
	waitFor(t, func() bool { return c.dictationSessions.Load() == 1 })
	dial(t, ctx, url).CloseNow()
}

// A session dials the contribution dictation uses, starts a live job in the app's language with the meetings'
// glossary, hands the job the app's audio and the app the job's text, and ends the job on stop.
func TestServeStreamsAJob(t *testing.T) {
	j := newJob(extwire.TranscriptionFrame{Type: extwire.TFReady})
	j.text = "example"
	h := &fakeHost{url: jobURL(t, j), glossary: []string{"Example"}}
	ctx := testContext(t)
	app := dial(t, ctx, serve(t, New(h)))
	defer app.CloseNow()
	write(t, ctx, app, map[string]string{"type": "start", "lang": "zh-CN"})
	if m := read(t, ctx, app); m["type"] != "ready" {
		t.Fatalf("first frame %v", m)
	}
	start := <-j.starts
	if start.Type != extwire.TFStart || start.Mode != extwire.TranscriptionLive || start.Language != "zh-CN" ||
		!slices.Equal(start.Glossary, []string{"Example"}) || !slices.Equal(h.dials(), []string{"example/tx"}) {
		t.Fatalf("start %+v, dialled %v", start, h.dials())
	}
	if err := app.Write(ctx, websocket.MessageBinary, make([]byte, 3200)); err != nil {
		t.Fatal(err)
	}
	if n := <-j.audio; n != 3200 {
		t.Fatalf("audio frame of %d bytes", n)
	}
	if m := read(t, ctx, app); m["type"] != extwire.TFSentence || m["text"] != "example" {
		t.Fatalf("text frame %v", m)
	}
	write(t, ctx, app, map[string]string{"type": "stop"})
	if m := read(t, ctx, app); m["type"] != "done" {
		t.Fatalf("last frame %v", m)
	}
	if _, _, err := app.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("close status: %v", err)
	}
}

// A start without lang (the iPhone's: its owner may mix languages in one sentence) starts the job with no language,
// so the service keeps its automatic detection; a held mic's stop right after the last audio still gets the job's text.
func TestServeLeavesTheLanguageToTheServiceWithoutLang(t *testing.T) {
	j := newJob(extwire.TranscriptionFrame{Type: extwire.TFReady})
	j.text = "帮我 review 一下这个 PR" // i18n-ignore: mixed-language speech is the point
	h := &fakeHost{url: jobURL(t, j)}
	ctx := testContext(t)
	app := dial(t, ctx, serve(t, New(h)))
	defer app.CloseNow()
	write(t, ctx, app, map[string]string{"type": "start"})
	if m := read(t, ctx, app); m["type"] != "ready" {
		t.Fatalf("first frame %v", m)
	}
	if start := <-j.starts; start.Language != "" || start.Mode != extwire.TranscriptionLive {
		t.Fatalf("start %+v, want a live job with no language", start)
	}
	if err := app.Write(ctx, websocket.MessageBinary, make([]byte, 3200)); err != nil {
		t.Fatal(err)
	}
	write(t, ctx, app, map[string]string{"type": "stop"})
	var got []string
	for {
		m := read(t, ctx, app)
		if m["type"] == "done" {
			break
		}
		if m["type"] == extwire.TFSentence {
			got = append(got, m["text"].(string))
		}
	}
	if !slices.Equal(got, []string{"帮我 review 一下这个 PR"}) { // i18n-ignore
		t.Fatalf("sentences %q", got)
	}
}

// A session that cannot start tells the app why in one error frame.
func TestServeTellsWhyAJobDidNotStart(t *testing.T) {
	for _, tc := range []struct {
		name  string
		first extwire.TranscriptionFrame
		err   error
		want  string
	}{
		{"no contribution", extwire.TranscriptionFrame{Type: extwire.TFReady}, errors.New("none chosen"),
			extwire.TEUpstreamUnavailable},
		{"busy", extwire.TranscriptionFrame{Type: extwire.TFError, Fatal: true, Code: extwire.TEUpstreamBusy}, nil,
			extwire.TEUpstreamBusy},
		{"unknown code", extwire.TranscriptionFrame{Type: extwire.TFError, Fatal: true, Code: "quota_gone"}, nil,
			extwire.TEUpstreamFailed},
		{"done before ready", extwire.TranscriptionFrame{Type: extwire.TFDone}, nil, extwire.TEUpstreamFailed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := &fakeHost{url: jobURL(t, newJob(tc.first)), err: tc.err}
			ctx := testContext(t)
			app := dial(t, ctx, serve(t, New(h)))
			defer app.CloseNow()
			write(t, ctx, app, map[string]string{"type": "start"})
			if m := read(t, ctx, app); m["type"] != "error" || m["code"] != tc.want {
				t.Fatalf("got %v, want the error %s", m, tc.want)
			}
		})
	}
}

// The app's audio comes in frames of at most 64 KiB of PCM16 (an even length), at most five minutes of it in all: a
// frame past a limit ends the session before the job gets it.
func TestServeHoldsTheFrameLimits(t *testing.T) {
	for _, tc := range []struct {
		name string
		ok   []int // frames the job gets, in order
		past int   // the frame that ends the session
	}{
		{"odd length", nil, 3},
		{"frame", []int{dictationFrameLimit}, dictationFrameLimit + 2},
		{"five minutes", slices.Repeat([]int{64000}, dictationAudioLimit/64000), 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			j := newJob(extwire.TranscriptionFrame{Type: extwire.TFReady})
			ctx := testContext(t)
			app := dial(t, ctx, serve(t, New(&fakeHost{url: jobURL(t, j)})))
			defer app.CloseNow()
			write(t, ctx, app, map[string]string{"type": "start"})
			if m := read(t, ctx, app); m["type"] != "ready" {
				t.Fatalf("first frame %v", m)
			}
			for i, n := range tc.ok {
				if err := app.Write(ctx, websocket.MessageBinary, make([]byte, n)); err != nil {
					t.Fatal(err)
				}
				if got := <-j.audio; got != n {
					t.Fatalf("frame %d: the job got %d bytes, want %d", i, got, n)
				}
			}
			_ = app.Write(ctx, websocket.MessageBinary, make([]byte, tc.past))
			if _, _, err := app.Read(ctx); err == nil {
				t.Fatal("the session went on past the limit")
			}
			<-j.over
			if n := len(j.audio); n != 0 {
				t.Fatalf("the job got %d frames past the limit", n)
			}
		})
	}
}

// fakeHost hands out contribution example/tx, or err, and dials its jobs at url.
type fakeHost struct {
	url      string
	err      error
	glossary []string

	mu     sync.Mutex
	dialed []string
}

func (h *fakeHost) DictationTarget(context.Context) (string, error) { return "example/tx", h.err }

func (h *fakeHost) DialJob(ctx context.Context, ref string) (*transcribejob.Conn, error) {
	h.mu.Lock()
	h.dialed = append(h.dialed, ref)
	h.mu.Unlock()
	c, _, err := websocket.Dial(ctx, h.url, nil)
	if err != nil {
		return nil, err
	}
	return transcribejob.New(c, nil), nil
}

func (h *fakeHost) MeetingGlossary(context.Context) []string { return h.glossary }

func (h *fakeHost) dials() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return slices.Clone(h.dialed)
}

// job is a contribution's job socket: it answers start with first, tells the test each audio frame's size and sends
// text once as a sentence after the first, answers end with done, and closes over when its socket ends.
type job struct {
	first  extwire.TranscriptionFrame
	text   string
	starts chan extwire.TranscriptionFrame
	audio  chan int
	over   chan struct{}
}

func newJob(first extwire.TranscriptionFrame) *job {
	return &job{first: first, starts: make(chan extwire.TranscriptionFrame, 1), audio: make(chan int, 256),
		over: make(chan struct{})}
}

func jobURL(t *testing.T, j *job) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer close(j.over)
		c, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		defer c.CloseNow()
		c.SetReadLimit(1 << 20)
		send := func(f extwire.TranscriptionFrame) {
			raw, _ := json.Marshal(f)
			_ = c.Write(r.Context(), websocket.MessageText, raw)
		}
		for {
			typ, raw, err := c.Read(r.Context())
			if err != nil {
				return
			}
			if typ == websocket.MessageBinary {
				j.audio <- len(raw)
				if j.text != "" {
					send(extwire.TranscriptionFrame{Type: extwire.TFSentence, Text: &j.text})
					j.text = ""
				}
				continue
			}
			var f extwire.TranscriptionFrame
			if json.Unmarshal(raw, &f) != nil {
				return
			}
			switch f.Type {
			case extwire.TFStart:
				j.starts <- f
				send(j.first)
			case extwire.TFEnd:
				send(extwire.TranscriptionFrame{Type: extwire.TFDone})
				return
			}
		}
	}))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http")
}

// serve is c's socket on a test server.
func serve(t *testing.T, c *Component) string {
	srv := httptest.NewServer(http.HandlerFunc(c.Serve))
	t.Cleanup(srv.Close)
	return "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/assistant/dictation"
}

func testContext(t *testing.T) context.Context {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func dial(t *testing.T, ctx context.Context, url string) *websocket.Conn {
	t.Helper()
	c, _, err := websocket.Dial(ctx, url, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func write(t *testing.T, ctx context.Context, c *websocket.Conn, v any) {
	t.Helper()
	raw, _ := json.Marshal(v)
	if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, ctx context.Context, c *websocket.Conn) map[string]any {
	t.Helper()
	_, raw, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatalf("%s: %v", raw, err)
	}
	return m
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	tick := time.NewTicker(5 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(10 * time.Second)
	for !ok() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatal("timed out")
		}
	}
}
