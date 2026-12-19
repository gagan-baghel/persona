package overviewdigest_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/overviewdigest"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

type countingReadSource struct {
	calls int
	in    assistantwire.OverviewDigestInput
	err   error
}

func (s *countingReadSource) OverviewDigestInput(context.Context) (assistantwire.OverviewDigestInput, error) {
	s.calls++
	return s.in, s.err
}

func TestReadPortUsesServerDigestOnce(t *testing.T) {
	now := time.Date(2026, 12, 5, 12, 0, 0, 0, time.FixedZone("test", 3600))
	src := &countingReadSource{in: assistantwire.OverviewDigestInput{
		Now: now,
		Items: []assistantwire.OverviewDigestItem{
			{ID: "todo_a", Kind: assistantwire.OverviewDigestKindAsk, Title: "older", Open: true, AskWaiting: true, CreatedAt: now.Add(-48 * time.Hour), WaitingSince: now.Add(-48 * time.Hour)},
			{ID: "todo_b", Kind: assistantwire.OverviewDigestKindAsk, Title: "newer", Open: true, AskWaiting: true, CreatedAt: now.Add(-time.Hour), WaitingSince: now.Add(-time.Hour)},
		},
	}}
	digest, err := overviewdigest.NewCardPort(src, nil).OverviewDigest(context.Background(), overviewdigest.AxisProject, 1)
	if err != nil {
		t.Fatal(err)
	}
	if src.calls != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls)
	}
	if digest.Axis != overviewdigest.AxisProject || len(digest.TopN) != 1 {
		t.Fatalf("digest axis/topN = %q/%d", digest.Axis, len(digest.TopN))
	}
	if digest.TopN[0].ID != "todo_a" || digest.TopN[0].Title != "older" {
		t.Fatalf("server ranking changed: %+v", digest.TopN[0])
	}
	if !digest.GeneratedAt.Equal(now.UTC()) {
		t.Fatalf("generated_at = %s, want %s", digest.GeneratedAt, now.UTC())
	}
}

func TestReadPortPropagatesSourceError(t *testing.T) {
	want := errors.New("read failed")
	src := &countingReadSource{err: want}
	if _, err := overviewdigest.Read(context.Background(), src, "", 10); !errors.Is(err, want) {
		t.Fatalf("error = %v, want %v", err, want)
	}
	if src.calls != 1 {
		t.Fatalf("source calls = %d, want 1", src.calls)
	}
}

type fakeCardSettings struct {
	on  bool
	ok  bool
	err error
}

func (f fakeCardSettings) Setting(_ context.Context, key string, out any) (bool, error) {
	if key != assistantwire.FeishuCardChartsSetting {
		return false, errors.New("unexpected setting")
	}
	*(out.(*bool)) = f.on
	return f.ok, f.err
}

func TestCardPortChartsKillSwitch(t *testing.T) {
	for _, tc := range []struct {
		name string
		st   fakeCardSettings
		want bool
	}{
		{"explicit on", fakeCardSettings{on: true, ok: true}, true},
		{"explicit off", fakeCardSettings{on: false, ok: true}, false},
		{"missing fails open", fakeCardSettings{on: false, ok: false}, true},
		{"error fails open", fakeCardSettings{err: errors.New("unavailable")}, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := overviewdigest.NewCardPort(nil, func() overviewdigest.CardSettings { return tc.st }).FeishuCardChartsEnabled(context.Background()); got != tc.want {
				t.Fatalf("enabled = %v, want %v", got, tc.want)
			}
		})
	}
	if !overviewdigest.NewCardPort(nil, nil).FeishuCardChartsEnabled(context.Background()) {
		t.Fatal("nil settings did not fail open")
	}
}

func TestCardPortReadsLateAndReplacementSettings(t *testing.T) {
	var current overviewdigest.CardSettings
	port := overviewdigest.NewCardPort(nil, func() overviewdigest.CardSettings { return current })
	if !port.FeishuCardChartsEnabled(context.Background()) {
		t.Fatal("nil late-injected store did not fail open")
	}
	current = fakeCardSettings{on: false, ok: true}
	if port.FeishuCardChartsEnabled(context.Background()) {
		t.Fatal("late-injected disabled store was not read")
	}
	current = fakeCardSettings{on: true, ok: true}
	if !port.FeishuCardChartsEnabled(context.Background()) {
		t.Fatal("replacement enabled store was not read")
	}
}
