package exttranscribe

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/transcribejob"
)

// testInfoTimeout is the info's bound the tests hand to New, as the root hands its transcriptionInfoTimeout.
const testInfoTimeout = 2 * time.Second

// fakeHost is the transcription's Host in its tests: the platform's fake base, jobs of its own, the contributions a
// test gives it (none by default) and the target it names.
type fakeHost struct {
	*platformtest.FakeBase
	jobs      Jobs
	trans     Transcribers
	target    string
	targetErr error
}

var _ Host = (*fakeHost)(nil)

func newFakeHost(t *testing.T) *fakeHost { return &fakeHost{FakeBase: platformtest.NewBase(t)} }

func (h *fakeHost) transcription() *Component { return New(h, testInfoTimeout) }

func (h *fakeHost) Jobs() *Jobs { return &h.jobs }

func (h *fakeHost) Transcribers() Transcribers { return h.trans }

func (h *fakeHost) TranscriptionTarget(context.Context) (string, error) { return h.target, h.targetErr }

// fakeTranscribers answers info with info (or infoErr) and refuses every dial with dialErr, keeping what it was asked.
type fakeTranscribers struct {
	info    extwire.TranscriptionInfo
	infoErr error
	dialErr error

	mu         sync.Mutex
	asked      []string      // the refs info was asked for
	infoWithin time.Duration // how long the last info's context had left when it was asked
	dialed     []string
}

func (f *fakeTranscribers) TranscriptionInfo(ctx context.Context, ref string) (extwire.TranscriptionInfo, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, ref)
	if deadline, ok := ctx.Deadline(); ok {
		f.infoWithin = time.Until(deadline)
	}
	return f.info, f.infoErr
}

func (f *fakeTranscribers) TranscriptionDial(_ context.Context, ref string) (*websocket.Conn, func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.dialed = append(f.dialed, ref)
	return nil, nil, f.dialErr
}

func (f *fakeTranscribers) IsTranscriptionContribution(string) bool { return true }

func (f *fakeTranscribers) TranscriptionInstall(string) string { return "" }

// held are the ids of the jobs that hold a place in jobs now, read under its lock.
func held(jobs *Jobs) []string {
	jobs.mu.Lock()
	defer jobs.mu.Unlock()
	return slices.Collect(maps.Keys(jobs.jobs))
}

// start is a transcription.start of extension ext, its error as the call answers it.
func start(t *testing.T, c *Component, ext string) error {
	t.Helper()
	params, _ := json.Marshal(assistantwire.TranscriptionStartParams{})
	env, _ := json.Marshal(assistantwire.ExtensionTranscription{Extension: ext, Method: assistantwire.MethodTranscriptionStart,
		Params: params})
	out, handled, err := c.Request(context.Background(), assistantwire.MethodTranscriptionExtension, env)
	if !handled || err == nil {
		t.Fatalf("start: handled %t, reply %v, error %v", handled, out, err)
	}
	return err
}

// unavailable says whether err is transcription_unavailable with a message that ends in why.
func unavailable(err error, why string) bool {
	var re *rpc.Error
	return errors.As(err, &re) && re.Code == assistantwire.CodeTranscriptionUnavailable &&
		strings.HasPrefix(re.Message, "transcription.start: ") && strings.HasSuffix(re.Message, why)
}

// The component answers only transcription.extension; with no transcription in the manager, a start is unavailable,
// holds no place, and the job dial says there are none.
func TestNewTakesNoService(t *testing.T) {
	h := newFakeHost(t)
	c := h.transcription()
	if out, handled, err := c.Request(context.Background(), assistantwire.MethodTranscriptionStart, nil); handled || out != nil || err != nil {
		t.Fatalf("another method: handled %t, reply %v, error %v", handled, out, err)
	}
	if err := start(t, c, "ext-a"); !unavailable(err, "no transcription in this manager") {
		t.Fatalf("no transcribers: %v", err)
	}
	if ids := held(&h.jobs); len(ids) != 0 {
		t.Fatalf("held after an unavailable start: %v", ids)
	}
	if _, err := c.DialJob(context.Background(), ""); !errors.Is(err, transcribejob.ErrNoTranscribers) {
		t.Fatalf("dial with no transcribers: %v", err)
	}
	if logs := h.Logs(); len(logs) != 0 {
		t.Fatalf("an unavailable start logs nothing: %q", logs)
	}
}

// A start asks the Host for the target, asks that contribution's info within the bound New was handed, and is
// unavailable, holding no place, at each step that refuses.
func TestStartAsksTheTargetWithinTheInfoBound(t *testing.T) {
	h := newFakeHost(t)
	tr := &fakeTranscribers{info: extwire.TranscriptionInfo{Protocol: extwire.TranscriptionProtocol,
		Features: []string{extwire.TranscriptionLive}}}
	h.trans, h.targetErr = tr, errors.New("the extension named is not installed")
	c := h.transcription()
	if err := start(t, c, "ext-a"); !unavailable(err, "the extension named is not installed") {
		t.Fatalf("no target: %v", err)
	}
	h.target, h.targetErr = "acme/tx", nil
	if err := start(t, c, "ext-a"); !unavailable(err, "cannot transcribe recorded audio (no replay)") {
		t.Fatalf("no replay: %v", err)
	}
	tr.mu.Lock()
	asked, within := tr.asked, tr.infoWithin
	tr.mu.Unlock()
	if len(asked) != 1 || asked[0] != "acme/tx" || within <= 0 || within > testInfoTimeout {
		t.Fatalf("info asked for %q with %v left, want acme/tx within %v", asked, within, testInfoTimeout)
	}
	tr.info.Features = []string{extwire.TranscriptionLive, extwire.TranscriptionReplay}
	tr.dialErr = errors.New("refused")
	if err := start(t, c, "ext-a"); !unavailable(err, "refused") {
		t.Fatalf("dial refused: %v", err)
	}
	tr.mu.Lock()
	dialed := tr.dialed
	tr.mu.Unlock()
	if len(dialed) != 1 || dialed[0] != "acme/tx" {
		t.Fatalf("dialed %q", dialed)
	}
	if ids := held(&h.jobs); len(ids) != 0 {
		t.Fatalf("held after unavailable starts: %v", ids)
	}
}
