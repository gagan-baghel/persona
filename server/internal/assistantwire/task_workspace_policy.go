package assistantwire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/server/internal/repositorywire"
)

// Task workspace selection modes shared by the manager and its persisted plans.
const (
	WorkspaceModeBackend   = "backend"
	WorkspaceModeContainer = "container"
	WorkspaceModeNew       = "new"
	WorkspaceModeExisting  = "existing"
	WorkspaceModeNone      = "none"
	WorkspaceModeScratch   = "scratch"
	WorkspaceModeSpace     = "space"
)

// TaskWorkspace is a task-level policy, separate from its resolved checkout. The
// object variants leave room for future repository entries without changing cwd.
type TaskWorkspace struct {
	Mode          string                       `json:"mode,omitempty"`
	Existing      string                       `json:"existing,omitempty"`
	Queue         bool                         `json:"queue,omitempty"`
	Branch        string                       `json:"branch,omitempty"`
	Backend       *BackendWorkspaceSelection   `json:"backend,omitempty"`
	Container     *ContainerWorkspaceSelection `json:"container,omitempty"`
	Space         string                       `json:"space,omitempty"`
	TargetSubpath string                       `json:"target_subpath,omitempty"`
	SpaceDir      string                       `json:"space_dir,omitempty"`
}

// BackendWorkspaceSelection references a saved naming plan for the target to-do.
type BackendWorkspaceSelection struct {
	OperationID string `json:"operation_id"`
	Host        string `json:"host,omitempty"`
}

// ContainerWorkspaceSelection selects a multi-repository container backend workspace:
// saved repository IDs to plan/prepare on the target machine, an existing saved/prepared
// container operation_id on todo_id, or both to pin a stable operation_id.
type ContainerWorkspaceSelection struct {
	SelectedRepoIDs []string `json:"selected_repo_ids,omitempty"`
	OperationID     string   `json:"operation_id,omitempty"`
	Host            string   `json:"host,omitempty"`
}

func (w *TaskWorkspace) UnmarshalJSON(raw []byte) error {
	*w = TaskWorkspace{}
	if err := w.parseJSON(raw); err != nil {
		return fmt.Errorf(`invalid workspace: %w. Examples: "none", "scratch", {"new":{"branch":"task/example"}}, {"existing":"/path/to/checkout","queue":false}, {"backend":{"operation_id":"op-example"}}, or {"container":{"selected_repo_ids":["repo-example"]}}`, err)
	}
	return nil
}

func (w *TaskWorkspace) parseJSON(raw []byte) error {
	var mode string
	if json.Unmarshal(raw, &mode) == nil {
		if mode != WorkspaceModeNew && mode != WorkspaceModeNone && mode != WorkspaceModeScratch {
			return fmt.Errorf("unknown workspace mode %q", mode)
		}
		w.Mode = mode
		return nil
	}
	var in struct {
		Mode          string                       `json:"mode"`
		Space         string                       `json:"space"`
		TargetSubpath string                       `json:"target_subpath"`
		Backend       *BackendWorkspaceSelection   `json:"backend"`
		Container     *ContainerWorkspaceSelection `json:"container"`
		Existing      string                       `json:"existing"`
		Queue         bool                         `json:"queue"`
		None          json.RawMessage              `json:"none"`
		Scratch       json.RawMessage              `json:"scratch"`
		New           *struct {
			Branch string `json:"branch"`
		} `json:"new"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return err
	}
	if in.Mode == WorkspaceModeSpace {
		if strings.TrimSpace(in.Space) == "" {
			return errors.New("workspace.space requires the caller's space")
		}
		w.Mode, w.Space, w.TargetSubpath = WorkspaceModeSpace, strings.TrimSpace(in.Space), strings.TrimSpace(in.TargetSubpath)
		return nil
	}
	if in.Mode != "" {
		return fmt.Errorf("unknown workspace mode %q", in.Mode)
	}
	if in.None != nil || in.Scratch != nil {
		mode := WorkspaceModeNone
		if in.None == nil {
			mode = WorkspaceModeScratch
		}
		// Check field presence, including duplicate keys and explicit false or null values.
		fields := json.NewDecoder(bytes.NewReader(raw))
		_, _ = fields.Token() // opening brace
		_, _ = fields.Token() // first key
		var enabled bool
		if err := fields.Decode(&enabled); err != nil || !enabled || fields.More() {
			return fmt.Errorf("workspace.%s shorthand must be true and the only field", mode)
		}
		w.Mode = mode
		return nil
	}
	in.Existing = strings.TrimSpace(in.Existing)
	if in.Backend != nil {
		if in.Container != nil || in.New != nil || in.Existing != "" || in.Queue || !validOperationID(in.Backend.OperationID) {
			return fmt.Errorf("workspace.backend requires a single saved operation_id")
		}
		w.Mode, w.Backend = WorkspaceModeBackend, in.Backend
		return nil
	}
	if in.Container != nil {
		if in.New != nil || in.Existing != "" || in.Queue {
			return errors.New("workspace must select exactly one mode")
		}
		sel := &ContainerWorkspaceSelection{
			OperationID: strings.TrimSpace(in.Container.OperationID),
			Host:        strings.TrimSpace(in.Container.Host),
		}
		if sel.OperationID != "" && !validOperationID(sel.OperationID) {
			return fmt.Errorf("workspace.container.operation_id is invalid")
		}
		if len(in.Container.SelectedRepoIDs) > repositorywire.MaxTaskRepositories {
			return fmt.Errorf("workspace.container.selected_repo_ids exceeds maximum of %d repositories", repositorywire.MaxTaskRepositories)
		}
		if len(in.Container.SelectedRepoIDs) > 0 {
			seen := make(map[string]bool, len(in.Container.SelectedRepoIDs))
			sel.SelectedRepoIDs = make([]string, 0, len(in.Container.SelectedRepoIDs))
			for _, id := range in.Container.SelectedRepoIDs {
				id = strings.TrimSpace(id)
				if id == "" || len(id) > 80 {
					return fmt.Errorf("workspace.container.selected_repo_ids contains an invalid repository id")
				}
				if seen[id] {
					return fmt.Errorf("workspace.container.selected_repo_ids contains duplicate repository id %q", id)
				}
				seen[id] = true
				sel.SelectedRepoIDs = append(sel.SelectedRepoIDs, id)
			}
		}
		if len(sel.SelectedRepoIDs) == 0 && sel.OperationID == "" {
			return fmt.Errorf("workspace.container requires selected_repo_ids or operation_id")
		}
		w.Mode, w.Container = WorkspaceModeContainer, sel
		return nil
	}
	if in.Existing != "" && in.New == nil {
		w.Mode, w.Existing, w.Queue = WorkspaceModeExisting, in.Existing, in.Queue
		return nil
	}
	if in.New != nil && in.Existing == "" && !in.Queue {
		w.Mode, w.Branch = WorkspaceModeNew, strings.TrimSpace(in.New.Branch)
		return nil
	}
	return errors.New("workspace must select exactly one mode")
}

func (w TaskWorkspace) MarshalJSON() ([]byte, error) {
	switch w.Mode {
	case WorkspaceModeBackend:
		return json.Marshal(map[string]any{"backend": w.Backend})
	case WorkspaceModeContainer:
		return json.Marshal(map[string]any{"container": w.Container})
	case WorkspaceModeExisting:
		if w.Queue {
			return json.Marshal(map[string]any{"existing": w.Existing, "queue": true})
		}
		return json.Marshal(map[string]string{"existing": w.Existing})
	case WorkspaceModeNew:
		if w.Branch != "" {
			return json.Marshal(map[string]any{"new": map[string]string{"branch": w.Branch}})
		}
	case WorkspaceModeSpace:
		return json.Marshal(map[string]string{"mode": WorkspaceModeSpace, "space": w.Space, "target_subpath": w.TargetSubpath})
	}
	return json.Marshal(w.Mode)
}

func validOperationID(id string) bool {
	return len(id) > 0 && len(id) <= 100 && repositorywire.ValidateAlias(id) == nil
}
