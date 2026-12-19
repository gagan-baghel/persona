package prompts

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDeploymentFailureGoldens(t *testing.T) {
	for _, tc := range []struct{ name, lang string }{{"en", "English"}, {"zh-Hans", ""}, {"ja", "日本語"}} {
		t.Run(tc.name, func(t *testing.T) {
			got := RenderDeploymentFailure(DeploymentFailure{Language: tc.lang, TodoID: "todo_deploy", Batch: "batch-1", Stage: "verify", Log: "/tmp/deploy.log", Summary: "Checks exited 1", PRs: []string{"https://github.com/example/app/pull/42"}})
			path := filepath.Join("testdata", "deployment_failure."+tc.name+".golden")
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
				t.Fatalf("golden differs: %s", path)
			}
		})
	}
}
