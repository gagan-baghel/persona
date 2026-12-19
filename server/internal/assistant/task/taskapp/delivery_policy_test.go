package taskapp

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestDeliveryFloor(t *testing.T) {
	for _, test := range []struct {
		configured *string
		legacy     *bool
		want       string
	}{
		{nil, nil, "merged"}, {nil, new(true), "live"}, {nil, new(false), "off"},
		{new("merged"), new(false), "merged"}, {new("off"), new(true), "off"},
		{new("live"), new(false), "live"}, {new("unknown"), new(true), "live"},
	} {
		if got := DeliveryFloor(test.configured, test.legacy); got != test.want {
			t.Errorf("floor = %q, want %q", got, test.want)
		}
	}
}

func TestEffectiveDeliveryGate(t *testing.T) {
	for _, test := range []struct {
		mode              assistantwire.CompletionMode
		off, merged, live string
	}{
		{"", "off", "merged", "live"},
		{"inherit", "off", "merged", "live"},
		{"draft", "off", "merged", "live"},
		{"ready", "off", "merged", "live"},
		{"landed", "merged", "merged", "live"},
		{"verified", "live", "live", "live"},
		{"future", "off", "merged", "live"},
	} {
		for floor, want := range map[string]string{"off": test.off, "merged": test.merged, "live": test.live} {
			if got := EffectiveDeliveryGate(floor, test.mode); got != want {
				t.Errorf("%s + %q = %q, want %q", floor, test.mode, got, want)
			}
		}
	}
}

func TestDeliveryGateCovers(t *testing.T) {
	gates := []string{DeliveryGateOff, DeliveryGateMerged, DeliveryGateLive}
	for required, gate := range gates {
		for checked, proof := range append(slices.Clone(gates), "", "unknown") {
			if DeliveryGateCovers(proof, gate) != (checked < len(gates) && checked >= required) {
				t.Errorf("proof %q against %q", proof, gate)
			}
		}
	}
}

func TestValidateDeliveryMode(t *testing.T) {
	for _, test := range []struct {
		floor   string
		current assistantwire.CompletionMode
		denied  []assistantwire.CompletionMode
	}{
		{"off", "", nil},
		{"merged", "", []assistantwire.CompletionMode{"draft", "ready"}},
		{"live", "", []assistantwire.CompletionMode{"draft", "ready", "landed"}},
		{"off", "draft", []assistantwire.CompletionMode{"inherit"}},
		{"off", "ready", []assistantwire.CompletionMode{"inherit", "draft"}},
		{"off", "landed", []assistantwire.CompletionMode{"inherit", "draft", "ready"}},
		{"merged", "verified", []assistantwire.CompletionMode{"inherit", "draft", "ready", "landed"}},
		{"merged", "ready", []assistantwire.CompletionMode{"draft", "ready"}},
		{"live", "future", []assistantwire.CompletionMode{"draft", "ready", "landed"}},
	} {
		for _, request := range []assistantwire.CompletionMode{"", "inherit", "draft", "ready", "landed", "verified"} {
			err := ValidateDeliveryMode(test.floor, test.current, request)
			if (err != nil) != slices.Contains(test.denied, request) {
				t.Errorf("%s, %q -> %q: %v", test.floor, test.current, request, err)
			}
			if err != nil && test.current == "" && !strings.Contains(err.Error(), "inherit") {
				t.Errorf("missing recovery for %s: %v", request, err)
			}
		}
	}
}
