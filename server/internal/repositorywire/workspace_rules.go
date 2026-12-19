package repositorywire

// WorkspaceRules is the saved naming configuration for independent task workspaces.
type WorkspaceRules struct {
	BaseDirectory         string `json:"base_directory,omitempty"`
	TaskDirectoryTemplate string `json:"task_directory_template,omitempty"`
	BranchTemplate        string `json:"branch_template,omitempty"`
}
