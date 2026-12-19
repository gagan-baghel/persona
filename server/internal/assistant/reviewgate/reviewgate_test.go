package reviewgate

import "testing"

func TestCanCloseSpaceConsumedReadonly(t *testing.T) {
	cases := []struct {
		name                                string
		origin, inSpace, readonly, evidence bool
		want                                bool
	}{
		{"space dispatcher consumed readonly with evidence", true, true, true, true, true},
		{"main conversation keeps the owner result gate", true, false, true, true, false},
		{"ordinary conversation keeps the owner result gate", true, false, true, true, false},
		{"reviewer is not the dispatching origin", false, true, true, true, false},
		{"writable task is not on this path", true, true, false, true, false},
		{"no review evidence recorded", true, true, true, false, false},
		{"zero facts refuse", false, false, false, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanCloseSpaceConsumedReadonly(tc.origin, tc.inSpace, tc.readonly, tc.evidence); got != tc.want {
				t.Fatalf("CanCloseSpaceConsumedReadonly(%v,%v,%v,%v) = %v, want %v",
					tc.origin, tc.inSpace, tc.readonly, tc.evidence, got, tc.want)
			}
		})
	}
}

func TestCanCloseSpaceReadonlyResult(t *testing.T) {
	cases := []struct {
		name                      string
		space                     string
		inSpace, origin, readonly bool
		reason, note              string
		want                      bool
	}{
		{"space origin readonly with reason", "trip", true, true, true, "verified", "", true},
		{"evidence in note", "trip", true, true, true, "", "checked", true},
		{"blank space refuses", "   ", true, true, true, "ok", "", false},
		{"not a space track", "trip", false, true, true, "ok", "", false},
		{"reviewer not origin", "trip", true, false, true, "ok", "", false},
		{"writable task", "trip", true, true, false, "ok", "", false},
		{"no evidence", "trip", true, true, true, "  ", "", false},
		{"empty everything", "", false, false, false, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := CanCloseSpaceReadonlyResult(tc.space, tc.inSpace, tc.origin, tc.readonly, tc.reason, tc.note); got != tc.want {
				t.Fatalf("CanCloseSpaceReadonlyResult = %v, want %v", got, tc.want)
			}
		})
	}
}

func TestCanCloseSpaceGovernedReadonlyResult(t *testing.T) {
	const space = "example-space"
	for _, tc := range []struct {
		name, reviewer                    string
		inSpace, origin, active, assigned bool
		source                            string
		known, readonly, human            bool
		reason, note                      string
		want                              bool
	}{
		{"original dispatcher", space, true, true, false, false, "", false, true, false, "verified", "", true},
		{"adoption", space, true, false, true, true, space, true, true, false, "verified", "", true},
		{"delegation with note", space, true, false, true, true, space, true, true, false, "", "checked", true},
		{"human delivery", space, true, false, true, true, space, true, true, true, "verified", "", false},
		{"main origin", space, true, false, true, true, "", true, true, false, "verified", "", false},
		{"different space", space, true, false, true, true, "other-space", true, true, false, "verified", "", false},
		{"unconfirmed origin", space, true, false, true, true, space, false, true, false, "verified", "", false},
		{"another supervisor", space, true, false, true, false, space, true, true, false, "verified", "", false},
		{"former supervisor", space, true, false, false, true, space, true, true, false, "verified", "", false},
		{"ordinary member", space, true, false, false, false, space, true, true, false, "verified", "", false},
		{"direction supervisor", "", true, false, false, true, space, true, true, false, "verified", "", false},
		{"unknown reviewer space", space, false, false, true, true, space, true, true, false, "verified", "", false},
		{"blank spaces", " ", true, false, true, true, "", true, true, false, "verified", "", false},
		{"writable", space, true, false, true, true, space, true, false, false, "verified", "", false},
		{"missing evidence", space, true, false, true, true, space, true, true, false, " ", "\t", false},
		{"dispatcher missing evidence", space, true, true, true, true, space, true, true, false, "", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := CanCloseSpaceGovernedReadonlyResult(tc.reviewer, tc.inSpace, tc.origin, tc.active, tc.assigned,
				tc.source, tc.known, tc.readonly, tc.human, tc.reason, tc.note)
			if got != tc.want {
				t.Fatalf("can close = %v, want %v", got, tc.want)
			}
		})
	}
}
