// Owner-facing schedule views for an extension's details (#13402, design section 8).
//
// GET /api/v1/extensions/{id}/-/ carries `schedules[]`: one extwire.ExtensionScheduleView per item of the
// extension's FULL manifest, in manifest order, including jobs the owner switched off. The manager — not the
// clients — decides the translated title, the typed rule and its words, the on/off/held state, the next run and
// the newest last run with localized status words. This file only projects the stored rows (server/internal/db
// extension_schedules) onto the generated wire types; it owns no scheduling, claiming or dispatch.
package extmgr

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/extwire"
	"github.com/nwverse/persona/server/internal/i18n"
)

// scheduleViews builds the Automatic runs rows for p's full manifest in request language l. It returns nil when the
// manifest declares no jobs, so the details answer omits `schedules`. A manager without the schedule store (a test
// store or a build without the table) still returns the declared jobs with their titles, rule and state; only
// next_run and last_run are absent, because those come from the rows.
func (ps *extensions) scheduleViews(ctx context.Context, p *extension.Extension, l i18n.Lang) []extwire.ExtensionScheduleView {
	if p == nil || p.Full == nil {
		return nil
	}
	items := p.Full.Schedules()
	if len(items) == 0 {
		return nil
	}

	rows := ps.scheduleViewRows(ctx, p.Record.ID)
	byContribution := make(map[string]db.ExtensionScheduleRow, len(rows))
	for _, row := range rows {
		byContribution[row.Contribution] = row
	}

	// p.Manifest is the effective manifest with switched-off contributions removed; its schedule ids are the jobs
	// whose own switch is on. The view still walks p.Full so switched-off jobs are listed (design section 8).
	active := make(map[string]bool)
	if p.Manifest != nil {
		for _, item := range p.Manifest.Schedules() {
			active[item.ID.String()] = true
		}
	}
	// Held per design 7.1/8: enabled and contribution-on but not runnable now — a compatibility problem, setup not
	// complete (Registry.Missing, the same needs-setup answer the list shows), or this hub is a mesh member where
	// the loop claims nothing. The off checks above take precedence.
	held := p.Problem != "" || ps.scheduleNeedsSetup(ctx, p) || ps.scheduleMeshMember()
	now := ps.scheduleViewNow()

	views := make([]extwire.ExtensionScheduleView, 0, len(items))
	for _, item := range items {
		id := item.ID.String()
		view := extwire.ExtensionScheduleView{
			ID:       extwire.ExtensionScheduleID(id),
			Title:    p.L10n.ScheduleTitle(l, id, item.Title),
			Rule:     scheduleRuleView(item),
			RuleText: extension.ScheduleRuleText(l, item),
			Durable:  item.Durable,
		}
		switch {
		case !p.Record.Enabled || !active[id]:
			view.State = extwire.ExtensionScheduleStateOff
		case held:
			view.State = extwire.ExtensionScheduleStateHeld
		default:
			view.State = extwire.ExtensionScheduleStateOn
		}
		if row, ok := byContribution[id]; ok {
			// Next run is the row's due pointer only while the server calls the job on; a paused/off/held row has
			// its next_due cleared or must not advertise a run.
			if view.State == extwire.ExtensionScheduleStateOn && !row.NextDue.IsZero() {
				view.NextRun = row.NextDue
				// next_text words the same instant in the owner's zone and the request language with a zone label,
				// so clients never format the UTC timestamp in the device's zone. It is additive: next_run stays.
				view.NextText = scheduleNextText(l, row.NextDue, ps.scheduleOwnerLocation())
			}
			view.LastRun = scheduleLastRun(row, now, l)
		}
		views = append(views, view)
	}
	return views
}

// scheduleViewRows reads this extension's schedule rows from the scheduler's store. A missing store or a read
// failure yields no rows: the view still describes the declared jobs and the next request retries. The error is
// logged with the extension id only, never row contents.
func (ps *extensions) scheduleViewRows(ctx context.Context, extensionID string) []db.ExtensionScheduleRow {
	ss := ps.scheduleStore()
	if ss == nil {
		return nil
	}
	rows, err := ss.ExtensionSchedules(ctx, extensionID)
	if err != nil {
		if ps.h != nil {
			ps.h.logf("extension schedules: read owner view rows for %q: %v", extensionID, err)
		}
		return nil
	}
	return rows
}

// scheduleStore resolves the scheduler's published schedule store the same way the reconcile loop does (injected
// in tests, the Manager's database store in production). Nil when no store keeps extension_schedules.
func (ps *extensions) scheduleStore() scheduleStore {
	if ps == nil || ps.h == nil || ps.h.schedules == nil {
		return nil
	}
	return ps.h.schedules.storeFor(ps.h)
}

// scheduleNeedsSetup reports whether the registry still lists required setup for p. It is false without a
// registry (unit-built extensions in tests).
func (ps *extensions) scheduleNeedsSetup(ctx context.Context, p *extension.Extension) bool {
	if ps == nil || ps.reg == nil || p == nil {
		return false
	}
	return len(ps.reg.Missing(ctx, p)) > 0
}

// scheduleMeshMember reports whether this manager's hub is a mesh member (claims nothing there).
func (ps *extensions) scheduleMeshMember() bool {
	return ps != nil && ps.h != nil && ps.h.isMember()
}

// scheduleViewNow is the instant used for the live-lease test. The scheduler's clock is injectable in tests and
// is time.Now in production, so the view and the store's lease timestamps share one clock in deterministic tests.
func (ps *extensions) scheduleViewNow() time.Time {
	if ps != nil && ps.h != nil && ps.h.schedules != nil && ps.h.schedules.now != nil {
		return ps.h.schedules.now()
	}
	return time.Now()
}

// scheduleRuleView projects one manifest timing onto the typed wire rule. Validation guarantees exactly one of
// every_minutes and cron is present; an interval keeps its minute gap, a cron job keeps its expression.
func scheduleRuleView(item wire.ScheduleItem) extwire.ExtensionScheduleRule {
	if item.EveryMinutes > 0 {
		return extwire.ExtensionScheduleRule{
			Kind:         extwire.ExtensionScheduleRuleKindInterval,
			EveryMinutes: item.EveryMinutes,
		}
	}
	return extwire.ExtensionScheduleRule{
		Kind: extwire.ExtensionScheduleRuleKindCron,
		Cron: item.Cron,
	}
}

// scheduleLastRun projects the newest run for the owner view. An open occurrence whose lease is still live is shown
// as a synthesized `running` record carrying the row's open occurrence identity, due, stamped start, attempt and the
// measured start delay (`started - due`, the queueing latency already known once the run reached dispatch; the
// pinned durable_retry_running fixture pins 1000 ms for a one-second delay). Execution duration stays absent for an
// in-flight run because its finish is unknown. Otherwise the newest closed record is runs[0] — the history is
// newest-first — decoded from the stored extwire.ExtensionScheduleRun JSON, which carries no localized words;
// status_text is filled here in the request language. A row with no history returns nil so the field is omitted.
func scheduleLastRun(row db.ExtensionScheduleRow, now time.Time, l i18n.Lang) *extwire.ExtensionScheduleRun {
	if row.LeaseToken != "" && !row.LeaseUntil.IsZero() && row.LeaseUntil.After(now) {
		run := extwire.ExtensionScheduleRun{
			Run:     extwire.ExtensionScheduleRunID(row.RunID),
			Due:     row.RunDue,
			Started: row.StartedAt,
			Status:  extwire.ExtensionScheduleRunStatusRunning,
			Attempt: row.Attempt,
		}
		// Start delay is a measured difference between two stamped instants on the row, not a fabricated timing; it is
		// present for every live run that reached dispatch (StartedAt non-zero), matching scheduleRecord for closed runs.
		if !row.StartedAt.IsZero() {
			delay := row.StartedAt.Sub(row.RunDue).Milliseconds()
			run.StartDelayMs = &delay
		}
		run.StatusText = scheduleStatusText(l, run.Status)
		return &run
	}
	if len(row.Runs) == 0 {
		return nil
	}
	var records []extwire.ExtensionScheduleRun
	if err := json.Unmarshal(row.Runs, &records); err != nil {
		return nil
	}
	if len(records) == 0 {
		return nil
	}
	run := records[0]
	run.StatusText = scheduleStatusText(l, run.Status)
	return &run
}

// scheduleStatusText maps a run status to its localized owner words (extension-schedules.status_*). The five
// closed statuses have explicit catalog keys in every server language; an unknown status keeps the key-shaped
// fallback rather than inventing words.
func scheduleStatusText(l i18n.Lang, status extwire.ExtensionScheduleRunStatus) string {
	switch status {
	case extwire.ExtensionScheduleRunStatusOk:
		return i18n.T(l, "extension-schedules.status_ok")
	case extwire.ExtensionScheduleRunStatusFailed:
		return i18n.T(l, "extension-schedules.status_failed")
	case extwire.ExtensionScheduleRunStatusInterrupted:
		return i18n.T(l, "extension-schedules.status_interrupted")
	case extwire.ExtensionScheduleRunStatusSkipped:
		return i18n.T(l, "extension-schedules.status_skipped")
	case extwire.ExtensionScheduleRunStatusRunning:
		return i18n.T(l, "extension-schedules.status_running")
	default:
		return i18n.T(l, "extension-schedules.status_"+string(status))
	}
}

// scheduleOwnerLocation is the owner's time zone the scheduler reads every rule in (Manager.userLocation: the
// configured owner zone, else this machine's) — the exact zone the planner matches cron rules in and the zone the
// next-run words must use, so rule_text and next_text agree. A unit-built view without a manager gets userLocation's
// own default.
func (ps *extensions) scheduleOwnerLocation() *time.Location {
	var h *Manager
	if ps != nil {
		h = ps.h
	}
	return h.userLocation()
}

// scheduleNextText words a next-run instant as one owner-facing phrase in l and loc: the localized weekday, month,
// day and 24-hour clock in the owner's zone, followed by a short unambiguous UTC-offset label (GMT+8, GMT-5,
// GMT+5:30), wrapped by the catalog's extension-schedules.next_at phrase ("Next: …", "下次：…", "次回：…"). The
// weekday and month names are catalog words so the phrase follows the request language; Go's own time names are
// English and are deliberately not used. The offset is read from the instant after converting to loc, so a DST
// transition carries the offset actually in effect at the next run.
func scheduleNextText(l i18n.Lang, next time.Time, loc *time.Location) string {
	if loc == nil { // no caller passes none (scheduleOwnerLocation never is); the offset label keeps a UTC phrase true
		loc = time.UTC
	}
	t := next.In(loc)
	when := i18n.T(l, "extension-schedules.next_when", i18n.Args{
		"weekday": i18n.T(l, "extension-schedules.weekday_"+scheduleWeekdayKey(t.Weekday())),
		"month":   i18n.T(l, "extension-schedules.month_"+strconv.Itoa(int(t.Month()))),
		"day":     t.Day(),
		"time":    t.Format("15:04"),
	})
	return i18n.T(l, "extension-schedules.next_at", i18n.Args{"when": when, "zone": scheduleZoneLabel(t)})
}

// scheduleWeekdayKey maps Go's Sunday=0..Saturday=6 weekday to the catalog's ISO ordering Monday=1..Sunday=7, the
// same numbering the manifest's weekday fields and the cron describer use.
func scheduleWeekdayKey(w time.Weekday) string {
	if w == time.Sunday {
		return "7"
	}
	return strconv.Itoa(int(w))
}

// scheduleZoneLabel renders the instant's UTC offset as a short label that cannot be read as a locale-specific
// abbreviation: GMT+8, GMT-5 or GMT+5:30 (GMT+0 for UTC). It is a label for a reader on another device, not the
// zone name; the wall-clock fields already are the owner zone's.
func scheduleZoneLabel(t time.Time) string {
	_, offset := t.Zone()
	sign := "+"
	if offset < 0 {
		sign = "-"
		offset = -offset
	}
	hours, minutes := offset/3600, (offset%3600)/60
	if minutes == 0 {
		return "GMT" + sign + strconv.Itoa(hours)
	}
	return "GMT" + sign + strconv.Itoa(hours) + ":" + strconv.Itoa(minutes)
}
