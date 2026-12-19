package schedule

import (
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The cron rule itself (parsing, next-run matching, wall-clock DST helpers and the words) lives in
// server/internal/cronrule, shared with the extension host so Scheduled tasks and extension jobs apply exactly the
// same rule. This file keeps the assistant's wording and reply shaping on top of it.

// CronRuns is how many upcoming runs a view, a preview and a tool's reply list.
const CronRuns = 5

// ParseCron reads a cron expression with the assistant's minimum gap (minEvery); the errors say what is wrong in the
// user's words (English for the tools).
func ParseCron(expr string) (cronrule.Rule, error) {
	return cronrule.Parse(expr, minEvery)
}

// cronNext is the next run of a stored expression after `after`; zero when it does not parse (checkTask refuses those).
func cronNext(expr string, after time.Time, loc *time.Location) time.Time {
	r, err := ParseCron(expr)
	if err != nil {
		return time.Time{}
	}
	return r.Next(after, loc)
}

// CronText is a stored expression in words in l; "" when it does not parse or has none.
func CronText(expr string, l i18n.Lang) string {
	r, err := ParseCron(expr)
	if err != nil {
		return ""
	}
	return r.Text(l)
}

// runsText lists runs for the tools: "11-12 09:00 Thu, 11-13 09:00 Fri".
func runsText(runs []time.Time, loc *time.Location) string {
	parts := make([]string, len(runs))
	for i, at := range runs {
		parts[i] = at.In(loc).Format("01-02 15:04 Mon")
	}
	return strings.Join(parts, ", ")
}

// zoneName names loc for the tools and the preview: its IANA name, and the offset now.
func zoneName(loc *time.Location, now time.Time) string {
	return loc.String() + " (UTC" + now.In(loc).Format("-07:00") + ")"
}

// cronReply is a rule as the tools' replies say it: "cron `0 9 * * 1-5` (At 09:00, Monday through Friday) in Asia/Taipei
// (UTC+08:00); next runs 11-12 09:00 Thu, 11-13 09:00 Fri, …".
func cronReply(r cronrule.Rule, loc *time.Location, now time.Time) string {
	s := "cron `" + r.Expr() + "`"
	if text := r.Text(i18n.En); text != "" {
		s += " (" + text + ")"
	}
	return s + " in " + zoneName(loc, now) + "; next runs " + runsText(r.NextRuns(now, loc, CronRuns), loc)
}
