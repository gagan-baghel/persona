// Package cronrule parses and matches the standard 5-field cron rule shared by the owner's Scheduled tasks
// (server/internal/assistant/schedule/schedule_cron.go) and the extension jobs the extension host runs
// (server/internal/extension and server/internal/extmgr). Both must apply exactly the same rule, and neither side
// imports the other. This is a pure library: it owns no store, route, process or model call.
//
// A rule is `minute hour day-of-month month day-of-week`, or an alias (@hourly, @daily / @midnight, @weekly,
// @monthly, @yearly / @annually), read in the caller's time zone (docs/assistant/assistant.md "Scheduled tasks").
// robfig/cron parses it and finds the next match; on top:
//   - it is matched on the wall clock, so a clock change never runs one time twice: the hour a fall-back repeats runs
//     once (its first pass), and a time the clock skips (spring forward) runs shifted by the gap (02:30 → 03:30), at
//     most once even when that is a time it runs anyway;
//   - day of month and day of week are Vixie cron's: when both are restricted (neither starts with *), a day matching
//     either one runs, otherwise both have to match. robfig takes "*/2" for restricted; Vixie does not;
//   - 7 is Sunday as well as 0;
//   - two runs are at least minGap minutes apart, as an interval task's;
//   - @every, a seconds field and a TZ= / CRON_TZ= prefix are refused: an interval is `every`, the time zone the user's.
//
// The error keys stay in the assistant-schedule namespace (assistant-schedule.cron_*) because the assistant's task
// tools and views own their English wording and the en / zh-Hans / ja catalogs; the rule itself is behavior only.
//
//persona:layer library
package cronrule

import (
	"strconv"
	"strings"
	"sync"
	"time"

	crondesc "github.com/lnquy/cron"
	"github.com/robfig/cron/v3"

	"github.com/nwverse/persona/server/internal/i18n"
)

// cronStar is robfig's mark of a field written as * (its starBit): a day field with it leaves the other one in charge.
const cronStar = 1 << 63

var cronParser = cron.NewParser(cron.Minute | cron.Hour | cron.Dom | cron.Month | cron.Dow)

var cronAliases = map[string]string{
	"@yearly":   "0 0 1 1 *",
	"@annually": "0 0 1 1 *",
	"@monthly":  "0 0 1 * *",
	"@weekly":   "0 0 * * 0",
	"@daily":    "0 0 * * *",
	"@midnight": "0 0 * * *",
	"@hourly":   "0 * * * *",
}

// cronFields name the five fields in errors, with what each takes.
var cronFields = [5]string{
	"assistant-schedule.cron_minute",
	"assistant-schedule.cron_hour",
	"assistant-schedule.cron_day_of_month",
	"assistant-schedule.cron_month",
	"assistant-schedule.cron_day_of_week",
}

// Rule is one parsed 5-field cron expression. The zero Rule is no rule; Parse never returns one with a nil error.
type Rule struct {
	expr   string             // as stored: trimmed, single spaces, an alias as written
	fields [5]string          // the five fields it stands for, aliases spelled out and 7 read as Sunday
	spec   *cron.SpecSchedule // matched on the wall clock, written in UTC
}

// Expr returns the stored expression as parsed: trimmed, single spaces, an alias as written.
func (c Rule) Expr() string { return c.expr }

// IsZero reports whether c is the zero Rule (no parsed expression).
func (c Rule) IsZero() bool { return c.spec == nil }

// Parse reads a cron expression; minGap is the fewest minutes two runs may be apart (the assistant passes its
// interval minimum). The errors say what is wrong in the user's words (English for the tools).
func Parse(expr string, minGap int) (Rule, error) {
	expr = strings.Join(strings.Fields(expr), " ")
	q := strconv.Quote(expr)
	if expr == "" {
		return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_empty")
	}
	if upper := strings.ToUpper(expr); strings.HasPrefix(upper, "TZ=") || strings.HasPrefix(upper, "CRON_TZ=") {
		return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_zone", i18n.Args{"cron": q})
	}
	written := strings.Fields(expr)
	if strings.HasPrefix(expr, "@") {
		if strings.EqualFold(written[0], "@every") {
			return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_every", i18n.Args{"min": minGap})
		}
		alias, ok := cronAliases[strings.ToLower(written[0])]
		if !ok || len(written) > 1 {
			return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_alias", i18n.Args{"cron": q})
		}
		written = strings.Fields(alias)
	}
	if len(written) != 5 {
		return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_fields", i18n.Args{"cron": q, "n": len(written)})
	}
	r := Rule{expr: expr}
	copy(r.fields[:], written)
	r.fields[4] = sundaySeven(r.fields[4])
	sched, err := cronParser.Parse(strings.Join(r.fields[:], " "))
	if err != nil {
		return Rule{}, cronFieldError(q, written, r.fields)
	}
	spec, ok := sched.(*cron.SpecSchedule)
	if !ok { // the parser's options make only these; anything else is no cron line of ours
		return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_alias", i18n.Args{"cron": q})
	}
	spec.Location = time.UTC
	if strings.HasPrefix(r.fields[2], "*") {
		spec.Dom |= cronStar
	}
	if strings.HasPrefix(r.fields[4], "*") {
		spec.Dow |= cronStar
	}
	r.spec = spec
	if g := r.Gap(); g < minGap {
		return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_often", i18n.Args{"cron": q, "gap": g, "min": minGap})
	}
	if spec.Next(time.Now().UTC()).IsZero() {
		return Rule{}, i18n.ErrEnglish("assistant-schedule.cron_never", i18n.Args{"cron": q})
	}
	return r, nil
}

// cronFieldError names the first field that does not parse on its own (written: as the user wrote them).
func cronFieldError(q string, written []string, fields [5]string) error {
	for i := range fields {
		probe := []string{"*", "*", "*", "*", "*"}
		probe[i] = fields[i]
		if _, err := cronParser.Parse(strings.Join(probe, " ")); err != nil {
			return i18n.ErrEnglish("assistant-schedule.cron_field", i18n.Args{"cron": q, "field": i18n.ErrEnglish(cronFields[i]),
				"value": strconv.Quote(written[i])})
		}
	}
	return i18n.ErrEnglish("assistant-schedule.cron_fields", i18n.Args{"cron": q, "n": len(written)})
}

// sundaySeven reads a 7 in the day-of-week field as Sunday, as Vixie cron does (robfig knows only 0): "7" → "0",
// "5-7" → "5-6,0". A step over a range to 7 is left for the parser to refuse.
func sundaySeven(f string) string {
	items := strings.Split(f, ",")
	for i, it := range items {
		switch {
		case it == "7" || it == "7-7":
			items[i] = "0"
		case strings.HasSuffix(it, "-7") && !strings.Contains(it, "/"):
			items[i] = strings.TrimSuffix(it, "-7") + "-6,0"
		}
	}
	return strings.Join(items, ",")
}

// Gap is the fewest minutes between two runs: within an hour, and from the last minute of one hour to the first of the
// next when two hours in a row run (23 and 0 count as in a row).
func (c Rule) Gap() int {
	if c.spec == nil {
		return 0
	}
	var mins []int
	for m := range 60 {
		if c.spec.Minute&(1<<m) != 0 {
			mins = append(mins, m)
		}
	}
	g := 24 * 60
	for i := 1; i < len(mins); i++ {
		g = min(g, mins[i]-mins[i-1])
	}
	hours := c.spec.Hour &^ cronStar
	if hours&(hours>>1) != 0 || hours&(1<<23) != 0 && hours&1 != 0 {
		g = min(g, 60-mins[len(mins)-1]+mins[0])
	}
	return g
}

// Next is the first run strictly after `after` in loc; zero when there is none in the next five years.
func (c Rule) Next(after time.Time, loc *time.Location) time.Time {
	if c.spec == nil {
		return time.Time{}
	}
	w := WallClock(after, loc)
	// When loc sprang forward within the last gap, skipped wall-clock times before w can shift past `after`.
	_, afterOff := after.In(loc).Zone()
	if _, prevOff := after.Add(-12 * time.Hour).In(loc).Zone(); afterOff > prevOff {
		gap := time.Duration(afterOff-prevOff) * time.Second
		if _, beforeGap := after.Add(-gap).In(loc).Zone(); beforeGap < afterOff {
			w = w.Add(-gap)
		}
	}
	// A match can come out at or before `after` (fall-back second pass or spring-forward lookback), and a skipped
	// wall time can shift later than a subsequent real wall time (e.g. 30m or 2h DST). Once a match is found, keep
	// scanning until wall time reaches WallClock(best, loc) so the earliest actual instant wins.
	var best, stop time.Time
	for range 1000 {
		if w = c.spec.Next(w); w.IsZero() {
			break
		}
		if !best.IsZero() && !w.Before(stop) {
			break
		}
		if at := WallInstant(w, loc); at.After(after) && (best.IsZero() || at.Before(best)) {
			best = at
			stop = WallClock(best, loc)
			if !w.Before(stop) {
				break
			}
		}
	}
	return best
}

// NextRuns are the n runs after `after`.
func (c Rule) NextRuns(after time.Time, loc *time.Location, n int) []time.Time {
	var out []time.Time
	for at := after; len(out) < n; {
		if at = c.Next(at, loc); at.IsZero() {
			break
		}
		out = append(out, at)
	}
	return out
}

// WallClock is what the wall clock in loc shows at t, written in UTC.
func WallClock(t time.Time, loc *time.Location) time.Time {
	l := t.In(loc)
	return time.Date(l.Year(), l.Month(), l.Day(), l.Hour(), l.Minute(), l.Second(), l.Nanosecond(), time.UTC)
}

// WallInstant is when the wall clock in loc shows w (a minute written in UTC). Of the two passes of a fall-back hour it
// is the first; a time the clock skips is shifted by the gap, as if the clock had not moved.
func WallInstant(w time.Time, loc *time.Location) time.Time {
	t := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), 0, 0, loc)
	_, before := t.Add(-12 * time.Hour).Zone()
	if !shows(t, w, loc) {
		m := time.Date(w.Year(), w.Month(), w.Day(), w.Hour(), w.Minute(), 0, 0, time.UTC)
		return time.Unix(m.Unix()-int64(before), 0).In(loc)
	}
	if _, off := t.Zone(); before > off { // the clock went back in the last 12 hours: is there an earlier pass?
		if e := t.Add(-time.Duration(before-off) * time.Second); shows(e, w, loc) {
			return e
		}
	}
	return t
}

func shows(t, w time.Time, loc *time.Location) bool {
	l := t.In(loc)
	return l.Year() == w.Year() && l.YearDay() == w.YearDay() && l.Hour() == w.Hour() && l.Minute() == w.Minute()
}

var cronDescriber = sync.OnceValue(func() *crondesc.ExpressionDescriptor {
	d, err := crondesc.NewDescriptor(crondesc.Use24HourTimeFormat(true),
		crondesc.SetLocales(crondesc.Locale_en, crondesc.Locale_zh_CN, crondesc.Locale_ja))
	if err != nil {
		return nil
	}
	return d
})

// Text is the expression in words in l ("At 09:00, Monday through Friday"), from lnquy/cron. "" when it has none, and
// when a day field is a step from * and the other one is restricted: Vixie cron then wants both, which the words
// ("every 2 days, and on Monday") would read as either. The next runs show it then.
func (c Rule) Text(l i18n.Lang) string {
	d := cronDescriber()
	dom, dow := c.fields[2], c.fields[4]
	plain := func(f string) bool { return f == "*" || f == "?" }
	if d == nil || !plain(dom) && !plain(dow) && (strings.HasPrefix(dom, "*") || strings.HasPrefix(dow, "*")) {
		return ""
	}
	locale := crondesc.Locale_en
	switch l {
	case i18n.ZhHans:
		locale = crondesc.Locale_zh_CN
	case i18n.Ja:
		locale = crondesc.Locale_ja
	}
	s, err := d.ToDescription(strings.Join(c.fields[:], " "), locale)
	if err != nil {
		return ""
	}
	return s
}
