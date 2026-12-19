package node

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/host"
	"github.com/nwverse/persona/server/internal/proto"
)

func foregroundTestSession(at time.Time) proto.Session {
	return proto.Session{SessionID: "s1", PaneID: "w1:p1", Agent: "claude",
		Status: proto.StatusWorking, UpdatedAt: at, Rev: 100}
}

func sampleForeground(t *testing.T, w *foregroundStallWatch, rows []proto.Session, at time.Time, text string, err error) {
	t.Helper()
	probe := w.observe(rows, at, nil)
	if probe == nil {
		t.Fatal("eligible pane did not get a sample")
	}
	w.finish(probe, at, text, err)
}

func TestForegroundStallNeedsContinuousQuiet(t *testing.T) {
	now := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	rows := []proto.Session{foregroundTestSession(now.Add(-time.Hour))}
	var w foregroundStallWatch
	if p := w.observe(rows, now, nil); p != nil || rows[0].ForegroundStalledSince != 0 {
		t.Fatal("old transcript alone cannot establish a stall or trigger an immediate read")
	}
	first := now.Add(foregroundStallEvery)
	frames := []string{"✶ Thinking… (49s · ↓ 13 tokens)", "✻ Thinking… (1m 19s · ↓ 30 tokens)"}
	for i := 0; i <= int(foregroundStallAfter/foregroundStallEvery); i++ {
		at := first.Add(time.Duration(i) * foregroundStallEvery)
		sampleForeground(t, &w, rows, at, frames[i%len(frames)], nil)
		if p := w.observe(rows, at.Add(time.Second), nil); p != nil {
			t.Fatal("pane was read again inside the throttle interval")
		}
		var want proto.UnixTime32
		if at.Sub(first) >= foregroundStallAfter {
			want = proto.UnixTime32Of(first)
		}
		if got := rows[0].ForegroundStalledSince; got != want {
			t.Fatalf("since at %v = %v, want %v", at, got, want)
		}
	}
	at := first.Add(foregroundStallAfter + foregroundStallEvery)
	sampleForeground(t, &w, rows, at, frames[0]+"\nerror: tests failed", nil)
	w.observe(rows, at.Add(time.Second), nil)
	if rows[0].ForegroundStalledSince != 0 {
		t.Fatal("substantive pane output must clear the alert")
	}
}

func TestForegroundStallClearsOnLostEvidence(t *testing.T) {
	start := time.Date(2026, 12, 5, 1, 2, 3, 0, time.UTC)
	const text = "• Working (40s • esc to interrupt)"
	claudeDialog, err := os.ReadFile("../screen/testdata/claude-2.1.316-danger-rm-120.txt")
	if err != nil {
		t.Fatal(err)
	}
	codexDialog, err := os.ReadFile("../screen/testdata/codex-0.163.0-exec-approval-120.txt")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(*proto.Session)
		child  bool
		prompt bool
		screen string
		err    error
	}{
		{name: "transcript timestamp", change: func(s *proto.Session) { s.UpdatedAt = s.UpdatedAt.Add(time.Second) }},
		{name: "activity even before updated_at", change: func(s *proto.Session) {
			at := s.UpdatedAt.Add(-time.Second)
			s.ActivityAt = &at
		}},
		{name: "transcript revision", change: func(s *proto.Session) { s.Rev++ }},
		{name: "turn ended", change: func(s *proto.Session) { s.Status = proto.StatusDone }},
		{name: "background working", change: func(s *proto.Session) { s.BackgroundWorking = true }},
		{name: "pending card", change: func(s *proto.Session) { s.PendingInteractions = 1 }},
		{name: "live prompt bookkeeping", prompt: true},
		{name: "subagent", change: func(s *proto.Session) { s.Subagents = []proto.Subagent{{Running: true}} }},
		{name: "separately listed child", child: true},
		{name: "workflow", change: func(s *proto.Session) { s.Workflows = []proto.Workflow{{Status: proto.WorkflowRunning}} }},
		{name: "shell", change: func(s *proto.Session) { s.Background = []proto.BackgroundTask{{Kind: proto.BackgroundTaskKindShell}} }},
		{name: "pane changed", change: func(s *proto.Session) { s.PaneID = "w1:p2" }},
		{name: "pane removed", change: func(s *proto.Session) { s.PaneID = "" }},
		{name: "missing transcript", change: func(s *proto.Session) { s.UpdatedAt, s.Rev = time.Time{}, 0 }},
		{name: "Claude permission overlay", screen: string(claudeDialog)},
		{name: "Codex approval overlay", screen: string(codexDialog)},
		{name: "Codex background terminal", screen: "• Working (12s • esc to interrupt) · 1 background terminal running · /ps to view"},
		{name: "failed capture", err: errors.New("pane unavailable")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := foregroundStallWatch{after: foregroundStallEvery}
			rows := []proto.Session{foregroundTestSession(start.Add(-time.Minute))}
			if tc.name == "Codex approval overlay" || tc.name == "Codex background terminal" {
				rows[0].Agent = "codex"
			}
			w.observe(rows, start, nil)
			sampleForeground(t, &w, rows, start.Add(foregroundStallEvery), text, nil)
			sampleForeground(t, &w, rows, start.Add(2*foregroundStallEvery), text, nil)
			w.observe(rows, start.Add(2*foregroundStallEvery+time.Second), nil)
			if rows[0].ForegroundStalledSince == 0 {
				t.Fatal("test setup did not reach a stall")
			}
			if tc.change != nil {
				tc.change(&rows[0])
			}
			if tc.child {
				rows = append(rows, proto.Session{SessionID: "child", ParentSessionID: "s1", Status: proto.StatusWorking})
			}
			at := start.Add(3 * foregroundStallEvery)
			if tc.screen != "" || tc.err != nil {
				sampleForeground(t, &w, rows, at, tc.screen, tc.err)
			}
			w.observe(rows, at.Add(time.Second), func(*proto.Session) bool { return tc.prompt })
			if rows[0].ForegroundStalledSince != 0 {
				t.Fatal("alert survived loss of evidence or progress")
			}
		})
	}
}

func TestForegroundStallRejectsStaleReadsAndObservationGaps(t *testing.T) {
	start := time.Date(2026, 12, 5, 0, 0, 0, 0, time.UTC)
	rows := []proto.Session{foregroundTestSession(start)}
	w := foregroundStallWatch{after: foregroundStallEvery}
	w.observe(rows, start, nil)
	at := start.Add(foregroundStallEvery)
	old := w.observe(rows, at, nil)
	if old == nil {
		t.Fatal("first probe missing")
	}
	rows[0].Rev++
	w.observe(rows, at.Add(time.Second), nil)
	w.finish(old, at.Add(2*time.Second), "✶ Thinking… (5s)", nil)
	at = at.Add(2 * foregroundStallEvery)
	sampleForeground(t, &w, rows, at, "✻ Thinking… (10s)", nil)
	w.observe(rows, at.Add(time.Second), nil)
	if rows[0].ForegroundStalledSince != 0 {
		t.Fatal("a capture from before transcript progress was reused")
	}
	at = at.Add(foregroundStallEvery)
	sampleForeground(t, &w, rows, at, "✶ Thinking… (40s)", nil)
	w.observe(rows, at.Add(time.Second), nil)
	if rows[0].ForegroundStalledSince == 0 {
		t.Fatal("expected a stall from current observations")
	}
	w.observe(rows, at.Add(foregroundStallAfter), nil)
	if rows[0].ForegroundStalledSince != 0 {
		t.Fatal("alert survived a gap in pane observations")
	}
}

type foregroundReadOnlyHost struct {
	host.Host // any call other than Kind and Read fails the test
	calls     int
}

func (*foregroundReadOnlyHost) Kind() string { return host.Herdr }

func (h *foregroundReadOnlyHost) Read(_ context.Context, _ host.PaneRef, opts host.ReadOpts) (string, error) {
	h.calls++
	if opts.Source != "visible" || opts.ANSI {
		return "", errors.New("wrong pane read")
	}
	return "⠹ Working (30s)", nil
}

func TestForegroundStallProbeOnlyReadsPane(t *testing.T) {
	h := &foregroundReadOnlyHost{}
	n := Node{hosts: host.NewRegistry(h)}
	now := time.Now()
	rows := []proto.Session{foregroundTestSession(now)}
	n.foregroundStall.observe(rows, now.Add(-foregroundStallEvery), nil)
	probe := n.foregroundStall.observe(rows, now, nil)
	if probe == nil {
		t.Fatal("missing probe")
	}
	n.captureForegroundStall(probe)
	if h.calls != 1 || n.foregroundStall.observe(rows, now.Add(time.Second), nil) != nil {
		t.Fatal("probe did not make exactly one throttled read")
	}
}
