//go:build !assistant_shard || assistant_fleet

package assistant

import (
	"net/http"
	"testing"
)

// Both Labs trials save with compare-and-set, default off, and roll back without touching stored data.
func TestCollaborationAndCheckpointLabsSettingsLifecycle(t *testing.T) {
	s := newServiceOn(t, newFakeHub().withMachine(), &memStore{})
	s.id = "example-manager"

	w, view := permissionSettingsRequest(t, s, http.MethodGet, "/api/v1/assistant", s.id, "full", "")
	if w.Code != http.StatusOK || view.CollaborationRoles || view.WorkspaceCheckpointRewind {
		t.Fatalf("defaults: code=%d collaboration=%t checkpoints=%t", w.Code, view.CollaborationRoles, view.WorkspaceCheckpointRewind)
	}
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "read",
		`{"collaboration_roles":true,"workspace_checkpoint_rewind":true}`); w.Code != http.StatusForbidden {
		t.Fatalf("read-only: %d", w.Code)
	}
	// A stale expectation changes neither switch.
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full",
		`{"collaboration_roles":true,"expected_collaboration_roles":true}`); w.Code != http.StatusConflict {
		t.Fatalf("stale collaboration_roles: %d %s", w.Code, w.Body.String())
	}
	if w, _ := permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full",
		`{"workspace_checkpoint_rewind":true,"expected_workspace_checkpoint_rewind":true}`); w.Code != http.StatusConflict {
		t.Fatalf("stale workspace_checkpoint_rewind: %d %s", w.Code, w.Body.String())
	}

	w, view = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full",
		`{"collaboration_roles":true,"expected_collaboration_roles":false,"workspace_checkpoint_rewind":true,"expected_workspace_checkpoint_rewind":false}`)
	if w.Code != http.StatusOK || !view.CollaborationRoles || !view.WorkspaceCheckpointRewind {
		t.Fatalf("enable: %d collaboration=%t checkpoints=%t %s", w.Code, view.CollaborationRoles, view.WorkspaceCheckpointRewind, w.Body.String())
	}

	w, view = permissionSettingsRequest(t, s, http.MethodPut, "/api/v1/assistant", s.id, "full",
		`{"collaboration_roles":false,"expected_collaboration_roles":true,"workspace_checkpoint_rewind":false,"expected_workspace_checkpoint_rewind":true}`)
	if w.Code != http.StatusOK || view.CollaborationRoles || view.WorkspaceCheckpointRewind {
		t.Fatalf("disable: %d collaboration=%t checkpoints=%t %s", w.Code, view.CollaborationRoles, view.WorkspaceCheckpointRewind, w.Body.String())
	}
}
