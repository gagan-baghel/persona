package proto

// MethodWorktreeReadTracked reads explicitly named git-tracked text files from a worktree with strict safety bounds.
const MethodWorktreeReadTracked = "worktree.read_tracked"

// MethodGitStatus queries git status or repository identity on a node.
const MethodGitStatus = "git.status"

// GitIdentityParams asks git.status to return only RepositoryIdentity without scanning files or history.
type GitIdentityParams struct {
	Cwd          string `json:"cwd"`
	IdentityOnly bool   `json:"identity_only"`
}

// WorktreeReadTrackedParams requests bounded reads of tracked files in a git worktree.
type WorktreeReadTrackedParams struct {
	Cwd           string   `json:"cwd"`
	Paths         []string `json:"paths"`
	MaxFileBytes  int      `json:"max_file_bytes,omitempty"`
	MaxTotalBytes int      `json:"max_total_bytes,omitempty"`
}

// WorktreeTrackedFile is one git-tracked regular text file read from the worktree.
type WorktreeTrackedFile struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	SHA256    string `json:"sha256"`
	BytesRead int    `json:"bytes_read"`
	Truncated bool   `json:"truncated,omitempty"`
}

// WorktreeReadTrackedResult returns the verified repository identity and bounded file payloads.
type WorktreeReadTrackedResult struct {
	Root   string                `json:"root"`
	Origin string                `json:"origin,omitempty"`
	Files  []WorktreeTrackedFile `json:"files"`
}
