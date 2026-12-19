package extension

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/cronrule"
	"github.com/nwverse/persona/server/internal/i18n"
)

// scheduleItemCheck runs the schedules point's Item validator on one item's JSON.
func scheduleItemCheck(t *testing.T, raw string) (string, error) {
	t.Helper()
	return Points["schedules"].Item(json.RawMessage(raw))
}

// schedulesManifest parses a manifest whose contributes.schedules are the given item JSON objects, with an RPC
// runtime so the point's NeedsRPC check passes.
func schedulesManifest(t *testing.T, version string, jobs ...string) *Manifest {
	t.Helper()
	doc := `{"manifest_version": 1, "id": "sched-demo", "name": "Sched Demo", "version": "` + version +
		`", "engines": {"plugin_protocol": 1}, "runtime": {"command": {"linux-amd64": "bin/app"}}, "contributes": {"schedules": [` +
		strings.Join(jobs, ", ") + `]}}`
	m, err := Parse([]byte(doc))
	if err != nil {
		t.Fatalf("Parse: %v\nmanifest: %s", err, doc)
	}
	return m
}

// Valid interval and cron jobs are accepted and advertised as point version 1.
func TestSchedulesPointAccepted(t *testing.T) {
	if got := PointVersions()["schedules"]; got != 1 {
		t.Fatalf("PointVersions()[schedules] = %d, want 1", got)
	}
	for _, raw := range []string{
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
		`{"id": "digest", "title": "Morning check", "cron": "0 7 * * 1-5", "durable": true}`,
		`{"id": "least", "title": "Least", "every_minutes": 5}`,
		`{"id": "week", "title": "Week", "every_minutes": 10080}`,
		`{"id": "hourly", "title": "Hourly", "cron": "@hourly"}`,
	} {
		id, err := scheduleItemCheck(t, raw)
		if err != nil {
			t.Errorf("accepted item refused: %s: %v", raw, err)
			continue
		}
		if id == "" {
			t.Errorf("accepted item returned no id: %s", raw)
		}
	}

	m := schedulesManifest(t, "1.0.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
		`{"id": "digest", "title": "Morning check", "cron": "0 7 * * 1-5", "durable": true}`)
	items := m.Schedules()
	if len(items) != 2 {
		t.Fatalf("Schedules() = %d items, want 2: %+v", len(items), items)
	}
	if items[0].ID != "water" || items[0].Title != "Water reminders" || items[0].EveryMinutes != 30 {
		t.Errorf("interval item wrong: %+v", items[0])
	}
	if items[1].ID != "digest" || items[1].Cron != "0 7 * * 1-5" || !items[1].Durable {
		t.Errorf("cron item wrong: %+v", items[1])
	}
}

// Every invalid declaration is refused with an error that names the item (or the unknown field).
func TestSchedulesPointRejected(t *testing.T) {
	for _, tc := range []struct {
		name string
		raw  string
		want string
	}{
		{"both rules", `{"id": "both", "title": "Both", "every_minutes": 30, "cron": "0 9 * * *"}`, "not both"},
		{"neither rule", `{"id": "neither", "title": "Neither"}`, "give every_minutes or cron"},
		{"interval too often", `{"id": "often", "title": "Often", "every_minutes": 4}`, "every_minutes is 5 to 10080"},
		{"interval too rare", `{"id": "rare", "title": "Rare", "every_minutes": 10081}`, "every_minutes is 5 to 10080"},
		{"cron too often", `{"id": "cronoften", "title": "Cron often", "cron": "*/2 * * * *"}`, "minutes apart"},
		{"at-every alias", `{"id": "atevery", "title": "At every", "cron": "@every"}`, "@every"},
		{"title too long", `{"id": "longtitle", "title": "` + strings.Repeat("水", 81) + `", "every_minutes": 30}`, "title"},
		{"title blank", `{"id": "blanktitle", "title": "   ", "every_minutes": 30}`, "title"},
		{"bad id", `{"id": "Bad_ID", "title": "Bad id", "every_minutes": 30}`, "invalid id"},
		{"unknown field", `{"id": "extra", "title": "Extra", "every_minutes": 30, "unexpected": true}`, "unknown field"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := scheduleItemCheck(t, tc.raw)
			if err == nil {
				t.Fatalf("item accepted, want error containing %q (id=%q)", tc.want, id)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if tc.want != "unknown field" && !strings.Contains(err.Error(), "schedules") {
				t.Fatalf("error does not name the schedules point/item: %q", err.Error())
			}
		})
	}
}

// The manifest-level validation also refuses the bad declarations through Parse, prefixed by contributes.schedules.
func TestSchedulesManifestParseRejects(t *testing.T) {
	for _, job := range []string{
		`{"id": "both", "title": "Both", "every_minutes": 30, "cron": "0 9 * * *"}`,
		`{"id": "often", "title": "Often", "every_minutes": 1}`,
		`{"id": "cronoften", "title": "Cron often", "cron": "*/2 * * * *"}`,
	} {
		doc := `{"manifest_version": 1, "id": "sched-demo", "name": "Sched Demo", "version": "1.0.0",
			"runtime": {"command": {"linux-amd64": "bin/app"}},
			"contributes": {"schedules": [` + job + `]}}`
		if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "contributes.schedules") {
			t.Fatalf("Parse must refuse %s under contributes.schedules, got %v", job, err)
		}
	}
}

// ScheduleRuleText reads interval minutes as days, hours or minutes in all three languages with the design's words,
// and a cron rule uses the shared cronrule description verbatim.
func TestScheduleRuleText(t *testing.T) {
	cases := []struct {
		minutes int
		want    map[i18n.Lang]string
	}{
		{30, map[i18n.Lang]string{i18n.En: "Every 30 minutes", i18n.ZhHans: "每 30 分钟", i18n.Ja: "30 分ごと"}},
		{60, map[i18n.Lang]string{i18n.En: "Every hour", i18n.ZhHans: "每小时", i18n.Ja: "1 時間ごと"}},
		{120, map[i18n.Lang]string{i18n.En: "Every 2 hours", i18n.ZhHans: "每 2 小时", i18n.Ja: "2 時間ごと"}},
		{1440, map[i18n.Lang]string{i18n.En: "Every day", i18n.ZhHans: "每天", i18n.Ja: "毎日"}},
		{2880, map[i18n.Lang]string{i18n.En: "Every 2 days", i18n.ZhHans: "每 2 天", i18n.Ja: "2 日ごと"}},
	}
	for _, tc := range cases {
		item := wire.ScheduleItem{ID: "x", Title: "X", EveryMinutes: tc.minutes}
		for l, want := range tc.want {
			if got := ScheduleRuleText(l, item); got != want {
				t.Errorf("every_minutes=%d %s: got %q, want %q", tc.minutes, l, got, want)
			}
		}
	}

	cronItem := wire.ScheduleItem{ID: "digest", Title: "Morning check", Cron: "0 9 * * 1-5"}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		rule, err := cronrule.Parse(cronItem.Cron, ScheduleMinMinutes)
		if err != nil {
			t.Fatal(err)
		}
		want := rule.Text(l)
		if want == "" {
			t.Fatalf("cronrule text empty for %s", l)
		}
		if got := ScheduleRuleText(l, cronItem); got != want {
			t.Errorf("cron %s: got %q, want cronrule text %q", l, got, want)
		}
	}

	// An unparseable cron falls back to the fixed custom-schedule words.
	bad := wire.ScheduleItem{ID: "bad", Title: "Bad", Cron: "not a cron"}
	for l, wantKey := range map[i18n.Lang]string{
		i18n.En: "On a custom schedule", i18n.ZhHans: "按自定义时间", i18n.Ja: "カスタムスケジュール",
	} {
		if got := ScheduleRuleText(l, bad); got != wantKey {
			t.Errorf("bad cron %s: got %q, want %q", l, got, wantKey)
		}
	}
}

// The package's own l10n schedules.<id> titles translate a job title through the same chain as UI titles.
func TestScheduleTitleTranslation(t *testing.T) {
	ts := Translations{i18n.En: &Translation{Schedules: map[string]string{"water": "Watering"}}}
	if got := ts.ScheduleTitle(i18n.En, "water", "Water reminders"); got != "Watering" {
		t.Fatalf("translated title = %q", got)
	}
	if got := ts.ScheduleTitle(i18n.ZhHans, "water", "浇水提醒"); got != "浇水提醒" {
		t.Fatalf("zh-Hans falls back to the manifest title (no zh file, English chain skipped): %q", got)
	}
	ja := Translations{i18n.Ja: &Translation{Schedules: map[string]string{"water": "水やり"}}}
	if got := ja.ScheduleTitle(i18n.Ja, "water", "Water reminders"); got != "水やり" {
		t.Fatalf("ja title = %q", got)
	}
}

// The host enforces the schema's exactly-one timing property from the raw property presence, range-checks a present
// every_minutes even when it decodes to zero or negative, and bounds the raw cron string to 1..120 runes before
// cronrule normalizes whitespace. The probes the GPT verifier used to slip past the old zero-value proxy are refused.
func TestSchedulesTimingPresenceAndLength(t *testing.T) {
	// A valid five-field rule padded with enough spaces to exceed the 120-character schema limit; cronrule's
	// Fields/Join normalization would reduce it to "0 9 * * 1-5", so the raw length must be checked first.
	longPaddedCron := "0" + strings.Repeat(" ", 120) + "9 * * 1-5"
	if len(longPaddedCron) <= ScheduleCronMostRunes {
		t.Fatalf("fixture is %d bytes, want more than %d", len(longPaddedCron), ScheduleCronMostRunes)
	}
	cases := []struct {
		name string
		raw  string
		want string
	}{
		{"explicit zero interval with cron", `{"id": "z0c", "title": "Zero with cron", "every_minutes": 0, "cron": "0 9 * * *"}`, "not both"},
		{"negative interval with cron", `{"id": "znc", "title": "Negative with cron", "every_minutes": -1, "cron": "0 9 * * *"}`, "not both"},
		{"explicit zero interval alone", `{"id": "z0", "title": "Zero", "every_minutes": 0}`, "every_minutes is 5 to 10080"},
		{"explicit negative interval alone", `{"id": "zn", "title": "Negative", "every_minutes": -1}`, "every_minutes is 5 to 10080"},
		{"empty cron string", `{"id": "cempty", "title": "Empty cron", "cron": ""}`, "cron must be 1 to 120"},
		{"cron over 120 raw characters", `{"id": "clong", "title": "Long cron", "cron": "` + longPaddedCron + `"}`, "cron must be 1 to 120"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			id, err := scheduleItemCheck(t, tc.raw)
			if err == nil {
				t.Fatalf("invalid timing accepted (id=%q): %s", id, tc.raw)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error %q does not contain %q", err.Error(), tc.want)
			}
			if !strings.Contains(err.Error(), "schedules") {
				t.Fatalf("error does not name the schedules point/item: %q", err.Error())
			}
		})
	}

	// The same malformed timing values are refused through Parse (the preview admission path).
	for _, job := range []string{
		`{"id": "z0c", "title": "Zero with cron", "every_minutes": 0, "cron": "0 9 * * *"}`,
		`{"id": "clong", "title": "Long cron", "cron": "` + longPaddedCron + `"}`,
	} {
		doc := `{"manifest_version": 1, "id": "sched-timing", "name": "Sched Timing", "version": "1.0.0",
			"runtime": {"command": {"linux-amd64": "bin/app"}},
			"contributes": {"schedules": [` + job + `]}}`
		if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "contributes.schedules") {
			t.Fatalf("Parse must refuse %s under contributes.schedules, got %v", job, err)
		}
	}
}

// The manifest admits at most ScheduleItemsMost jobs: eight unique valid jobs parse, nine are refused even though
// every item passes its own validator (the count lives on the list, not the item).
func TestSchedulesJobCountLimit(t *testing.T) {
	if ScheduleItemsMost != 8 {
		t.Fatalf("ScheduleItemsMost = %d, want 8 (manifest.schema.json maxItems)", ScheduleItemsMost)
	}
	jobs := func(n int) []string {
		out := make([]string, n)
		for i := 0; i < n; i++ {
			out[i] = fmt.Sprintf(`{"id": "job%d", "title": "Job %d", "every_minutes": 5}`, i, i)
		}
		return out
	}

	eight := schedulesManifest(t, "1.0.0", jobs(ScheduleItemsMost)...)
	if got := len(eight.Schedules()); got != ScheduleItemsMost {
		t.Fatalf("eight jobs: Schedules() = %d, want %d", got, ScheduleItemsMost)
	}

	nine := strings.Join(jobs(ScheduleItemsMost+1), ", ")
	doc := `{"manifest_version": 1, "id": "sched-count", "name": "Sched Count", "version": "1.0.0",
		"engines": {"plugin_protocol": 1}, "runtime": {"command": {"linux-amd64": "bin/app"}},
		"contributes": {"schedules": [` + nine + `]}}`
	_, err := Parse([]byte(doc))
	if err == nil {
		t.Fatal("nine unique valid jobs must be refused by the job-count limit")
	}
	if !strings.Contains(err.Error(), "at most 8 jobs") || !strings.Contains(err.Error(), "contributes.schedules") {
		t.Fatalf("nine-job error must name the count and contributes.schedules, got: %v", err)
	}
}
