package extension

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Scheduled jobs declared in the manifest's `schedules` contribution point (#13402): a package declares jobs that the
// extension manager runs on a schedule through `schedule.run`. This slice only declares, validates and discloses them:
// nothing runs yet (the runner and the store come in later #13402 slices). The rule itself is the shared cronrule
// library, the same parser and minimum gap the assistant's Scheduled tasks use.

const (
	// ScheduleMinMinutes is the fewest minutes two scheduled runs may be apart: the same minimum as the assistant's
	// minEvery, so every declared job runs at most once every 5 minutes.
	ScheduleMinMinutes = 5
	// ScheduleMaxMinutes is the largest every_minutes: seven days (7 * 24 * 60).
	ScheduleMaxMinutes = 10080
	// ScheduleItemsMost is the largest number of jobs one manifest may declare (manifest.schema.json maxItems).
	ScheduleItemsMost = 8
	// ScheduleCronMinRunes and ScheduleCronMostRunes bound the raw cron string (manifest.schema.json cron minLength /
	// maxLength). The length is checked on the bytes the manifest wrote, before cronrule normalizes whitespace, so a
	// long expression padded with spaces cannot slip past the schema's character limit.
	ScheduleCronMinRunes  = 1
	ScheduleCronMostRunes = 120
)

func init() {
	Points["schedules"] = Point{
		Name: "schedules", Namespace: "schedule", Version: 1, NeedsRPC: true,
		Item: func(raw json.RawMessage) (string, error) {
			var item wire.ScheduleItem
			if err := strict(raw, &item); err != nil {
				return "", err
			}
			// Presence is read from the raw object: the wire struct's zero values cannot tell an explicit
			// `every_minutes: 0` (or `-1`, or `cron: ""`) from a property the manifest omitted. The schema's
			// exactly-one rule and the numeric/string ranges must hold for what was actually written.
			var present map[string]json.RawMessage
			if err := json.Unmarshal(raw, &present); err != nil {
				return "", err
			}
			id := item.ID.String()
			if !ValidID(id) {
				return id, fmt.Errorf("schedules: invalid id %q", item.ID)
			}
			if !shortText(item.Title, 80) {
				return id, fmt.Errorf("schedules %s: title must have 1 to 80 characters of plain text", id)
			}
			_, hasInterval := present["every_minutes"]
			_, hasCron := present["cron"]
			switch {
			case !hasInterval && !hasCron:
				return id, fmt.Errorf("schedules %s: give every_minutes or cron", id)
			case hasInterval && hasCron:
				return id, fmt.Errorf("schedules %s: give every_minutes or cron, not both", id)
			case hasInterval:
				// Range-check the decoded value even when it is the zero value: an explicit 0 or a negative number
				// is a present interval that violates the schema's minimum of 5.
				if item.EveryMinutes < ScheduleMinMinutes || item.EveryMinutes > ScheduleMaxMinutes {
					return id, fmt.Errorf("schedules %s: every_minutes is %d to %d", id, ScheduleMinMinutes, ScheduleMaxMinutes)
				}
			default: // hasCron
				if n := utf8.RuneCountInString(item.Cron); n < ScheduleCronMinRunes || n > ScheduleCronMostRunes {
					return id, fmt.Errorf("schedules %s: cron must be %d to %d characters", id, ScheduleCronMinRunes, ScheduleCronMostRunes)
				}
				if _, err := cronrule.Parse(item.Cron, ScheduleMinMinutes); err != nil {
					return id, fmt.Errorf("schedules %s: %w", id, err)
				}
			}
			return id, nil
		},
	}
	catalogItemTypes["schedules"] = reflect.TypeFor[wire.ScheduleItem]()
}

// Schedules lists the manifest's declared scheduled jobs (contributes.schedules), in manifest order.
func (m *Manifest) Schedules() []wire.ScheduleItem {
	var items []wire.ScheduleItem
	_ = json.Unmarshal(m.Contributes["schedules"], &items)
	return items
}

// scheduleIDs are the ids of m's scheduled jobs, sorted: what the consent digest holds of them. Nil when there are no
// jobs, so every digest of a manifest without schedules stays byte-identical.
func scheduleIDs(m *Manifest) []string {
	if m == nil {
		return nil
	}
	items := m.Schedules()
	if len(items) == 0 {
		return nil
	}
	ids := make([]string, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ID.String())
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// newSchedules are m's jobs whose ids old did not declare (old nil: all of them). A change of only the timing of an
// existing id is not a new consent: the upgrade asks again only for a job id the installed manifest lacked.
func newSchedules(old, m *Manifest) []wire.ScheduleItem {
	var had []string
	if old != nil {
		had = scheduleIDs(old)
	}
	var out []wire.ScheduleItem
	for _, item := range m.Schedules() {
		if !slices.Contains(had, item.ID.String()) {
			out = append(out, item)
		}
	}
	return out
}

// schedulesLine is the install/upgrade disclosure for scheduled jobs: one "title (rule words)" per job, joined with
// the catalog's list separator. ts carries the package's l10n translations for the request language; when it is nil
// (or has no schedules.<id> text) the manifest's own title is used. The translation only changes the presentation
// copy: the manifest and the consent digest are never rewritten.
func schedulesLine(l i18n.Lang, ts Translations, title string, items []wire.ScheduleItem) PermissionLine {
	parts := make([]string, 0, len(items))
	for _, item := range items {
		name := item.Title
		if ts != nil {
			name = ts.ScheduleTitle(l, item.ID.String(), item.Title)
		}
		parts = append(parts, permissionText(l, "schedule_item", i18n.Args{
			"title": name,
			"rule":  ScheduleRuleText(l, item),
		}))
	}
	return PermissionLine{Key: "schedules", Title: title,
		Detail: strings.Join(parts, permissionText(l, "list_separator"))}
}

// ScheduleRuleText is the job's rule in owner-facing words in l. Interval minutes that divide a day or an hour read as
// days or hours (singular forms without a number); anything else reads as minutes. A cron rule uses the shared
// cronrule description; when it cannot be parsed or has no words, the fixed "custom schedule" text is used.
func ScheduleRuleText(l i18n.Lang, item wire.ScheduleItem) string {
	if item.EveryMinutes > 0 {
		switch minutes := item.EveryMinutes; {
		case minutes%1440 == 0:
			if minutes == 1440 {
				return i18n.T(l, "extension-schedules.every_day")
			}
			return i18n.T(l, "extension-schedules.every_days", i18n.Args{"n": minutes / 1440})
		case minutes%60 == 0:
			if minutes == 60 {
				return i18n.T(l, "extension-schedules.every_hour")
			}
			return i18n.T(l, "extension-schedules.every_hours", i18n.Args{"n": minutes / 60})
		default:
			return i18n.T(l, "extension-schedules.every_minutes", i18n.Args{"n": minutes})
		}
	}
	rule, err := cronrule.Parse(item.Cron, ScheduleMinMinutes)
	if err == nil {
		if text := rule.Text(l); text != "" {
			return text
		}
	}
	return i18n.T(l, "extension-schedules.cron_custom")
}
