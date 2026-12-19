package taskapp

import (
	"testing"
)

func TestValidateHandoffRouteInput(t *testing.T) {
	cases := []struct {
		name       string
		hasSession bool
		mid, sid   string
		kind, text string
		hasImages  bool
		wantErr    string
	}{
		{"text only", false, "", "", "", "check", false, ""},
		{"image only", false, "", "", "", "   ", true, ""},
		{"text and images", false, "", "", "", "check", true, ""},
		{"empty text no images", false, "", "", "", "   ", false, "text is required"},
		{"record agent ok", true, "m1", "s1", "agent", "", false, ""},
		{"record conversation ok", true, "m1", "s1", "conversation", "", false, ""},
		{"record missing session ref", true, "m1", " ", "agent", "", false, "session requires machine_id and session_id"},
		{"record bad kind", true, "m1", "s1", "main", "", false, "kind must be agent or conversation"},
		{"record rejects text", true, "m1", "s1", "agent", "hi", false, "text must be empty when session is set"},
		{"record rejects images", true, "m1", "s1", "conversation", "", true, "images must be empty when session is set"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := ValidateHandoffRouteInput(tc.hasSession, tc.mid, tc.sid, tc.kind, tc.text, tc.hasImages)
			if tc.wantErr == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil || err.Error() != tc.wantErr {
				t.Fatalf("err = %v, want %q", err, tc.wantErr)
			}
		})
	}
}
