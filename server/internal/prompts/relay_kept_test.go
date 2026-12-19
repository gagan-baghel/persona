package prompts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRelayKeptGoldens(t *testing.T) {
	items := []RelayKeptItem{
		{Why: "unread", To: "conv-lead", ToTitle: "Platform lead", FromTitle: "Patrol", At: "12-03 09:15", LookBy: "12-04 09:15",
			Excerpt: "component X is behind upstream"},
		{Why: "wake_refused", To: "conv-b", ToTitle: "Release", At: "12-03 10:00", LookBy: "12-04 10:00", Reason: "hop cap",
			Excerpt: "please rebase"},
		{Why: "expired", To: "conv-c", ToTitle: "Docs", At: "11-26 08:00"},
		{Why: "overflow", To: "conv-d", ToTitle: "Infra", At: "12-01 07:30", Excerpt: "fyi"},
	}
	for _, tc := range []struct {
		name, lang string
	}{
		{"zh-Hans", ""},
		{"en", "English"},
		{"ja", "日本語"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderRelayKept(RelayKept{Language: tc.lang, Items: items})
			path := filepath.Join("testdata", "relay_kept."+tc.name+".golden")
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
