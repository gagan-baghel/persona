package assistant

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/nwverse/persona/server/internal/extwire"
)

func TestDictationSettings(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	if got := transcriptionSettingsRequest(t, s, "PUT", "", `{"dictation_transcription_ready":true}`, 200); got["dictation_transcription_ready"] != false {
		t.Fatal("client changed read-only readiness", got)
	}
	f := newFakeTranscriber(t)
	s.trans = f
	get := func() map[string]any { return transcriptionSettingsRequest(t, s, "GET", "", "", 200) }
	if got := get(); got["dictation_transcription_mode"] != "auto" || got["dictation_transcription_extension"] != "" {
		t.Fatal(got)
	}
	for _, tc := range []struct{ body, code string }{
		{`{"dictation_transcription_mode":null}`, "bad_dictation_mode"}, {`{"dictation_transcription_mode":"bad"}`, "bad_dictation_mode"},
		{`{"dictation_transcription_extension":4}`, "bad_dictation_extension"}, {`{"dictation_transcription_extension":"unknown/tx"}`, "bad_dictation_extension"},
	} {
		if got := transcriptionSettingsRequest(t, s, "PUT", "", tc.body, 400); got["code"] != tc.code {
			t.Fatal(got)
		}
	}
	got := transcriptionSettingsRequest(t, s, "PUT", "", `{"dictation_transcription_mode":"hub","dictation_transcription_extension":"acme/tx","dictation_transcription_install":"forged","dictation_transcription_ready":true}`, 200)
	if got["dictation_transcription_mode"] != "hub" || got["dictation_transcription_extension"] != "acme/tx" {
		t.Fatal(got)
	}
	v := s.settings(context.Background())
	if v.DictationTranscriptionInstall == nil || *v.DictationTranscriptionInstall != "acme@1" {
		t.Fatal(v.DictationTranscriptionInstall)
	}
	restarted := New(Options{Hub: newFakeHub().withMachine(), Store: s.storeAccessor()})
	restored := restarted.settings(context.Background())
	if dictationModeOf(restored) != "hub" || dictationExtensionOf(restored) != "acme/tx" || restored.DictationTranscriptionInstall == nil || *restored.DictationTranscriptionInstall != "acme@1" {
		t.Fatal("dictation settings were not persisted")
	}
	f.set(func(f *fakeTranscriber) { f.install = "acme@2" })
	if _, _, err := s.dictationTarget(context.Background()); err != errNotChosen {
		t.Fatalf("unpinned: %v", err)
	}
	if get()["dictation_transcription_ready"] != false {
		t.Fatal("reinstalled extension is ready")
	}
}

func TestDictationSocket(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	f := newFakeTranscriber(t)
	s.trans = f
	f.set(func(f *fakeTranscriber) {
		f.live = jobScript{interim: true, lines: []fakeLine{{start: 0, end: .01, text: "example"}}}
	})
	transcriptionSettingsRequest(t, s, "PUT", "", `{"meeting_glossary":["Example"]}`, 200)
	srv := httptest.NewServer(http.HandlerFunc(s.ServeSocket))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func(role string) (*websocket.Conn, *http.Response, error) {
		return websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/assistant/dictation", &websocket.DialOptions{HTTPHeader: http.Header{RoleHeader: {role}}})
	}
	if c, resp, err := dial("answer"); err == nil || resp == nil || resp.StatusCode != 403 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("role: %v %v", resp, err)
	}
	c, _, err := dial("full")
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	write := func(v any) {
		t.Helper()
		raw, _ := json.Marshal(v)
		if err := c.Write(ctx, websocket.MessageText, raw); err != nil {
			t.Fatal(err)
		}
	}
	read := func(want string) {
		t.Helper()
		_, raw, err := c.Read(ctx)
		if err != nil {
			t.Fatal(err)
		}
		var m map[string]any
		if json.Unmarshal(raw, &m) != nil || m["type"] != want {
			t.Fatalf("got %s, want %s", raw, want)
		}
	}
	write(map[string]string{"type": "start", "lang": "zh-CN"})
	read("ready")
	if err := c.Write(ctx, websocket.MessageBinary, make([]byte, 3200)); err != nil {
		t.Fatal(err)
	}
	read("interim")
	read("sentence")
	jobs := f.jobsOf(extwire.TranscriptionLive)
	if len(jobs) != 1 || jobs[0].start.Language != "zh-CN" || len(jobs[0].start.Glossary) != 1 || jobs[0].start.Glossary[0] != "Example" {
		t.Fatalf("start: %+v", jobs)
	}
	write(map[string]string{"type": "stop"})
	read("done")
	if _, _, err := c.Read(ctx); websocket.CloseStatus(err) != websocket.StatusNormalClosure {
		t.Fatalf("close status: %v", err)
	}
}

func TestDictationConcurrencyAndCancel(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	f := newFakeTranscriber(t)
	s.trans = f
	srv := httptest.NewServer(http.HandlerFunc(s.ServeSocket))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	url := "ws" + strings.TrimPrefix(srv.URL, "http") + "/api/v1/assistant/dictation"
	dial := func() (*websocket.Conn, *http.Response, error) { return websocket.Dial(ctx, url, nil) }
	a, _, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer a.CloseNow()
	b, _, err := dial()
	if err != nil {
		t.Fatal(err)
	}
	defer b.CloseNow()
	if c, resp, err := dial(); err == nil || resp == nil || resp.StatusCode != 429 {
		if c != nil {
			c.CloseNow()
		}
		t.Fatalf("limit: %v %v", resp, err)
	}
	if err := a.Write(ctx, websocket.MessageText, []byte(`{"type":"start"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := a.Read(ctx); err != nil {
		t.Fatal(err)
	}
	if err := a.Write(ctx, websocket.MessageText, []byte(`{"type":"cancel"}`)); err != nil {
		t.Fatal(err)
	}
	waitUntil(t, func() bool {
		jobs := f.jobsOf(extwire.TranscriptionLive)
		return len(jobs) == 1 && jobs[0].over()
	})
}

func TestDictationUpstreamErrorAndDisconnect(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	f := newFakeTranscriber(t)
	s.trans = f
	f.set(func(f *fakeTranscriber) { f.live = jobScript{refuse: extwire.TEUpstreamBusy} })
	srv := httptest.NewServer(http.HandlerFunc(s.ServeSocket))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	dial := func() *websocket.Conn {
		c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/assistant/dictation", nil)
		if err != nil {
			t.Fatal(err)
		}
		return c
	}
	c := dial()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"start"}`)); err != nil {
		t.Fatal(err)
	}
	_, raw, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) != nil || m["type"] != "error" || m["code"] != extwire.TEUpstreamBusy {
		t.Fatalf("error: %s", raw)
	}
	c.CloseNow()
	f.set(func(f *fakeTranscriber) { f.live = jobScript{} })
	c = dial()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"start"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	c.CloseNow()
	waitUntil(t, func() bool {
		jobs := f.jobsOf(extwire.TranscriptionLive)
		return len(jobs) == 2 && jobs[1].over()
	})
}

func TestDictationReadinessDoesNotBlockProfile(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	f := newSettingsTranscribers()
	started, release := make(chan struct{}), make(chan struct{})
	f.hook = func(ctx context.Context, ref string) {
		if ref == "example/text" {
			select {
			case <-started:
			default:
				close(started)
			}
			select {
			case <-release:
			case <-ctx.Done():
			}
		}
	}
	s.trans = f
	ref, install := "example/text", "example@1"
	setSettings(t, s, func(v *Settings) {
		v.DictationTranscriptionExtension = &ref
		v.DictationTranscriptionInstall = &install
	})
	done := make(chan map[string]any, 1)
	go func() {
		r := httptest.NewRequest("GET", "/api/v1/assistant", nil)
		w := httptest.NewRecorder()
		s.ServeHTTP(w, r)
		var out map[string]any
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		done <- out
	}()
	select {
	case <-started:
	case <-time.After(5 * time.Second):
		close(release)
		t.Fatal("probe did not start")
	}
	select {
	case out := <-done:
		if out["dictation_transcription_ready"] != false {
			t.Fatal(out)
		}
	case <-time.After(time.Second):
		close(release)
		t.Fatal("profile waited for probe")
	}
	close(release)
	var ready bool
	waitUntil(t, func() bool {
		s.dictationReady.mu.Lock()
		done := !s.dictationReady.probing
		ready = s.dictationReady.ready
		s.dictationReady.mu.Unlock()
		return done
	})
	if !ready {
		t.Fatal("ready probe was not published")
	}
}

func TestDictationTargetFollowsMeeting(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	f := newFakeTranscriber(t)
	s.trans = f
	transcriptionSettingsRequest(t, s, "PUT", "", `{"meeting_transcription_extension":"acme/tx"}`, 200)
	ref, _, err := s.dictationTarget(context.Background())
	if err != nil || ref != "acme/tx" {
		t.Fatalf("meeting selection: %q %v", ref, err)
	}
	f.set(func(f *fakeTranscriber) { f.install = "acme@2" })
	if _, _, err = s.dictationTarget(context.Background()); err != errNotChosen {
		t.Fatalf("meeting pin was not honored: %v", err)
	}
}

func TestDictationCancelWhileStarting(t *testing.T) {
	for _, how := range []string{"cancel", "disconnect"} {
		t.Run(how, func(t *testing.T) {
			s := newTestService(t, newFakeHub().withMachine())
			f := newFakeTranscriber(t)
			s.trans = f
			f.set(func(f *fakeTranscriber) { f.live = jobScript{noReady: true} })
			srv := httptest.NewServer(http.HandlerFunc(s.ServeSocket))
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/assistant/dictation", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer c.CloseNow()
			if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"start"}`)); err != nil {
				t.Fatal(err)
			}
			var jobs []*fakeJob
			waitUntil(t, func() bool {
				jobs = f.jobsOf(extwire.TranscriptionLive)
				return len(jobs) == 1
			})
			if how == "cancel" {
				if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"cancel"}`)); err != nil {
					t.Fatal(err)
				}
			} else {
				c.CloseNow()
			}
			waitUntil(t, func() bool { return jobs[0].over() })
		})
	}
}

func TestDictationStopTimeout(t *testing.T) {
	s := newTestService(t, newFakeHub().withMachine())
	shorten(t, s.dictationSocket().StopWait(), 600*time.Millisecond, 8*time.Second) // the bound below keeps 2 s of slack
	f := newFakeTranscriber(t)
	s.trans = f
	gate := make(chan struct{})
	defer close(gate)
	f.set(func(f *fakeTranscriber) { f.live = jobScript{endGate: gate} })
	srv := httptest.NewServer(http.HandlerFunc(s.ServeSocket))
	defer srv.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer cancel()
	c, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/api/v1/assistant/dictation", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer c.CloseNow()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"start"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	if err := c.Write(ctx, websocket.MessageText, []byte(`{"type":"stop"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := c.Read(ctx); err == nil {
		t.Fatal("expected closed connection")
	}
	if elapsed := time.Since(start); elapsed > *s.dictationSocket().StopWait()+2*time.Second {
		t.Fatalf("stop took %v", elapsed)
	}
}
