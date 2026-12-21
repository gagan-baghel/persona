package capturelive

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"

	"github.com/nwverse/persona/server/extensions/recording/docwriter"
	"github.com/nwverse/persona/server/extensions/recording/livealgo"
	"github.com/nwverse/persona/server/extensions/recording/materialalgo"
)

// fakeAudio is a deterministic in-memory AudioStore with sample-addressed PCM
// and injectable failures.
type fakeAudio struct {
	mu sync.Mutex

	// ranges holds PCM keyed by logical id and sample offset.
	data map[string]map[int64][]byte
	// final marks.
	final map[string]bool
	// calls records operations for assertions.
	appends []audioCall
	syncs   int
	finals  int
	reads   int

	appendErr error
	syncErr   error
	readErr   error
	finalErr  error
}

type audioCall struct {
	id   string
	from int64
	pcm  []byte
}

func newFakeAudio() *fakeAudio {
	return &fakeAudio{data: map[string]map[int64][]byte{}, final: map[string]bool{}}
}

func (f *fakeAudio) Append(_ context.Context, id string, from int64, pcm []byte) (audioState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.appendErr != nil {
		return audioState{}, f.appendErr
	}
	if f.data[id] == nil {
		f.data[id] = map[int64][]byte{}
	}
	cp := append([]byte(nil), pcm...)
	f.data[id][from] = cp
	f.appends = append(f.appends, audioCall{id: id, from: from, pcm: cp})
	return f.stateLocked(id), nil
}

func (f *fakeAudio) Sync(context.Context, string) (audioState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.syncs++
	if f.syncErr != nil {
		return audioState{}, f.syncErr
	}
	return f.stateLocked(""), nil
}

func (f *fakeAudio) ReadRange(_ context.Context, id string, from, maxBytes int64) (audioRange, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	if f.readErr != nil {
		return audioRange{}, f.readErr
	}
	var buf []byte
	var next int64 = from
	eof := true
	for off, pcm := range f.data[id] {
		if off < from {
			continue
		}
		if int64(len(buf))+int64(len(pcm)) > maxBytes && len(buf) > 0 {
			eof = false
			break
		}
		buf = append(buf, pcm...)
		next = off + int64(len(pcm)/2)
		eof = false
		if int64(len(buf)) >= maxBytes {
			break
		}
	}
	if len(buf) == 0 {
		return audioRange{pcm: nil, from: from, next: from, eof: true}, nil
	}
	return audioRange{pcm: buf, from: from, next: next, eof: eof}, nil
}

func (f *fakeAudio) State(_ context.Context, id string) (audioState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stateLocked(id), nil
}

func (f *fakeAudio) MarkFinal(_ context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.finals++
	if f.finalErr != nil {
		return f.finalErr
	}
	f.final[id] = true
	return nil
}

func (f *fakeAudio) stateLocked(id string) audioState {
	var confirmed int64
	for off, pcm := range f.data[id] {
		if end := off + int64(len(pcm)/2); end > confirmed {
			confirmed = end
		}
	}
	return audioState{confirmedTo: confirmed, final: f.final[id]}
}

func (f *fakeAudio) lenBytes(id string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, pcm := range f.data[id] {
		n += len(pcm)
	}
	return n
}

// lastAppend returns the most recent Append call for id under the fake's
// lock, so tests can assert the exact sample offset without racing the server.
func (f *fakeAudio) lastAppend(id string) (audioCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.appends) - 1; i >= 0; i-- {
		if f.appends[i].id == id {
			return f.appends[i], true
		}
	}
	return audioCall{}, false
}

// fakeDocs is a recording DocWriter.
type fakeDocs struct {
	mu        sync.Mutex
	puts      []docwriter.PutRecordingRequest
	artifacts []docwriter.ArtifactInput
	putErr    error
	artErr    error
	out       *docwriter.WriteOutcome
}

func newFakeDocs() *fakeDocs { return &fakeDocs{} }

func (d *fakeDocs) PutRecording(_ context.Context, req docwriter.PutRecordingRequest) (*docwriter.WriteOutcome, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.putErr != nil {
		return nil, d.putErr
	}
	d.puts = append(d.puts, req)
	if d.out != nil {
		return d.out, nil
	}
	return &docwriter.WriteOutcome{Status: "stored", Revision: 1, Changed: true, Next: req.Upload.Next}, nil
}

func (d *fakeDocs) AddArtifact(_ context.Context, id string, in docwriter.ArtifactInput) (*docwriter.ArtifactOutcome, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.artErr != nil {
		return nil, d.artErr
	}
	d.artifacts = append(d.artifacts, in)
	return &docwriter.ArtifactOutcome{
		N: 1, Created: true, Material: true,
		Artifact: materialalgo.Artifact{
			N: 1, ID: in.ID, Kind: in.Kind, Source: in.Source, At: in.At,
			Title: in.Title, URL: in.URL, HasImage: len(in.ImageData) > 0,
			Mime: in.Mime, Width: in.Width, Height: in.Height,
			AddedAt: time.Now().UTC(), OwnerShared: in.OwnerShared,
		},
	}, nil
}

// fakeTranscriber opens scripted sessions.
type fakeTranscriber struct {
	session TranscriptionSession
	dialErr error
	dials   int
}

func (t *fakeTranscriber) Dial(context.Context) (TranscriptionSession, error) {
	t.dials++
	if t.dialErr != nil {
		return nil, t.dialErr
	}
	return t.session, nil
}

// scriptedSession replays queued frames and records sent audio.
type scriptedSession struct {
	mu        sync.Mutex
	frames    []wire.TranscriptionFrame
	idx       int
	sentAudio [][]byte
	sent      []wire.TranscriptionFrame
	closed    bool
}

func (s *scriptedSession) Send(_ context.Context, f wire.TranscriptionFrame) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sent = append(s.sent, f)
	return nil
}

func (s *scriptedSession) SendAudio(_ context.Context, pcm []byte) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.sentAudio = append(s.sentAudio, append([]byte(nil), pcm...))
	return nil
}

func (s *scriptedSession) Read(_ context.Context) (wire.TranscriptionFrame, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.idx >= len(s.frames) {
		// Block forever is undesirable in tests; return a closed error via a
		// channel-free sentinel. Tests drive a finite frame list.
		return wire.TranscriptionFrame{}, context.Canceled
	}
	f := s.frames[s.idx]
	s.idx++
	return f, nil
}

func (s *scriptedSession) Close() error {
	s.mu.Lock()
	s.closed = true
	s.mu.Unlock()
	return nil
}

// fakeFinalRunner returns scripted windows.
type fakeFinalRunner struct {
	windows []livealgo.FinalWindow
	err     error
	calls   int
}

func (r *fakeFinalRunner) Run(_ context.Context, _ string, pcm []byte) ([]livealgo.FinalWindow, error) {
	r.calls++
	if r.err != nil {
		return nil, r.err
	}
	_ = len(pcm)
	return r.windows, nil
}

// newTestService builds a Service with fakes and a fixed token.
func newTestService(t *testing.T, opts ...Option) (*Service, *fakeAudio, *fakeDocs) {
	t.Helper()
	audio := newFakeAudio()
	docs := newFakeDocs()
	all := []Option{WithToken("test-token-123"), WithAudioStore(audio), WithDocWriter(docs)}
	all = append(all, opts...)
	s, err := New(all...)
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	return s, audio, docs
}

// withTimeout returns a context with a bounded deadline for test operations.
func withTimeout(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	return context.WithTimeout(context.Background(), 10*time.Second)
}
