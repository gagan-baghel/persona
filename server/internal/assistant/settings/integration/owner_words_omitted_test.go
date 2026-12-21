//go:build persona_without_task_workspace || persona_core_only

package integration_test

import "testing"

func TestOwnerWordsWorkspaceOmitted(t *testing.T) {
	if len(workspaceModules()) != 0 {
		t.Fatal("the trimmed build still links Task Workspace")
	}
}
