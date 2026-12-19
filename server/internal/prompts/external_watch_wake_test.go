package prompts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestExternalWatchWakeGoldens(t *testing.T) {
	for _, tc := range []struct {
		name, lang string
	}{
		{"zh-Hans", ""},
		{"en", "English"},
		{"ja", "日本語"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderExternalWatchWake(ExternalWatchWake{
				Language:    tc.lang,
				Event:       "evt-1",
				WatchTitle:  "Alice email",
				Instruction: "Summarize key dates.",
				Source:      "Mail · work",
				Sender:      "alice@example.com",
				Title:       "Flight itinerary",
				Summary:     "Departing Friday at 10:00",
				URL:         "https://mail.example.com/threads/1",
			})
			path := filepath.Join("testdata", "external_watch_wake."+tc.name+".golden")
			if os.Getenv("UPDATE_GOLDEN") == "1" {
				if err := os.WriteFile(path, []byte(got), 0600); err != nil {
					t.Fatal(err)
				}
			}
			want, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			if got != string(want) {
				t.Fatalf("%s mismatch:\ngot:\n%s\nwant:\n%s", path, got, want)
			}
		})
	}
}
