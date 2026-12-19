package prompts

// CheckpointForkHandoff is the compact handoff a candidate session forked from a checkpoint starts with: its source
// conversation and turn, the managed worktree and branch that materialize the snapshot, and the optional instruction.
type CheckpointForkHandoff struct {
	SourceTitle     string
	SourceSessionID string
	Turn            int64
	Hash            string
	WorktreePath    string
	Branch          string
	Root            string
	Role            string
	Prompt          string
}

func RenderCheckpointForkHandoff(p CheckpointForkHandoff) string {
	return render("assistant/checkpoint_fork_handoff", p)
}
