package assistantwire

import "testing"

func TestChannelPaceEnumsValid(t *testing.T) {
	for _, s := range []ChannelPaceState{ChannelPaceNormal, ChannelPacePacing, ChannelPaceCooling, ChannelPaceHalfOpen} {
		if !s.Valid() {
			t.Errorf("state %q should be valid", s)
		}
	}
	if ChannelPaceState("bogus").Valid() {
		t.Error("unknown state should be invalid")
	}
	for _, a := range []ChannelPaceAction{ChannelPaceAdmit, ChannelPaceProbe, ChannelPaceDefer} {
		if !a.Valid() {
			t.Errorf("action %q should be valid", a)
		}
	}
	if ChannelPaceAction("bogus").Valid() {
		t.Error("unknown action should be invalid")
	}
	for _, r := range []ChannelPaceReason{
		ChannelPaceReasonOK,
		ChannelPaceReasonDisabled,
		ChannelPaceReasonPacing,
		ChannelPaceReasonCooling,
		ChannelPaceReasonHalfOpenProbe,
		ChannelPaceReasonHalfOpenBusy,
		ChannelPaceReasonRampUp,
	} {
		if !r.Valid() {
			t.Errorf("reason %q should be valid", r)
		}
	}
	if ChannelPaceReason("bogus").Valid() {
		t.Error("unknown reason should be invalid")
	}
	for _, m := range []ChannelPaceMode{ChannelPaceModeDefault, ChannelPaceModeEnabled, ChannelPaceModeDisabled} {
		if !m.Valid() {
			t.Errorf("mode %q should be valid", m)
		}
	}
	if ChannelPaceMode("bogus").Valid() {
		t.Error("unknown mode should be invalid")
	}
}
