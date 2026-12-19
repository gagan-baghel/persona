package db

import (
	"context"
	"errors"
	"testing"
)

// Outside-direction creation is one transaction across its marker and the settings that make it current. The migration
// also rejects a half machine/session reference without leaving a partial create behind.
func TestOutsideDirectionsPersistAtomically(t *testing.T) {
	d, ctx := open(t), context.Background()
	if got, err := d.OutsideDirections(ctx); err != nil || len(got) != 0 {
		t.Fatalf("initial outside directions: %+v %v", got, err)
	}
	settings := map[string]any{"assistant": map[string]any{"leaders": []string{"dir_bound"}}}
	if err := d.CreateOutsideDirection(ctx, "dir_bound", OutsideDirection{MachineID: "box", SessionID: "agent-1"}, settings); err != nil {
		t.Fatal(err)
	}
	if err := d.CreateOutsideDirection(ctx, "dir_standalone", OutsideDirection{}, map[string]any{
		"assistant":            map[string]any{"leaders": []string{"dir_bound", "dir_standalone"}},
		"assistant.directions": map[string]any{"dir_standalone": map[string]any{"name": "Standalone"}},
	}); err != nil {
		t.Fatal(err)
	}
	got, err := d.OutsideDirections(ctx)
	if err != nil || len(got) != 2 || got["dir_bound"].MachineID != "box" || got["dir_bound"].SessionID != "agent-1" || got["dir_standalone"].MachineID != "" {
		t.Fatalf("stored outside directions: %+v %v", got, err)
	}
	var current struct {
		Leaders []string `json:"leaders"`
	}
	if found, err := d.Setting(ctx, "assistant", &current); err != nil || !found || len(current.Leaders) != 2 {
		t.Fatalf("stored settings: found=%v %+v %v", found, current, err)
	}

	if err := d.CreateOutsideDirection(ctx, "dir_bad", OutsideDirection{MachineID: "box"}, map[string]any{
		"assistant": map[string]any{"leaders": []string{"dir_bad"}},
	}); err == nil {
		t.Fatal("a half Agent reference was accepted")
	}
	if err := d.CreateOutsideDirection(ctx, "dir_bound", OutsideDirection{}, map[string]any{
		"assistant": map[string]any{"leaders": []string{"dir_replacement"}},
	}); err == nil {
		t.Fatal("a duplicate direction id was accepted")
	}
	current.Leaders = nil
	if found, err := d.Setting(ctx, "assistant", &current); err != nil || !found || len(current.Leaders) != 2 || current.Leaders[0] != "dir_bound" {
		t.Fatalf("a failed create changed settings: found=%v %+v %v", found, current, err)
	}
	got, err = d.OutsideDirections(ctx)
	if err != nil || len(got) != 2 || got["dir_bad"].MachineID != "" {
		t.Fatalf("a failed create left a binding: %+v %v", got, err)
	}
}

func TestCompareOutsideDirectionRollsBackSettingsAndBinding(t *testing.T) {
	d, ctx := open(t), t.Context()
	const profile, gate, id = "assistant", "z.guard", "outside-id"
	ref := OutsideDirection{MachineID: "machine", SessionID: "agent"}
	values := map[string]any{profile: "created", "assistant.directions": id}
	if err := d.PutSetting(ctx, gate, true); err != nil {
		t.Fatal(err)
	}
	unchanged := readSettingsTestRow(t, d, gate)
	if ok, err := d.CompareOutsideDirection(ctx, map[string]int64{profile: 0, gate: 0}, values, id, ref); err != nil || ok {
		t.Fatalf("stale companion: saved=%t err=%v", ok, err)
	}
	if markers, err := d.OutsideDirections(ctx); err != nil || len(markers) != 0 {
		t.Fatalf("binding after conflict: %v %v", markers, err)
	}
	for key := range values {
		if r := readSettingsTestRow(t, d, key); r.revision != 0 {
			t.Fatalf("conflict leaked %s: %v", key, r)
		}
	}
	if ok, err := d.CompareOutsideDirection(ctx, map[string]int64{profile: 0, gate: unchanged.revision}, values, id, ref); err != nil || !ok {
		t.Fatalf("matching revision: saved=%t err=%v", ok, err)
	}
	if r := readSettingsTestRow(t, d, gate); r != unchanged {
		t.Fatalf("binding rewrote companion: %v", r)
	}
	created := readSettingsTestRow(t, d, profile)
	if created.value != `"created"` || created.revision != 1 {
		t.Fatalf("missing committed profile: %v", created)
	}
	replacement := map[string]any{profile: "replacement"}
	if err := d.CreateOutsideDirectionWithRevision(ctx, "stale", ref, 0, replacement); !errors.Is(err, ErrSettingRevisionConflict) {
		t.Fatalf("stale profile error: %v", err)
	}
	if ok, err := d.CompareOutsideDirection(ctx, map[string]int64{profile: created.revision}, replacement, id, OutsideDirection{}); err == nil || ok {
		t.Fatalf("duplicate binding: saved=%t err=%v", ok, err)
	}
	if r := readSettingsTestRow(t, d, profile); r != created {
		t.Fatalf("binding failure changed profile: %v", r)
	}
	if markers, err := d.OutsideDirections(ctx); err != nil || len(markers) != 1 || markers[id] != ref {
		t.Fatalf("bindings changed after failed writes: %v %v", markers, err)
	}
	if err := d.CreateOutsideDirectionWithRevision(ctx, "second", OutsideDirection{}, created.revision, replacement); err != nil {
		t.Fatal(err)
	}
	if r := readSettingsTestRow(t, d, profile); r.value != `"replacement"` || r.revision != created.revision+1 {
		t.Fatalf("revision-aware create: %v", r)
	}
}
