package health

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const waterReminderKey = "health.intake.water_reminder"

type waterReminderState struct {
	Last   time.Time `json:"last"`
	Snooze time.Time `json:"snooze"`
	Reason string    `json:"reason"`
}

type waterPlan struct {
	Next   time.Time
	Reason string
}

func waterClock(s string) (int, bool) {
	t, err := time.Parse("15:04", s)
	return t.Hour()*60 + t.Minute(), err == nil && t.Format("15:04") == s
}

func waterAt(t time.Time, minutes int) time.Time {
	return waterAtDate(t.Year(), t.Month(), t.Day(), minutes, t.Location())
}

// waterAtDate resolves HH:MM on civil date (year, month, day) in loc. When DST springs
// forward across that wall clock time, Go shifts time.Date backward by the offset jump;
// ZoneBounds advances it to the transition instant so windows never start or close early
// or roll back onto the previous day.
func waterAtDate(year int, month time.Month, day, minutes int, loc *time.Location) time.Time {
	cal := time.Date(year, month, day, 0, 0, 0, 0, time.UTC)
	y, m, d := cal.Date()
	h, min := minutes/60, minutes%60
	t := time.Date(y, m, d, h, min, 0, 0, loc)
	if t.Year() != y || t.Month() != m || t.Day() != d || t.Hour() != h || t.Minute() != min {
		_, end := t.ZoneBounds()
		if !end.IsZero() {
			return end.In(loc)
		}
	}
	return t
}

// scheduleWater ports the water extension's calendar rules. Overdue occurrences collapse to
// one send at now; dates and window boundaries follow the phone's last reported time zone.
func scheduleWater(c healthWaterSettings, s waterReminderState, rows []assistantwire.HealthIntakeRow, now time.Time, loc *time.Location) waterPlan {
	if loc == nil {
		loc = time.UTC
	}
	now = now.In(loc)
	start, ok := waterClock(c.Start)
	end, okEnd := waterClock(c.End)
	if !ok || !okEnd || start >= end || c.Interval <= 0 {
		return waterPlan{Reason: "invalid"}
	}
	if !c.Remind {
		return waterPlan{Reason: "off"}
	}
	last := s.Last
	for _, r := range rows {
		if r.Kind == "water" && r.DeletedAt == nil && r.At.After(last) {
			last = r.At
		}
	}
	activeSnooze := !s.Snooze.IsZero() && (last.IsZero() || s.Snooze.After(last))
	nextDay := func(reason string) waterPlan {
		y, m, day := now.Date()
		cal := time.Date(y, m, day+1, 0, 0, 0, 0, time.UTC)
		dayStart := func(d time.Time) time.Time {
			return waterAtDate(d.Year(), d.Month(), d.Day(), start, loc)
		}
		dayEnd := func(d time.Time) time.Time {
			return waterAtDate(d.Year(), d.Month(), d.Day(), end, loc)
		}
		if activeSnooze {
			sn := s.Snooze.In(loc)
			if sn.After(dayStart(cal)) {
				sy, sm, sd := sn.Date()
				snCal := time.Date(sy, sm, sd, 0, 0, 0, 0, time.UTC)
				if snCal.After(cal) {
					cal = snCal
				}
				for !c.Weekends && (cal.Weekday() == time.Saturday || cal.Weekday() == time.Sunday) {
					cal = cal.AddDate(0, 0, 1)
				}
				if sn.After(dayStart(cal)) && !sn.After(dayEnd(cal)) {
					return waterPlan{sn, reason}
				}
				if sn.After(dayEnd(cal)) {
					cal = cal.AddDate(0, 0, 1)
				}
			}
		}
		for !c.Weekends && (cal.Weekday() == time.Saturday || cal.Weekday() == time.Sunday) {
			cal = cal.AddDate(0, 0, 1)
		}
		return waterPlan{dayStart(cal), reason}
	}
	if !c.Weekends && (now.Weekday() == time.Saturday || now.Weekday() == time.Sunday) {
		return nextDay("weekend")
	}
	settings := defaultHealthIntakeSettings()
	settings.Water = c
	v := sumHealthIntake(rows, settings, now, loc, 1)
	if c.Stop && v.Water.Today >= float64(c.Goal) {
		return nextDay("done")
	}
	if now.After(waterAt(now, end)) {
		return nextDay("closed")
	}
	next := waterAt(now, start)
	if !last.IsZero() {
		candidate := last.In(loc).Add(time.Duration(c.Interval) * time.Minute)
		if candidate.After(next) {
			next = candidate
		}
	}
	if activeSnooze {
		next = s.Snooze.In(loc)
		if next.Before(waterAt(now, start)) {
			next = waterAt(now, start)
		}
	}
	if next.After(waterAt(now, end)) {
		return nextDay("closed")
	}
	if next.Before(now) {
		next = now
	}
	return waterPlan{Next: next}
}
