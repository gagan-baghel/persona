package outboundcompose

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestModeClosedEnumJSONRoundTrip(t *testing.T) {
	// Closed enum JSON round-trip and invalid rejection.
	for _, m := range AllModes() {
		raw, err := json.Marshal(m)
		if err != nil {
			t.Fatalf("marshal mode %s: %v", m, err)
		}
		var back Mode
		if err := json.Unmarshal(raw, &back); err != nil || back != m {
			t.Fatalf("unmarshal mode %s: back=%v err=%v", m, back, err)
		}
	}
	var badMode Mode
	if err := json.Unmarshal([]byte(`"advisory"`), &badMode); err == nil {
		t.Fatal("expected unknown Mode to fail unmarshal")
	}
}

func TestSanitizeModelID(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"gpt-5.4-mini", "gpt-5.4-mini"},
		{"claude-haiku-4-5", "claude-haiku-4-5"},
		{"providers/model:v2", "providers/model:v2"},
		{"https://api.example.com/v1/models", ""},
		{"sk-secret-key-1234", ""},
		{"model?api_key=abc", ""},
		{"model with spaces", ""},
		{"user@internal.host/model", ""},
		{"AIzaSySecretKeyToken", ""},
		{"AKIAIOSFODNN7EXAMPLE", ""},
		{"ghp_secretToken12345", ""},
		{"a/b/c/model", ""},
	}
	for _, tc := range cases {
		if got := SanitizeModelID(tc.in); got != tc.want {
			t.Errorf("SanitizeModelID(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestHashAnonymous16IsStableAndDoesNotLeakRaw(t *testing.T) {
	raw := "acct-sensitive-identifier-4455"
	h1 := HashAnonymous16(raw)
	h2 := HashAnonymous16(raw)
	if h1 == "" || h1 != h2 {
		t.Fatalf("hash must be non-empty and stable: %q %q", h1, h2)
	}
	if len(h1) != anonHashHexLen {
		t.Fatalf("hash length = %d, want %d", len(h1), anonHashHexLen)
	}
	if strings.Contains(h1, raw) || strings.ContainsAny(h1, " \t") {
		t.Fatalf("hash %q must not contain raw identifier", h1)
	}
	if HashAnonymous16(raw) == HashAnonymous16(raw+"-other") {
		t.Fatal("different inputs must hash differently")
	}
	if HashAnonymous16("") != "" {
		t.Fatal("empty input must hash to empty")
	}
}

func TestFormatRecordedAtIsUTCISO(t *testing.T) {
	got := formatRecordedAt(time.Date(2026, 12, 18, 9, 30, 0, 0, time.FixedZone("x", 3600)))
	if want := "2026-12-18T08:30:00Z"; got != want {
		t.Fatalf("formatRecordedAt = %q, want %q", got, want)
	}
}
