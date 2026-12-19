package assistantwire

// MethodViewMaterialize is the node method the manager calls to write a managed rulebook's rendered view into a file
// on that computer. The request names a target only by its slug: which files the slug writes is the node's own
// configuration (view-targets.json in its data folder), never the manager's, so no path ever crosses the wire.
const MethodViewMaterialize = "assistant.view_materialize"

// Error codes a node answers assistant.view_materialize with.
const (
	CodeViewTargetNotAllowed = "target_not_allowed" // the slug is not in the node's view_targets
	CodeViewBadDigest        = "bad_digest"         // active_sha256 does not match active_markdown
	CodeViewUnsafePath       = "unsafe_path"        // a target file is a symbolic link, or its folder cannot be opened
)

// ViewMaterializeRequest is one rendered view to write. ActiveSHA256 is the lowercase hex SHA-256 of ActiveMarkdown's
// bytes. HistoryMarkdown, when set, replaces the managed region of the target's history file.
type ViewMaterializeRequest struct {
	TargetSlug      string `json:"target_slug"`
	Rev             int64  `json:"rev"`
	ActiveMarkdown  string `json:"active_markdown"`
	ActiveSHA256    string `json:"active_sha256"`
	HistoryMarkdown string `json:"history_markdown,omitempty"`
	Reason          string `json:"reason,omitempty"`
}

// ViewGitFailure says which git step left a written view uncommitted. Git's own words go beside it (GitErrorMessage);
// an older node may still send those words here, so a reader checks Valid.
type ViewGitFailure string

const (
	// ViewGitStageFailed: git add of the written files failed.
	ViewGitStageFailed ViewGitFailure = "stage_failed"
	// ViewGitCommitFailed: git commit of the staged files failed.
	ViewGitCommitFailed ViewGitFailure = "commit_failed"
	// ViewGitHeadUnread: the commit was made, but its id could not be read back.
	ViewGitHeadUnread ViewGitFailure = "head_unread"
)

// Valid reports whether f is one of the three failures.
func (f ViewGitFailure) Valid() bool {
	return f == ViewGitStageFailed || f == ViewGitCommitFailed || f == ViewGitHeadUnread
}

// ViewMaterializeResponse says what the node did. Paths in it are file names relative to the target's folder.
type ViewMaterializeResponse struct {
	TargetSlug            string         `json:"target_slug"`
	Rev                   int64          `json:"rev"`
	ActiveWritten         bool           `json:"active_written"`
	HistoryWritten        bool           `json:"history_written"`
	ManualEditOverwritten bool           `json:"manual_edit_overwritten,omitempty"`
	BackupPath            string         `json:"backup_path,omitempty"`
	GitCommitted          bool           `json:"git_committed,omitempty"`
	GitCommit             string         `json:"git_commit,omitempty"`
	GitError              ViewGitFailure `json:"git_error,omitempty"`
	// GitErrorMessage is git's own words for GitError, for a person reading the log.
	GitErrorMessage string `json:"git_error_message,omitempty"`
}
