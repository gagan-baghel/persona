//go:build !assistant_shard || assistant_schedule

package assistant

import (
	"bytes"
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

func mustZone(t *testing.T, name string) *time.Location {
	t.Helper()
	loc, err := time.LoadLocation(name)
	if err != nil {
		t.Fatal(err)
	}
	return loc
}

// The scheduler runs a cron task at its time, in the user's time zone, once per time; a time missed while the hub was
// down runs if it is less than 30 minutes ago and is skipped and recorded otherwise.
func TestSchedulerRunsCronTasks(t *testing.T) {
	f := readyHub()
	f.settings = &Settings{Timezone: "Asia/Taipei"}
	h := newStorelessService(t, f)
	tpe := mustZone(t, "Asia/Taipei")
	at := func(d, hh, mm int) time.Time { return time.Date(2026, 11, d, hh, mm, 0, 0, tpe) }
	armed := at(11, 8, 0) // created Wednesday 08:00
	setTasks(h,
		schedule.Task{ID: "c", Title: "巡检", Prompt: "看看部署", Repeat: schedule.RepeatCron, Cron: "*/30 9-18 * * 1-5", Enabled: true, ArmedAt: armed},
		schedule.Task{ID: "m", Title: "月报", Prompt: "写月报", Repeat: schedule.RepeatCron, Cron: "0 10 1 * *", Enabled: true, ArmedAt: armed},
		schedule.Task{ID: "r", Title: "早报", Prompt: "早报", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true, ArmedAt: armed})

	if next := h.schedule().NextDue(context.Background(), at(11, 8, 10)); !next.Equal(at(11, 9, 0)) {
		t.Fatalf("the scheduler wakes for 09:00: %v", next)
	}
	h.schedule().RunDue(context.Background(), at(11, 8, 59))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.IsZero() {
		t.Fatalf("not yet: %+v", c)
	}
	// 09:00:20: both the cron task and the daily one run; the cron task's run is due 09:00.
	nine := at(11, 9, 0).Add(20 * time.Second)
	h.schedule().RunDue(context.Background(), nine)
	h.schedule().SchedState().Inflight.Wait()
	runs := waitRuns(t, h, 2)
	var cronRun *schedule.ScheduleRun
	for i := range runs {
		if runs[i].RefID == "c" {
			cronRun = &runs[i]
		}
	}
	if cronRun == nil || !cronRun.Due.Equal(at(11, 9, 0)) || cronRun.Status != schedule.RunOK || cronRun.Kind != "routine" {
		t.Fatalf("the cron task ran at 09:00: %+v", runs)
	}
	sentPrompt := false
	f.mu.Lock()
	for _, p := range f.sends {
		if text, _ := p["text"].(string); strings.Contains(text, "看看部署") && strings.Contains(text, "⏰ 巡检（定时任务）") {
			sentPrompt = true
		}
	}
	f.mu.Unlock()
	if !sentPrompt {
		t.Fatal("its run sends its prompt as a scheduled task's")
	}
	// Not again in the same half hour; again at 09:30.
	h.schedule().RunDue(context.Background(), at(11, 9, 10))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.Equal(nine) {
		t.Fatalf("one run per time: %+v", c)
	}
	h.schedule().RunDue(context.Background(), at(11, 9, 30))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.Equal(at(11, 9, 30)) {
		t.Fatalf("09:30 runs: %+v", c)
	}
	// Down from 09:40 to 10:20: 10:00 is missed, the latest time (10:00) is less than 30 minutes ago and runs once now.
	h.schedule().RunDue(context.Background(), at(11, 10, 20))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.Equal(at(11, 10, 20)) || c.LastStatus == schedule.RunSkipped {
		t.Fatalf("a time missed by 20 minutes runs late: %+v", c)
	}
	// Down from 10:20 to 12:45 on a task whose last time is long past: 12:30 is 15 minutes ago and runs.
	h.schedule().RunDue(context.Background(), at(11, 12, 45))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.Equal(at(11, 12, 45)) || c.LastStatus == schedule.RunSkipped {
		t.Fatalf("the latest missed time runs: %+v", c)
	}
	// Saturday is not a weekday.
	sc := h.schedule().LoadSchedule(context.Background())
	sc.Mu.Lock()
	sc.Tasks[0].LastRun = at(13, 18, 30)
	sc.Mu.Unlock()
	h.schedule().RunDue(context.Background(), at(14, 9, 0))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.Equal(at(13, 18, 30)) {
		t.Fatalf("no run on Saturday: %+v", c)
	}
	// Switched off, it does not run on Monday either.
	sc.Mu.Lock()
	sc.Tasks[0].Enabled, sc.Tasks[2].Enabled = false, false
	sc.Tasks[1].LastRun = time.Date(2026, 11, 1, 10, 0, 5, 0, tpe) // the monthly one ran last month
	sc.Mu.Unlock()
	h.schedule().RunDue(context.Background(), at(16, 9, 0))
	h.schedule().SchedState().Inflight.Wait()
	if c, _ := taskByID(h, "c"); !c.LastRun.Equal(at(13, 18, 30)) {
		t.Fatalf("off: %+v", c)
	}
	// The monthly one, a month after its last run, waits for the 1st; down over 10:00 until 11:00 it is skipped and
	// recorded, not sent an hour late, and only once.
	h.schedule().RunDue(context.Background(), at(30, 23, 0))
	h.schedule().SchedState().Inflight.Wait()
	if m, _ := taskByID(h, "m"); m.LastRun.Day() != 1 {
		t.Fatalf("not before the 1st: %+v", m)
	}
	dec := time.Date(2026, 12, 1, 11, 0, 0, 0, tpe)
	h.schedule().RunDue(context.Background(), dec)
	h.schedule().SchedState().Inflight.Wait()
	if m, _ := taskByID(h, "m"); !m.LastRun.Equal(dec) || m.LastStatus != schedule.RunSkipped {
		t.Fatalf("the monthly run an hour late is skipped: %+v", m)
	}
	h.schedule().RunDue(context.Background(), dec.Add(time.Minute))
	h.schedule().SchedState().Inflight.Wait()
	runs = waitRuns(t, h, 1)
	if last := runs[len(runs)-1]; last.RefID != "m" || last.Status != schedule.RunSkipped || !last.Due.Equal(time.Date(2026, 12, 1, 10, 0, 0, 0, tpe)) {
		t.Fatalf("one skip, due 10:00: %+v", last)
	}
	skips := 0
	for _, r := range runs {
		if r.RefID == "m" {
			skips++
		}
	}
	if skips != 1 {
		t.Fatalf("skipped once: %+v", runs)
	}
}

func TestCronTaskRoutes(t *testing.T) {
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Taipei"}
	h := newStorelessService(t, f)
	setTasks(h, schedule.Task{ID: "morning", Title: "早报", Prompt: "x", Repeat: schedule.RepeatDaily, Time: "09:00", Enabled: true})
	type answer struct {
		Code int
		Body *bytes.Buffer
	}
	// As the hub relays an app's request (bus.go serveHTTP): the errors read in its Accept-Language.
	in := func(lang, method, target, body string) answer {
		path, query, _ := strings.Cut(target, "?")
		res, err := serveHTTP(context.Background(), h, assistantwire.HTTPRequest{Method: method, Path: path, Query: query,
			Header: map[string][]string{"Accept-Language": {lang}}, Body: []byte(body)}, nil)
		if err != nil {
			t.Fatal(err)
		}
		return answer{res.Status, bytes.NewBuffer(res.Body)}
	}
	do := func(method, target, body string) answer { return in("en", method, target, body) }
	rec := do("POST", "/api/v1/assistant/tasks", `{"title":"巡检","prompt":"看看部署","repeat":"cron","cron":"*/30 9-18 * * 1-5","enabled":true}`)
	var created struct{ Task schedule.Task }
	if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil || rec.Code != 200 {
		t.Fatalf("create: %d %s", rec.Code, rec.Body)
	}
	c := created.Task
	if c.Repeat != schedule.RepeatCron || c.Cron != "*/30 9-18 * * 1-5" || len(c.NextRuns) != schedule.CronRuns || !c.NextRun.Equal(c.NextRuns[0]) ||
		c.CronText != "Every 30 minutes, between 09:00 and 18:59, Monday through Friday" {
		t.Fatalf("created: %+v", c)
	}
	tpe := mustZone(t, "Asia/Taipei")
	for _, at := range c.NextRuns {
		if l := at.In(tpe); l.Minute()%30 != 0 || l.Hour() < 9 || l.Hour() > 18 || l.Weekday() == time.Saturday || l.Weekday() == time.Sunday {
			t.Fatalf("a next run off the rule: %v", l)
		}
	}
	if stored, _ := taskByID(h, c.ID); stored.CronText != "" || stored.NextRuns != nil || stored.ArmedAt.IsZero() {
		t.Fatalf("words and next runs are the view's, the task is armed: %+v", stored)
	}
	// A bad expression: 400, saying what is wrong, in the app's language.
	rec = do("POST", "/api/v1/assistant/tasks", `{"title":"x","prompt":"y","repeat":"cron","cron":"0 25 * * *","enabled":true}`)
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), `the hour (0–23) can’t be \"25\"`) {
		t.Fatalf("bad: %d %s", rec.Code, rec.Body)
	}
	// An app that does not know cron tasks (an older iOS app sends it back as a one-off without an expression) keeps the rule.
	rec = do("PUT", "/api/v1/assistant/tasks/"+c.ID, `{"title":"巡检","prompt":"看看部署和 CI","repeat":"once","time":"09:00","weekdays":[],"every_minutes":0,"enabled":false}`)
	if rec.Code != 200 {
		t.Fatalf("old app's put: %d %s", rec.Code, rec.Body)
	}
	if stored, _ := taskByID(h, c.ID); stored.Repeat != schedule.RepeatCron || stored.Cron != "*/30 9-18 * * 1-5" || stored.Enabled || stored.Prompt != "看看部署和 CI" {
		t.Fatalf("the rule stays, the rest changes: %+v", stored)
	}
	// One that does changes it, back to daily as well.
	rec = do("PUT", "/api/v1/assistant/tasks/"+c.ID, `{"title":"巡检","prompt":"y","repeat":"cron","cron":"@hourly","enabled":true}`)
	if stored, _ := taskByID(h, c.ID); rec.Code != 200 || stored.Cron != "@hourly" || !stored.Enabled {
		t.Fatalf("new expression: %d %s", rec.Code, rec.Body)
	}
	rec = do("PUT", "/api/v1/assistant/tasks/"+c.ID, `{"title":"巡检","prompt":"y","repeat":"daily","time":"08:30","cron":"","enabled":true}`)
	if stored, _ := taskByID(h, c.ID); rec.Code != 200 || stored.Repeat != schedule.RepeatDaily || stored.Cron != "" || stored.Time != "08:30" {
		t.Fatalf("back to daily: %d %+v", rec.Code, stored)
	}
	// The list has the other tasks as they were.
	rec = do("GET", "/api/v1/assistant/tasks", "")
	if !strings.Contains(rec.Body.String(), `"id":"morning"`) || strings.Contains(rec.Body.String(), `"cron"`) {
		t.Fatalf("list: %s", rec.Body)
	}

	// The preview: words, the time zone and the next runs; or what is wrong.
	rec = do("GET", "/api/v1/assistant/tasks/cron?cron="+url.QueryEscape("0 10 1 * *"), "")
	var preview struct {
		Cron, Text, Timezone string
		NextRuns             []time.Time `json:"next_runs"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &preview); err != nil || rec.Code != 200 {
		t.Fatalf("preview: %d %s", rec.Code, rec.Body)
	}
	if preview.Cron != "0 10 1 * *" || preview.Text != "At 10:00, on day 1 of the month" || preview.Timezone != "Asia/Taipei" || len(preview.NextRuns) != schedule.CronRuns {
		t.Fatalf("preview: %+v", preview)
	}
	for _, at := range preview.NextRuns {
		if l := at.In(tpe); l.Day() != 1 || l.Hour() != 10 || l.Minute() != 0 {
			t.Fatalf("a preview run off the rule: %v", l)
		}
	}
	rec = do("GET", "/api/v1/assistant/tasks/cron?cron="+url.QueryEscape("*/2 * * * *"), "")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "at most every 5 minutes") {
		t.Fatalf("preview of a bad one: %d %s", rec.Code, rec.Body)
	}
	rec = in("zh-Hans", "GET", "/api/v1/assistant/tasks/cron?cron="+url.QueryEscape("0 9 * *"), "")
	if rec.Code != 400 || !strings.Contains(rec.Body.String(), "cron 表达式是 5 段") {
		t.Fatalf("in Chinese: %d %s", rec.Code, rec.Body)
	}
}

func TestCronInTheTools(t *testing.T) {
	f := newFakeHub()
	f.settings = &Settings{Timezone: "Asia/Taipei"}
	h := newStorelessService(t, f)
	ctx := context.Background()
	for at, want := range map[time.Time]string{ // the expectation helper itself, before it reads the real clock
		time.Date(2026, 11, 15, 0, 0, 0, 0, time.UTC): "next runs 12-01 10:00 Tue, 01-01 10:00 Fri",
		time.Date(2026, 12, 1, 2, 0, 0, 0, time.UTC):  "next runs 01-01 10:00 Fri, 02-01 10:00 Mon", // exactly at a run: strictly after
		time.Date(2026, 12, 1, 1, 59, 0, 0, time.UTC): "next runs 12-01 10:00 Tue, 01-01 10:00 Fri",
	} {
		if got := firstsAt10(t, at); got != want {
			t.Fatalf("firstsAt10(%s) = %q, want %q", at, got, want)
		}
	}
	before := time.Now()
	attestScheduleOwner(t, h, "server", "s1")
	out, err := h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"title":"月报","prompt":"写月报","cron":"0 10 1 * *","user_requested":true}`))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"cron `0 10 1 * *` (At 10:00, on day 1 of the month)", "Asia/Taipei (UTC+08:00)"} {
		if !strings.Contains(out, want) {
			t.Fatalf("the reply says %q: %s", want, out)
		}
	}
	// The reply's runs come from the real clock: work out the next two 1sts at 10:00 in Taipei without the parser under test,
	// from either side of the call in case a run fell between the two readings.
	if a, b := firstsAt10(t, before), firstsAt10(t, time.Now()); !strings.Contains(out, a) && !strings.Contains(out, b) {
		t.Fatalf("the reply says %q: %s", a, out)
	}
	sc := h.schedule().LoadSchedule(ctx)
	r := sc.Tasks[len(sc.Tasks)-1]
	if r.Repeat != schedule.RepeatCron || r.Cron != "0 10 1 * *" || r.CreatedBy != "assistant" || r.ArmedAt.IsZero() {
		t.Fatalf("routine: %+v", r)
	}
	if !strings.Contains(h.schedule().DescribeSchedule(ctx, ""), "cron `0 10 1 * *` (At 10:00, on day 1 of the month), next ") {
		t.Fatalf("list_followups: %s", h.schedule().DescribeSchedule(ctx, ""))
	}
	// Back to a time of day by id; a bad expression changes nothing and says why.
	if _, err := h.schedule().ToolScheduleRoutine(ctx, "server", "s1", json.RawMessage(`{"id":"`+r.ID+`","time":"09:00","user_requested":true}`)); err != nil {
		t.Fatal(err)
	}
	if r2, _ := taskByID(h, r.ID); r2.Repeat != schedule.RepeatDaily || r2.Cron != "" || r2.Time != "09:00" {
		t.Fatalf("back to daily: %+v", r2)
	}
	if _, err := h.schedule().ToolScheduleRoutine(ctx, "", "", json.RawMessage(`{"id":"`+r.ID+`","cron":"0 9 31 2 *"}`)); err == nil || !strings.Contains(err.Error(), "never runs") {
		t.Fatalf("never: %v", err)
	}
	if r2, _ := taskByID(h, r.ID); r2.Repeat != schedule.RepeatDaily {
		t.Fatalf("a refused change is not saved: %+v", r2)
	}
	if _, err := h.schedule().ToolScheduleRoutine(ctx, "", "", json.RawMessage(`{"title":"x","prompt":"y","cron":"0 9 * * *","time":"09:00"}`)); err == nil {
		t.Fatal("cron and time together are refused")
	}

	// A repeating follow-up on cron, into this conversation.
	out, err = h.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(`{"prompt":"看看 CI","title":"CI","cron":"*/30 9-18 * * 1-5","user_requested":true}`))
	if err != nil || !strings.Contains(out, "on cron `*/30 9-18 * * 1-5`") || !strings.Contains(out, "It repeats by itself") {
		t.Fatalf("follow-up: %q %v", out, err)
	}
	fu := sc.Tasks[len(sc.Tasks)-1]
	if fu.Repeat != schedule.RepeatCron || fu.SessionID != "s1" || !fu.At.IsZero() || fu.EveryMinutes != 0 || fu.ArmedAt.IsZero() {
		t.Fatalf("follow-up task: %+v", fu)
	}
	for _, bad := range []string{`{"prompt":"x","cron":"0 9 * * *","every":"30m"}`, `{"prompt":"x","cron":"0 9 * * *","at":"2h"}`, `{"prompt":"x","cron":"*/1 * * * *"}`} {
		if _, err := h.schedule().ToolScheduleFollowup(ctx, "server", "s1", json.RawMessage(bad)); err == nil {
			t.Fatalf("refused: %s", bad)
		}
	}
	// The snapshot lists it with the routines, by its rule.
	snap := prompts.Snapshot{Now: time.Now().In(mustZone(t, "Asia/Taipei"))}
	h.schedule().FillSnapshot(ctx, "", &snap)
	found := false
	for _, rt := range snap.Routines {
		found = found || strings.HasPrefix(rt.Rule, "cron `*/30 9-18 * * 1-5`")
	}
	if !found {
		t.Fatalf("snapshot: %+v", snap.Routines)
	}
}

// firstsAt10 is "next runs MM-01 10:00 Day, MM-01 10:00 Day" for the two 1sts of a month at 10:00 in Asia/Taipei
// strictly after now, worked out with plain calendar arithmetic so the expectation does not lean on the cron parser.
func firstsAt10(t *testing.T, now time.Time) string {
	tpe := mustZone(t, "Asia/Taipei")
	local := now.In(tpe)
	first := time.Date(local.Year(), local.Month(), 1, 10, 0, 0, 0, tpe)
	if !first.After(now) {
		first = first.AddDate(0, 1, 0)
	}
	const layout = "01-02 15:04 Mon"
	return "next runs " + first.Format(layout) + ", " + first.AddDate(0, 1, 0).Format(layout)
}
