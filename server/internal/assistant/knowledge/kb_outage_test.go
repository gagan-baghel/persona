package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/kb"
)

type outageCall struct {
	use string
	err error
}

func runOutageLane(c *Component, name string, calls ...outageCall) {
	c.RunLane(context.Background(), nil, &Lane{name: name, run: func(ctx context.Context, _ *kb.Engine) {
		for _, call := range calls {
			_ = kbCounted(call.use, lanesModel{err: call.err}).JSONMax(ctx, "", "", 1, nil)
		}
	}})
}

func outageClock() time.Time { return time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC) }

func TestKBLaneOutageLifecycle(t *testing.T) {
	f := newFakeHub()
	f.hello.Locale = "en"
	f.SetStore(&platformtest.MemStore{})
	var logs []string
	f.setLogf(func(format string, args ...any) { logs = append(logs, fmt.Sprintf(format, args...)) })
	c := New(f, Options{})
	now := outageClock()
	c.outage.now = func() time.Time { return now }
	compress := outageCall{"kb.compress", errors.New("connection reset")}
	topics := outageCall{"kb.topics", errors.New("service unavailable")}
	items := outageCall{"kb.items", errors.New("deadline elapsed")}

	runOutageLane(c, "archive", compress)
	now = now.Add(59 * time.Minute)
	runOutageLane(c, "topics", topics)
	runOutageLane(c, "archive", compress)
	if got := f.Pushes(); len(got) != 0 {
		t.Fatalf("notice below an hour: %+v", got)
	}
	now = now.Add(time.Minute)
	runOutageLane(c, "index")
	if got := f.Pushes(); len(got) != 0 {
		t.Fatalf("notice without a failure in this run: %+v", got)
	}
	runOutageLane(c, "archive", compress, outageCall{"kb.compress", errors.New("gateway reset\nextra detail")})
	got := f.Pushes()
	if len(got) != 1 || !strings.Contains(got[0].Title, "1 hour") || !strings.Contains(got[0].Body, "kb.compress, kb.topics") ||
		!strings.Contains(got[0].Body, "gateway reset") || strings.Contains(got[0].Body, "extra detail") {
		t.Fatalf("notice at one hour: %+v", got)
	}
	firstID := got[0].ID
	runOutageLane(c, "archive", items, outageCall{use: compress.use})
	now = now.Add(2 * time.Hour)
	runOutageLane(c, "topics", topics)
	runOutageLane(c, "archive", items)
	if got := f.Pushes(); len(got) != 1 || strings.Contains(got[0].Body, "kb.items") {
		t.Fatalf("a use that joined after delivery changed the notice: %+v", got)
	}
	runOutageLane(c, "topics", outageCall{use: topics.use})
	runOutageLane(c, "archive", outageCall{use: items.use})
	if len(c.outage.state.Uses) != 0 || !c.outage.state.Start.IsZero() {
		t.Fatalf("outage after recovery: %+v", c.outage.state)
	}
	runOutageLane(c, "archive", compress)
	now = now.Add(time.Hour)
	runOutageLane(c, "archive", compress)
	if got := f.Pushes(); len(got) != 2 || got[1].ID == firstID {
		t.Fatalf("notice for the next outage: %+v", got)
	}
	joined := strings.Join(logs, "\n")
	if strings.Count(joined, "model outage notice sent") != 2 || strings.Count(joined, "model outage ended") != 1 {
		t.Fatalf("outage manager logs: %s", joined)
	}
}

func TestKBLaneOutageIgnoredCallsDoNotStartOrExtend(t *testing.T) {
	f := newFakeHub()
	f.SetStore(&platformtest.MemStore{})
	c := New(f, Options{})
	now := outageClock()
	c.outage.now = func() time.Time { return now }
	const use = "kb.project"
	ignored := []outageCall{
		{use, &ai.PausedError{Pause: ai.Pause{Reason: ai.ReasonBusy, Until: now.Add(10 * time.Hour)}}},
		{use, ai.New(ai.Config{}).JSONMax(t.Context(), "", "", 1, &struct{}{})},
		{use, fmt.Errorf("model stopped: %w", context.Canceled)},
	}
	runOutageLane(c, "archive", ignored...)
	if len(c.outage.state.Uses) != 0 {
		t.Fatalf("ignored calls started failures: %+v", c.outage.state)
	}
	failure := outageCall{use, context.DeadlineExceeded}
	runOutageLane(c, "archive", failure)
	now = now.Add(time.Hour)
	runOutageLane(c, "archive", ignored...)
	if got := f.Pushes(); len(got) != 0 {
		t.Fatalf("ignored calls sent a notice: %+v", got)
	}
	runOutageLane(c, "archive", failure)
	if got := f.Pushes(); len(got) != 1 {
		t.Fatalf("real failure did not send a notice: %+v", got)
	}
	now = now.Add(5 * time.Hour)
	runOutageLane(c, "archive", ignored...)
	if len(c.outage.state.Uses) != 1 {
		t.Fatalf("use expired before six hours: %+v", c.outage.state)
	}
	now = now.Add(time.Hour)
	runOutageLane(c, "archive", ignored...)
	if len(c.outage.state.Uses) != 0 {
		t.Fatalf("ignored calls extended the outage: %+v", c.outage.state)
	}
}

func TestKBLaneOutageSurvivesRestart(t *testing.T) {
	f := newFakeHub()
	st := newKBStore()
	f.SetStore(st)
	start := outageClock()
	now := start
	restart := func() *Component {
		c := New(f, Options{})
		c.outage.now = func() time.Time { return now }
		return c
	}
	failure := outageCall{"kb.dedupe", errors.New("upstream unavailable")}
	runOutageLane(restart(), "archive", failure)
	now = now.Add(time.Hour)
	c := restart()
	st.setDown(true)
	runOutageLane(c, "archive", failure)
	if got := f.Pushes(); len(got) != 0 {
		t.Fatalf("notice with an unread outage setting: %+v", got)
	}
	st.setDown(false)
	runOutageLane(c, "archive", failure)
	if got := f.Pushes(); len(got) != 1 || got[0].ID != kbOutageID(start) {
		t.Fatalf("manager restart lost the first failure: %+v", got)
	}
	now = now.Add(time.Hour)
	c = restart()
	runOutageLane(c, "archive", failure)
	if got := f.Pushes(); len(got) != 1 || !c.outage.state.Sent || !c.outage.state.Uses[failure.use].Since.Equal(start) {
		t.Fatalf("manager restart lost the receipt or failure time: %+v, state %+v", got, c.outage.state)
	}
}

func TestKBLaneOutageCheckpointsWithinTheRun(t *testing.T) {
	f := newFakeHub()
	st := &platformtest.MemStore{}
	f.SetStore(st)
	c := New(f, Options{})
	c.outage.now = outageClock
	const use = "kb.compress"
	c.RunLane(t.Context(), nil, &Lane{name: "archive", run: func(ctx context.Context, _ *kb.Engine) {
		_ = kbCounted(use, lanesModel{err: errors.New("connection reset")}).JSONMax(ctx, "", "", 1, nil)
		var saved kbOutageState
		if ok, err := st.Setting(ctx, kbOutageKey, &saved); err != nil || !ok || !saved.Uses[use].Since.Equal(outageClock()) {
			t.Fatalf("streak checkpoint: %+v, found %v, error %v", saved, ok, err)
		}
		_ = kbCounted(use, lanesModel{}).JSONMax(ctx, "", "", 1, nil)
		saved = kbOutageState{}
		if ok, err := st.Setting(ctx, kbOutageKey, &saved); err != nil || !ok || len(saved.Uses) != 0 {
			t.Fatalf("answer checkpoint: %+v, found %v, error %v", saved, ok, err)
		}
	}})
}

type outageRetryHost struct {
	*fakeHub
	attempts []string
}

func (h *outageRetryHost) OutageNotice(ctx context.Context, id, title, body string) error {
	h.attempts = append(h.attempts, id)
	if len(h.attempts) == 1 {
		return errors.New("hub unavailable")
	}
	return h.fakeHub.OutageNotice(ctx, id, title, body)
}

func TestKBLaneOutageDeliveryRetryKeepsID(t *testing.T) {
	h := &outageRetryHost{fakeHub: newFakeHub()}
	h.SetStore(&platformtest.MemStore{})
	now := outageClock()
	c := New(h, Options{})
	c.outage.now = func() time.Time { return now }
	failure := outageCall{"kb.dedupe", errors.New("upstream unavailable")}
	runOutageLane(c, "archive", failure)
	now = now.Add(time.Hour)
	runOutageLane(c, "archive", failure)
	if got := h.Pushes(); len(got) != 0 || len(h.attempts) != 1 {
		t.Fatalf("first delivery: %+v, attempts %v", got, h.attempts)
	}
	now = now.Add(time.Minute)
	c = New(h, Options{})
	c.outage.now = func() time.Time { return now }
	runOutageLane(c, "archive", failure)
	if got := h.Pushes(); len(got) != 1 || len(h.attempts) != 2 || got[0].ID != h.attempts[0] {
		t.Fatalf("retry changed the delivery ID: %+v, attempts %v", got, h.attempts)
	}
}

func TestKBLaneOutageRetriesSettingWrite(t *testing.T) {
	f := newFakeHub()
	st := &platformtest.MemStore{}
	f.SetStore(st)
	c := New(f, Options{})
	start := outageClock()
	now := start
	c.outage.now = func() time.Time { return now }
	failure := outageCall{"kb.compress", errors.New("upstream unavailable")}
	st.FailPuts(errors.New("database unavailable"))
	runOutageLane(c, "archive", failure)
	now = now.Add(time.Hour)
	runOutageLane(c, "archive", failure)
	if got := f.Pushes(); len(got) != 0 {
		t.Fatalf("notice before checkpointing the start: %+v", got)
	}
	st.FailPuts(nil)
	runOutageLane(c, "archive", failure)
	if got := f.Pushes(); len(got) != 1 || got[0].ID != kbOutageID(start) {
		t.Fatalf("write failure reset the outage: %+v", got)
	}
}

func TestKBLaneOutageTracksCallOrderAcrossLanes(t *testing.T) {
	f := newFakeHub()
	f.SetStore(&platformtest.MemStore{})
	c := New(f, Options{})
	now := outageClock()
	c.outage.now = func() time.Time { return now }
	const use = "kb.compress"
	failure := errors.New("connection reset")
	runOutageLane(c, "archive", outageCall{use, failure})
	now = now.Add(time.Hour)
	c.RunLane(t.Context(), nil, &Lane{name: "archive", run: func(ctx context.Context, _ *kb.Engine) {
		_ = kbCounted(use, lanesModel{err: failure}).JSONMax(ctx, "", "", 1, nil)
		// Another lane answers this use before the archive run returns.
		runOutageLane(c, "titles", outageCall{use: use})
	}})
	if got := f.Pushes(); len(got) != 0 || len(c.outage.state.Uses) != 0 {
		t.Fatalf("an older result revived a recovered failure: %+v, state %+v", got, c.outage.state)
	}
}

func TestKBLaneFailureReasonIsBoundedAndScrubbed(t *testing.T) {
	st := &kbLaneStats{}
	ctx := context.WithValue(t.Context(), kbLaneStatsKey{}, st)
	const use = "kb.compress"
	for _, text := range []string{"older error", "gateway rejected Bearer example-secret " + strings.Repeat("é", 200) + "\nsecond line"} {
		_ = kbCounted(use, lanesModel{err: errors.New(text)}).JSONMax(ctx, "", "", 1, nil)
	}
	got := st.failures[use]
	if utf8.RuneCountInString(got) != 120 || !strings.HasPrefix(got, "gateway rejected Bearer ***") ||
		strings.Contains(got, "example-secret") || strings.Contains(got, "second line") {
		t.Fatalf("failure reason %q", got)
	}
}
