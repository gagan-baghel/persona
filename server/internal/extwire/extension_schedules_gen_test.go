package extwire

import (
	"bytes"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/jsonsubset"
)

// TestExtensionScheduleViewsRoundTrip reads every case of spec/fixtures/extension-schedules/views.json (#13402):
// each expected.view decodes into the generated ExtensionScheduleView with unknown fields refused, marshals back as
// the same JSON values (no field lost, renamed or added, and every time written the way Go writes it), and holds to
// schema/wire/extension-schedules.schema.json. The nine cases pin the on/off/held states, both rule kinds, the
// ok/failed/interrupted/running/skipped outcomes and both skip reasons, plus the explicit-zero timing, the
// above-Int32 delay boundary and the crash record that keeps `started` but omits the unknown `finished`/`duration_ms`.
func TestExtensionScheduleViewsRoundTrip(t *testing.T) {
	root := extensionSchedulesSchema(t)
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "spec", "fixtures", "extension-schedules", "views.json"))
	if err != nil {
		t.Fatal(err)
	}
	var doc struct {
		Cases []struct {
			Name     string `json:"name"`
			Expected struct {
				View json.RawMessage `json:"view"`
			} `json:"expected"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	if len(doc.Cases) != 9 {
		t.Fatalf("extension-schedules/views.json has %d cases, want 9", len(doc.Cases))
	}

	seenState := map[ExtensionScheduleState]bool{}
	seenKind := map[ExtensionScheduleRuleKind]bool{}
	seenStatus := map[ExtensionScheduleRunStatus]bool{}
	seenSkip := map[ExtensionScheduleSkipReason]bool{}

	for _, c := range doc.Cases {
		var view ExtensionScheduleView
		dec := json.NewDecoder(bytes.NewReader(c.Expected.View))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&view); err != nil {
			t.Fatalf("%s: decode: %v", c.Name, err)
		}
		if !view.State.Valid() {
			t.Errorf("%s: invalid state %q", c.Name, view.State)
		}
		if !view.Rule.Kind.Valid() {
			t.Errorf("%s: invalid rule kind %q", c.Name, view.Rule.Kind)
		}
		seenState[view.State] = true
		seenKind[view.Rule.Kind] = true
		if view.LastRun != nil {
			run := view.LastRun
			if !run.Status.Valid() {
				t.Errorf("%s: invalid run status %q", c.Name, run.Status)
			}
			seenStatus[run.Status] = true
			if run.SkipReason != "" {
				if !run.SkipReason.Valid() {
					t.Errorf("%s: invalid skip reason %q", c.Name, run.SkipReason)
				}
				seenSkip[run.SkipReason] = true
			}
		}

		out, err := json.Marshal(view)
		if err != nil {
			t.Fatalf("%s: marshal: %v", c.Name, err)
		}
		var want, got any
		if err := json.Unmarshal(c.Expected.View, &want); err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(out, &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s: round-trip mismatch\n want %s\n got  %s", c.Name, c.Expected.View, out)
		}
		if problem := checkExtensionSchedulesSchema(t, root, "ExtensionScheduleView", out); problem != "" {
			t.Errorf("%s: schema violation: %s", c.Name, problem)
		}
	}

	for _, want := range []ExtensionScheduleState{
		ExtensionScheduleStateOn, ExtensionScheduleStateOff, ExtensionScheduleStateHeld,
	} {
		if !seenState[want] {
			t.Errorf("extension-schedules/views.json misses state %q", want)
		}
	}
	for _, want := range []ExtensionScheduleRuleKind{
		ExtensionScheduleRuleKindInterval, ExtensionScheduleRuleKindCron,
	} {
		if !seenKind[want] {
			t.Errorf("extension-schedules/views.json misses rule kind %q", want)
		}
	}
	for _, want := range []ExtensionScheduleRunStatus{
		ExtensionScheduleRunStatusOk, ExtensionScheduleRunStatusFailed,
		ExtensionScheduleRunStatusInterrupted, ExtensionScheduleRunStatusSkipped,
		ExtensionScheduleRunStatusRunning,
	} {
		if !seenStatus[want] {
			t.Errorf("extension-schedules/views.json misses run status %q", want)
		}
	}
	for _, want := range []ExtensionScheduleSkipReason{
		ExtensionScheduleSkipReasonMissed, ExtensionScheduleSkipReasonUnavailable,
	} {
		if !seenSkip[want] {
			t.Errorf("extension-schedules/views.json misses skip reason %q", want)
		}
	}
	for _, v := range ExtensionScheduleRunStatuses {
		if !v.Valid() {
			t.Errorf("generated run status %q is not Valid", v)
		}
	}
}

// TestExtensionScheduleTimingPresenceAndWidth pins the two wire-contract boundaries the follow-up to #22640 fixes:
// an explicit 0 ms is a measured value and must serialize as 0 (the optional timing fields are pointers with
// omitempty, so a non-nil zero is not dropped), and start_delay_ms is a 64-bit integer because a late interval run
// keeps its original due time and its delay can exceed the 32-bit millisecond range.
func TestExtensionScheduleTimingPresenceAndWidth(t *testing.T) {
	due := time.Date(2026, 12, 4, 9, 0, 0, 0, time.UTC)

	// A run with both timings explicitly zero marshals the zero values on the wire.
	zeroDelay, zeroDuration := int64(0), 0
	zeroRun := ExtensionScheduleRun{
		Run:          ExtensionScheduleRunID("zero-timing"),
		Due:          due,
		Status:       ExtensionScheduleRunStatusOk,
		Attempt:      1,
		StartDelayMs: &zeroDelay,
		DurationMs:   &zeroDuration,
	}
	raw, err := json.Marshal(zeroRun)
	if err != nil {
		t.Fatal(err)
	}
	var zeroObj map[string]any
	if err := json.Unmarshal(raw, &zeroObj); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"start_delay_ms", "duration_ms"} {
		value, ok := zeroObj[key]
		if !ok {
			t.Errorf("zero %s was omitted from %s", key, raw)
		}
		if value != float64(0) {
			t.Errorf("zero %s marshaled as %v, want 0", key, value)
		}
	}

	// Absent timings stay nil pointers and are omitted: absence still means the run never started/finished.
	absentRun := ExtensionScheduleRun{
		Run:     ExtensionScheduleRunID("absent-timing"),
		Due:     due,
		Status:  ExtensionScheduleRunStatusRunning,
		Attempt: 1,
	}
	absentRaw, err := json.Marshal(absentRun)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"start_delay_ms", "duration_ms"} {
		if strings.Contains(string(absentRaw), `"`+key+`"`) {
			t.Errorf("absent %s was serialized in %s", key, absentRaw)
		}
	}

	// Decoding explicit zero yields non-nil pointers to zero, not the absent state.
	var decodedZero ExtensionScheduleRun
	if err := json.Unmarshal([]byte(`{"run":"zero-decode","due":"2026-12-04T09:00:00Z","status":"ok","attempt":1,`+
		`"start_delay_ms":0,"duration_ms":0}`), &decodedZero); err != nil {
		t.Fatal(err)
	}
	if decodedZero.StartDelayMs == nil || *decodedZero.StartDelayMs != 0 {
		t.Errorf("start_delay_ms 0 decoded as %v, want non-nil *int64(0)", decodedZero.StartDelayMs)
	}
	if decodedZero.DurationMs == nil || *decodedZero.DurationMs != 0 {
		t.Errorf("duration_ms 0 decoded as %v, want non-nil *int(0)", decodedZero.DurationMs)
	}

	// 40 days in milliseconds is above math.MaxInt32 (about 24.9 days); the Go field is int64 and keeps it.
	const wideDelay int64 = 3_456_000_000
	if wideDelay <= math.MaxInt32 {
		t.Fatalf("test value %d is not above Int32 max %d", wideDelay, math.MaxInt32)
	}
	var wideRun ExtensionScheduleRun
	wideJSON := []byte(`{"run":"wide-delay","due":"2026-10-25T08:00:00Z","status":"ok","attempt":1,` +
		`"start_delay_ms":3456000000,"duration_ms":5000}`)
	if err := json.Unmarshal(wideJSON, &wideRun); err != nil {
		t.Fatalf("decode wide start_delay_ms: %v", err)
	}
	if wideRun.StartDelayMs == nil {
		t.Fatal("start_delay_ms above Int32 decoded as absent")
	}
	if *wideRun.StartDelayMs != wideDelay {
		t.Errorf("start_delay_ms = %d, want %d", *wideRun.StartDelayMs, wideDelay)
	}
	wideOut, err := json.Marshal(wideRun)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(wideOut), "3456000000") {
		t.Errorf("wide start_delay_ms lost on marshal: %s", wideOut)
	}
}

// extensionSchedulesSchema compiles schema/wire/extension-schedules.schema.json for jsonsubset checks.
func extensionSchedulesSchema(t *testing.T) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "wire", "extension-schedules.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	root, err := jsonsubset.Compile(data)
	if err != nil {
		t.Fatal(err)
	}
	return root
}

// checkExtensionSchedulesSchema reports what in raw does not hold to the named definition, "" when it all does.
func checkExtensionSchedulesSchema(t *testing.T, root map[string]any, def string, raw []byte) string {
	t.Helper()
	v, err := jsonsubset.Decode(raw)
	if err != nil {
		t.Fatal(err)
	}
	schema, _ := root["$defs"].(map[string]any)[def].(map[string]any)
	if schema == nil {
		t.Fatalf("no definition %s", def)
	}
	return jsonsubset.ValidateAt(root, schema, v, "$", 0)
}
