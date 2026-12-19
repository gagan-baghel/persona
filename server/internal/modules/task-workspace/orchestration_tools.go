package taskworkspace

import (
	"context"

	"github.com/nwverse/persona/server/internal/modapi"
)

type workspaceTaskArgs struct {
	TaskID modapi.WorkspaceTaskID `json:"task_id"`
}

type hierarchySetArgs struct {
	workspaceTaskArgs
	hierarchySetBody
}

type splitArgs struct {
	ID modapi.WorkspaceTaskID `json:"id"`
	modapi.WorkspaceSplitRequest
}

type mergeArgs struct {
	TargetID modapi.WorkspaceTaskID `json:"target_id"`
	modapi.WorkspaceMergeRequest
}

func orchestrationTools(p modapi.WorkspaceOrchestrationPort, prompts modapi.PromptPort) []modapi.MCPTool {
	return []modapi.MCPTool{
		workspaceTool(prompts, "workspace_hierarchy_get", func(ctx context.Context, _ modapi.ToolCall, _ string, in workspaceTaskArgs) (modapi.ToolResult, error) {
			return toolWorkspaceResult(p.Hierarchy(ctx, in.TaskID))
		}),
		workspaceTool(prompts, "workspace_hierarchy_set", func(ctx context.Context, _ modapi.ToolCall, _ string, in hierarchySetArgs) (modapi.ToolResult, error) {
			if in.PartOf == nil {
				return modapi.ToolResult{}, modapi.ErrWorkspaceParentRequired
			}
			return toolWorkspaceResult(p.SetParent(ctx, in.TaskID, *in.PartOf))
		}),
		workspaceTool(prompts, "workspace_split", func(ctx context.Context, _ modapi.ToolCall, _ string, in splitArgs) (modapi.ToolResult, error) {
			return toolWorkspaceResult(p.SplitTask(ctx, in.ID, in.WorkspaceSplitRequest))
		}),
		workspaceTool(prompts, "workspace_merge", func(ctx context.Context, _ modapi.ToolCall, _ string, in mergeArgs) (modapi.ToolResult, error) {
			return toolWorkspaceResult(p.MergeTasks(ctx, in.TargetID, in.WorkspaceMergeRequest))
		}),
		workspaceTool(prompts, "workspace_write_conflicts", func(ctx context.Context, _ modapi.ToolCall, _ string, in workspaceTaskArgs) (modapi.ToolResult, error) {
			return toolWorkspaceResult(p.WriteConflicts(ctx, in.TaskID))
		}),
		workspaceTool(prompts, "workspace_merge_train", func(ctx context.Context, _ modapi.ToolCall, _ string, _ struct{}) (modapi.ToolResult, error) {
			return toolWorkspaceResult(p.MergeTrain(ctx))
		}),
	}
}
