package placement

import (
	"bytes"
	"encoding/json"
	"testing"
)

// legacyMachineFact and legacyMachineFacts are MachineFact and MachineFacts as #27908 wrote them, with exported
// fields. machines_list must write the same bytes now that the fields are private.
type legacyMachineFact struct {
	Value  any    `json:"value"`
	Reason string `json:"reason,omitempty"`
}

type legacyMachineFacts struct {
	ID                   string             `json:"id"`
	Name                 string             `json:"name"`
	State                string             `json:"state"`
	StateReason          legacyMachineFact  `json:"state_reason"`
	OS                   legacyMachineFact  `json:"os"`
	Cores                legacyMachineFact  `json:"cores"`
	CPUBusyPercent       legacyMachineFact  `json:"cpu_busy_percent"`
	Load                 legacyMachineFact  `json:"load_1m"`
	MemoryAvailableBytes legacyMachineFact  `json:"memory_available_bytes"`
	Swap                 legacyMachineFact  `json:"swap_bytes"`
	DiskFreeBytes        legacyMachineFact  `json:"disk_free_bytes"`
	RxBytesPerSec        legacyMachineFact  `json:"rx_bytes_per_sec"`
	TxBytesPerSec        legacyMachineFact  `json:"tx_bytes_per_sec"`
	BatteryPercent       *legacyMachineFact `json:"battery_percent,omitempty"`
	BatteryCharging      *legacyMachineFact `json:"battery_charging,omitempty"`
	TempC                *legacyMachineFact `json:"temp_c,omitempty"`
	SampleAgeSeconds     legacyMachineFact  `json:"sample_age_seconds"`
	WorkingAgents        legacyMachineFact  `json:"working_agents"`
	FailingLaunchers     legacyMachineFact  `json:"failing_launchers"`
	NodeOutdated         legacyMachineFact  `json:"node_outdated"`
	SecretFill           legacyMachineFact  `json:"secret_fill"`
}

func legacyKnown(v any) legacyMachineFact           { return legacyMachineFact{Value: v} }
func legacyUnknown(reason string) legacyMachineFact { return legacyMachineFact{Reason: reason} }

// legacyPending is the row the assistant root started every computer with before NewMachineFacts.
func legacyPending(id, name string, secretFill legacyMachineFact) legacyMachineFacts {
	return legacyMachineFacts{ID: id, Name: name, State: "pending", StateReason: legacyUnknown("connection_pending"),
		OS: legacyUnknown("system_not_reported"), Cores: legacyUnknown("system_not_reported"),
		CPUBusyPercent: legacyUnknown("sample_not_reported"), Load: legacyUnknown("sample_not_reported"),
		MemoryAvailableBytes: legacyUnknown("sample_not_reported"), Swap: legacyUnknown("sample_not_reported"), DiskFreeBytes: legacyUnknown("sample_not_reported"),
		RxBytesPerSec: legacyUnknown("sample_not_reported"), TxBytesPerSec: legacyUnknown("sample_not_reported"),
		SampleAgeSeconds: legacyUnknown("sample_not_reported"), WorkingAgents: legacyUnknown("connection_not_available"),
		FailingLaunchers: legacyUnknown("health_not_available"), NodeOutdated: legacyUnknown("connection_not_available"), SecretFill: secretFill}
}

func TestMachineFactsJSONMatchesTheExportedFieldStructs(t *testing.T) {
	// A computer with every fact set, the detail carrying characters an HTML-escaping encoder rewrites.
	detail := map[string]string{"category": "unreachable", "detail": "dial <hub> & retry   done"}
	rx, zero, invalid := 1250.5, 0.0, -1.0
	full := NewMachineFacts("box-1", "Box <one> & two", ExplainedFact(false, "persona_link_older_than_secret_fill"))
	full.SetState("offline", KnownFact(detail))
	full.SetOS(KnownFact("Example OS"))
	full.SetCores(KnownFact(8))
	full.SetNodeOutdated(KnownFact(true))
	full.SetSampleAgeSeconds(KnownFact(12.25))
	full.SetCPUBusyPercent(KnownFact(37.5))
	full.SetLoad(KnownFact(1.5))
	full.SetMemoryAvailableBytes(KnownFact(int64(1 << 33)))
	full.SetSwap(KnownFact(map[string]int64{"used": 10, "total": 20}))
	full.SetDiskFreeBytes(UnknownFact("disk_measurement_missing_or_ambiguous"))
	full.SetBatteryPercent(KnownFact(81.0))
	full.SetBatteryCharging(KnownFact(true))
	full.SetTempC(KnownFact(55.5))
	rxMeasured, txMeasured := full.SetNetworkRates(&rx, &invalid)
	full.SetWorkingAgents(KnownFact(3))
	full.SetFailingLaunchers(KnownFact([]string{"work"}))
	if rxMeasured == nil || *rxMeasured != rx || txMeasured != nil {
		t.Fatalf("SetNetworkRates measured = %v, %v; want %v and nil", rxMeasured, txMeasured, rx)
	}
	// A computer that answered but whose sample is stale, with only a zero receive rate measured.
	stale := NewMachineFacts("box-2", "Stale", KnownFact(true))
	stale.SetState("online", UnknownFact("not_applicable"))
	stale.SetSampleAgeSeconds(KnownFact(90.0))
	stale.SetSampleUnknown("sample_stale")
	stale.SetNetworkRates(&zero, nil)
	// A computer nothing has been heard from.
	pending := NewMachineFacts("box-3", "", UnknownFact("connection_not_available"))
	pending.SetState("pending", UnknownFact("manager_snapshot_unavailable"))

	battery, charging, temp := legacyKnown(81.0), legacyKnown(true), legacyKnown(55.5)
	legacyFull := legacyPending("box-1", "Box <one> & two", legacyMachineFact{Value: false, Reason: "persona_link_older_than_secret_fill"})
	legacyFull.State, legacyFull.StateReason = "offline", legacyKnown(detail)
	legacyFull.OS, legacyFull.Cores, legacyFull.NodeOutdated = legacyKnown("Example OS"), legacyKnown(8), legacyKnown(true)
	legacyFull.SampleAgeSeconds, legacyFull.CPUBusyPercent, legacyFull.Load = legacyKnown(12.25), legacyKnown(37.5), legacyKnown(1.5)
	legacyFull.MemoryAvailableBytes = legacyKnown(int64(1 << 33))
	legacyFull.Swap = legacyKnown(map[string]int64{"used": 10, "total": 20})
	legacyFull.DiskFreeBytes = legacyUnknown("disk_measurement_missing_or_ambiguous")
	legacyFull.BatteryPercent, legacyFull.BatteryCharging, legacyFull.TempC = &battery, &charging, &temp
	legacyFull.RxBytesPerSec, legacyFull.TxBytesPerSec = legacyKnown(rx), legacyUnknown("network_rate_missing_or_ambiguous")
	legacyFull.WorkingAgents, legacyFull.FailingLaunchers = legacyKnown(3), legacyKnown([]string{"work"})
	legacyStale := legacyPending("box-2", "Stale", legacyKnown(true))
	legacyStale.State, legacyStale.StateReason = "online", legacyUnknown("not_applicable")
	legacyStale.SampleAgeSeconds = legacyKnown(90.0)
	r := legacyUnknown("sample_stale")
	legacyStale.CPUBusyPercent, legacyStale.Load, legacyStale.MemoryAvailableBytes, legacyStale.Swap, legacyStale.DiskFreeBytes = r, r, r, r, r
	legacyStale.RxBytesPerSec, legacyStale.TxBytesPerSec = legacyKnown(zero), legacyUnknown("network_rate_not_reported")
	legacyPendingRow := legacyPending("box-3", "", legacyUnknown("connection_not_available"))
	legacyPendingRow.StateReason = legacyUnknown("manager_snapshot_unavailable")

	rows := map[string]any{"machines": []MachineFacts{full, stale, pending}, "complete": true}
	legacy := map[string]any{"machines": []legacyMachineFacts{legacyFull, legacyStale, legacyPendingRow}, "complete": true}
	encoders := map[string]func(any) ([]byte, error){
		"json.Marshal": json.Marshal,
		"json.MarshalIndent": func(v any) ([]byte, error) {
			return json.MarshalIndent(v, "", "  ")
		},
		"Encoder without HTML escaping": func(v any) ([]byte, error) {
			var b bytes.Buffer
			enc := json.NewEncoder(&b)
			enc.SetEscapeHTML(false)
			err := enc.Encode(v)
			return b.Bytes(), err
		},
	}
	for name, encode := range encoders {
		got, err := encode(rows)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		want, err := encode(legacy)
		if err != nil {
			t.Fatalf("%s legacy: %v", name, err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s writes\n%s\nwant the exported-field structs' bytes\n%s", name, got, want)
		}
	}

	// What machines_list writes reads back into the same facts.
	written, err := json.Marshal(rows["machines"])
	if err != nil {
		t.Fatal(err)
	}
	var read []MachineFacts
	if err := json.Unmarshal(written, &read); err != nil {
		t.Fatal(err)
	}
	again, err := json.Marshal(read)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(again, written) {
		t.Fatalf("round trip writes\n%s\nwant\n%s", again, written)
	}
	if read[0].ID() != "box-1" || read[0].State() != "offline" || read[0].TempC() == nil || read[2].BatteryPercent() != nil ||
		read[1].RxBytesPerSec().Value() != zero || read[1].TxBytesPerSec().Reason() != "network_rate_not_reported" {
		t.Fatalf("read back = %+v", read)
	}
}
