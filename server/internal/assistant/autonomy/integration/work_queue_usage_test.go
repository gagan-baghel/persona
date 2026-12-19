package integration_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant"
	"github.com/nwverse/persona/server/internal/assistant/autonomy"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/platform/platformtest"
	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/settings"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/modapi"
)

type launcherUsageRead struct {
	bounds []time.Time
	detail bool
	dirs   []string
}

type launcherUsageMemStore struct {
	*autonomyMemStore
	mu    sync.Mutex
	rows  []db.UsageDirSpan
	err   error
	block bool
	reads []launcherUsageRead
}

func (m *launcherUsageMemStore) UsageDirSpans(ctx context.Context, bounds []time.Time, detail bool, dirs []string) ([]db.UsageDirSpan, error) {
	m.mu.Lock()
	m.reads = append(m.reads, launcherUsageRead{bounds: append([]time.Time(nil), bounds...), detail: detail, dirs: dirs})
	block, rows, err := m.block, m.rows, m.err
	m.mu.Unlock()
	if block {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return rows, err
}

func (m *launcherUsageMemStore) setOutcome(rows []db.UsageDirSpan, err error, block bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.rows, m.err, m.block = rows, err, block
}

func (m *launcherUsageMemStore) lastReads() []launcherUsageRead {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]launcherUsageRead(nil), m.reads...)
}

func usageSpan(launcher, model string, input, cacheWrite, cacheRead, output int64) db.UsageDirSpan {
	return db.UsageDirSpan{
		Machine: "box", Dir: "/code/app", Agent: "claude", Model: model, Launcher: launcher,
		Input: input, CacheWrite: cacheWrite, CacheRead: cacheRead, Output: output, Requests: 1,
	}
}

func newUsageService(t *testing.T, tier string, groups []models.LauncherGroup, rows ...db.UsageDirSpan) (*assistant.Service, *launcherUsageMemStore) {
	t.Helper()
	ctx := context.Background()
	base := &autonomyMemStore{MemStore: &platformtest.MemStore{}}
	st := &launcherUsageMemStore{autonomyMemStore: base, rows: rows}
	seedScheduledUsageSettings(t, ctx, st, tier, groups)
	hub := newAutonomyTestHub(assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true, Reachable: true})
	svc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     hub,
		Devices: &autonomyTestDevices{hub: hub},
		Store:   func() assistant.Store { return st },
		Modules: []modapi.Module{},
		Logf:    func(string, ...any) {},
	})
	return svc, st
}

func seedScheduledUsageSettings(t *testing.T, ctx context.Context, st assistant.Store, tier string, groups []models.LauncherGroup) {
	t.Helper()
	if err := st.PutSetting(ctx, "assistant", map[string]any{
		"machine_id":           "server",
		"main":                 "main-sess",
		"orchestration_policy": tier,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, "assistant.admission", map[string]any{
		"launcher_groups": groups,
	}); err != nil {
		t.Fatal(err)
	}
	if err := st.PutSetting(ctx, schedule.TasksKey, []schedule.Task{
		{ID: "sched_usage", Title: "Hourly patrol", RunSessionID: "iso-sched"},
	}); err != nil {
		t.Fatal(err)
	}
}

func extractWorkQueueLines(t *testing.T, contextText string) []string {
	t.Helper()
	const open, end = "<persona-work-queue>\n", "\n</persona-work-queue>"
	start := strings.Index(contextText, open)
	stop := strings.Index(contextText, end)
	if start < 0 || stop <= start {
		t.Fatalf("missing <persona-work-queue> block in:\n%s", contextText)
	}
	return strings.Split(contextText[start+len(open):stop], "\n")
}

func filterLines(lines []string, part string) []string {
	var out []string
	for _, line := range lines {
		if strings.Contains(line, part) {
			out = append(out, line)
		}
	}
	return out
}

func TestWorkQueueShowsLauncherGroupUsage(t *testing.T) {
	pool := models.LauncherGroup{Name: "pool", Launchers: []string{"work", "work-2"}, Cap: 2}
	spare := models.LauncherGroup{Name: "spare", Launchers: []string{"side"}, Cap: 1}
	svc, st := newUsageService(t, settings.OrchestrationAutonomous, []models.LauncherGroup{pool, spare},
		usageSpan("work", "model-a", 100, 20, 3, 7),    // 130
		usageSpan("work-2", "model-a", 1000, 0, 0, 0),  // 1000
		usageSpan("work-2", "model-b", 5000, 0, 0, 50), // 5050
		usageSpan("work", "model-c", 1, 0, 0, 0),       // 1
		usageSpan("work", "model-d", 0, 0, 0, 2),       // 2: fourth model not named
		usageSpan("side", "model-x", 40, 0, 0, 2),      // 42
	)
	before := time.Now()
	res := svc.Context(context.Background(), assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"})
	lines := extractWorkQueueLines(t, res.Text)

	if got := filterLines(lines, `group "pool"`); len(got) != 1 ||
		got[0] != `Tokens past hour, group "pool": 6183; top models: model-b, model-a, model-d` {
		t.Fatalf("pool line = %q", got)
	}
	if got := filterLines(lines, `group "spare"`); len(got) != 1 ||
		got[0] != `Tokens past hour, group "spare": 42; top models: model-x` {
		t.Fatalf("spare line = %q", got)
	}
	if got := filterLines(lines, "not in any group"); len(got) != 1 || got[0] != "Tokens past hour, not in any group: 0" {
		t.Fatalf("line for usage outside every group = %q", got)
	}
	at := func(part string) int {
		for i, line := range lines {
			if strings.Contains(line, part) {
				return i
			}
		}
		t.Fatalf("no line with %q in %q", part, lines)
		return -1
	}
	poolIdx, spareIdx, outsideIdx, activeIdx := at(`group "pool"`), at(`group "spare"`), at("not in any group"), at("Active tasks")
	if spareIdx != poolIdx+1 || outsideIdx != spareIdx+1 || outsideIdx >= activeIdx {
		t.Fatalf("order of lines: %q", lines)
	}

	reads := st.lastReads()
	if len(reads) != 1 {
		t.Fatalf("%d usage reads for one block, want 1", len(reads))
	}
	read := reads[0]
	if !read.detail || read.dirs != nil || len(read.bounds) != 2 || read.bounds[1].Sub(read.bounds[0]) != autonomy.LauncherUsageWindow ||
		read.bounds[1].Before(before) || read.bounds[1].After(time.Now()) {
		t.Fatalf("usage read = %+v, want the hour up to now, with detail, over every directory", read)
	}

	// Guided policy emits no work-queue block and makes no usage read.
	guidedSvc, guidedSt := newUsageService(t, settings.OrchestrationGuided, []models.LauncherGroup{pool}, usageSpan("work", "model-a", 10, 0, 0, 0))
	if res := guidedSvc.Context(context.Background(), assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"}); strings.Contains(res.Text, "<persona-work-queue>") {
		t.Fatalf("guided policy unexpectedly included work queue:\n%s", res.Text)
	}
	if len(guidedSt.lastReads()) != 0 {
		t.Fatalf("guided policy made %d usage reads, want 0", len(guidedSt.lastReads()))
	}
}

func TestWorkQueueLauncherUsageOutsideEveryGroup(t *testing.T) {
	pool := models.LauncherGroup{Name: "pool", Launchers: []string{"work", "work-2"}, Cap: 2}
	svc, _ := newUsageService(t, settings.OrchestrationAutonomous, []models.LauncherGroup{pool},
		usageSpan("", "model-a", 300, 0, 0, 0),
		usageSpan("free", "model-b", 30, 0, 0, 3),
		usageSpan("work", "model-a", 9, 0, 0, 0),
	)
	lines := extractWorkQueueLines(t, svc.Context(context.Background(), assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"}).Text)
	if got := filterLines(lines, "not in any group"); len(got) != 1 ||
		got[0] != "Tokens past hour, not in any group: 333; top models: model-a, model-b" {
		t.Fatalf("line for usage outside every group = %q", got)
	}
	if got := filterLines(lines, `group "pool"`); len(got) != 1 || got[0] != `Tokens past hour, group "pool": 9; top models: model-a` {
		t.Fatalf("pool line = %q", got)
	}

	// With no group configured there is only that line.
	noGroupSvc, _ := newUsageService(t, settings.OrchestrationAutonomous, nil,
		usageSpan("", "model-a", 300, 0, 0, 0),
		usageSpan("free", "model-b", 30, 0, 0, 3),
		usageSpan("work", "model-a", 9, 0, 0, 0),
	)
	lines = extractWorkQueueLines(t, noGroupSvc.Context(context.Background(), assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"}).Text)
	if got := filterLines(lines, "Tokens past hour"); len(got) != 1 ||
		got[0] != "Tokens past hour, not in any group: 342; top models: model-a, model-b" {
		t.Fatalf("lines without groups = %q", got)
	}
}

func TestWorkQueueLauncherUsageCountsEveryRowUnderItsLauncher(t *testing.T) {
	pool := models.LauncherGroup{Name: "pool", Launchers: []string{"work", "work-2"}, Cap: 2}
	review := usageSpan("work", "model-review", 0, 0, 700, 77)
	review.Machine, review.Dir, review.Agent = "other-box", "/tmp/review-checkout", "codex"
	svc, _ := newUsageService(t, settings.OrchestrationAutonomous, []models.LauncherGroup{pool},
		usageSpan("work", "model-a", 10, 0, 0, 0),
		review,
	)
	lines := extractWorkQueueLines(t, svc.Context(context.Background(), assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"}).Text)
	if got := filterLines(lines, `group "pool"`); len(got) != 1 ||
		got[0] != `Tokens past hour, group "pool": 787; top models: model-review, model-a` {
		t.Fatalf("pool line = %q", got)
	}
}

func TestWorkQueueLauncherUsageShowsThreeGroupsAndBoundsRunes(t *testing.T) {
	var groups []autonomy.LauncherUsageGroup
	var rows []autonomy.LauncherUsageRow
	for i := range 5 {
		launcher := fmt.Sprintf("launcher-%d", i)
		groups = append(groups, autonomy.NewLauncherUsageGroup(
			fmt.Sprintf("group-%d-%s", i, strings.Repeat("n", 40)), []string{launcher}))
		for m := range 4 {
			rows = append(rows, autonomy.NewLauncherUsageRow(launcher, fmt.Sprintf("model-%d-%s", m, strings.Repeat("m", 60)),
				int64(1_000_000_000_000*(i+1)+m), 0, 0, 0))
		}
	}
	rows = append(rows, autonomy.NewLauncherUsageRow("", strings.Repeat("o", 90), 5, 0, 0, 0))
	lines := autonomy.FormatLauncherGroupUsage(groups, rows)
	if len(lines) != 5 {
		t.Fatalf("usage lines = %q, want three groups, outside every group, and overflow note", lines)
	}
	for i, want := range []string{`group "group-4-`, `group "group-3-`, `group "group-2-`, "not in any group", "+2 more groups"} {
		if !strings.Contains(lines[i], want) {
			t.Fatalf("line %d = %q, want %q", i, lines[i], want)
		}
	}
	if lines[4] != "+2 more groups" {
		t.Fatalf("note = %q", lines[4])
	}
	total := len(lines) - 1
	for _, line := range lines {
		n := utf8.RuneCountInString(line)
		if n > autonomy.LauncherUsageLineRunes {
			t.Fatalf("%d runes in %q, want at most %d", n, line, autonomy.LauncherUsageLineRunes)
		}
		total += n
	}
	if total+1 > 600 {
		t.Fatalf("usage lines take %d runes with their breaks, want at most 600", total+1)
	}
	if !strings.Contains(lines[0], `"group-4-nnnnnnnnnnn…"`) {
		t.Fatalf("group name not cut to %d runes: %q", autonomy.LauncherUsageNameRunes, lines[0])
	}
	if !strings.Contains(lines[0], "top models: model-3-mmmmmmmmmmmmmmmmmmm…, model-2-") {
		t.Fatalf("model names not cut to %d runes, most used first: %q", autonomy.LauncherUsageModelRunes, lines[0])
	}

	// Idle groups preserve setting order while still counting toward the shown/hidden group total.
	idleLines := autonomy.FormatLauncherGroupUsage(groups, []autonomy.LauncherUsageRow{
		autonomy.NewLauncherUsageRow("launcher-4", "model-a", 8, 0, 0, 0),
	})
	if len(idleLines) != 5 || !strings.Contains(idleLines[0], `group "group-4-`) || !strings.HasSuffix(idleLines[1], ": 0") ||
		!strings.Contains(idleLines[1], `group "group-0-`) || idleLines[4] != "+2 more groups" {
		t.Fatalf("usage lines with idle groups = %q", idleLines)
	}
}

func TestWorkQueueWithoutReadableUsage(t *testing.T) {
	ctx := context.Background()
	pool := models.LauncherGroup{Name: "pool", Launchers: []string{"work", "work-2"}, Cap: 2}
	svc, st := newUsageService(t, settings.OrchestrationAutonomous, []models.LauncherGroup{pool}, usageSpan("work", "model-a", 10, 0, 0, 0))

	checkFallback := func(t *testing.T, s *assistant.Service) {
		t.Helper()
		lines := extractWorkQueueLines(t, s.Context(ctx, assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"}).Text)
		if got := filterLines(lines, "Tokens past hour"); len(got) != 0 {
			t.Fatalf("usage lines without readable usage: %q", got)
		}
		if got := filterLines(lines, "more groups"); len(got) != 0 {
			t.Fatalf("hidden-group note without usage lines: %q", got)
		}
		if len(filterLines(lines, "Active tasks: 0")) != 1 || len(filterLines(lines, "Workspace queue: 0")) != 1 {
			t.Fatalf("the rest of the block changed: %q", lines)
		}
	}

	if got := filterLines(extractWorkQueueLines(t, svc.Context(ctx, assistant.ContextParams{MachineID: "server", SessionID: "iso-sched"}).Text), "Tokens past hour"); len(got) != 2 {
		t.Fatalf("usage lines while the read works = %q", got)
	}

	st.setOutcome(nil, errors.New("usage table unavailable"), false)
	checkFallback(t, svc)

	st.setOutcome(nil, nil, true)
	started := time.Now()
	checkFallback(t, svc)
	if took := time.Since(started); took < autonomy.LauncherUsageTimeout || took > autonomy.LauncherUsageTimeout+30*time.Second {
		t.Fatalf("a read that never answers held the block for %v, want about %v", took, autonomy.LauncherUsageTimeout)
	}

	// Store without UsageDirSpans omits usage lines cleanly.
	plainSt := &autonomyMemStore{MemStore: &platformtest.MemStore{}}
	seedScheduledUsageSettings(t, ctx, plainSt, settings.OrchestrationAutonomous, []models.LauncherGroup{pool})
	hub := newAutonomyTestHub(assistant.Device{ID: "server", Name: "Server", Home: "/home/dev", Online: true, Reachable: true})
	plainSvc := assistant.New(assistant.Options{
		ID:      "assistant",
		Hub:     hub,
		Devices: &autonomyTestDevices{hub: hub},
		Store:   func() assistant.Store { return plainSt },
		Modules: []modapi.Module{},
		Logf:    func(string, ...any) {},
	})
	checkFallback(t, plainSvc)
}
