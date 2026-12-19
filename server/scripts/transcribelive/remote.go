package main

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// Where run reads the meeting once it is stored: the hub's knowledge base directory (-kb), or, for a hub on another
// machine (-remote), GET /api/v1/kb/recordings/{id}. The API has the minutes and the transcript of record but not the
// transcript's timing (hub_segments.json), the billed seconds (meeting.json's transcription.usage_seconds) or the
// audio, so a remote run leaves usage_seconds and audio_deleted null and those are read on the hub machine
// (docs/operations/testing.md "Speakers from the final pass").

// hubFiles reads a recording's results from the hub's knowledge base directory or, remote, over the API.
type hubFiles struct {
	c      *client
	kbDir  string
	remote bool
}

// meetingResult is what run reads once the minutes are settled.
type meetingResult struct {
	segments  hubSegmentsFile
	raw       []byte // hub_segments.json as the hub keeps it; remote, one made from detail.segments
	minutes   string // minutes.md
	usage     any    // the billed seconds; nil remote
	audioGone any    // whether the audio is gone; nil remote
}

// recordingDetail is what a remote run reads of GET /api/v1/kb/recordings/{id}.
type recordingDetail struct {
	Detail struct {
		Meta struct {
			MinutesState string `json:"minutes_state"`
		} `json:"meta"`
		Minutes *struct {
			Markdown string `json:"markdown"`
		} `json:"minutes"`
		Segments []struct {
			hubSentence
			Source string `json:"source"`
		} `json:"segments"`
	} `json:"detail"`
}

func (h hubFiles) dir(id string) string { return filepath.Join(h.kbDir, "recordings", id) }

// detail is the recording as GET /api/v1/kb/recordings/{id} has it; false until it is stored.
func (h hubFiles) detail(id string) (recordingDetail, bool) {
	var d recordingDetail
	st, b, _ := h.c.do("GET", "/api/v1/kb/recordings/"+id, nil)
	if st != http.StatusOK || json.Unmarshal(b, &d) != nil {
		return d, false
	}
	return d, true
}

// stored waits up to timeout for the hub to have stored the recording.
func (h hubFiles) stored(id string, timeout time.Duration) bool {
	if !h.remote {
		return waitForMeta(h.kbDir, id, timeout)
	}
	for deadline := time.Now().Add(timeout); ; time.Sleep(500 * time.Millisecond) {
		if _, ok := h.detail(id); ok {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
	}
}

// minutesState is the recording's minutes_state, "" while there is none.
func (h hubFiles) minutesState(id string) string {
	if h.remote {
		d, _ := h.detail(id)
		return d.Detail.Meta.MinutesState
	}
	var meta struct {
		MinutesState string `json:"minutes_state"`
	}
	if b, err := os.ReadFile(filepath.Join(h.dir(id), "meta.json")); err == nil {
		json.Unmarshal(b, &meta)
	}
	return meta.MinutesState
}

// results reads the hub's transcript, the minutes, the billed seconds and whether the audio is gone. Remote, the
// transcript is detail.segments' hub sentences and the pass is not known. Until the minutes are settled the audio may
// still be there, and whether it is gone is left unknown.
func (h hubFiles) results(id string, settled bool) meetingResult {
	var r meetingResult
	if h.remote {
		d, _ := h.detail(id)
		for _, s := range d.Detail.Segments {
			if s.Source == "hub" {
				r.segments.Segments = append(r.segments.Segments, s.hubSentence)
			}
		}
		if len(r.segments.Segments) > 0 {
			r.raw, _ = json.MarshalIndent(r.segments, "", " ")
		}
		if d.Detail.Minutes != nil {
			r.minutes = d.Detail.Minutes.Markdown
		}
		return r
	}
	dir := h.dir(id)
	minutes, _ := os.ReadFile(filepath.Join(dir, "minutes.md"))
	r.minutes = string(minutes)
	if b, err := os.ReadFile(filepath.Join(dir, "hub_segments.json")); err == nil {
		r.raw = b
		json.Unmarshal(b, &r.segments)
	}
	var mj struct {
		Transcription map[string]any `json:"transcription"`
	}
	if b, err := os.ReadFile(filepath.Join(dir, "meeting.json")); err == nil {
		json.Unmarshal(b, &mj)
	}
	r.usage = mj.Transcription["usage_seconds"]
	if settled {
		time.Sleep(5 * time.Second) // the deletion follows the minutes' write
		_, err := os.Stat(filepath.Join(dir, "attachments", "audio"))
		r.audioGone = os.IsNotExist(err)
	}
	return r
}

// liveWatch keeps the last hub transcript (hub_segments.json) the live pass wrote, until the final pass replaces it.
type liveWatch struct {
	mu   sync.Mutex
	last hubSegmentsFile
	raw  []byte
	done chan struct{}
	once sync.Once
}

// watchLive reads the recording's hub_segments.json every 2 s and keeps the live pass's last one; remote, none.
func (h hubFiles) watchLive(id string) *liveWatch {
	w := &liveWatch{done: make(chan struct{})}
	if h.remote {
		return w
	}
	path := filepath.Join(h.dir(id), "hub_segments.json")
	go func() {
		t := time.NewTicker(2 * time.Second)
		defer t.Stop()
		for {
			select {
			case <-w.done:
				return
			case <-t.C:
				w.take(path)
			}
		}
	}()
	return w
}

// take reads the transcript at path and keeps it when the live pass wrote it.
func (w *liveWatch) take(path string) {
	b, err := os.ReadFile(path)
	var hs hubSegmentsFile
	if err != nil || json.Unmarshal(b, &hs) != nil || hs.Pass != "live" {
		return
	}
	w.mu.Lock()
	w.last, w.raw = hs, b
	w.mu.Unlock()
}

func (w *liveWatch) stop() { w.once.Do(func() { close(w.done) }) }

// copy is the live pass's last transcript and its bytes; none yet, empty.
func (w *liveWatch) copy() (hubSegmentsFile, []byte) {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.last, w.raw
}

// sameTexts: a and b say the same lines, in order.
func sameTexts(a, b []line) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i].Text != b[i].Text {
			return false
		}
	}
	return true
}
