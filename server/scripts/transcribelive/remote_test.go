package main

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// A remote run reads the recording over the API: stored once the detail answers, the minutes' state and text, and the
// hub's sentences of the transcript of record; the billed seconds and the audio stay unknown.
func TestHubFilesRemote(t *testing.T) {
	var calls atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/kb/recordings/rec-1" || r.Header.Get("Authorization") != "Bearer tok" {
			http.NotFound(w, r)
			return
		}
		if calls.Add(1) == 1 { // not stored yet
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(`{"detail": {"meta": {"minutes_state": "ready"}, "minutes": {"markdown": "# Minutes"},
			"segments": [{"start": 0, "end": 2, "text": "first", "source": "hub"},
				{"start": 2, "end": 3, "text": "echo", "source": "hub", "echo": true},
				{"start": 3, "end": 4, "text": "phone", "source": "device"}]}}`))
	}))
	defer srv.Close()
	h := hubFiles{c: &client{base: srv.URL, token: "tok", http: srv.Client()}, remote: true}
	if !h.stored("rec-1", 5*time.Second) {
		t.Fatal("not stored")
	}
	if h.stored("rec-2", 0) {
		t.Fatal("rec-2 stored")
	}
	if s := h.minutesState("rec-1"); s != "ready" {
		t.Fatalf("minutes_state %q", s)
	}
	r := h.results("rec-1", true)
	want := []hubSentence{{Start: 0, End: 2, Text: "first"}, {Start: 2, End: 3, Text: "echo", Echo: true}}
	if r.minutes != "# Minutes" || r.usage != nil || r.audioGone != nil || len(r.raw) == 0 || len(r.segments.Segments) != len(want) {
		t.Fatalf("results %+v", r)
	}
	for i, s := range want {
		if r.segments.Segments[i] != s {
			t.Fatalf("segment %d: %+v", i, r.segments.Segments[i])
		}
	}
}

// The glossary is the made-up meeting's: only a run of its lines (synthesized, or reused unchanged) may set it.
func TestSameTexts(t *testing.T) {
	a := []line{{Text: "one", Start: 1}, {Text: "two"}}
	if !sameTexts(a, []line{{Text: "one", Start: 2}, {Text: "two"}}) || sameTexts(a, a[:1]) || sameTexts(a, []line{{Text: "one"}, {Text: "three"}}) {
		t.Fatal("sameTexts")
	}
}

// The watch keeps the live pass's last transcript and ignores the final pass's that replaces it.
func TestWatchLive(t *testing.T) {
	path := filepath.Join(t.TempDir(), "hub_segments.json")
	put := func(pass, text string) {
		b := []byte(`{"pass": "` + pass + `", "segments": [{"start": 0, "end": 1, "text": "` + text + `"}]}`)
		if err := os.WriteFile(path, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w := &liveWatch{done: make(chan struct{})}
	w.take(path) // none yet
	put("live", "said first")
	w.take(path)
	put("live", "said live")
	w.take(path)
	put("final", "said again")
	w.take(path)
	if hs, raw := w.copy(); hs.Pass != "live" || len(hs.Segments) != 1 || hs.Segments[0].Text != "said live" || len(raw) == 0 {
		t.Fatalf("copy %+v", hs)
	}
	remote := hubFiles{remote: true}.watchLive("rec-1")
	remote.stop()
	if hs, _ := remote.copy(); len(hs.Segments) != 0 {
		t.Fatal("a remote watch read files")
	}
}
