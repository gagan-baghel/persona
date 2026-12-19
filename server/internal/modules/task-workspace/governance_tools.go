package taskworkspace

import (
	"context"
	"encoding/json"

	"github.com/nwverse/persona/server/internal/modapi"
)

type workspaceRetitleArgs struct {
	DryRun bool `json:"dry_run"`
}

func governanceTools(p modapi.WorkspaceGovernancePort, prompts modapi.PromptPort) []modapi.MCPTool {
	return []modapi.MCPTool{
		workspaceTool(prompts, "workspace_decision_groups", func(ctx context.Context, _ modapi.ToolCall, _ string, _ struct{}) (modapi.ToolResult, error) {
			return toolWorkspaceResult(p.DecisionGroups(ctx))
		}),
		workspaceTool(prompts, "workspace_decisions_batch", func(ctx context.Context, call modapi.ToolCall, tool string, in modapi.WorkspaceDecisionBatch) (modapi.ToolResult, error) {
			if err := checkDecisionBatchSize(in); err != nil {
				return modapi.ToolResult{}, err
			}
			if err := confirmGovernanceWrite(ctx, p, call, tool, in); err != nil {
				return modapi.ToolResult{}, err
			}
			return toolWorkspaceResult(submitDecisionBatch(ctx, p, in))
		}),
		workspaceTool(prompts, "workspace_reorganize", func(ctx context.Context, call modapi.ToolCall, tool string, in modapi.WorkspaceReorganizeRequest) (modapi.ToolResult, error) {
			if err := confirmGovernanceWrite(ctx, p, call, tool, in); err != nil {
				return modapi.ToolResult{}, err
			}
			return toolWorkspaceResult(p.Reorganize(ctx, in))
		}),
		workspaceTool(prompts, "workspace_retitle", func(ctx context.Context, call modapi.ToolCall, tool string, in workspaceRetitleArgs) (modapi.ToolResult, error) {
			if !in.DryRun {
				if err := confirmGovernanceWrite(ctx, p, call, tool, in); err != nil {
					return modapi.ToolResult{}, err
				}
			}
			return toolWorkspaceResult(p.Retitle(ctx, in.DryRun))
		}),
		workspaceTool(prompts, "workspace_task_trace", func(ctx context.Context, _ modapi.ToolCall, _ string, in workspaceTaskArgs) (modapi.ToolResult, error) {
			return toolWorkspaceResult(traceTask(ctx, in.TaskID, p.TaskTimeline))
		}),
	}
}

func confirmGovernanceWrite[A any](ctx context.Context, p modapi.WorkspaceGovernancePort, call modapi.ToolCall, tool string, in A) error {
	// The owner sees the decoded request that will run, even if the incoming JSON repeats a key.
	raw, err := json.Marshal(in)
	if err != nil {
		return err
	}
	call.Args = modapi.ToolArgs(raw)
	return p.ConfirmWrite(ctx, call, tool)
}
