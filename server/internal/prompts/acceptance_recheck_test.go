package prompts

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAcceptanceRecheckGoldens(t *testing.T) {
	for _, lang := range []string{"en", "zh-Hans", "ja"} {
		t.Run(lang, func(t *testing.T) {
			got := RenderAcceptanceRecheck(AcceptanceRecheck{Language: lang, TodoID: "todo-example", Key: "delivery-version-2", Reason: "links"})
			path := filepath.Join("testdata", "acceptance_recheck."+lang+".golden")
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
				t.Fatalf("%s differs from golden", lang)
			}
			for _, required := range []string{"todo-example", `delivery_review_key="delivery-version-2"`, "user_check=true", "links"} {
				if !strings.Contains(got, required) {
					t.Fatalf("missing %q", required)
				}
			}
		})
	}
}
