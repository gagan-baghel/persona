package views

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/i18n"
)

func toJSONMap(t *testing.T, v any) map[string]any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// Every one of the 15 draws in spec/fixtures/dashboards/watch.json matches the manager's first section (`persona.watch`)
// and Dashboards index row glance (`glance_row`) exactly in English with UTC at `now`.
func TestWatchFixtureDrawsExact(t *testing.T) {
	fx := loadWatchFixture(t)
	if len(fx.Draws) != 15 {
		t.Fatalf("fixture has %d draws, want 15", len(fx.Draws))
	}
	now, err := time.Parse(time.RFC3339, fx.Now)
	if err != nil {
		t.Fatal(err)
	}
	loc, err := time.LoadLocation(fx.TZ)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range fx.Draws {
		t.Run(tc.Name, func(t *testing.T) {
			watch, err := wire.ParsePageWatch(tc.Watch)
			if err != nil {
				t.Fatalf("ParsePageWatch: %v", err)
			}
			readings := make([]watchReading, 0, len(tc.Readings))
			dbRowsDesc := make([]db.AssistantPageReadingRow, len(tc.Readings))
			for i, rf := range tc.Readings {
				at, err := time.Parse(time.RFC3339, rf.At)
				if err != nil {
					t.Fatalf("reading[%d].at: %v", i, err)
				}
				r := wire.PageWatchReading{
					Value:  rf.Value,
					Status: wire.PageWatchStatusValue(rf.Status),
					Text:   rf.Text,
					Rows:   rf.Rows,
				}
				rawReading, err := json.Marshal(r)
				if err != nil {
					t.Fatalf("marshal reading[%d]: %v", i, err)
				}
				parsed, err := wire.ParsePageReading(watch, rawReading)
				if err != nil {
					t.Fatalf("ParsePageReading[%d]: %v", i, err)
				}
				readings = append(readings, watchReading{reading: *parsed, at: at})
				dbRowsDesc[len(tc.Readings)-1-i] = db.AssistantPageReadingRow{Reading: rawReading, At: at}
			}

			var gotTripped bool
			if len(readings) > 0 {
				gotTripped = wire.Trips(watch.Alert, &readings[len(readings)-1].reading)
			}
			if gotTripped != tc.Tripped {
				t.Fatalf("tripped = %v, want %v", gotTripped, tc.Tripped)
			}

			sec := drawWatchSection(watch, readings, i18n.En, loc, now, 0)
			gotSection := toJSONMap(t, sec)
			if !reflect.DeepEqual(gotSection, tc.Section) {
				gotB, _ := json.MarshalIndent(gotSection, "", "  ")
				wantB, _ := json.MarshalIndent(tc.Section, "", "  ")
				t.Fatalf("section mismatch:\ngot:\n%s\nwant:\n%s", gotB, wantB)
			}

			glance := drawWatchGlance(watch, readings, i18n.En)
			gotGlance := toJSONMap(t, struct {
				Value     string      `json:"value,omitempty"`
				Spark     *wire.Spark `json:"spark,omitempty"`
				Icon      string      `json:"icon,omitempty"`
				IconColor string      `json:"icon_color,omitempty"`
			}{
				Value:     glance.value,
				Spark:     glance.spark,
				Icon:      glance.icon,
				IconColor: glance.iconColor,
			})
			if !reflect.DeepEqual(gotGlance, tc.GlanceRow) {
				gotB, _ := json.MarshalIndent(gotGlance, "", "  ")
				wantB, _ := json.MarshalIndent(tc.GlanceRow, "", "  ")
				t.Fatalf("glance_row mismatch:\ngot:\n%s\nwant:\n%s", gotB, wantB)
			}

			// Verify keptPageRowWith applies the glance without a badge and preserves page icon when empty.
			page := db.AssistantPageRow{ID: "pg_0123456789abcdef", Title: "Test watch", Icon: "heart", IconColor: "blue", Watch: tc.Watch, RoutineID: "rt_1"}
			row := keptPageRowWith(page, dbRowsDesc, i18n.En, loc, now)
			if row.Badge != nil {
				t.Fatalf("watch index row must never have a badge: %+v", row.Badge)
			}
			if row.Value != glance.value {
				t.Fatalf("row.Value = %q, want %q", row.Value, glance.value)
			}
			if len(readings) == 0 {
				if row.Icon != "heart" || row.IconColor != "blue" {
					t.Fatalf("empty watch must keep page icon: got icon=%q color=%q", row.Icon, row.IconColor)
				}
			} else if glance.icon != "" {
				if row.Icon != glance.icon || row.IconColor != glance.iconColor {
					t.Fatalf("row icon=%q color=%q, want %q %q", row.Icon, row.IconColor, glance.icon, glance.iconColor)
				}
			}
		})
	}
}

// zh-Hans and ja translations exist for every watch drawing, rule, footer and alert string, with no missing keys or
// unexpanded placeholders.
func TestWatchLocalizedWords(t *testing.T) {
	now := time.Date(2026, 11, 25, 9, 0, 0, 0, time.UTC)
	checked := time.Date(2026, 11, 25, 8, 2, 0, 0, time.UTC)
	next := time.Date(2026, 11, 25, 20, 0, 0, 0, time.UTC)
	tomorrow := time.Date(2026, 11, 26, 8, 0, 0, 0, time.UTC)
	later := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)

	watch, err := wire.ParsePageWatch(json.RawMessage(`{"question":"Elm Street rent","display":"number","unit":"USD","alert":{"when":"below","value":2000}}`))
	if err != nil {
		t.Fatal(err)
	}
	v := 1950.0
	readings := []watchReading{{reading: wire.PageWatchReading{Value: &v}, at: checked}}
	routine := &pageRoutine{nextRun: next}
	page := &db.AssistantPageRow{ID: "pg_1111111111111111", Title: "Rent", Watch: json.RawMessage(`{"question":"Elm Street rent","display":"number","unit":"USD","alert":{"when":"below","value":2000}}`), RoutineID: "rt_1"}

	checkText := func(lang i18n.Lang, label, s string) {
		t.Helper()
		if strings.TrimSpace(s) == "" || strings.Contains(s, "assistant-page-watch.") || strings.Contains(s, "{") {
			t.Errorf("%s %s invalid: %q", lang, label, s)
		}
	}
	enDetails := map[string]string{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		sec := drawWatchSection(watch, readings, lang, time.UTC, now, 0)
		checkText(lang, "detail", sec.Items[0].Detail)
		checkText(lang, "empty", drawWatchSection(watch, nil, lang, time.UTC, now, 0).Items[0].Detail)
		checkText(lang, "yesterday", watchCheckedTime(lang, time.UTC, now, now.AddDate(0, 0, -1)))
		checkText(lang, "older", watchCheckedTime(lang, time.UTC, now, now.AddDate(0, 0, -3)))
		checkText(lang, "next_today", watchNextTime(lang, time.UTC, now, next))
		checkText(lang, "next_tomorrow", watchNextTime(lang, time.UTC, now, tomorrow))
		checkText(lang, "next_on", watchNextTime(lang, time.UTC, now, later))
		checkText(lang, "footer_line", pageFooterTimeLine(page, pageDrawExtra{
			readings: []db.AssistantPageReadingRow{{At: checked}},
			routine:  routine,
		}, lang, time.UTC, now))
		checkText(lang, "alert_body", pageAlertBody(watch.Question, "1,950 USD", "Drop", lang))
		checkText(lang, "status_ok", watchStatusText(wire.PageWatchStatusOK, lang))
		checkText(lang, "status_warning", watchStatusText(wire.PageWatchStatusWarning, lang))
		checkText(lang, "status_problem", watchStatusText(wire.PageWatchStatusProblem, lang))
		if lang == i18n.En {
			enDetails["detail"] = sec.Items[0].Detail
			enDetails["next_today"] = watchNextTime(lang, time.UTC, now, next)
		} else {
			if sec.Items[0].Detail == enDetails["detail"] {
				t.Errorf("%s detail was not translated: %q", lang, sec.Items[0].Detail)
			}
			if watchNextTime(lang, time.UTC, now, next) == enDetails["next_today"] {
				t.Errorf("%s next_today was not translated", lang)
			}
		}
	}
}
