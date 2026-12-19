package assistantwire

import (
	"encoding/json"
	"strconv"
	"testing"
)

func TestCapabilityVisibilityValid(t *testing.T) {
	for _, v := range []CapabilityVisibility{CapabilityVisibilityAllowed, CapabilityVisibilityDisabled, "", "unknown"} {
		want := v == CapabilityVisibilityAllowed || v == CapabilityVisibilityDisabled
		if v.Valid() != want {
			t.Fatalf("%q.Valid() = %v, want %v", v, v.Valid(), want)
		}
	}
}

func TestCapabilityUsageVisibilityJSON(t *testing.T) {
	for _, v := range []CapabilityVisibility{CapabilityVisibilityAllowed, CapabilityVisibilityDisabled, ""} {
		t.Run(string(v), func(t *testing.T) {
			data, err := json.Marshal(CapabilityUsageEntry{Visibility: v})
			if err != nil {
				t.Fatal(err)
			}
			var fields map[string]json.RawMessage
			if err := json.Unmarshal(data, &fields); err != nil {
				t.Fatal(err)
			}
			if _, present := fields["visibility"]; present != (v != "") {
				t.Fatalf("visibility presence for %q: %s", v, data)
			}
			if legacy, present := fields["visibility_disabled"]; present != (v != "") {
				t.Fatalf("legacy visibility presence: %s", data)
			} else if present && string(legacy) != strconv.FormatBool(v == CapabilityVisibilityDisabled) {
				t.Fatalf("legacy visibility value: %s", data)
			}
			if v != "" {
				var got string
				if err := json.Unmarshal(fields["visibility"], &got); err != nil || got != string(v) {
					t.Fatalf("visibility = %q, err = %v", got, err)
				}
			}
			var roundTrip CapabilityUsageEntry
			if err := json.Unmarshal(data, &roundTrip); err != nil || roundTrip.Visibility != v {
				t.Fatalf("round trip = %+v, err = %v", roundTrip, err)
			}
		})
	}
}

func TestCapabilityUsageVisibilityDualRead(t *testing.T) {
	for _, tt := range []struct {
		data string
		want CapabilityVisibility
	}{
		{`{"visibility":"allowed","visibility_disabled":true}`, CapabilityVisibilityAllowed},
		{`{"visibility":"disabled","visibility_disabled":false}`, CapabilityVisibilityDisabled},
		{`{"visibility":"allowed","visibility_disabled":"invalid"}`, CapabilityVisibilityAllowed},
		{`{"visibility":"","visibility_disabled":true}`, ""},
		{`{"visibility":null,"visibility_disabled":true}`, ""},
		{`{"visibility_disabled":false}`, CapabilityVisibilityAllowed},
		{`{"visibility_disabled":true}`, CapabilityVisibilityDisabled},
		{`{"visibility_disabled":null}`, ""},
		{`{}`, ""},
	} {
		t.Run(tt.data, func(t *testing.T) {
			entry := CapabilityUsageEntry{Visibility: CapabilityVisibilityDisabled}
			if err := json.Unmarshal([]byte(tt.data), &entry); err != nil || entry.Visibility != tt.want {
				t.Fatalf("visibility = %q, err = %v; want %q", entry.Visibility, err, tt.want)
			}
		})
	}
	for _, data := range []string{`{"visibility":"other","visibility_disabled":false}`, `{"visibility_disabled":"false"}`, `{`} {
		var entry CapabilityUsageEntry
		if err := json.Unmarshal([]byte(data), &entry); err == nil {
			t.Fatalf("accepted invalid visibility: %s", data)
		}
	}
	if _, err := json.Marshal(CapabilityUsageEntry{Visibility: "other"}); err == nil {
		t.Fatal("accepted unknown visibility for serialization")
	}
}
