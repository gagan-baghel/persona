package taskworkspace

import (
	"net/http"
	"strings"

	"github.com/nwverse/persona/server/internal/modapi"
)

const maxOrchestrationBody = 128 << 10

type hierarchySetBody struct {
	PartOf *modapi.WorkspaceTaskID `json:"part_of"`
}

func orchestrationRoutes(p modapi.WorkspaceOrchestrationPort) []workspaceRoute {
	return []workspaceRoute{
		{"GET", "/hierarchy/{task_id}", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceHierarchy, error) {
			return p.Hierarchy(r.Context(), modapi.WorkspaceTaskID(r.PathValue("task_id")))
		})},
		{"PUT", "/hierarchy/{task_id}", serveWorkspaceBody(p, maxOrchestrationBody, func(r *http.Request, in hierarchySetBody) (modapi.WorkspaceHierarchyLink, error) {
			if in.PartOf == nil || strings.TrimSpace(in.PartOf.String()) == "" {
				return modapi.WorkspaceHierarchyLink{}, modapi.ErrWorkspaceParentRequired
			}
			return p.SetParent(r.Context(), modapi.WorkspaceTaskID(r.PathValue("task_id")), *in.PartOf)
		})},
		{"DELETE", "/hierarchy/{task_id}", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceHierarchyLink, error) {
			return p.SetParent(r.Context(), modapi.WorkspaceTaskID(r.PathValue("task_id")), "")
		})},
		{"POST", "/tasks/{id}/split", serveWorkspaceBody(p, maxOrchestrationBody, func(r *http.Request, in modapi.WorkspaceSplitRequest) (modapi.WorkspaceSplitResult, error) {
			return p.SplitTask(r.Context(), modapi.WorkspaceTaskID(r.PathValue("id")), in)
		})},
		{"POST", "/tasks/{id}/merge", serveWorkspaceBody(p, maxOrchestrationBody, func(r *http.Request, in modapi.WorkspaceMergeRequest) (modapi.WorkspaceMergeResult, error) {
			return p.MergeTasks(r.Context(), modapi.WorkspaceTaskID(r.PathValue("id")), in)
		})},
		{"GET", "/write-conflicts", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceWriteConflicts, error) {
			return p.WriteConflicts(r.Context(), modapi.WorkspaceTaskID(r.URL.Query().Get("task_id")))
		})},
		{"GET", "/mergetrain", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceMergeTrain, error) {
			return p.MergeTrain(r.Context())
		})},
	}
}
