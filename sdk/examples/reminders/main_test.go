package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/exttest"
	"github.com/nwverse/persona/sdk/go/wire"
)

// The conformance kit holds the program to the extension protocol and validates the embedded manifest against the
// host's rules (handshake, error codes, snake_case keys, declared contributions).
func TestConformance(t *testing.T) {
	t.Setenv("PERSONA_EXTENSION_DATA", t.TempDir())
	exttest.Check(t, manifest, exttest.Serve(t, program()))
}

// The manifest declares exactly the two jobs and the one P2 category the sample documents, with the two test-only
// configuration fields.
func TestManifestDeclaresTheSample(t *testing.T) {
	var m struct {
		ID          string   `json:"id"`
		Name        string   `json:"name"`
		Version     string   `json:"version"`
		Activation  []string `json:"activation_events"`
		Permissions struct {
			Hub []string `json:"hub"`
		} `json:"permissions"`
		Configuration struct {
			Properties map[string]struct {
				Type    string `json:"type"`
				Minimum int    `json:"minimum"`
				Maximum int    `json:"maximum"`
				Default any    `json:"default"`
				Title   string `json:"title"`
			} `json:"properties"`
		} `json:"configuration"`
		Contributes struct {
			Schedules []struct {
				ID           string `json:"id"`
				Title        string `json:"title"`
				EveryMinutes int    `json:"every_minutes"`
				Cron         string `json:"cron"`
				Durable      bool   `json:"durable"`
			} `json:"schedules"`
			NotificationCategories []struct {
				ID       string `json:"id"`
				Title    string `json:"title"`
				Priority string `json:"priority"`
			} `json:"notification_categories"`
		} `json:"contributes"`
	}
	if err := json.Unmarshal(manifest, &m); err != nil {
		t.Fatal(err)
	}
	if m.ID != "reminders" || m.Version != "0.1.0" || m.Name != "Reminders sample" {
		t.Fatalf("identity: %q %q %q", m.ID, m.Version, m.Name)
	}
	if len(m.Activation) != 1 || m.Activation[0] != "on_call" {
		t.Fatalf("activation_events: %v", m.Activation)
	}
	if len(m.Permissions.Hub) != 1 || m.Permissions.Hub[0] != "notify" {
		t.Fatalf("permissions.hub: %v", m.Permissions.Hub)
	}
	slow := m.Configuration.Properties["slow_seconds"]
	if slow.Type != "integer" || slow.Minimum != 0 || slow.Maximum != 25 || slow.Title == "" {
		t.Fatalf("slow_seconds config: %+v", slow)
	}
	if d, ok := slow.Default.(float64); !ok || d != 0 {
		t.Fatalf("slow_seconds default: %v", slow.Default)
	}
	always := m.Configuration.Properties["always_send"]
	if always.Type != "boolean" || always.Title == "" {
		t.Fatalf("always_send config: %+v", always)
	}
	if d, ok := always.Default.(bool); !ok || d {
		t.Fatalf("always_send default: %v", always.Default)
	}
	jobs := m.Contributes.Schedules
	if len(jobs) != 2 {
		t.Fatalf("schedules: %+v", jobs)
	}
	if jobs[0].ID != "stretch" || jobs[0].EveryMinutes != 60 || jobs[0].Cron != "" || jobs[0].Durable {
		t.Fatalf("stretch job: %+v", jobs[0])
	}
	if jobs[1].ID != "check" || jobs[1].Cron != "0 9 * * 1-5" || !jobs[1].Durable || jobs[1].EveryMinutes != 0 {
		t.Fatalf("check job: %+v", jobs[1])
	}
	cats := m.Contributes.NotificationCategories
	if len(cats) != 1 || cats[0].ID != "stretch" || cats[0].Priority != "P2" {
		t.Fatalf("notification_categories: %+v", cats)
	}
}

// Every translated word the sample uses exists in all three l10n files: the manifest texts (name, schedules.<id>,
// notification_categories.<id>) and the runtime stretch alert title (alerts.stretch) selected from
// ScheduleRunParams.Language, as the repository's mandatory localization rule requires.
func TestL10nCoversEveryDeclaredText(t *testing.T) {
	var manifestTexts struct {
		Name        string `json:"name"`
		Contributes struct {
			Schedules []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"schedules"`
			NotificationCategories []struct {
				ID    string `json:"id"`
				Title string `json:"title"`
			} `json:"notification_categories"`
		} `json:"contributes"`
	}
	if err := json.Unmarshal(manifest, &manifestTexts); err != nil {
		t.Fatal(err)
	}
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		raw, err := os.ReadFile(filepath.Join("l10n", lang+".json"))
		if err != nil {
			t.Fatal(err)
		}
		var tr struct {
			Name                   string            `json:"name"`
			Schedules              map[string]string `json:"schedules"`
			NotificationCategories map[string]string `json:"notification_categories"`
			Alerts                 map[string]string `json:"alerts"`
		}
		if err := json.Unmarshal(raw, &tr); err != nil {
			t.Fatalf("%s: %v", lang, err)
		}
		if tr.Name == "" {
			t.Errorf("%s: missing name", lang)
		}
		for _, job := range manifestTexts.Contributes.Schedules {
			if tr.Schedules[job.ID] == "" {
				t.Errorf("%s: missing schedules.%s", lang, job.ID)
			}
		}
		for _, cat := range manifestTexts.Contributes.NotificationCategories {
			if tr.NotificationCategories[cat.ID] == "" {
				t.Errorf("%s: missing notification_categories.%s", lang, cat.ID)
			}
		}
		if tr.Alerts[categoryStretch] == "" {
			t.Errorf("%s: missing alerts.%s (the runtime alert title)", lang, categoryStretch)
		}
	}
	// English keeps the exact source wording the sample has always sent.
	if got := stretchAlertTitles[langEN]; got != "Time to stretch" {
		t.Fatalf("English alert title resource = %q, want %q", got, "Time to stretch")
	}
}

// Driving the real program over exttest.Serve's pipes: one schedule.run per job appends one line each, and the
// stretch run hands exactly one categorized notify to the fake hub with the timed handoff and the hub decision.
func TestScheduleRunsAppendLinesAndSendAlert(t *testing.T) {
	active := map[string][]string{
		"schedules":               {"stretch", "check"},
		"notification_categories": {"stretch"},
	}
	h := startSample(t, active, map[string]any{"slow_seconds": 0, "always_send": false}, `{"sent":true}`)
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()

	if resp := h.runSchedule(ctx, jobStretch, "20261205T090000Z-aaaaaa", 1); resp.Error != nil {
		t.Fatalf("stretch schedule.run: %+v", resp.Error)
	} else {
		var res wire.ScheduleRunResult
		if err := json.Unmarshal(resp.Result, &res); err != nil {
			t.Fatalf("stretch result is not ScheduleRunResult: %v", err)
		}
	}
	if resp := h.runSchedule(ctx, jobCheck, "20261205T090000Z-bbbbbb", 1); resp.Error != nil {
		t.Fatalf("check schedule.run: %+v", resp.Error)
	}

	recs := h.records()
	if len(recs) != 2 {
		t.Fatalf("want 2 run lines, got %d: %+v", len(recs), recs)
	}
	stretch := recs[0]
	if stretch.Job != jobStretch || stretch.Run != "20261205T090000Z-aaaaaa" || stretch.Attempt != 1 {
		t.Fatalf("stretch line identity: %+v", stretch)
	}
	wantDue := time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC)
	if !stretch.Due.Equal(wantDue) {
		t.Fatalf("stretch due %v, want %v", stretch.Due, wantDue)
	}
	if stretch.ReceivedAt.IsZero() || stretch.FinishedAt.IsZero() || stretch.FinishedAt.Before(stretch.ReceivedAt) {
		t.Fatalf("stretch timings: received=%v finished=%v", stretch.ReceivedAt, stretch.FinishedAt)
	}
	if stretch.Sent == nil || !*stretch.Sent {
		t.Fatalf("stretch sent decision: %+v", stretch.Sent)
	}
	if stretch.NotifyMS == nil {
		t.Fatalf("stretch attempted an alert but notify_ms is absent: %+v", stretch)
	}
	if *stretch.NotifyMS < 0 {
		t.Fatalf("notify_ms negative: %d", *stretch.NotifyMS)
	}
	// The raw JSON line must carry the notify_ms key whenever an alert was attempted, including a sub-millisecond
	// handoff that serializes the value 0 (the struct round-trip alone cannot distinguish a missing key from 0).
	rawStretch := rawRunLine(t, h.dataDir, stretch.Run)
	if !strings.Contains(rawStretch, `"notify_ms":`) {
		t.Fatalf("stretch raw line omits notify_ms: %s", rawStretch)
	}
	if !strings.Contains(rawStretch, `"sent":true`) {
		t.Fatalf("stretch raw line omits the sent decision: %s", rawStretch)
	}
	check := recs[1]
	if check.Job != jobCheck || check.Run != "20261205T090000Z-bbbbbb" || check.Attempt != 1 {
		t.Fatalf("check line identity: %+v", check)
	}
	if check.Sent != nil || check.NotifyMS != nil || check.Reason != "" {
		t.Fatalf("check must not attempt an alert: %+v", check)
	}
	rawCheck := rawRunLine(t, h.dataDir, check.Run)
	if strings.Contains(rawCheck, "notify_ms") || strings.Contains(rawCheck, `"sent"`) || strings.Contains(rawCheck, "reason") {
		t.Fatalf("check raw line must omit alert handoff fields: %s", rawCheck)
	}

	calls := h.hub.notifyCalls()
	if len(calls) != 1 {
		t.Fatalf("want exactly one notify, got %d: %+v", len(calls), calls)
	}
	body := calls[0].Body
	if body["title"] != "Time to stretch" || body["category"] != "stretch" || body["id"] != "stretch" {
		t.Fatalf("notify body: %+v", body)
	}
	if calls[0].Auth != "Bearer test-extension-token" {
		t.Fatalf("notify authorization: %q", calls[0].Auth)
	}
}

// The stretch alert title is a runtime word: the run's ScheduleRunParams.Language selects alerts.stretch from the
// l10n resources, so Chinese and Japanese owners receive their own title while English keeps "Time to stretch".
// Each language is driven through the real JSON-RPC program to the fake hub and the captured notify body is pinned.
func TestStretchAlertTitleFollowsRunLanguage(t *testing.T) {
	wantTitle := map[string]string{
		langEN:     "Time to stretch",
		langZhHans: "该拉伸了",
		langJA:     "ストレッチの時間です",
	}
	for _, lang := range []string{langEN, langZhHans, langJA} {
		t.Run(lang, func(t *testing.T) {
			// The pinned expectation must equal the shipped resource file, so a translation change is a deliberate
			// edit to both rather than the test following the code.
			raw, err := os.ReadFile(filepath.Join("l10n", lang+".json"))
			if err != nil {
				t.Fatal(err)
			}
			var tr struct {
				Alerts map[string]string `json:"alerts"`
			}
			if err := json.Unmarshal(raw, &tr); err != nil {
				t.Fatal(err)
			}
			if got := tr.Alerts[categoryStretch]; got != wantTitle[lang] {
				t.Fatalf("l10n/%s.json alerts.stretch = %q, pinned %q", lang, got, wantTitle[lang])
			}

			active := map[string][]string{
				"schedules":               {"stretch", "check"},
				"notification_categories": {"stretch"},
			}
			h := startSample(t, active, map[string]any{"slow_seconds": 0, "always_send": false}, `{"sent":true}`)
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()

			runID := "run-title-" + lang
			if resp := h.runScheduleLang(ctx, jobStretch, runID, 1, lang); resp.Error != nil {
				t.Fatalf("stretch schedule.run (%s): %+v", lang, resp.Error)
			}
			calls := h.hub.notifyCalls()
			if len(calls) != 1 {
				t.Fatalf("%s: want exactly one notify, got %d: %+v", lang, len(calls), calls)
			}
			if got := calls[0].Body["title"]; got != wantTitle[lang] {
				t.Fatalf("%s notify title = %q, want %q", lang, got, wantTitle[lang])
			}
			if calls[0].Body["category"] != categoryStretch || calls[0].Body["id"] != stretchAlertID {
				t.Fatalf("%s notify identity: %+v", lang, calls[0].Body)
			}
		})
	}

	// An unknown or empty language falls back to the English source title instead of sending an empty title.
	for _, lang := range []string{"fr", ""} {
		if got := stretchAlertTitleFor(lang); got != "Time to stretch" {
			t.Fatalf("stretchAlertTitleFor(%q) = %q, want the English fallback", lang, got)
		}
	}
}

// The category switch reaches the program as initialize.active: with the category absent and always_send false the
// program sends nothing; with always_send true it calls the hub anyway and records the hub's muted decision.
func TestStretchCategoryMuteAndAlwaysSend(t *testing.T) {
	t.Run("category off and always_send false sends nothing", func(t *testing.T) {
		active := map[string][]string{"schedules": {"stretch", "check"}}
		h := startSample(t, active, map[string]any{"slow_seconds": 0, "always_send": false}, `{"sent":true}`)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		if resp := h.runSchedule(ctx, jobStretch, "run-skipped-muted", 1); resp.Error != nil {
			t.Fatalf("stretch: %+v", resp.Error)
		}
		recs := h.records()
		if len(recs) != 1 {
			t.Fatalf("want one line, got %d", len(recs))
		}
		if recs[0].Sent != nil || recs[0].NotifyMS != nil {
			t.Fatalf("no alert must be attempted: %+v", recs[0])
		}
		if calls := h.hub.notifyCalls(); len(calls) != 0 {
			t.Fatalf("want no notify call, got %d", len(calls))
		}
	})

	t.Run("always_send forces the call and records muted", func(t *testing.T) {
		active := map[string][]string{"schedules": {"stretch", "check"}}
		h := startSample(t, active, map[string]any{"slow_seconds": 0, "always_send": true},
			`{"sent":false,"reason":"muted"}`)
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()

		if resp := h.runSchedule(ctx, jobStretch, "run-forced-muted", 1); resp.Error != nil {
			t.Fatalf("stretch: %+v", resp.Error)
		}
		recs := h.records()
		if len(recs) != 1 {
			t.Fatalf("want one line, got %d", len(recs))
		}
		rec := recs[0]
		if rec.Sent == nil || *rec.Sent {
			t.Fatalf("want sent=false recorded, got %+v", rec.Sent)
		}
		if rec.Reason != "muted" {
			t.Fatalf("reason %q, want muted", rec.Reason)
		}
		if rec.NotifyMS == nil {
			t.Fatalf("forced alert attempted but notify_ms is absent: %+v", rec)
		}
		if *rec.NotifyMS < 0 {
			t.Fatalf("notify_ms negative: %d", *rec.NotifyMS)
		}
		calls := h.hub.notifyCalls()
		if len(calls) != 1 || calls[0].Body["category"] != "stretch" {
			t.Fatalf("want one categorized notify, got %+v", calls)
		}
	})
}

// A schedule.run for a contribution the program does not have is rejected by the SDK dispatcher with
// no_contribution and writes no run line.
func TestUnknownScheduleContribution(t *testing.T) {
	active := map[string][]string{
		"schedules":               {"stretch", "check"},
		"notification_categories": {"stretch"},
	}
	h := startSample(t, active, nil, `{"sent":true}`)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()

	resp := h.runSchedule(ctx, "does-not-exist", "run-unknown", 1)
	if resp.Error == nil {
		t.Fatal("unknown contribution answered without an error")
	}
	if resp.Error.Code != wire.ErrorCodeNoContribution {
		t.Fatalf("error code %q, want %q (message %q)", resp.Error.Code, wire.ErrorCodeNoContribution, resp.Error.Message)
	}
	if recs := h.records(); len(recs) != 0 {
		t.Fatalf("an unknown job wrote %d run lines", len(recs))
	}
}

// The test-only slow_seconds configuration is actually waited on (and the wait is bounded by the config maximum).
func TestSlowSecondsIsWaited(t *testing.T) {
	active := map[string][]string{"schedules": {"check"}}
	h := startSample(t, active, map[string]any{"slow_seconds": 1, "always_send": false}, `{"sent":true}`)
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()

	start := time.Now()
	if resp := h.runSchedule(ctx, jobCheck, "run-slow", 1); resp.Error != nil {
		t.Fatalf("check: %+v", resp.Error)
	}
	if elapsed := time.Since(start); elapsed < 900*time.Millisecond {
		t.Fatalf("slow_seconds=1 waited only %v", elapsed)
	}
}

// A cancelled run must stop before the alert handoff and before appending a run line: the runner returns the
// context error so the durable scheduler records the occurrence interrupted and retries the same run id, and the
// sample leaves no runs.jsonl record or notify call. This holds the regression where waitSlow swallowed ctx.Done
// and runJob fell through to append and returned success.
func TestRunJobCancelledStopsBeforeSideEffects(t *testing.T) {
	params := func(job, run string, attempt int) wire.ScheduleRunParams {
		return wire.ScheduleRunParams{
			Contribution: wire.ScheduleContributionID(job),
			Run:          run,
			Due:          time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC),
			Attempt:      attempt,
			Language:     "en",
			TimeZone:     "Asia/Shanghai",
		}
	}

	t.Run("already cancelled context writes no record and no alert", func(t *testing.T) {
		dataDir := t.TempDir()
		log := OpenRunLog(dataDir)
		hub := newFakeHub(t, `{"sent":true}`)
		r := &reminders{
			cfg:  sampleConfig{SlowSeconds: maxSlowSeconds},
			runs: log,
			init: &ext.Init{InitializeParams: wire.InitializeParams{
				Active: map[string][]string{"notification_categories": {categoryStretch}},
			}},
		}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()

		_, err := r.runStretch(ctx, (*ext.Hub)(nil), params(jobStretch, "run-cancelled-already", 1))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancelled stretch run error = %v, want context.Canceled", err)
		}
		if recs, err := log.Records(); err != nil {
			t.Fatal(err)
		} else if len(recs) != 0 {
			t.Fatalf("cancelled run wrote %d records: %+v", len(recs), recs)
		}
		if calls := hub.notifyCalls(); len(calls) != 0 {
			t.Fatalf("cancelled run made %d notify calls: %+v", len(calls), calls)
		}
		if _, err := os.Stat(log.Path()); !os.IsNotExist(err) {
			t.Fatalf("runs.jsonl should not be created for a cancelled run, stat error: %v", err)
		}
	})

	t.Run("cancelled during the slow wait returns promptly with no record", func(t *testing.T) {
		dataDir := t.TempDir()
		log := OpenRunLog(dataDir)
		r := &reminders{cfg: sampleConfig{SlowSeconds: maxSlowSeconds}, runs: log}
		ctx, cancel := context.WithCancel(context.Background())
		go func() {
			time.Sleep(150 * time.Millisecond)
			cancel()
		}()

		start := time.Now()
		_, err := r.runCheck(ctx, nil, params(jobCheck, "run-cancelled-midwait", 2))
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("mid-wait cancellation error = %v, want context.Canceled", err)
		}
		if elapsed := time.Since(start); elapsed > 3*time.Second {
			t.Fatalf("cancelled wait took %v to return", elapsed)
		}
		if recs, err := log.Records(); err != nil {
			t.Fatal(err)
		} else if len(recs) != 0 {
			t.Fatalf("cancelled check wrote %d records: %+v", len(recs), recs)
		}
	})
}

// notify_ms is a pointer on RunRecord so an attempted alert whose handoff took under a millisecond still serializes
// the key as 0; the key is absent only for runs that did not attempt an alert. The raw JSON is asserted because a
// decode into the struct cannot tell a missing key from a zero value.
func TestRunRecordNotifyMSKeyPresence(t *testing.T) {
	zeroMS := int64(0)
	sent := true
	attempted, err := json.Marshal(RunRecord{
		Job:        jobStretch,
		Run:        "run-zero-notify-ms",
		Due:        time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC),
		Attempt:    1,
		ReceivedAt: time.Date(2026, 12, 5, 9, 0, 1, 204_000_000, time.UTC),
		FinishedAt: time.Date(2026, 12, 5, 9, 0, 1, 205_000_000, time.UTC),
		NotifyMS:   &zeroMS,
		Sent:       &sent,
	})
	if err != nil {
		t.Fatal(err)
	}
	raw := string(attempted)
	if !strings.Contains(raw, `"notify_ms":0`) {
		t.Fatalf("an attempted alert with 0 ms must encode notify_ms: %s", raw)
	}
	if !strings.Contains(raw, `"sent":true`) {
		t.Fatalf("the sent decision must be encoded: %s", raw)
	}

	check, err := json.Marshal(RunRecord{
		Job:        jobCheck,
		Run:        "run-check-no-alert",
		Due:        time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC),
		Attempt:    1,
		ReceivedAt: time.Now().UTC(),
		FinishedAt: time.Now().UTC(),
	})
	if err != nil {
		t.Fatal(err)
	}
	checkRaw := string(check)
	if strings.Contains(checkRaw, "notify_ms") || strings.Contains(checkRaw, `"sent"`) || strings.Contains(checkRaw, "reason") {
		t.Fatalf("a run with no alert attempt must omit handoff fields: %s", checkRaw)
	}
}

// The log keeps at most the last 500 lines and leaves no temp file behind.
func TestRunLogKeepsLast500Lines(t *testing.T) {
	log := OpenRunLog(t.TempDir())
	for i := 0; i < maxRunLines+5; i++ {
		rec := RunRecord{Job: jobStretch, Run: fmt.Sprintf("run-%d", i), Attempt: 1,
			ReceivedAt: time.Now().UTC(), FinishedAt: time.Now().UTC()}
		if err := log.Append(rec); err != nil {
			t.Fatalf("append %d: %v", i, err)
		}
	}
	recs, err := log.Records()
	if err != nil {
		t.Fatal(err)
	}
	if len(recs) != maxRunLines {
		t.Fatalf("the log holds %d lines, want %d", len(recs), maxRunLines)
	}
	if recs[0].Run != "run-5" || recs[len(recs)-1].Run != fmt.Sprintf("run-%d", maxRunLines+4) {
		t.Fatalf("the kept window is %s..%s", recs[0].Run, recs[len(recs)-1].Run)
	}
	if _, err := os.Stat(filepath.Join(filepath.Dir(log.Path()), "runs.jsonl.tmp")); !os.IsNotExist(err) {
		t.Fatalf("a temp file was left behind: %v", err)
	}
}

// --- minimal JSON-RPC driver over an exttest.Run's pipes ---

// rpcFrame is one newline-delimited protocol frame (the same shape exttest's hub speaks).
type rpcFrame struct {
	ID     string          `json:"id,omitempty"`
	Method string          `json:"method,omitempty"`
	Params json.RawMessage `json:"params,omitempty"`
	Result json.RawMessage `json:"result,omitempty"`
	Error  *ext.Error      `json:"error,omitempty"`
}

// rpcClient is the hub side of the protocol for one in-process program.
type rpcClient struct {
	t       *testing.T
	to      io.WriteCloser
	from    io.Reader
	mu      sync.Mutex
	next    int
	pending map[string]chan rpcFrame
}

func serveRPCClient(t *testing.T, run exttest.Run) *rpcClient {
	c := &rpcClient{t: t, to: run.ToProgram, from: run.FromProgram, pending: map[string]chan rpcFrame{}}
	go func() {
		sc := bufio.NewScanner(run.FromProgram)
		sc.Buffer(make([]byte, 64*1024), 16*1024*1024)
		for sc.Scan() {
			var f rpcFrame
			if json.Unmarshal(sc.Bytes(), &f) != nil || f.ID == "" {
				continue
			}
			c.mu.Lock()
			ch := c.pending[f.ID]
			c.mu.Unlock()
			if ch != nil {
				select {
				case ch <- f:
				default:
				}
			}
		}
	}()
	return c
}

func (c *rpcClient) call(ctx context.Context, method string, params any) (rpcFrame, error) {
	c.mu.Lock()
	c.next++
	id := fmt.Sprintf("test-%d", c.next)
	ch := make(chan rpcFrame, 1)
	c.pending[id] = ch
	c.mu.Unlock()
	defer func() {
		c.mu.Lock()
		delete(c.pending, id)
		c.mu.Unlock()
	}()
	raw, err := json.Marshal(params)
	if err != nil {
		return rpcFrame{}, err
	}
	frame, err := json.Marshal(rpcFrame{ID: id, Method: method, Params: raw})
	if err != nil {
		return rpcFrame{}, err
	}
	if _, err := c.to.Write(append(frame, '\n')); err != nil {
		return rpcFrame{}, err
	}
	select {
	case f := <-ch:
		return f, nil
	case <-ctx.Done():
		return rpcFrame{}, ctx.Err()
	}
}

// --- fake hub HTTP server for POST /api/v1/notify ---

type notifyCall struct {
	Body map[string]any
	Auth string
}

type fakeHub struct {
	server   *httptest.Server
	mu       sync.Mutex
	calls    []notifyCall
	response string
}

func newFakeHub(t *testing.T, response string) *fakeHub {
	t.Helper()
	h := &fakeHub{response: response}
	h.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, _ := io.ReadAll(r.Body)
		var body map[string]any
		_ = json.Unmarshal(raw, &body)
		h.mu.Lock()
		h.calls = append(h.calls, notifyCall{Body: body, Auth: r.Header.Get("Authorization")})
		h.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(h.response))
	}))
	t.Cleanup(h.server.Close)
	// The SDK's Hub.HTTPClient reads the hub credentials from the process environment at call time.
	t.Setenv("PERSONA_HUB_URL", h.server.URL)
	t.Setenv("PERSONA_HUB_TOKEN", "test-extension-token")
	return h
}

func (h *fakeHub) notifyCalls() []notifyCall {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]notifyCall(nil), h.calls...)
}

// sampleHarness is one initialized program plus its data directory and fake hub.
type sampleHarness struct {
	t       *testing.T
	client  *rpcClient
	dataDir string
	hub     *fakeHub
}

func startSample(t *testing.T, active map[string][]string, config map[string]any, hubResponse string) *sampleHarness {
	t.Helper()
	dataDir := t.TempDir()
	hub := newFakeHub(t, hubResponse)
	run := exttest.Serve(t, program())
	client := serveRPCClient(t, run)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	info := &wire.ExtensionInfo{ID: "reminders", Version: "0.1.0", Dir: t.TempDir(), DataDir: dataDir}
	initParams := wire.InitializeParams{
		Protocol:  ext.Protocol,
		Extension: info,
		Plugin:    info,
		Hub: wire.HubInfo{
			Role:            wire.HubRoleCenter,
			Timezone:        "Asia/Shanghai",
			ExtensionPoints: map[string]int{},
		},
		Granted: wire.Permissions{Hub: []string{"notify"}},
		Active:  active,
	}
	if config != nil {
		raw, err := json.Marshal(config)
		if err != nil {
			t.Fatal(err)
		}
		initParams.Config = raw
	}
	resp, err := client.call(ctx, wire.MethodInitialize, initParams)
	if err != nil {
		t.Fatalf("initialize call: %v", err)
	}
	if resp.Error != nil {
		t.Fatalf("initialize answered error: %+v", resp.Error)
	}
	return &sampleHarness{t: t, client: client, dataDir: dataDir, hub: hub}
}

func (h *sampleHarness) runSchedule(ctx context.Context, job, runID string, attempt int) rpcFrame {
	return h.runScheduleLang(ctx, job, runID, attempt, langEN)
}

// runScheduleLang drives one schedule.run with an explicit owner language, so the localized alert title can be
// asserted on the wire the hub actually sends.
func (h *sampleHarness) runScheduleLang(ctx context.Context, job, runID string, attempt int, language string) rpcFrame {
	h.t.Helper()
	params := wire.ScheduleRunParams{
		Contribution: wire.ScheduleContributionID(job),
		Run:          runID,
		Due:          time.Date(2026, 12, 5, 9, 0, 0, 0, time.UTC),
		Attempt:      attempt,
		Language:     language,
		TimeZone:     "Asia/Shanghai",
	}
	resp, err := h.client.call(ctx, "schedule.run", params)
	if err != nil {
		h.t.Fatalf("schedule.run %s: %v", job, err)
	}
	return resp
}

func (h *sampleHarness) records() []RunRecord {
	h.t.Helper()
	recs, err := OpenRunLog(h.dataDir).Records()
	if err != nil {
		h.t.Fatalf("read runs.jsonl: %v", err)
	}
	return recs
}

// rawRunLine returns the raw runs.jsonl line for the given run id, so tests can assert on the exact JSON keys
// (for example that a zero notify_ms is present) rather than only the decoded struct.
func rawRunLine(t *testing.T, dataDir, runID string) string {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(dataDir, "runs.jsonl"))
	if err != nil {
		t.Fatalf("read runs.jsonl: %v", err)
	}
	for _, line := range bytes.Split(raw, []byte{'\n'}) {
		if len(bytes.TrimSpace(line)) == 0 {
			continue
		}
		var head struct {
			Run string `json:"run"`
		}
		if err := json.Unmarshal(line, &head); err != nil {
			t.Fatalf("parse runs.jsonl line: %v", err)
		}
		if head.Run == runID {
			return string(line)
		}
	}
	t.Fatalf("no runs.jsonl line for run %q", runID)
	return ""
}
