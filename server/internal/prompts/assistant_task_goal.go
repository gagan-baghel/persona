package prompts

import "strings"

// RenderTaskGoal is a task's done_when as a single checkable goal for Claude Code and Codex.
func RenderTaskGoal(criteria []string) string {
	return RenderTaskGoalWithFeedback(criteria, "")
}

// RenderTaskGoalWithFeedback carries the current review into the goal set after a replacement's first message.
func RenderTaskGoalWithFeedback(criteria []string, feedback string) string {
	return strings.TrimSpace(render("assistant/task_goal", struct {
		Criteria []string
		Feedback string
	}{criteria, strings.Join(strings.Fields(feedback), " ")}))
}
