package prfacts

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestGitHubTerminalWorkspaceMergeProof(t *testing.T) {
	head, result := strings.Repeat("1", 40), strings.Repeat("2", 40)
	for _, tc := range []struct {
		name, repo, head string
		valid            bool
	}{
		{"complete", "example/web", head, true},
		{"different repository", "example/other", head, false},
		{"abbreviated source", "example/web", head[:7], false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			at := time.Now().UTC()
			get := func(_ context.Context, path string, out any) error {
				if path != "/repos/example/web/pulls/12" {
					t.Fatalf("unexpected forge read %s", path)
				}
				raw, err := json.Marshal(map[string]any{
					"number": 12, "state": "closed", "merged": true, "merged_at": at, "merge_commit_sha": result,
					"head": map[string]any{"sha": tc.head}, "base": map[string]any{"repo": map[string]any{"full_name": tc.repo}},
				})
				if err != nil {
					return err
				}
				return json.Unmarshal(raw, out)
			}
			status, _, err := ReadGitHubPRStatus(t.Context(), get, "example/web", 12, false)
			proof := status.MergeProof()
			if err != nil || status.State() != "merged" || (proof != nil) != tc.valid {
				t.Fatalf("status proof: %+v %v", proof, err)
			}
			if proof != nil && (string(proof.HeadOID) != head || string(proof.ResultOID) != result || !proof.MergedAt.Equal(at) || proof.PRURL != "https://github.com/example/web/pull/12") {
				t.Fatalf("wrong terminal facts: %+v", proof)
			}
		})
	}
}
