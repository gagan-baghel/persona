// Reminders sample: a small, real extension that uses the scheduled-jobs and notification-categories points
// added for #13402. It declares two jobs:
//
//   - "stretch": an interval job every 60 minutes. Each run sends one alert in the "stretch" category (priority P2).
//     The alert title is a runtime word selected from the run's ScheduleRunParams.Language (en, zh-Hans or ja;
//     English is "Time to stretch"), unless the owner switched that category off and the test-only always_send
//     setting is false.
//   - "check": a durable weekday cron job ("0 9 * * 1-5"). It records a run like the stretch job but sends no
//     alert; the host retries an interrupted occurrence with the same run id and a higher attempt.
//
// Every run appends one JSON line to runs.jsonl in the extension's data directory (see runs.go): the occurrence
// identity, due time, attempt, when the runner received and finished it, and for an alert attempt the hub handoff
// time in milliseconds plus the hub's sent decision and reason.
//
// The two configuration fields slow_seconds (0-25) and always_send are test-only knobs used by the end-to-end check
// that forces due times and interrupts a durable run mid-sleep. They are ordinary manifest configuration, not
// product-code time controls.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"time"

	"github.com/nwverse/persona/sdk/go/ext"
	"github.com/nwverse/persona/sdk/go/wire"
)

//go:embed persona-extension.json
var manifest []byte

const (
	// jobStretch is the hourly alert job; jobCheck is the durable weekday check.
	jobStretch = "stretch"
	jobCheck   = "check"

	// pointNotificationCategories is the extension point whose active list carries the owner's category switches.
	pointNotificationCategories = "notification_categories"
	// categoryStretch is the one alert category this sample declares and sends.
	categoryStretch = "stretch"

	// stretchAlertTitleEN is the English source alert title and the fallback for an unsupported run language; the
	// en/zh-Hans/ja titles themselves are the alerts.stretch resources in l10n/*.json (see l10n.go).
	stretchAlertTitleEN = "Time to stretch"
	stretchAlertID      = "stretch"

	// maxSlowSeconds mirrors the manifest configuration's maximum; the program clamps to it so a hand-edited
	// configuration can never sleep past the host's call budget.
	maxSlowSeconds = 25
)

// sampleConfig is the manifest's configuration object, with the schema's defaults filled in by the host.
type sampleConfig struct {
	// SlowSeconds makes each run wait before its work; 0 (the default) runs immediately. It exists for tests.
	SlowSeconds int `json:"slow_seconds"`
	// AlwaysSend sends the stretch alert even when the stretch category is not in initialize.active (the owner
	// switched it off). The hub still enforces the mute and answers sent:false, reason:"muted". It exists for tests.
	AlwaysSend bool `json:"always_send"`
}

// reminders is the extension program: the initialize-time Init and configuration, and the bounded run log.
type reminders struct {
	init *ext.Init
	cfg  sampleConfig
	runs *RunLog
}

func main() { ext.Main(program()) }

// program builds the SDK program from the embedded manifest. Tests serve the same value through exttest.Serve.
func program() ext.Program {
	var m struct {
		ID      string `json:"id"`
		Version string `json:"version"`
	}
	_ = json.Unmarshal(manifest, &m)
	r := &reminders{}
	return ext.Program{
		ID:       m.ID,
		Version:  m.Version,
		Manifest: manifest,
		Init:     r.initProgram,
		Schedules: map[string]ext.ScheduleRunner{
			jobStretch: r.runStretch,
			jobCheck:   r.runCheck,
		},
	}
}

// initProgram keeps the initialize payload (for Init.On) and decodes the configuration, then opens runs.jsonl in
// the data directory the hub gave.
func (r *reminders) initProgram(_ context.Context, in *ext.Init, _ *ext.Hub) (map[string]any, error) {
	var cfg sampleConfig
	if err := in.Config(&cfg); err != nil {
		return nil, err
	}
	if cfg.SlowSeconds < 0 {
		cfg.SlowSeconds = 0
	}
	if cfg.SlowSeconds > maxSlowSeconds {
		cfg.SlowSeconds = maxSlowSeconds
	}
	dir := in.Info().DataDir
	if dir == "" {
		dir = ext.Env().Data
	}
	if dir == "" {
		return nil, errors.New("the hub gave no data directory")
	}
	r.init = in
	r.cfg = cfg
	r.runs = OpenRunLog(dir)
	return nil, nil
}

// runStretch is the hourly job: wait the test-only delay, send the stretch alert when the category is on (or
// always_send is set), and record the run.
func (r *reminders) runStretch(ctx context.Context, hub *ext.Hub, p wire.ScheduleRunParams) (wire.ScheduleRunResult, error) {
	return r.runJob(ctx, hub, p, jobStretch, true)
}

// runCheck is the durable weekday job: it only records the run. Its slow wait gives the end-to-end check a window
// in which to interrupt the occurrence; the host then retries it with the same run id and attempt 2.
func (r *reminders) runCheck(ctx context.Context, hub *ext.Hub, p wire.ScheduleRunParams) (wire.ScheduleRunResult, error) {
	return r.runJob(ctx, hub, p, jobCheck, false)
}

// runJob records one occurrence, performs the optional alert handoff, appends the JSON line and returns the reserved
// empty ScheduleRunResult. A failure to append the record is a failed run; an alert call error is returned after the
// attempt is recorded so the host classifies the run and keeps only the error code.
func (r *reminders) runJob(ctx context.Context, hub *ext.Hub, p wire.ScheduleRunParams, job string, alert bool) (wire.ScheduleRunResult, error) {
	rec := RunRecord{
		Job:        job,
		Run:        p.Run,
		Due:        p.Due.UTC(),
		Attempt:    p.Attempt,
		ReceivedAt: time.Now().UTC(),
	}
	// A cancelled or timed-out wait ends the occurrence as an interrupted run: return the context error before any
	// alert handoff or run line, so the durable scheduler retries the same run id instead of recording a success.
	if err := r.waitSlow(ctx); err != nil {
		return wire.ScheduleRunResult{}, err
	}

	var alertErr error
	if alert && r.alertAllowed() {
		title := stretchAlertTitleFor(p.Language)
		rec.NotifyMS, rec.Sent, rec.Reason, alertErr = r.sendStretchAlert(ctx, hub, title)
	}
	rec.FinishedAt = time.Now().UTC()

	if err := r.runs.Append(rec); err != nil {
		return wire.ScheduleRunResult{}, err
	}
	if alertErr != nil {
		return wire.ScheduleRunResult{}, alertErr
	}
	return wire.ScheduleRunResult{}, nil
}

// alertAllowed reports whether this run should attempt the stretch alert: the category is active in initialize
// (the owner's switch is on; an older hub sends no active map and Init.On reports on), or the test-only
// always_send configuration forces the call so the hub's own mute enforcement can be observed.
func (r *reminders) alertAllowed() bool {
	return r.cfg.AlwaysSend || r.init.On(pointNotificationCategories, categoryStretch)
}

// sendStretchAlert times the hub handoff (POST /api/v1/notify) and returns the elapsed milliseconds as a pointer
// (so a sub-millisecond call is recorded as `"notify_ms":0` rather than omitted), together with the hub's sent
// decision and reason. The title is already localized for the run's owner language by stretchAlertTitleFor. The SDK
// client uses the extension's scoped hub credentials delivered in the process environment
// (PERSONA_HUB_URL / PERSONA_HUB_TOKEN).
func (r *reminders) sendStretchAlert(ctx context.Context, hub *ext.Hub, title string) (*int64, *bool, string, error) {
	client, err := hub.HTTPClient()
	if err != nil {
		return nil, nil, "", err
	}
	start := time.Now()
	res, err := client.SendNotify(ctx, ext.NotifyRequest{
		Title:    title,
		ID:       stretchAlertID,
		Category: categoryStretch,
	})
	notifyMS := time.Since(start).Milliseconds()
	if err != nil {
		return &notifyMS, nil, "", err
	}
	sent := res.Sent
	return &notifyMS, &sent, res.Reason, nil
}

// waitSlow sleeps the configured test-only delay and returns nil when the full delay elapsed. It returns the
// context error as soon as the run's context ends (the host stopping the program or cancelling the call), including
// a context already cancelled before the run started; the caller stops without sending an alert or recording a run.
func (r *reminders) waitSlow(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	seconds := r.cfg.SlowSeconds
	if seconds <= 0 {
		return nil
	}
	timer := time.NewTimer(time.Duration(seconds) * time.Second)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}
