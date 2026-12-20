package httpauth

import (
	"net/http"
	"testing"
)

func TestNoteHubAuthStatus(t *testing.T) {
	for _, tc := range []struct {
		name            string
		status          int
		securityFailure bool
		initial         string
		want            string
	}{
		{name: "hub refusal", status: http.StatusUnauthorized, securityFailure: true, want: HubAuthRejected},
		{name: "forged non-auth 401 removed", status: http.StatusUnauthorized, initial: HubAuthRejected, want: ""},
		{name: "token store outage unmarked", status: http.StatusServiceUnavailable, securityFailure: true, initial: HubAuthRejected, want: ""},
		{name: "success unmarked", status: http.StatusOK, initial: HubAuthRejected, want: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := make(http.Header)
			if tc.initial != "" {
				h.Set(HeaderHubAuth, tc.initial)
			}
			NoteHubAuthStatus(h, tc.status, tc.securityFailure)
			if got := h.Get(HeaderHubAuth); got != tc.want {
				t.Fatalf("%s = %q, want %q", HeaderHubAuth, got, tc.want)
			}
		})
	}
}
