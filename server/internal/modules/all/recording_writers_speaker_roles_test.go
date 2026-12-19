//go:build !persona_without_recording && !persona_core_only

package all_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

func speakerPerson(t *testing.T, d *recordingwire.DetailSpeakers, id recordingwire.SpeakerID) recordingwire.DetailSpeakerPerson {
	t.Helper()
	if d == nil {
		t.Fatal("no speakers")
	}
	for _, p := range d.People {
		if p.ID == id {
			return p
		}
	}
	t.Fatalf("speaker %s not in %+v", id, d.People)
	return recordingwire.DetailSpeakerPerson{}
}

func TestSpeakerRoleHintsValidateIdempotencyAndOwnerPrompt(t *testing.T) {
	now := dayClock.Add(2 * time.Hour)
	f := &dayFake{}
	e := dayEngine(t, f, &now)
	mustPut(t, e, dayID, daySpeakerUpload(), now)

	req := daySpeakerImport()
	req.Run = "role-run-1"
	req.Source = recordingwire.SpeakerSourceExtension
	req.Speakers = map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint{
		"c1": {Role: recordingwire.SpeakerRoleOwner, Confidence: ptr(0.92)},
		"c2": {Role: recordingwire.SpeakerRoleOther},
	}
	if changed, err := e.ImportSpeakerTurns(dayID, req, now); err != nil || !changed {
		t.Fatalf("import roles: changed=%v err=%v", changed, err)
	}
	d, err := e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p := speakerPerson(t, d.Speakers, "s1"); !p.Me {
		t.Fatalf("owner cluster did not mark s1: %+v", p)
	}
	for _, id := range []recordingwire.SpeakerID{"s2", "s3"} {
		if p := speakerPerson(t, d.Speakers, id); p.Me {
			t.Fatalf("%s unexpectedly marked me: %+v", id, p)
		}
	}

	// Same run and body is an exact retry; changing only the roles changes the digest and is run_reused.
	if changed, err := e.ImportSpeakerTurns(dayID, req, now.Add(time.Second)); err != nil || changed {
		t.Fatalf("same run/body: changed=%v err=%v", changed, err)
	}
	conflict := req
	conflict.Speakers = map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint{
		"c1": {Role: recordingwire.SpeakerRoleOther},
	}
	if _, err := e.ImportSpeakerTurns(dayID, conflict, now); !errors.Is(err, recordingwire.ErrOpIDReused) {
		t.Fatalf("same run different roles: %v", err)
	}

	// The existing owner path reaches the recap prompt without any prompt change.
	if n := e.WriteDayRecaps(context.Background(), 1); n != 1 {
		t.Fatalf("notes worked on %d", n)
	}
	if err := e.AskMinutes(dayID); err != nil {
		t.Fatal(err)
	}
	if n := e.WriteDayRecaps(context.Background(), 1); n != 1 {
		t.Fatalf("merge worked on %d", n)
	}
	if system := f.system[len(f.system)-1]; !strings.Contains(system, "〔S1〕是") || !strings.Contains(system, "其他说话人之间") {
		t.Fatalf("owner-aware merge prompt missing the marked speaker:\n%s", system)
	}
}

func TestSpeakerRoleHintsRejectInvalidShapes(t *testing.T) {
	now := dayClock.Add(2 * time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, daySpeakerUpload(), now)
	base := daySpeakerImport()
	base.Source = recordingwire.SpeakerSourceExtension

	tooMany := make(map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint, 65)
	for i := range 65 {
		tooMany[recordingwire.SpeakerClusterID(fmt.Sprintf("c%d", i))] = recordingwire.SpeakerRoleHint{Role: recordingwire.SpeakerRoleOther}
	}
	cases := []map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint{
		{"c1": {Role: recordingwire.SpeakerRoleOwner}, "c2": {Role: recordingwire.SpeakerRoleOwner}},
		{"c1": {Role: recordingwire.SpeakerRole("guest")}},
		{"unknown": {Role: recordingwire.SpeakerRoleOther}},
		{"c1": {Role: recordingwire.SpeakerRoleOther}, " c1 ": {Role: recordingwire.SpeakerRoleOwner}},
		{"c1": {Role: recordingwire.SpeakerRoleOwner, Confidence: ptr(-0.1)}},
		{"c1": {Role: recordingwire.SpeakerRoleOwner, Confidence: ptr(1.1)}},
		tooMany,
	}
	for i, speakers := range cases {
		req := base
		req.Run = recordingwire.SpeakerRunID(fmt.Sprintf("bad-role-%d", i))
		req.Speakers = speakers
		if _, err := e.ImportSpeakerTurns(dayID, req, now); !errors.Is(err, recordingwire.ErrBadSpeakers) {
			t.Errorf("case %d: got %v, want ErrBadSpeakers", i, err)
		}
	}
}

func TestSpeakerRoleOwnerResolvesMergedPerson(t *testing.T) {
	now := dayClock.Add(2 * time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, daySpeakerUpload(), now)
	first := daySpeakerImport()
	first.Run = "merge-baseline"
	if _, err := e.ImportSpeakerTurns(dayID, first, now); err != nil {
		t.Fatal(err)
	}
	d, err := e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.EditSpeakers(dayID, d.Speakers.Rev, []recordingwire.SpeakerEditOp{{Op: recordingwire.SpeakerOpMerge, From: "s2", Into: "s1"}}, ""); err != nil {
		t.Fatal(err)
	}

	second := daySpeakerImport()
	second.Run = "merge-owner-hint"
	second.Source = recordingwire.SpeakerSourceExtension
	second.Speakers = map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint{
		"c2": {Role: recordingwire.SpeakerRoleOwner},
	}
	if _, err := e.ImportSpeakerTurns(dayID, second, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	d, err = e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if p := speakerPerson(t, d.Speakers, "s1"); !p.Me {
		t.Fatalf("merged owner hint did not mark s1: %+v", p)
	}
	if p := speakerPerson(t, d.Speakers, "s2"); p.Me || p.MergedInto != "s1" {
		t.Fatalf("merged person was marked or lost its chain: %+v", p)
	}
}

func TestSpeakerRolesNeverOverrideManualIdentity(t *testing.T) {
	now := dayClock.Add(2 * time.Hour)
	e := dayEngine(t, nil, &now)
	mustPut(t, e, dayID, daySpeakerUpload(), now)
	first := daySpeakerImport()
	first.Run = "manual-baseline"
	first.Source = recordingwire.SpeakerSourceExtension
	first.Speakers = map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint{"c1": {Role: recordingwire.SpeakerRoleOwner}}
	if _, err := e.ImportSpeakerTurns(dayID, first, now); err != nil {
		t.Fatal(err)
	}
	d, err := e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.EditSpeakers(dayID, d.Speakers.Rev, []recordingwire.SpeakerEditOp{{Op: recordingwire.SpeakerOpName, ID: "s2", Name: "Alice", Me: true}}, ""); err != nil {
		t.Fatal(err)
	}
	d, err = e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	manual := speakerPerson(t, d.Speakers, "s2")

	second := daySpeakerImport()
	second.Run = "manual-different-owner"
	second.Source = recordingwire.SpeakerSourceExtension
	second.Speakers = map[recordingwire.SpeakerClusterID]recordingwire.SpeakerRoleHint{"c1": {Role: recordingwire.SpeakerRoleOwner}}
	if _, err := e.ImportSpeakerTurns(dayID, second, now.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	d, err = e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	after := speakerPerson(t, d.Speakers, "s2")
	if !after.Me || after.Name != manual.Name || after.Name != "Alice" {
		t.Fatalf("manual identity changed: before %+v after %+v", manual, after)
	}
	if p := speakerPerson(t, d.Speakers, "s1"); p.Me {
		t.Fatalf("automatic owner overrode the manual owner: %+v", p)
	}

	d, err = e.Get(recordingwire.KindRecording, dayID, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.EditSpeakers(dayID, d.Speakers.Rev, []recordingwire.SpeakerEditOp{{Op: recordingwire.SpeakerOpClear}}, ""); err != nil {
		t.Fatal(err)
	}
	third := second
	third.Run = "manual-after-clear"
	if _, err := e.ImportSpeakerTurns(dayID, third, now.Add(2*time.Minute)); !errors.Is(err, recordingwire.ErrSpeakersCleared) {
		t.Fatalf("import after clear: %v", err)
	}
}
