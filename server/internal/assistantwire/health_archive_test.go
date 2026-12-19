package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestHealthArchiveSampleCarriesTheContractFields pins every field the contract names (docs/assistant/health-archive.md
// "A sample"), with HealthKit's raw value, unit and metadata kept as given.
func TestHealthArchiveSampleCarriesTheContractFields(t *testing.T) {
	v := 0.97
	s := HealthArchiveSample{
		Seq: 7, Op: HealthArchiveUpsert, UUID: "3C1E0000-0000-4000-8000-000000000001", Revision: 1,
		Of: "oxygen_saturation", Class: HealthArchiveKindQuantity,
		Start: HealthArchiveAt(time.Date(2026, 11, 27, 1, 2, 3, 0, time.FixedZone("x", 3600))),
		End:   HealthArchiveAt(time.Date(2026, 11, 27, 0, 2, 3, 456_000_000, time.UTC)),
		TZ:    "Europe/Berlin", TZSource: HealthArchiveTZFromSample, Value: &v, Unit: "%",
		SourceBundle: "com.apple.health.example", SourceName: "Apple Watch", SourceVer: "0.0",
		Device:   HealthArchiveDevice{Name: "Apple Watch", Model: "Watch", Hardware: "Watch0,0", ProductType: "Watch0,0"},
		Metadata: HealthArchiveMetadata(`{"HKWasUserEntered":false}`), Stream: "s", Generation: 2,
	}
	b, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"seq", "op", "uuid", "revision", "type", "kind", "start", "end", "tz", "tz_source", "value",
		"unit", "source_bundle_id", "source_name", "source_version", "device", "metadata", "generation"} {
		if _, ok := got[k]; !ok {
			t.Errorf("sample lacks %q: %s", k, b)
		}
	}
	if got["start"] != "2026-11-27T00:02:03.000Z" || got["end"] != "2026-11-27T00:02:03.456Z" {
		t.Errorf("times must be UTC with milliseconds: %s", b)
	}
	if got["value"] != 0.97 || got["unit"] != "%" {
		t.Errorf("value and unit must stay HealthKit's raw 0-1 fraction: %s", b)
	}
	dev := got["device"].(map[string]any)
	for _, k := range []string{"name", "model", "hardware", "product_type"} {
		if _, ok := dev[k]; !ok {
			t.Errorf("device lacks %q", k)
		}
	}
	if !strings.Contains(string(b), `"metadata":{"HKWasUserEntered":false}`) {
		t.Errorf("metadata must be verbatim: %s", b)
	}
	if _, ok := got["deleted_at"]; ok {
		t.Errorf("a live sample has no deleted_at: %s", b)
	}
}

func TestHealthArchiveSleepStageKeepsHealthKitsValue(t *testing.T) {
	raw := `{"v":1,"batch_id":"b","stream":{"install_id":"i","time_zone":"Europe/Berlin","device_model":"","os_version":"","app_version":""},
	"trigger":"foreground","type":"sleep_analysis","kind":"category","generation":0,"phase":"backfill","complete":false,
	"samples":[{"uuid":"u","start":"2026-11-27T22:41:00+01:00","end":"2026-11-27T23:12:30.5Z","value":3,"value_label":"asleepCore","unit":"",
	"metadata":{"HKTimeZone":"Europe/Berlin",  "nested": {"a": [1, 2]}}}]}`
	var b HealthArchiveBatch
	if err := json.Unmarshal([]byte(raw), &b); err != nil {
		t.Fatal(err)
	}
	s := b.Samples[0]
	if *s.Value != 3 || s.ValueLabel != "asleepCore" || s.Source != nil || s.Device != nil {
		t.Fatalf("sleep stage: %+v", s)
	}
	if !s.Start.Time().Equal(time.Date(2026, 11, 27, 21, 41, 0, 0, time.UTC)) || s.Start.Time().Location() != time.UTC {
		t.Fatalf("start must be kept in UTC: %v", s.Start.Time())
	}
	if string(s.Metadata) != `{"HKTimeZone":"Europe/Berlin","nested":{"a":[1,2]}}` {
		t.Fatalf("metadata: %s", s.Metadata)
	}
	if s.Extra != nil {
		t.Fatalf("no extra: %s", s.Extra)
	}
}

func TestHealthArchiveRawObjectsRefuseNonObjects(t *testing.T) {
	for _, bad := range []string{`[]`, `"x"`, `1`, `{`} {
		var m HealthArchiveMetadata
		if err := json.Unmarshal([]byte(bad), &m); err == nil {
			t.Errorf("metadata %s accepted", bad)
		}
	}
	var m HealthArchiveMetadata
	if err := json.Unmarshal([]byte(`null`), &m); err != nil || m != nil {
		t.Fatalf("null: %v %s", err, m)
	}
	out, _ := json.Marshal(struct {
		M HealthArchiveMetadata `json:"m"`
		E HealthArchiveExtra    `json:"e,omitempty"`
	}{})
	if string(out) != `{"m":{}}` {
		t.Fatalf("empty metadata is {} and empty extra is left out: %s", out)
	}
}

// TestHealthArchiveNamesHaveNoAllowList: any well-formed type or kind is kept, a new HealthKit class included.
func TestHealthArchiveNamesHaveNoAllowList(t *testing.T) {
	for _, ok := range []string{"heart_rate", "HKQuantityTypeIdentifierHeartRate", "electrocardiogram", "medication_dose_event", "a.b_c9"} {
		if !HealthArchiveSampleType(ok).Valid() || !HealthArchiveSampleKind(ok).Valid() {
			t.Errorf("%q refused", ok)
		}
	}
	for _, bad := range []string{"", "9x", "_x", "heart rate", "x/y", strings.Repeat("a", 129)} {
		if HealthArchiveSampleType(bad).Valid() {
			t.Errorf("%q accepted", bad)
		}
	}
	if !HealthArchiveTrigger("unlock").Valid() || HealthArchiveTrigger("x").Valid() || !HealthArchivePhase("incremental").Valid() {
		t.Error("closed sets")
	}
}
