package extension

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// scheduleDigestPin is Digest of a fixed manifest without schedules, computed on origin/main before the schedules
// point existed in the digest struct. The new Schedules field is omitempty and nil for such a manifest, so the
// canonical JSON (and therefore the digest) must stay byte-identical.
const scheduleDigestPin = "5c32e4efc3dbf57c074f7bcfc0524741dcf315c30735265d4c680d7129482287"

// schedulePinManifest is the fixed manifest the pin was computed from.
const schedulePinManifest = `{"manifest_version": 1, "id": "schedule-digest-pin", "name": "Schedule Digest Pin", "version": "1.0.0", "contributes": {"browser": [{"id": "tool", "name": "Tool"}]}}`

func scheduleInstalled(x *Manifest) *Extension {
	return &Extension{Record: Record{ID: x.ID, Granted: x.Permissions, GrantedDigest: Digest(x)}, Manifest: x, Full: x}
}

func schedulesLineOf(lines []PermissionLine) (PermissionLine, bool) {
	i := slices.IndexFunc(lines, func(line PermissionLine) bool { return line.Key == "schedules" })
	if i < 0 {
		return PermissionLine{}, false
	}
	return lines[i], true
}

// A manifest without schedules keeps the exact origin/main digest; adding a job changes it; job order does not matter.
func TestSchedulesDigestPin(t *testing.T) {
	pin, err := Parse([]byte(schedulePinManifest))
	if err != nil {
		t.Fatal(err)
	}
	if got := Digest(pin); got != scheduleDigestPin {
		t.Fatalf("digest of a manifest without schedules changed: got %s, want pinned %s", got, scheduleDigestPin)
	}

	withJob := schedulesManifest(t, "1.0.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`)
	if Digest(withJob) == scheduleDigestPin {
		t.Fatal("a manifest with schedules must have a different digest")
	}
	two := schedulesManifest(t, "1.0.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
		`{"id": "digest", "title": "Morning check", "cron": "0 7 * * 1-5"}`)
	swapped := schedulesManifest(t, "1.0.0",
		`{"id": "digest", "title": "Morning check", "cron": "0 7 * * 1-5"}`,
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`)
	if Digest(two) != Digest(swapped) {
		t.Fatal("the digest must not depend on the order of jobs")
	}
}

// The install preview carries a "schedules" line in en, zh-Hans and ja with each job's title and localized rule words.
func TestSchedulesExplainLine(t *testing.T) {
	m := schedulesManifest(t, "1.0.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
		`{"id": "digest", "title": "Morning check", "cron": "0 9 * * 1-5"}`)
	// A manifest without schedules has no schedules line in any language.
	pin, err := Parse([]byte(schedulePinManifest))
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		if _, ok := schedulesLineOf(ExplainWith(l, pin, nil)); ok {
			t.Errorf("%s: schedules line must be absent without jobs", l)
		}
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		line, ok := schedulesLineOf(ExplainWith(l, m, nil))
		if !ok {
			t.Fatalf("%s: no schedules permission line", l)
		}
		if want := i18n.T(l, "extension-permissions.schedules_title"); line.Title != want {
			t.Errorf("%s title = %q, want %q", l, line.Title, want)
		}
		if strings.Contains(line.Title+line.Detail, "extension-permissions.") || strings.Contains(line.Detail, "{") {
			t.Errorf("%s: unresolved template in line: %+v", l, line)
		}
		if !strings.Contains(line.Detail, "Water reminders") || !strings.Contains(line.Detail, "Morning check") {
			t.Errorf("%s detail missing job titles: %q", l, line.Detail)
		}
		if !strings.Contains(line.Detail, ScheduleRuleText(l, m.Schedules()[0])) {
			t.Errorf("%s detail missing the interval rule words %q: %q", l, ScheduleRuleText(l, m.Schedules()[0]), line.Detail)
		}
		if !strings.Contains(line.Detail, ScheduleRuleText(l, m.Schedules()[1])) {
			t.Errorf("%s detail missing the cron rule words %q: %q", l, ScheduleRuleText(l, m.Schedules()[1]), line.Detail)
		}
		// The three languages must read differently (the catalogs are all shipped).
		if l == i18n.En && !strings.Contains(line.Detail, "Every 30 minutes") {
			t.Errorf("en detail should use the English interval words: %q", line.Detail)
		}
	}
}

// An upgrade asks again only for a job id the installed manifest lacked: adding a job id lists just that job and
// flips MorePermissions; changing only an existing job's timing does neither.
func TestSchedulesUpgradeConsent(t *testing.T) {
	old := schedulesManifest(t, "1.0.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`)
	timing := schedulesManifest(t, "1.1.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 60}`)
	added := schedulesManifest(t, "1.2.0",
		`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
		`{"id": "digest", "title": "Morning check", "cron": "0 7 * * 1-5"}`)

	if MorePermissions(scheduleInstalled(old), timing) {
		t.Fatal("changing only every_minutes of an existing job must not ask again")
	}
	if line, ok := schedulesLineOf(AddedWith(i18n.En, old, timing, nil)); ok {
		t.Fatalf("a timing-only upgrade must not add a schedules line: %+v", line)
	}

	cur := scheduleInstalled(old)
	if !MorePermissions(cur, added) {
		t.Fatal("adding a new job id must require confirmation (MorePermissions)")
	}
	for _, l := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		line, ok := schedulesLineOf(AddedWith(l, old, added, nil))
		if !ok {
			t.Fatalf("%s: no added schedules line", l)
		}
		if want := i18n.T(l, "extension-permissions.schedules_more_title"); line.Title != want {
			t.Errorf("%s more title = %q, want %q", l, line.Title, want)
		}
		if !strings.Contains(line.Detail, "Morning check") {
			t.Errorf("%s added line must name only the new job: %q", l, line.Detail)
		}
		if strings.Contains(line.Detail, "Water reminders") {
			t.Errorf("%s added line must not repeat the existing job: %q", l, line.Detail)
		}
	}

	// An upgrade that keeps the same job ids (even with a title change) adds nothing.
	same := schedulesManifest(t, "1.3.0",
		`{"id": "water", "title": "Watering reminder", "every_minutes": 30}`)
	if MorePermissions(scheduleInstalled(old), same) {
		t.Fatal("a title-only change of an existing job must not ask again")
	}
	if line, ok := schedulesLineOf(AddedWith(i18n.En, old, same, nil)); ok {
		t.Fatalf("a title-only upgrade must not add a schedules line: %+v", line)
	}
}

// newSchedules returns the new ids in manifest order and nil for an empty old/new pair.
func TestNewSchedulesIDs(t *testing.T) {
	old := schedulesManifest(t, "1.0.0", `{"id": "a", "title": "A", "every_minutes": 5}`)
	m := schedulesManifest(t, "1.1.0",
		`{"id": "a", "title": "A", "every_minutes": 5}`,
		`{"id": "b", "title": "B", "cron": "@daily"}`,
		`{"id": "c", "title": "C", "every_minutes": 10}`)
	got := newSchedules(old, m)
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "c" {
		t.Fatalf("newSchedules = %+v, want b then c", got)
	}
	if ids := scheduleIDs(m); !slices.Equal(ids, []string{"a", "b", "c"}) {
		t.Fatalf("scheduleIDs sorted = %v", ids)
	}
	if ids := scheduleIDs(nil); ids != nil {
		t.Fatalf("scheduleIDs(nil) = %v, want nil", ids)
	}
}
