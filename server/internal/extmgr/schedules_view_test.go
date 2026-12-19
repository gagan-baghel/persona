package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/jsonsubset"
)

// scheduleViewPackageDir writes an installable schedules package whose test binary is the PERSONA_TEST_PLUGIN=schedules
// fixture, with l10n/<lang>.json files translating the job titles. titles maps a server language to job id -> title.
func scheduleViewPackageDir(t *testing.T, id, schedulesJSON string, titles map[i18n.Lang]map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	manifest := `{"manifest_version":1,"id":` + jsonString(id) + `,"name":"Schedule View ` + id + `","version":"1.0.0",
		"engines":{"extension_protocol":1},"activation_events":["on_startup","on_call"],
		"runtime":{"command":{` + jsonString(runtime.GOOS+"-"+runtime.GOARCH) + `:"schedule"}},
		"contributes":{"schedules":` + schedulesJSON + `}}`
	if err := os.WriteFile(filepath.Join(dir, extension.ManifestFile), []byte(manifest), 0o644); err != nil {
		t.Fatal(err)
	}
	wrapper := "#!/bin/sh\nPERSONA_TEST_PLUGIN=schedules exec " + jsonString(self) + ` "$@"` + "\n"
	if err := os.WriteFile(filepath.Join(dir, "schedule"), []byte(wrapper), 0o755); err != nil {
		t.Fatal(err)
	}
	for lang, jobTitles := range titles {
		ld := filepath.Join(dir, extension.L10nDir)
		if err := os.MkdirAll(ld, 0o755); err != nil {
			t.Fatal(err)
		}
		raw, err := json.Marshal(map[string]map[string]string{"schedules": jobTitles})
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(ld, string(lang)+".json"), raw, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// seedScheduleViewRow inserts a row directly into the in-memory schedule store (the view tests own their rows).
func seedScheduleViewRow(t *testing.T, mem *memScheduleStore, row db.ExtensionScheduleRow) {
	t.Helper()
	if row.Runs == nil {
		row.Runs = json.RawMessage(`[]`)
	}
	mem.mu.Lock()
	defer mem.mu.Unlock()
	cp := row
	mem.rows[row.ExtensionScheduleKey] = &cp
}

func scheduleViewByID(t *testing.T, views []extwire.ExtensionScheduleView, id string) extwire.ExtensionScheduleView {
	t.Helper()
	for _, v := range views {
		if string(v.ID) == id {
			return v
		}
	}
	t.Fatalf("schedule view %q missing from %d views", id, len(views))
	return extwire.ExtensionScheduleView{}
}

// TestScheduleViewsMultilingualRows covers the happy path the slice exists for: every manifest job gets a view in
// manifest order with a translated title, the typed rule and server words in en/zh-Hans/ja, the on state with next_run,
// a live-lease synthesized running record, and the newest closed records for ok (with start delay and run time),
// failed (with the kept error code) and skipped/missed. Every marshalled view holds to the generated wire schema.
func TestScheduleViewsMultilingualRows(t *testing.T) {
	h, _ := extensionTestHub(t)
	_, mem, clk := newTestScheduleScheduler(t, h)
	const id = "view-multi"
	// Manifest own titles are deliberately plain English; the l10n files carry the owner-facing titles per language.
	schedulesJSON := `[
		{"id":"water","title":"Water job","every_minutes":30},
		{"id":"digest","title":"Morning job","cron":"0 7 * * 1-5","durable":true},
		{"id":"failedjob","title":"Failed job","every_minutes":60},
		{"id":"missedjob","title":"Missed job","cron":"0 6 * * *"},
		{"id":"livejob","title":"Live job","every_minutes":5}]`
	titles := map[i18n.Lang]map[string]string{
		i18n.En:     {"water": "Water reminders", "digest": "Morning check", "failedjob": "Import reports", "missedjob": "Night digest", "livejob": "Live ping"},
		i18n.ZhHans: {"water": "浇水提醒", "digest": "晨间检查", "failedjob": "导入报告", "missedjob": "夜间摘要", "livejob": "实时心跳"},
		i18n.Ja:     {"water": "水やりリマインダー", "digest": "朝の確認", "failedjob": "レポート取り込み", "missedjob": "夜間ダイジェスト", "livejob": "ライブ ping"},
	}
	dir := scheduleViewPackageDir(t, id, schedulesJSON, titles)
	installForTest(t, h, dir)
	p := h.extensions.reg.Get(id)
	if p == nil {
		t.Fatal("installed extension missing")
	}
	if len(p.Full.Schedules()) != 5 {
		t.Fatalf("full manifest schedules = %d, want 5", len(p.Full.Schedules()))
	}

	now := clk.now()
	// water: on, next due in 30 minutes; newest record ok with measured delay and duration.
	waterDue := now.Add(-10 * time.Minute)
	waterStarted := waterDue.Add(250 * time.Millisecond)
	waterFinished := waterStarted.Add(5 * time.Second)
	waterOK := scheduleRecord("run-water-1", waterDue, waterStarted, waterFinished,
		extwire.ExtensionScheduleRunStatusOk, 1, "", "")
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "water"),
		InstalledAt:          now, Trigger: "every:30", NextDue: now.Add(30 * time.Minute),
		Runs: mustRecordsJSON(t, waterOK),
	})
	// digest: on, cron rule; newest record failed with a kept safe error code.
	digestDue := now.Add(-2 * time.Hour)
	digestFail := scheduleRecord("run-digest-1", digestDue, digestDue.Add(100*time.Millisecond), digestDue.Add(2*time.Second),
		extwire.ExtensionScheduleRunStatusFailed, 1, "reminder_failed", "")
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "digest"),
		InstalledAt:          now, Trigger: "cron:0 7 * * 1-5", NextDue: now.Add(12 * time.Hour),
		Runs: mustRecordsJSON(t, digestFail),
	})
	// failedjob: on; newest record failed too? No — failedjob carries the ok-with-timings? Keep the ok record on water;
	// failedjob has no history yet (omitted last_run).
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "failedjob"),
		InstalledAt:          now, Trigger: "every:60", NextDue: now.Add(time.Hour),
	})
	// missedjob: on; newest record skipped/missed with no start.
	missedDue := now.Add(-40 * time.Minute)
	missedSkip := scheduleRecord("run-missed-1", missedDue, time.Time{}, time.Time{},
		extwire.ExtensionScheduleRunStatusSkipped, 1, "", extwire.ExtensionScheduleSkipReasonMissed)
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "missedjob"),
		InstalledAt:          now, Trigger: "cron:0 6 * * *", NextDue: now.Add(22 * time.Hour),
		Runs: mustRecordsJSON(t, missedSkip),
	})
	// livejob: an open occurrence with a live lease is synthesized as running.
	liveDue := now.Add(-2 * time.Minute)
	liveStarted := now.Add(-90 * time.Second)
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "livejob"),
		InstalledAt:          now, Trigger: "every:5", NextDue: now.Add(3 * time.Minute),
		RunID: "20261205T100000Z-abcd12", RunDue: liveDue, Attempt: 1,
		LeaseToken: "lease-token-1", LeaseUntil: now.Add(3 * time.Minute), StartedAt: liveStarted,
		Runs: json.RawMessage(`[]`),
	})

	root := scheduleViewSchemaRoot(t)
	wantWords := map[i18n.Lang]map[extwire.ExtensionScheduleRunStatus]string{
		i18n.En:     {extwire.ExtensionScheduleRunStatusOk: "Done", extwire.ExtensionScheduleRunStatusFailed: "Failed", extwire.ExtensionScheduleRunStatusSkipped: "Skipped", extwire.ExtensionScheduleRunStatusRunning: "Running"},
		i18n.ZhHans: {extwire.ExtensionScheduleRunStatusOk: "已完成", extwire.ExtensionScheduleRunStatusFailed: "失败", extwire.ExtensionScheduleRunStatusSkipped: "已跳过", extwire.ExtensionScheduleRunStatusRunning: "运行中"},
		i18n.Ja:     {extwire.ExtensionScheduleRunStatusOk: "完了", extwire.ExtensionScheduleRunStatusFailed: "失敗", extwire.ExtensionScheduleRunStatusSkipped: "スキップ", extwire.ExtensionScheduleRunStatusRunning: "実行中"},
	}
	wantRuleText := map[i18n.Lang]string{
		i18n.En: "Every 30 minutes", i18n.ZhHans: "每 30 分钟", i18n.Ja: "30 分ごと",
	}
	wantTitle := map[i18n.Lang]map[string]string{
		i18n.En:     titles[i18n.En],
		i18n.ZhHans: titles[i18n.ZhHans],
		i18n.Ja:     titles[i18n.Ja],
	}

	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		views := h.extensions.scheduleViews(context.Background(), p, l)
		if len(views) != 5 {
			t.Fatalf("%s: %d views, want 5: %+v", l, len(views), views)
		}
		// Manifest order is kept.
		wantOrder := []string{"water", "digest", "failedjob", "missedjob", "livejob"}
		for i, wantID := range wantOrder {
			if string(views[i].ID) != wantID {
				t.Fatalf("%s: view %d id = %q, want %q", l, i, views[i].ID, wantID)
			}
		}
		for _, v := range views {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if problem := checkScheduleViewSchema(t, root, raw); problem != "" {
				t.Errorf("%s/%s schema violation: %s\n%s", l, v.ID, problem, raw)
			}
		}

		water := scheduleViewByID(t, views, "water")
		if water.Title != wantTitle[l]["water"] {
			t.Errorf("%s water title = %q, want %q", l, water.Title, wantTitle[l]["water"])
		}
		if water.State != extwire.ExtensionScheduleStateOn {
			t.Errorf("%s water state = %q, want on", l, water.State)
		}
		if water.Rule.Kind != extwire.ExtensionScheduleRuleKindInterval || water.Rule.EveryMinutes != 30 || water.Rule.Cron != "" {
			t.Errorf("%s water rule = %+v", l, water.Rule)
		}
		if water.RuleText != wantRuleText[l] {
			t.Errorf("%s water rule_text = %q, want %q", l, water.RuleText, wantRuleText[l])
		}
		if !water.NextRun.Equal(now.Add(30 * time.Minute)) {
			t.Errorf("%s water next_run = %v, want %v", l, water.NextRun, now.Add(30*time.Minute))
		}
		if water.LastRun == nil || water.LastRun.Status != extwire.ExtensionScheduleRunStatusOk {
			t.Fatalf("%s water last run = %+v, want ok", l, water.LastRun)
		}
		if water.LastRun.StatusText != wantWords[l][extwire.ExtensionScheduleRunStatusOk] {
			t.Errorf("%s water status_text = %q, want %q", l, water.LastRun.StatusText, wantWords[l][extwire.ExtensionScheduleRunStatusOk])
		}
		if water.LastRun.StartDelayMs == nil || *water.LastRun.StartDelayMs != 250 {
			t.Errorf("%s water start_delay_ms = %v, want 250", l, water.LastRun.StartDelayMs)
		}
		if water.LastRun.DurationMs == nil || *water.LastRun.DurationMs != 5000 {
			t.Errorf("%s water duration_ms = %v, want 5000", l, water.LastRun.DurationMs)
		}

		digestItem := p.Full.Schedules()[1]
		digest := scheduleViewByID(t, views, "digest")
		if digest.Title != wantTitle[l]["digest"] {
			t.Errorf("%s digest title = %q", l, digest.Title)
		}
		if digest.Rule.Kind != extwire.ExtensionScheduleRuleKindCron || digest.Rule.Cron != "0 7 * * 1-5" || digest.Rule.EveryMinutes != 0 {
			t.Errorf("%s digest rule = %+v", l, digest.Rule)
		}
		if !digest.Durable {
			t.Errorf("%s digest durable must be true", l)
		}
		// The cron rule words are exactly the shared ScheduleRuleText output in this language.
		if want := extension.ScheduleRuleText(l, digestItem); digest.RuleText != want || want == i18n.T(l, "extension-schedules.cron_custom") {
			t.Errorf("%s digest rule_text = %q, want ScheduleRuleText %q", l, digest.RuleText, want)
		}
		if digest.LastRun == nil || digest.LastRun.Status != extwire.ExtensionScheduleRunStatusFailed {
			t.Fatalf("%s digest last run = %+v, want failed", l, digest.LastRun)
		}
		if digest.LastRun.StatusText != wantWords[l][extwire.ExtensionScheduleRunStatusFailed] {
			t.Errorf("%s digest status_text = %q, want %q", l, digest.LastRun.StatusText, wantWords[l][extwire.ExtensionScheduleRunStatusFailed])
		}
		if string(digest.LastRun.ErrorCode) != "reminder_failed" {
			t.Errorf("%s digest error_code = %q", l, digest.LastRun.ErrorCode)
		}

		failedjob := scheduleViewByID(t, views, "failedjob")
		if failedjob.LastRun != nil {
			t.Errorf("%s failedjob has no history but last_run = %+v", l, failedjob.LastRun)
		}
		if failedjob.NextRun.IsZero() {
			t.Errorf("%s failedjob on state must carry next_run", l)
		}

		missed := scheduleViewByID(t, views, "missedjob")
		if missed.LastRun == nil || missed.LastRun.Status != extwire.ExtensionScheduleRunStatusSkipped {
			t.Fatalf("%s missed last run = %+v, want skipped", l, missed.LastRun)
		}
		if missed.LastRun.SkipReason != extwire.ExtensionScheduleSkipReasonMissed {
			t.Errorf("%s missed skip_reason = %q", l, missed.LastRun.SkipReason)
		}
		if missed.LastRun.StatusText != wantWords[l][extwire.ExtensionScheduleRunStatusSkipped] {
			t.Errorf("%s missed status_text = %q, want %q", l, missed.LastRun.StatusText, wantWords[l][extwire.ExtensionScheduleRunStatusSkipped])
		}
		if missed.LastRun.StartDelayMs != nil {
			t.Errorf("%s missed run never started: start_delay_ms must be absent", l)
		}

		live := scheduleViewByID(t, views, "livejob")
		if live.LastRun == nil || live.LastRun.Status != extwire.ExtensionScheduleRunStatusRunning {
			t.Fatalf("%s live last run = %+v, want synthesized running", l, live.LastRun)
		}
		lr := live.LastRun
		if string(lr.Run) != "20261205T100000Z-abcd12" || lr.Attempt != 1 {
			t.Errorf("%s running identity = run %q attempt %d", l, lr.Run, lr.Attempt)
		}
		if !lr.Due.Equal(liveDue) || !lr.Started.Equal(liveStarted) {
			t.Errorf("%s running times = due %v started %v", l, lr.Due, lr.Started)
		}
		// The synthesized running record carries the contracted start delay (started - due = 30 s = 30000 ms),
		// the same metric the pinned durable_retry_running fixture pins at 1000 ms.
		if lr.StartDelayMs == nil || *lr.StartDelayMs != 30000 {
			t.Errorf("%s running start_delay_ms = %v, want 30000 (started-due)", l, lr.StartDelayMs)
		}
		if lr.StatusText != wantWords[l][extwire.ExtensionScheduleRunStatusRunning] {
			t.Errorf("%s running status_text = %q, want %q", l, lr.StatusText, wantWords[l][extwire.ExtensionScheduleRunStatusRunning])
		}
		if !lr.Finished.IsZero() || lr.DurationMs != nil {
			t.Errorf("%s running record must omit finish/duration, got finished=%v duration=%v", l, lr.Finished, lr.DurationMs)
		}
	}
}

// TestScheduleLastRunRunningStartDelayPinsFixture holds the synthesized live-run shape to the pinned
// durable_retry_running case in spec/fixtures/extension-schedules/views.json: due 2026-12-04T08:00:00Z, started
// 08:00:01Z, attempt 2 -> start_delay_ms 1000, status running, with no finish or duration (the run is in flight).
func TestScheduleLastRunRunningStartDelayPinsFixture(t *testing.T) {
	due := time.Date(2026, 12, 4, 8, 0, 0, 0, time.UTC)
	started := due.Add(time.Second)
	now := started.Add(time.Minute) // the view clock is after the stamped start but inside the live lease
	row := db.ExtensionScheduleRow{
		RunID:      "20261204T080000Z-7f3a91",
		RunDue:     due,
		StartedAt:  started,
		Attempt:    2,
		LeaseToken: "lease-fixture",
		LeaseUntil: now.Add(3 * time.Minute),
		Runs:       json.RawMessage(`[]`),
	}
	run := scheduleLastRun(row, now, i18n.En)
	if run == nil {
		t.Fatal("scheduleLastRun returned nil for a row with a live lease")
	}
	if run.Status != extwire.ExtensionScheduleRunStatusRunning {
		t.Fatalf("status = %q, want running", run.Status)
	}
	if string(run.Run) != "20261204T080000Z-7f3a91" || run.Attempt != 2 {
		t.Errorf("identity = run %q attempt %d, want fixture run/attempt 2", run.Run, run.Attempt)
	}
	if run.StartDelayMs == nil || *run.StartDelayMs != 1000 {
		t.Errorf("start_delay_ms = %v, want 1000 (fixture durable_retry_running)", run.StartDelayMs)
	}
	if !run.Finished.IsZero() || run.DurationMs != nil {
		t.Errorf("running run must omit finish/duration, got finished=%v duration=%v", run.Finished, run.DurationMs)
	}
	if run.StatusText != "Running" {
		t.Errorf("status_text = %q, want Running", run.StatusText)
	}
	raw, err := json.Marshal(run)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if delay, _ := got["start_delay_ms"].(float64); delay != 1000 {
		t.Errorf("marshalled start_delay_ms = %v, want 1000; raw %s", got["start_delay_ms"], raw)
	}
}

// TestScheduleViewsStateOffAndHeld covers the server-computed state precedence from design section 8 and the slice
// steps: off when the extension is disabled or the job's own contribution switch is off (the item stays listed from
// the full manifest); held when setup is incomplete, the extension has a Problem, or this hub is a mesh member;
// on otherwise. Next_run is advertised only for on rows.
func TestScheduleViewsStateOffAndHeld(t *testing.T) {
	ctx := context.Background()

	t.Run("disabled extension is off and keeps last run", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		_, mem, clk := newTestScheduleScheduler(t, h)
		const id = "view-disabled"
		dir := scheduleViewPackageDir(t, id, `[{"id":"water","title":"Water","every_minutes":5}]`, nil)
		installForTest(t, h, dir)
		p := h.extensions.reg.Get(id)
		seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
			ExtensionScheduleKey: scheduleKey(id, "water"), InstalledAt: clk.now(), Trigger: "every:5",
			NextDue: clk.now().Add(5 * time.Minute), Runs: mustRecordsJSON(t, scheduleRecord(
				"run-off-1", clk.now().Add(-time.Minute), clk.now().Add(-50*time.Second), clk.now().Add(-40*time.Second),
				extwire.ExtensionScheduleRunStatusOk, 1, "", "")),
		})
		if err := h.extensions.reg.SetEnabled(ctx, id, false, "test"); err != nil {
			t.Fatal(err)
		}
		p = h.extensions.reg.Get(id)
		views := h.extensions.scheduleViews(ctx, p, i18n.En)
		v := scheduleViewByID(t, views, "water")
		if v.State != extwire.ExtensionScheduleStateOff {
			t.Fatalf("state = %q, want off", v.State)
		}
		if !v.NextRun.IsZero() {
			t.Errorf("off job must not advertise next_run, got %v", v.NextRun)
		}
		if v.LastRun == nil || v.LastRun.Status != extwire.ExtensionScheduleRunStatusOk {
			t.Errorf("off job keeps its newest last run: %+v", v.LastRun)
		}
	})

	t.Run("switched-off contribution stays listed as off", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		_, mem, clk := newTestScheduleScheduler(t, h)
		const id = "view-switch"
		dir := scheduleViewPackageDir(t, id, `[
			{"id":"water","title":"Water","every_minutes":5},
			{"id":"other","title":"Other","every_minutes":10}]`,
			map[i18n.Lang]map[string]string{i18n.En: {"water": "Water words", "other": "Other words"}})
		installForTest(t, h, dir)
		if err := h.extensions.reg.SetContribution(ctx, id, "schedules", "water", false, "test"); err != nil {
			t.Fatal(err)
		}
		p := h.extensions.reg.Get(id)
		for _, item := range p.Manifest.Schedules() {
			if item.ID.String() == "water" {
				t.Fatal("the switched-off job must be absent from the effective manifest")
			}
		}
		seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
			ExtensionScheduleKey: scheduleKey(id, "water"), InstalledAt: clk.now(), Trigger: "every:5",
			PausedAt: clk.now(), NextDue: time.Time{},
		})
		seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
			ExtensionScheduleKey: scheduleKey(id, "other"), InstalledAt: clk.now(), Trigger: "every:10",
			NextDue: clk.now().Add(10 * time.Minute),
		})
		views := h.extensions.scheduleViews(ctx, p, i18n.En)
		if len(views) != 2 {
			t.Fatalf("full manifest must list both jobs including the switched-off one: %+v", views)
		}
		water := scheduleViewByID(t, views, "water")
		if water.State != extwire.ExtensionScheduleStateOff {
			t.Errorf("switched-off job state = %q, want off", water.State)
		}
		if water.Title != "Water words" {
			t.Errorf("switched-off job still shows its translated title: %q", water.Title)
		}
		if !water.NextRun.IsZero() {
			t.Errorf("switched-off job must not show next_run")
		}
		other := scheduleViewByID(t, views, "other")
		if other.State != extwire.ExtensionScheduleStateOn || other.NextRun.IsZero() {
			t.Errorf("the still-on job must be on with next_run: %+v", other)
		}
	})

	t.Run("needs setup is held", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		_, mem, clk := newTestScheduleScheduler(t, h)
		const id = "view-setup"
		dir := scheduleSecretPackageDir(t, id, `[{"id":"job","title":"Job","every_minutes":5}]`)
		installForTest(t, h, dir)
		p := h.extensions.reg.Get(id)
		if missing := h.extensions.reg.Missing(ctx, p); len(missing) == 0 {
			t.Fatal("the required secret must make Missing non-empty")
		}
		seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
			ExtensionScheduleKey: scheduleKey(id, "job"), InstalledAt: clk.now(), Trigger: "every:5",
			NextDue: clk.now().Add(5 * time.Minute),
		})
		v := scheduleViewByID(t, h.extensions.scheduleViews(ctx, p, i18n.En), "job")
		if v.State != extwire.ExtensionScheduleStateHeld {
			t.Fatalf("needs-setup job state = %q, want held", v.State)
		}
		if !v.NextRun.IsZero() {
			t.Errorf("held job must not advertise next_run, got %v", v.NextRun)
		}
	})

	t.Run("mesh member is held", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		_, mem, clk := newTestScheduleScheduler(t, h)
		const id = "view-member"
		dir := scheduleViewPackageDir(t, id, `[{"id":"job","title":"Job","every_minutes":5}]`, nil)
		installForTest(t, h, dir)
		h.isMemberNow.Store(true)
		t.Cleanup(func() { h.isMemberNow.Store(false) })
		p := h.extensions.reg.Get(id)
		seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
			ExtensionScheduleKey: scheduleKey(id, "job"), InstalledAt: clk.now(), Trigger: "every:5",
			NextDue: clk.now().Add(5 * time.Minute),
		})
		v := scheduleViewByID(t, h.extensions.scheduleViews(ctx, p, i18n.En), "job")
		if v.State != extwire.ExtensionScheduleStateHeld {
			t.Fatalf("mesh member job state = %q, want held", v.State)
		}
		if !v.NextRun.IsZero() {
			t.Errorf("held (member) job must not advertise next_run")
		}
	})

	t.Run("compatibility problem is held", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		_, mem, clk := newTestScheduleScheduler(t, h)
		const id = "view-problem"
		dir := scheduleViewPackageDir(t, id, `[{"id":"job","title":"Job","every_minutes":5}]`, nil)
		installForTest(t, h, dir)
		p := h.extensions.reg.Get(id)
		p.Problem = "extension-status.package_missing"
		seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
			ExtensionScheduleKey: scheduleKey(id, "job"), InstalledAt: clk.now(), Trigger: "every:5",
			NextDue: clk.now().Add(5 * time.Minute),
		})
		v := scheduleViewByID(t, h.extensions.scheduleViews(ctx, p, i18n.En), "job")
		if v.State != extwire.ExtensionScheduleStateHeld {
			t.Fatalf("problem job state = %q, want held", v.State)
		}
	})
}

// TestScheduleViewsWithoutStoreOrJobs covers the absence paths: a manager whose store does not keep
// extension_schedules still returns the declared jobs without next_run/last_run, and an extension without schedules
// (or a nil extension) yields nil so the details field is omitted.
func TestScheduleViewsWithoutStoreOrJobs(t *testing.T) {
	ctx := context.Background()

	t.Run("no schedule store gives views without run data", func(t *testing.T) {
		h, _ := extensionTestHub(t) // the test extensionStore does not implement scheduleStore
		const id = "view-nostore"
		dir, _ := schedulePackageDir(t, id, "1.0.0", `[{"id":"water","title":"Water","every_minutes":5}]`)
		installForTest(t, h, dir)
		p := h.extensions.reg.Get(id)
		if ss := h.schedules.storeFor(h); ss != nil {
			t.Fatalf("test extensionStore must not resolve as a schedule store, got %T", ss)
		}
		views := h.extensions.scheduleViews(ctx, p, i18n.En)
		if len(views) != 1 {
			t.Fatalf("declared job still gets a view without a store: %+v", views)
		}
		v := views[0]
		if v.State != extwire.ExtensionScheduleStateOn || v.RuleText != "Every 5 minutes" {
			t.Errorf("view without store wrong: %+v", v)
		}
		if !v.NextRun.IsZero() || v.LastRun != nil {
			t.Errorf("no store must give no next_run/last_run: next=%v last=%+v", v.NextRun, v.LastRun)
		}
	})

	t.Run("extension without schedules yields nil", func(t *testing.T) {
		h, _ := extensionTestHub(t)
		dir := notesPackage(t, "1.0.0") // declares connectors, no schedules
		installForTest(t, h, dir)
		p := h.extensions.reg.Get("example-notes")
		if p == nil {
			t.Fatal("notes extension missing")
		}
		if views := h.extensions.scheduleViews(ctx, p, i18n.En); views != nil {
			t.Errorf("no schedules must yield nil, got %+v", views)
		}
		if views := h.extensions.scheduleViews(ctx, nil, i18n.En); views != nil {
			t.Errorf("nil extension must yield nil, got %+v", views)
		}
	})
}

// TestScheduleDetailRouteServesSchedulesAndHoldsSchema exercises the GET details route end to end: the answer's
// schedules array is the generated typed views and every entry holds to schema/wire/extension-schedules.schema.json;
// the request language reaches status words through detail's contextLang. An extension without jobs omits the field.
func TestScheduleDetailRouteServesSchedulesAndHoldsSchema(t *testing.T) {
	h, _ := extensionTestHub(t)
	_, mem, clk := newTestScheduleScheduler(t, h)
	h.opts.Lang = func() i18n.Lang { return i18n.Ja }
	const id = "view-route"
	schedulesJSON := `[
		{"id":"water","title":"Water job","every_minutes":30},
		{"id":"digest","title":"Morning job","cron":"0 7 * * 1-5","durable":true}]`
	titles := map[i18n.Lang]map[string]string{
		i18n.Ja: {"water": "水やりリマインダー", "digest": "朝の確認"},
	}
	dir := scheduleViewPackageDir(t, id, schedulesJSON, titles)
	installForTest(t, h, dir)
	now := clk.now()
	routeDue := now.Add(-2 * time.Minute)
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "water"), InstalledAt: now, Trigger: "every:30",
		NextDue: now.Add(30 * time.Minute),
		Runs: mustRecordsJSON(t, scheduleRecord("run-route-1", routeDue, routeDue.Add(100*time.Millisecond),
			routeDue.Add(50*time.Second), extwire.ExtensionScheduleRunStatusOk, 1, "", "")),
	})
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "digest"), InstalledAt: now, Trigger: "cron:0 7 * * 1-5",
		RunID: "20261205T100000Z-route01", RunDue: now.Add(-time.Minute), Attempt: 1,
		LeaseToken: "lease-route", LeaseUntil: now.Add(2 * time.Minute), StartedAt: now.Add(-50 * time.Second),
		Runs: json.RawMessage(`[]`),
	})

	req := httptest.NewRequest(http.MethodGet, "/api/v1/extensions/"+id+"/-/", nil)
	req.RemoteAddr = "127.0.0.1:12345"
	req.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	w := httptest.NewRecorder()
	h.routes().ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("GET detail = %d, body %s", w.Code, w.Body.String())
	}
	var doc struct {
		Schedules []json.RawMessage `json:"schedules"`
	}
	if err := json.Unmarshal(w.Body.Bytes(), &doc); err != nil {
		t.Fatalf("decode detail: %v", err)
	}
	if len(doc.Schedules) != 2 {
		t.Fatalf("detail schedules = %d entries, want 2; body %s", len(doc.Schedules), w.Body.String())
	}
	root := scheduleViewSchemaRoot(t)
	decoded := make([]extwire.ExtensionScheduleView, 0, len(doc.Schedules))
	for i, raw := range doc.Schedules {
		var view extwire.ExtensionScheduleView
		d := json.NewDecoder(bytes.NewReader(raw))
		d.DisallowUnknownFields()
		if err := d.Decode(&view); err != nil {
			t.Fatalf("schedule %d does not decode as the generated type: %v\n%s", i, err, raw)
		}
		if problem := checkScheduleViewSchema(t, root, raw); problem != "" {
			t.Fatalf("schedule %d schema violation: %s\n%s", i, problem, raw)
		}
		decoded = append(decoded, view)
	}
	water := scheduleViewByID(t, decoded, "water")
	if water.Title != "水やりリマインダー" {
		t.Errorf("ja detail title = %q", water.Title)
	}
	if water.LastRun == nil || water.LastRun.StatusText != "完了" {
		t.Errorf("ja detail status_text = %+v, want 完了", water.LastRun)
	}
	digest := scheduleViewByID(t, decoded, "digest")
	if digest.LastRun == nil || digest.LastRun.Status != extwire.ExtensionScheduleRunStatusRunning ||
		digest.LastRun.StatusText != "実行中" {
		t.Errorf("ja detail running status = %+v, want running/実行中", digest.LastRun)
	}
	// The route answer's synthesized running record must carry start_delay_ms (started - due = 10 s = 10000 ms).
	if digest.LastRun != nil {
		if digest.LastRun.StartDelayMs == nil || *digest.LastRun.StartDelayMs != 10000 {
			t.Errorf("ja detail running start_delay_ms = %v, want 10000", digest.LastRun.StartDelayMs)
		}
	}

	// An extension with no schedules answers without the field at all.
	notesDir := notesPackage(t, "1.0.0")
	installForTest(t, h, notesDir)
	req2 := httptest.NewRequest(http.MethodGet, "/api/v1/extensions/example-notes/-/", nil)
	req2.RemoteAddr = "127.0.0.1:12345"
	req2.Header.Set("Authorization", "Bearer "+h.cfg.Token)
	w2 := httptest.NewRecorder()
	h.routes().ServeHTTP(w2, req2)
	if w2.Code != http.StatusOK {
		t.Fatalf("GET notes detail = %d, body %s", w2.Code, w2.Body.String())
	}
	var noSched struct {
		Schedules json.RawMessage `json:"schedules"`
	}
	if err := json.Unmarshal(w2.Body.Bytes(), &noSched); err != nil {
		t.Fatal(err)
	}
	if len(noSched.Schedules) != 0 && string(noSched.Schedules) != "null" {
		t.Errorf("extension without jobs must omit schedules, got %s", noSched.Schedules)
	}
}

// TestScheduleNextTextFormatting pins the pure wording helper: the instant is converted into the owner zone, the
// weekday/month/clock follow the request language from the extension-schedules catalog, and the zone label is the
// unambiguous UTC offset (including a half-hour zone and the December New York offset). Go's English time names
// must not leak into zh-Hans or ja.
func TestScheduleNextTextFormatting(t *testing.T) {
	// Monday 2026-12-07 12:00 UTC.
	utc := time.Date(2026, 12, 7, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		name string
		lang i18n.Lang
		zone string
		want string
	}{
		{"shanghai-en", i18n.En, "Asia/Shanghai", "Next: Mon, Dec 7, 20:00 GMT+8"},
		{"newyork-en-dst-off", i18n.En, "America/New_York", "Next: Mon, Dec 7, 07:00 GMT-5"},
		{"kolkata-ja-half-hour", i18n.Ja, "Asia/Kolkata", "次回：12月7日（月）17:30 GMT+5:30"},
		{"shanghai-zh", i18n.ZhHans, "Asia/Shanghai", "下次：12月7日 周一 20:00 GMT+8"},
		{"tokyo-ja", i18n.Ja, "Asia/Tokyo", "次回：12月7日（月）21:00 GMT+9"},
		{"utc-en", i18n.En, "UTC", "Next: Mon, Dec 7, 12:00 GMT+0"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			loc, err := time.LoadLocation(tc.zone)
			if err != nil {
				t.Fatal(err)
			}
			if got := scheduleNextText(tc.lang, utc, loc); got != tc.want {
				t.Errorf("scheduleNextText(%s, %s) = %q, want %q", tc.lang, tc.zone, got, tc.want)
			}
		})
	}
}

// TestScheduleViewsNextText wires the wording into the owner view: an on row with a next run carries next_text in
// the owner's zone (the same Manager.userLocation the scheduler and rule words use) and the request language with
// a zone label, while next_run stays the unchanged UTC instant. Off, held and paused rows carry no next_text.
func TestScheduleViewsNextText(t *testing.T) {
	ctx := context.Background()
	h, _ := extensionTestHub(t)
	h.opts.Timezone = func() string { return "Asia/Shanghai" }
	_, mem, clk := newTestScheduleScheduler(t, h)
	const id = "view-next-text"
	schedulesJSON := `[
		{"id":"digest","title":"Morning job","cron":"0 7 * * 1-5"},
		{"id":"water","title":"Water job","every_minutes":30}]`
	titles := map[i18n.Lang]map[string]string{
		i18n.En:     {"digest": "Morning check", "water": "Water reminders"},
		i18n.ZhHans: {"digest": "晨间检查", "water": "浇水提醒"},
		i18n.Ja:     {"digest": "朝の確認", "water": "水やりリマインダー"},
	}
	dir := scheduleViewPackageDir(t, id, schedulesJSON, titles)
	installForTest(t, h, dir)
	p := h.extensions.reg.Get(id)
	if p == nil {
		t.Fatal("installed extension missing")
	}

	// 2026-12-06T23:00:00Z is Monday 2026-12-07 07:00 in Asia/Shanghai (UTC+8): the cron's weekday 07:00 match.
	nextUTC := time.Date(2026, 12, 6, 23, 0, 0, 0, time.UTC)
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "digest"),
		InstalledAt:          clk.now(), Trigger: "cron:0 7 * * 1-5", NextDue: nextUTC,
	})
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "water"),
		InstalledAt:          clk.now(), Trigger: "every:30", NextDue: clk.now().Add(30 * time.Minute),
	})

	wantDigestText := map[i18n.Lang]string{
		i18n.En:     "Next: Mon, Dec 7, 07:00 GMT+8",
		i18n.ZhHans: "下次：12月7日 周一 07:00 GMT+8",
		i18n.Ja:     "次回：12月7日（月）07:00 GMT+8",
	}
	root := scheduleViewSchemaRoot(t)
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		views := h.extensions.scheduleViews(ctx, p, l)
		digest := scheduleViewByID(t, views, "digest")
		if !digest.NextRun.Equal(nextUTC) {
			t.Errorf("%s next_run = %v, want unchanged UTC instant %v", l, digest.NextRun, nextUTC)
		}
		if digest.NextText != wantDigestText[l] {
			t.Errorf("%s digest next_text = %q, want %q", l, digest.NextText, wantDigestText[l])
		}
		water := scheduleViewByID(t, views, "water")
		if water.NextText == "" {
			t.Errorf("%s water on row with next_run must carry next_text", l)
		}
		for _, v := range views {
			raw, err := json.Marshal(v)
			if err != nil {
				t.Fatal(err)
			}
			if problem := checkScheduleViewSchema(t, root, raw); problem != "" {
				t.Errorf("%s/%s schema violation: %s\n%s", l, v.ID, problem, raw)
			}
		}
	}

	// The job's own contribution switch off: state off, and neither next_run nor next_text is advertised even though
	// the stored row still carries its due pointer.
	if err := h.extensions.reg.SetContribution(ctx, id, "schedules", "digest", false, "test"); err != nil {
		t.Fatal(err)
	}
	pOff := h.extensions.reg.Get(id)
	off := scheduleViewByID(t, h.extensions.scheduleViews(ctx, pOff, i18n.En), "digest")
	if off.State != extwire.ExtensionScheduleStateOff {
		t.Fatalf("switched-off digest state = %q, want off", off.State)
	}
	if !off.NextRun.IsZero() || off.NextText != "" {
		t.Errorf("off row must omit next_run/next_text, got next_run=%v next_text=%q", off.NextRun, off.NextText)
	}

	// A mesh member holds every job: the still-on water row loses its next text.
	h.isMemberNow.Store(true)
	t.Cleanup(func() { h.isMemberNow.Store(false) })
	held := scheduleViewByID(t, h.extensions.scheduleViews(ctx, pOff, i18n.En), "water")
	if held.State != extwire.ExtensionScheduleStateHeld {
		t.Fatalf("mesh water state = %q, want held", held.State)
	}
	if !held.NextRun.IsZero() || held.NextText != "" {
		t.Errorf("held row must omit next_run/next_text, got next_run=%v next_text=%q", held.NextRun, held.NextText)
	}
	h.isMemberNow.Store(false)

	// A paused row (next_due cleared by reconcile) while the registry still lists the job on: no next text.
	seedScheduleViewRow(t, mem, db.ExtensionScheduleRow{
		ExtensionScheduleKey: scheduleKey(id, "water"),
		InstalledAt:          clk.now(), Trigger: "every:30",
		PausedAt: clk.now(), NextDue: time.Time{},
	})
	pOn := h.extensions.reg.Get(id)
	paused := scheduleViewByID(t, h.extensions.scheduleViews(ctx, pOn, i18n.En), "water")
	if paused.State != extwire.ExtensionScheduleStateOn {
		t.Fatalf("registry-on water with a paused store row state = %q, want on", paused.State)
	}
	if !paused.NextRun.IsZero() || paused.NextText != "" {
		t.Errorf("paused row must omit next_run/next_text, got next_run=%v next_text=%q", paused.NextRun, paused.NextText)
	}
}

// mustRecordsJSON marshals stored run records into the runs JSON array shape.
func mustRecordsJSON(t *testing.T, records ...json.RawMessage) json.RawMessage {
	t.Helper()
	raw, err := json.Marshal(records)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// scheduleViewSchemaRoot compiles schema/wire/extension-schedules.schema.json for jsonsubset checks.
func scheduleViewSchemaRoot(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "wire", "extension-schedules.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := jsonsubset.Compile(data)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// checkScheduleViewSchema reports what in raw does not hold to ExtensionScheduleView, "" when it all does.
func checkScheduleViewSchema(t *testing.T, root map[string]any, raw []byte) string {
	t.Helper()
	v, err := jsonsubset.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	schema, _ := root["$defs"].(map[string]any)["ExtensionScheduleView"].(map[string]any)
	if schema == nil {
		t.Fatal("no ExtensionScheduleView definition")
	}
	return jsonsubset.ValidateAt(root, schema, v, "$", 0)
}
