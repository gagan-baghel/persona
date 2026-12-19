package prompts

import (
	"os"
	"strings"
	"testing"
)

func TestTimelineImportanceGoldens(t *testing.T) {
	for _, tc := range []struct {
		name   string
		batch  bool
		golden string
	}{
		{name: "single", batch: false, golden: "timeline_importance.single.golden"},
		{name: "batch", batch: true, golden: "timeline_importance.batch.golden"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw, err := os.ReadFile("testdata/" + tc.golden)
			if err != nil {
				t.Fatal(err)
			}
			got := RenderTimelineImportance(TimelineImportance{Batch: tc.batch})
			if want := strings.TrimSuffix(string(raw), "\n"); got != want {
				t.Fatalf("prompt differs from golden %s:\n%s\nwant:\n%s", tc.golden, got, want)
			}
			if !strings.Contains(got, "untrusted data") {
				t.Fatal("classifier prompt must mark transcript input as untrusted data")
			}
			if strings.Contains(got, "<persona-context>") {
				t.Fatal("classifier prompt must not inject conversation context")
			}
		})
	}
}
