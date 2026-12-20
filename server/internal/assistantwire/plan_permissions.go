package assistantwire

// TaskPermissionPreview is the server's proposed start, before any task, worktree
// or session is created. A non-empty Reason means this item cannot launch as requested.
type TaskPermissionPreview struct {
	Requested    string   `json:"requested"`
	Effective    string   `json:"effective"`
	Source       string   `json:"source"`
	Reason       string   `json:"reason,omitempty"`
	Revision     string   `json:"revision"`
	AllowedModes []string `json:"allowed_modes"`
	Machine      string   `json:"machine"`
	RoleHandle   string   `json:"role_id,omitempty"`
	RoleLabel    string   `json:"role,omitempty"`
	Workspace    string   `json:"workspace"`
	Launcher     string   `json:"launcher"`
	Host         string   `json:"host,omitempty"`
	Agent        string   `json:"agent"`
	Model        string   `json:"model,omitempty"`
}

// PlanPermissionReview holds the per-task permission previews for a plan start or partial resume.
// Previously admitted and deliberately skipped rows carry an empty preview at their stable index.
type PlanPermissionReview struct {
	Permissions  []TaskPermissionPreview `json:"permissions"`
	ReadyCount   int                     `json:"ready_count"`
	BlockedCount int                     `json:"blocked_count"`
}
