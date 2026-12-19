package taskworkspace

import (
	"context"
	"net/http"

	"github.com/nwverse/persona/server/internal/modapi"
)

const maxDecisionBatchBody = 512 << 10

func governanceRoutes(p modapi.WorkspaceGovernancePort) []workspaceRoute {
	return []workspaceRoute{
		{"GET", "/decisions/groups", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceDecisionGroups, error) {
			return p.DecisionGroups(r.Context())
		})},
		{"POST", "/decisions/batch", serveWorkspaceBody(p, maxDecisionBatchBody, func(r *http.Request, in modapi.WorkspaceDecisionBatch) (modapi.WorkspaceDecisionReceipt, error) {
			return submitDecisionBatch(r.Context(), p, in)
		})},
		{"POST", "/reorganize", serveWorkspaceBody(p, maxOrchestrationBody, func(r *http.Request, in modapi.WorkspaceReorganizeRequest) (modapi.WorkspaceReorganizeResult, error) {
			return p.Reorganize(r.Context(), in)
		})},
		{"POST", "/retitle", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceRetitleResult, error) {
			dry := r.URL.Query().Get("dry_run")
			return p.Retitle(r.Context(), dry != "" && dry != "0" && dry != "false")
		})},
		{"GET", "/tasks/{id}/trace", serveWorkspace(p, func(r *http.Request) (modapi.WorkspaceTaskTrace, error) {
			return traceTask(r.Context(), modapi.WorkspaceTaskID(r.PathValue("id")), p.TaskTimeline)
		})},
	}
}

func submitDecisionBatch(ctx context.Context, p modapi.WorkspaceGovernancePort, in modapi.WorkspaceDecisionBatch) (modapi.WorkspaceDecisionReceipt, error) {
	if err := checkDecisionBatchSize(in); err != nil {
		return modapi.WorkspaceDecisionReceipt{}, err
	}
	out := modapi.WorkspaceDecisionReceipt{Results: make([]modapi.WorkspaceDecisionResult, 0, len(in.Items))}
	for _, item := range in.Items {
		result := p.AnswerDecision(ctx, item)
		out.Results = append(out.Results, result)
		if result.OK {
			out.Succeeded++
		} else {
			out.Failed++
		}
	}
	return out, nil
}

func checkDecisionBatchSize(in modapi.WorkspaceDecisionBatch) error {
	if len(in.Items) == 0 || len(in.Items) > modapi.WorkspaceDecisionBatchLimit {
		return modapi.ErrWorkspaceDecisionBatchSize
	}
	return nil
}
