package assistantwire_test

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

func TestTaskWorkspaceContainerJSONValidation(t *testing.T) {
	validCases := []struct {
		name string
		raw  string
		mode string
	}{
		{"selected repos", `{"container":{"selected_repo_ids":["repo_web","repo_api"]}}`, assistantwire.WorkspaceModeContainer},
		{"existing operation", `{"container":{"operation_id":"op_existing","host":"herdr"}}`, assistantwire.WorkspaceModeContainer},
		{"repos plus operation", `{"container":{"selected_repo_ids":["repo_web"],"operation_id":"op_pin","host":"orca"}}`, assistantwire.WorkspaceModeContainer},
		{"legacy new", `"new"`, assistantwire.WorkspaceModeNew},
		{"legacy none", `"none"`, assistantwire.WorkspaceModeNone},
		{"legacy existing", `{"existing":"/code/app"}`, assistantwire.WorkspaceModeExisting},
		{"legacy new branch", `{"new":{"branch":"task/demo"}}`, assistantwire.WorkspaceModeNew},
		{"legacy backend", `{"backend":{"operation_id":"op_saved","host":"herdr"}}`, assistantwire.WorkspaceModeBackend},
	}
	for _, tc := range validCases {
		t.Run("valid/"+tc.name, func(t *testing.T) {
			var w assistantwire.TaskWorkspace
			if err := json.Unmarshal([]byte(tc.raw), &w); err != nil {
				t.Fatalf("unmarshal %s: %v", tc.raw, err)
			}
			if w.Mode != tc.mode {
				t.Fatalf("mode = %q, want %q", w.Mode, tc.mode)
			}
			encoded, err := json.Marshal(w)
			if err != nil {
				t.Fatalf("marshal %+v: %v", w, err)
			}
			var roundTrip assistantwire.TaskWorkspace
			if err := json.Unmarshal(encoded, &roundTrip); err != nil {
				t.Fatalf("round-trip %s: %v", encoded, err)
			}
			if roundTrip.Mode != tc.mode {
				t.Fatalf("round-trip mode = %q, want %q", roundTrip.Mode, tc.mode)
			}
		})
	}

	invalidCases := []struct {
		name string
		raw  string
	}{
		{"empty container", `{"container":{}}`},
		{"empty selected list", `{"container":{"selected_repo_ids":[]}}`},
		{"blank repo id", `{"container":{"selected_repo_ids":["repo_web","  "]}}`},
		{"duplicate repo id", `{"container":{"selected_repo_ids":["repo_web","repo_web"]}}`},
		{"invalid operation id", `{"container":{"operation_id":"bad/op"}}`},
		{"mixed with backend", `{"container":{"selected_repo_ids":["repo_web"]},"backend":{"operation_id":"op_1"}}`},
		{"mixed with existing", `{"container":{"selected_repo_ids":["repo_web"]},"existing":"/code/app"}`},
		{"mixed with new", `{"container":{"selected_repo_ids":["repo_web"]},"new":{"branch":"b"}}`},
		{"unknown field inside container", `{"container":{"selected_repo_ids":["repo_web"],"bogus":true}}`},
		{"too many repos", func() string {
			ids := make([]string, repository.MaxTaskRepositories+1)
			for i := range ids {
				ids[i] = fmt.Sprintf("repo_%d", i)
			}
			b, _ := json.Marshal(map[string]any{"container": map[string]any{"selected_repo_ids": ids}})
			return string(b)
		}()},
	}
	for _, tc := range invalidCases {
		t.Run("invalid/"+tc.name, func(t *testing.T) {
			var w assistantwire.TaskWorkspace
			if err := json.Unmarshal([]byte(tc.raw), &w); err == nil {
				t.Fatalf("expected error for %s, got %+v", tc.raw, w)
			}
		})
	}
}
