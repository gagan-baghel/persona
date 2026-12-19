package repositorywire

import (
	"encoding/hex"
	"time"

	"github.com/nwverse/persona/server/internal/wireids"
)

const MethodReclaimSharedStore = "machine.storage.reclaim-shared-store"

type StorageResourceKind string

const (
	StorageManagedWorktree StorageResourceKind = "managed_worktree"
	StorageEmptyWorkspace  StorageResourceKind = "empty_workspace"
	StoragePrivateStore    StorageResourceKind = "private_store"
	StorageSharedStore     StorageResourceKind = "shared_store"
	StorageRepoMirror      StorageResourceKind = "repo_mirror"
	StorageUnknownWorktree StorageResourceKind = "unknown_worktree"
)

type StorageResourceID string
type WorkspaceOperationID string

type StorageTaskStatus string

const (
	StorageTaskOpen   StorageTaskStatus = "open"
	StorageTaskClosed StorageTaskStatus = "closed"
)

func (s StorageTaskStatus) Valid() bool { return s == StorageTaskOpen || s == StorageTaskClosed }

// StoragePresence is omitted in reports when the Node could not observe it.
type StoragePresence string

const (
	StoragePresent StoragePresence = "present"
	StorageAbsent  StoragePresence = "absent"
)

func (s StoragePresence) Valid() bool { return s == StoragePresent || s == StorageAbsent }

func StoragePresenceOf(present bool) StoragePresence {
	if present {
		return StoragePresent
	}
	return StorageAbsent
}

func (id StorageResourceID) Valid() bool {
	_, err := hex.DecodeString(string(id))
	return len(id) == 64 && err == nil
}

// StorageTarget is the frozen Node identity. The receiving owner resolves
// its own path and compares this tuple while it holds the resource locks.
type StorageTarget struct {
	ResourceID       StorageResourceID   `json:"resource_id"`
	Kind             StorageResourceKind `json:"resource_kind"`
	RepoID           RepositoryID        `json:"repo_id,omitempty"`
	PhysicalIdentity string              `json:"physical_identity,omitempty"`
	ExpectedVersion  string              `json:"expected_version,omitempty"`
	ExpectedHead     CommitOID           `json:"expected_head,omitempty"`
}

type StorageResource struct {
	StorageTarget
	OperationID        WorkspaceOperationID     `json:"operation_id,omitempty"`
	WorkspacePath      string                   `json:"workspace_path,omitempty"`
	TaskID             wireids.TodoID           `json:"task_id,omitempty"`
	TaskTitle          string                   `json:"task_title,omitempty"`
	TaskStatus         StorageTaskStatus        `json:"task_status,omitempty"`
	TaskClosedAt       time.Time                `json:"task_closed_at,omitzero"`
	Path               string                   `json:"path,omitempty"`
	ObjectStoreID      StorageResourceID        `json:"object_store_id,omitempty"`
	EstimatedBytes     int64                    `json:"estimated_bytes"`
	SizePartial        bool                     `json:"size_partial,omitempty"`
	CanReclaim         bool                     `json:"can_reclaim"`
	SkipReason         string                   `json:"skip_reason,omitempty"`
	PreviewToken       string                   `json:"preview_token,omitempty"`
	ActiveWorktrees    *int                     `json:"active_worktrees,omitempty"`
	RetainedRefs       StoragePresence          `json:"retained_refs,omitempty"`
	RetainedObjects    StoragePresence          `json:"retained_objects,omitempty"`
	MirrorPresence     StoragePresence          `json:"mirror_presence,omitempty"`
	MirrorDefaultRef   string                   `json:"mirror_default_ref,omitempty"`
	MirrorLastSyncedAt time.Time                `json:"mirror_last_synced_at,omitzero"`
	MirrorConfig       *RepoMirrorRecord        `json:"mirror_config,omitempty"`
	MirrorAction       RepoMirrorRemovalOutcome `json:"mirror_action,omitempty"`
}

// StorageRemoval reports one selected resource. FreedBytes is the observed
// increase in free space on its filesystem, or nil if it could not be measured.
type StorageRemoval struct {
	ResourceID          StorageResourceID        `json:"resource_id"`
	Kind                StorageResourceKind      `json:"resource_kind"`
	EstimatedBytes      int64                    `json:"estimated_bytes"`
	SizePartial         bool                     `json:"size_partial,omitempty"`
	Removed             bool                     `json:"removed"`
	SkipReason          string                   `json:"skip_reason,omitempty"`
	FreedBytes          *int64                   `json:"freed_bytes"`
	ObjectStorePresence StoragePresence          `json:"object_store_presence,omitempty"`
	MirrorAction        RepoMirrorRemovalOutcome `json:"mirror_action,omitempty"`
	ContainerRemoved    bool                     `json:"container_removed,omitempty"`
	ContainerFreedBytes *int64                   `json:"container_freed_bytes,omitempty"`
}
