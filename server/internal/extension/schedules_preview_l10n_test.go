package extension

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// writeSchedulesL10nPackage writes a staged extension package whose manifest declares the given schedules jobs, with
// an executable runtime program (the schedules point needs an RPC runtime and the preview checks the program file) and
// an optional l10n/ja.json body.
func writeSchedulesL10nPackage(t *testing.T, dir, id, version string, jobs []string, jaL10n string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(dir, "bin"), 0o755); err != nil {
		t.Fatal(err)
	}
	doc := `{"manifest_version": 1, "id": "` + id + `", "name": "Sched L10n Demo", "version": "` + version +
		`", "engines": {"plugin_protocol": 1}, "runtime": {"command": {"` + platform + `": "bin/app"}}, ` +
		`"contributes": {"schedules": [` + strings.Join(jobs, ", ") + `]}}`
	if err := os.WriteFile(filepath.Join(dir, ManifestFile), []byte(doc), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bin", "app"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if jaL10n != "" {
		writeL10n(t, dir, "ja.json", jaL10n)
	}
}

var schedulesL10nJobs = []string{
	`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
	`{"id": "digest", "title": "Morning check", "cron": "0 9 * * 1-5"}`,
}

// A package's l10n/<lang>.json schedules.<id> titles must reach the localized install preview's "Runs on a schedule"
// line through Preview.In, while the approved manifest and digest stay untouched. This is the regression for the
// Japanese probe that still showed the English title ("Water reminders（30 分ごと）").
func TestSchedulesPreviewTranslatesTitlesFromPackageL10n(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newTestRegistry(t)
	pkg := t.TempDir()
	writeSchedulesL10nPackage(t, pkg, "sched-l10n-demo", "1.0.0", schedulesL10nJobs,
		`{"schedules": {"water": "水やりリマインダー", "digest": "朝の確認"}}`)

	pv, err := r.Preview(ctx, "dir:"+pkg, "")
	if err != nil {
		t.Fatalf("Preview: %v", err)
	}
	if pv.l10n == nil || pv.l10n[i18n.Ja] == nil {
		t.Fatal("the package's l10n/ja.json was not loaded into the preview")
	}

	ja := pv.In(i18n.Ja)
	line, ok := schedulesLineOf(ja.Permissions)
	if !ok {
		t.Fatal("the Japanese preview has no schedules permission line")
	}
	if want := i18n.T(i18n.Ja, "extension-permissions.schedules_title"); line.Title != want {
		t.Errorf("ja line title = %q, want %q", line.Title, want)
	}
	for _, want := range []string{"水やりリマインダー", "朝の確認", "30 分ごと"} {
		if !strings.Contains(line.Detail, want) {
			t.Errorf("ja install line detail missing %q: %q", want, line.Detail)
		}
	}
	if cronWant := ScheduleRuleText(i18n.Ja, pv.Manifest.Schedules()[1]); !strings.Contains(line.Detail, cronWant) {
		t.Errorf("ja install line missing the cron rule words %q: %q", cronWant, line.Detail)
	}
	if strings.Contains(line.Detail, "Water reminders") || strings.Contains(line.Detail, "Morning check") {
		t.Errorf("the Japanese line must use the translated titles, not the manifest titles: %q", line.Detail)
	}
	if ja.Digest != pv.Digest {
		t.Fatal("localizing the preview changed the consent digest")
	}
	// The approved manifest (pv.Manifest) and the presentation copy (ja.Manifest) keep the manifest's own titles:
	// translations are applied only while building the line.
	if got := pv.Manifest.Schedules()[0].Title; got != "Water reminders" {
		t.Fatalf("the approved manifest's title was mutated: %q", got)
	}
	if got := ja.Manifest.Schedules()[0].Title; got != "Water reminders" {
		t.Fatalf("the localized presentation copy's manifest title was mutated: %q", got)
	}

	// No English or Simplified-Chinese file: the chain falls back to the manifest titles (zh skips the English
	// chain) while the rule words stay localized.
	enLine, ok := schedulesLineOf(pv.In(i18n.En).Permissions)
	if !ok {
		t.Fatal("English preview has no schedules line")
	}
	if !strings.Contains(enLine.Detail, "Water reminders") || !strings.Contains(enLine.Detail, "Every 30 minutes") {
		t.Errorf("English fallback line wrong: %q", enLine.Detail)
	}
	zhLine, ok := schedulesLineOf(pv.In(i18n.ZhHans).Permissions)
	if !ok {
		t.Fatal("zh-Hans preview has no schedules line")
	}
	if !strings.Contains(zhLine.Detail, "Water reminders") || !strings.Contains(zhLine.Detail, "每 30 分钟") {
		t.Errorf("zh-Hans fallback line wrong: %q", zhLine.Detail)
	}
}

// An upgrade that adds a job id localizes the "Runs on a new schedule" added line with the new package's l10n and
// names only the new job; the full upgrade permission line translates every job.
func TestSchedulesUpgradePreviewTranslatesAddedTitles(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newTestRegistry(t)

	v1 := t.TempDir()
	writeSchedulesL10nPackage(t, v1, "sched-l10n-up", "1.0.0",
		[]string{`{"id": "water", "title": "Water reminders", "every_minutes": 30}`},
		`{"schedules": {"water": "水やり"}}`)
	pv1, err := r.Preview(ctx, "dir:"+v1, "")
	if err != nil {
		t.Fatalf("v1 Preview: %v", err)
	}
	if _, err := r.Install(ctx, pv1.ID, pv1.Digest, "cli"); err != nil {
		t.Fatalf("Install v1: %v", err)
	}

	v2 := t.TempDir()
	writeSchedulesL10nPackage(t, v2, "sched-l10n-up", "1.1.0",
		[]string{
			`{"id": "water", "title": "Water reminders", "every_minutes": 30}`,
			`{"id": "digest", "title": "Morning check", "cron": "0 7 * * 1-5"}`,
		},
		`{"schedules": {"water": "水やり", "digest": "朝の確認"}}`)
	up, err := r.Preview(ctx, "dir:"+v2, "sched-l10n-up")
	if err != nil {
		t.Fatalf("upgrade Preview: %v", err)
	}
	if !up.Upgrade || !up.MorePermissions {
		t.Fatalf("adding a job id must be an upgrade needing consent: upgrade=%v more=%v", up.Upgrade, up.MorePermissions)
	}

	ja := up.In(i18n.Ja)
	added, ok := schedulesLineOf(ja.AddedPermissions)
	if !ok {
		t.Fatal("the Japanese added permissions have no schedules line")
	}
	if want := i18n.T(i18n.Ja, "extension-permissions.schedules_more_title"); added.Title != want {
		t.Errorf("added line title = %q, want %q", added.Title, want)
	}
	if !strings.Contains(added.Detail, "朝の確認") {
		t.Errorf("the added line must name the new job's translated title: %q", added.Detail)
	}
	if strings.Contains(added.Detail, "水やり") || strings.Contains(added.Detail, "Water reminders") {
		t.Errorf("the added line must not repeat the existing job: %q", added.Detail)
	}

	full, ok := schedulesLineOf(ja.Permissions)
	if !ok {
		t.Fatal("the Japanese upgrade permissions have no schedules line")
	}
	if !strings.Contains(full.Detail, "水やり") || !strings.Contains(full.Detail, "朝の確認") {
		t.Errorf("the full upgrade line should translate both jobs: %q", full.Detail)
	}
	if ja.Digest != up.Digest {
		t.Fatal("localizing the upgrade preview changed the consent digest")
	}
}

// The real Preview admission path rejects a package declaring nine jobs with the count limit (the same Parse/Validate
// the verifier probed), so the limit is enforced at preview, not only in the unit helper.
func TestSchedulesPreviewRejectsNineJobs(t *testing.T) {
	ctx := context.Background()
	r, _, _ := newTestRegistry(t)
	pkg := t.TempDir()
	jobs := make([]string, ScheduleItemsMost+1)
	for i := range jobs {
		jobs[i] = `{"id": "job` + string(rune('0'+i)) + `", "title": "Job ` + string(rune('0'+i)) + `", "every_minutes": 5}`
	}
	writeSchedulesL10nPackage(t, pkg, "sched-count-preview", "1.0.0", jobs, "")
	_, err := r.Preview(ctx, "dir:"+pkg, "")
	if err == nil {
		t.Fatal("a nine-job package must fail Preview")
	}
	if !strings.Contains(err.Error(), "at most 8 jobs") {
		t.Fatalf("Preview error must enforce the eight-job limit, got: %v", err)
	}
}
