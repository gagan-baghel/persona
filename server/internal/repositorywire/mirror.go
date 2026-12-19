package repositorywire

import (
	"encoding/json"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/nodeproto"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Node RPC method names for managed bare repository mirrors under ~/.persona/repos/.
const (
	MethodRepoMirrorEnsure          = "repo.mirror.ensure"
	MethodRepoMirrorStatus          = "repo.mirror.status"
	MethodRepoMirrorRemove          = "repo.mirror.remove"
	MethodRepoMirrorRemoveConfirmed = "repo.mirror.remove-confirmed"
)

// MirrorColdFetchTimeout is the Node's cold build budget.
const MirrorColdFetchTimeout = nodeproto.RepoMirrorColdFetchSeconds * time.Second

// MirrorEnsureTimeout leaves time beyond the cold fetch for the Node to return its result.
const MirrorEnsureTimeout = nodeproto.RepoMirrorEnsureSeconds * time.Second

// Bounds and defaults for mirror TTL fetches and low-frequency periodic auto-sync.
const (
	DefaultMirrorFetchTTLSeconds     = 300
	MaxMirrorFetchTTLSeconds         = 86400
	DefaultMirrorSyncIntervalMinutes = 30
	MinMirrorSyncIntervalMinutes     = 15
	MaxMirrorSyncIntervalMinutes     = 1440
)

// ValidateMirrorRepoID validates a repository ID used as the filename stem under ~/.persona/repos/<repo_id>.git.
// It rejects empty IDs, path separators, traversal segments, control characters, and Windows reserved names.
func ValidateMirrorRepoID(repoID string) bool {
	if repoID == "" || len(repoID) > 80 || strings.HasSuffix(repoID, ".") || strings.Contains(repoID, "..") {
		return false
	}
	for i, c := range repoID {
		ok := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !ok && (i == 0 || !strings.ContainsRune("._-", c)) {
			return false
		}
	}
	return !IsWindowsReservedName(repoID)
}

// ValidateMirrorMachineID validates a machine ID for mirror configuration storage and APIs.
func ValidateMirrorMachineID(machineID string) bool {
	if machineID == "" || len(machineID) > 128 {
		return false
	}
	for _, c := range machineID {
		if !((c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9') || strings.ContainsRune("._-:", c)) {
			return false
		}
	}
	return true
}

// NormalizeMirrorTTLSeconds applies the default TTL when ttl is 0 and rejects negative or excessive values.
func NormalizeMirrorTTLSeconds(ttl int) (int, error) {
	if ttl < 0 || ttl > MaxMirrorFetchTTLSeconds {
		return 0, Problem("invalid")
	}
	if ttl == 0 {
		return DefaultMirrorFetchTTLSeconds, nil
	}
	return ttl, nil
}

// NormalizeMirrorSyncIntervalMinutes applies the default periodic sync interval when minutes is 0
// and validates explicit values against [MinMirrorSyncIntervalMinutes, MaxMirrorSyncIntervalMinutes].
func NormalizeMirrorSyncIntervalMinutes(minutes int) (int, error) {
	if minutes == 0 {
		return DefaultMirrorSyncIntervalMinutes, nil
	}
	if minutes < MinMirrorSyncIntervalMinutes || minutes > MaxMirrorSyncIntervalMinutes {
		return 0, Problem("invalid")
	}
	return minutes, nil
}

// RepoMirrorDefaultMode controls enrollment of a repository with no saved
// mirror configuration on the chosen computer.
type RepoMirrorDefaultMode string

const (
	RepoMirrorOff      RepoMirrorDefaultMode = "off"
	RepoMirrorOnDemand RepoMirrorDefaultMode = "on_demand"
	RepoMirrorAutoSync RepoMirrorDefaultMode = "auto_sync"
)

type RepoMirrorDefaultPolicy struct {
	Mode                RepoMirrorDefaultMode `json:"mode"`
	SyncIntervalMinutes int                   `json:"sync_interval_minutes"`
}

func DefaultRepoMirrorPolicy() RepoMirrorDefaultPolicy {
	return RepoMirrorDefaultPolicy{Mode: RepoMirrorAutoSync, SyncIntervalMinutes: DefaultMirrorSyncIntervalMinutes}
}

func (p RepoMirrorDefaultPolicy) Normalized() (RepoMirrorDefaultPolicy, error) {
	switch p.Mode {
	case RepoMirrorOff, RepoMirrorOnDemand, RepoMirrorAutoSync:
	default:
		return RepoMirrorDefaultPolicy{}, Problem("invalid")
	}
	interval, err := NormalizeMirrorSyncIntervalMinutes(p.SyncIntervalMinutes)
	p.SyncIntervalMinutes = interval
	return p, err
}

// MirrorEnsureRequest asks a Node to ensure ~/.persona/repos/<repo_id>.git exists and is fetched within TTL.
type MirrorEnsureRequest struct {
	RepoID     RepositoryID `json:"repo_id"`
	Identity   Identity     `json:"identity"`
	CloneURL   string       `json:"clone_url"`
	TTLSeconds int          `json:"ttl_seconds,omitempty"`
	Force      bool         `json:"force,omitempty"`
}

// MirrorStatusRequest asks a Node for the status of one mirror (or all mirrors when RepoID is empty).
type MirrorStatusRequest struct {
	RepoID RepositoryID `json:"repo_id,omitempty"`
}

// MirrorRemoveRequest asks a Node to safely delete ~/.persona/repos/<repo_id>.git and its metadata.
type MirrorRemoveRequest struct {
	RepoID RepositoryID `json:"repo_id"`
}

// MirrorInfo describes a single managed bare mirror on a Node.
type MirrorInfo struct {
	RepoID        RepositoryID `json:"repo_id"`
	Path          string       `json:"path,omitempty"`
	Exists        bool         `json:"exists"`
	CloneURL      string       `json:"clone_url,omitempty"`
	DefaultRef    string       `json:"default_ref,omitempty"`
	HeadCommit    string       `json:"head_commit,omitempty"`
	LastSyncedAt  time.Time    `json:"last_synced_at,omitzero"`
	DiskBytes     int64        `json:"disk_bytes"` // Measured by status. Ensure can leave it at zero.
	Fetched       bool         `json:"fetched,omitempty"`
	Coalesced     bool         `json:"coalesced,omitempty"`
	SkippedReason string       `json:"skipped_reason,omitempty"`
	Error         string       `json:"error,omitempty"`
}

// UnmarshalJSON keeps the legacy pointer field's explicit-null clearing behavior.
func (m *MirrorInfo) UnmarshalJSON(data []byte) error {
	type plain MirrorInfo
	if err := json.Unmarshal(data, (*plain)(m)); err != nil {
		return err
	}
	var raw struct {
		LastSyncedAt json.RawMessage `json:"last_synced_at"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if string(raw.LastSyncedAt) == "null" {
		m.LastSyncedAt = time.Time{}
	}
	return nil
}

// MirrorStatusResponse is returned by repo.mirror.status.
type MirrorStatusResponse struct {
	Mirror         *MirrorInfo  `json:"mirror,omitempty"`
	Mirrors        []MirrorInfo `json:"mirrors,omitempty"`
	TotalDiskBytes int64        `json:"total_disk_bytes"`
}

// MirrorRemoveResponse is returned by repo.mirror.remove.
type MirrorRemoveResponse struct {
	RepoID             RepositoryID `json:"repo_id"`
	Removed            bool         `json:"removed"`
	FreedBytes         int64        `json:"freed_bytes"`
	MeasuredFreedBytes *int64       `json:"measured_freed_bytes,omitempty"`
	SkipReason         string       `json:"skip_reason,omitempty"`
}

// RepoMirrorRemovalOutcome describes the result of a Manager DELETE. Only
// cache_deleted and disabled confirm that the Node handled the removal.
type RepoMirrorRemovalOutcome string

const (
	RepoMirrorCacheDeleted RepoMirrorRemovalOutcome = "cache_deleted"
	RepoMirrorDisabled     RepoMirrorRemovalOutcome = "disabled"
	RepoMirrorForgotten    RepoMirrorRemovalOutcome = "forgotten"
)

// RepoMirrorRecord is the Manager-persisted configuration and sync status for one (machine, repo_id) pair.
type RepoMirrorRecord struct {
	MachineID wireids.MachineID `json:"machine_id"`
	RepoID    RepositoryID      `json:"repo_id"`
	Enabled   bool              `json:"enabled"`
	AutoSync  bool              `json:"auto_sync"`
	// ManualOnly serves task preparation from the local mirror. Without this
	// flag an enabled mirror can refresh during use even if AutoSync is false.
	ManualOnly          bool      `json:"manual_only,omitempty"`
	SyncIntervalMinutes int       `json:"sync_interval_minutes"`
	LastSyncedAt        time.Time `json:"last_synced_at,omitzero"`
	LastHeadCommit      string    `json:"last_head_commit,omitempty"`
	LastDefaultRef      string    `json:"last_default_ref,omitempty"`
	LastError           string    `json:"last_error,omitempty"`
	DiskBytes           int64     `json:"disk_bytes"`
	ConsecutiveFailures int       `json:"consecutive_failures"`
	NextSyncAt          time.Time `json:"next_sync_at,omitzero"`
	UpdatedAt           time.Time `json:"updated_at"`
}

// UnmarshalJSON keeps the legacy pointer fields' explicit-null clearing behavior.
func (r *RepoMirrorRecord) UnmarshalJSON(data []byte) error {
	type plain RepoMirrorRecord
	if err := json.Unmarshal(data, (*plain)(r)); err != nil {
		return err
	}
	var raw struct {
		LastSyncedAt json.RawMessage `json:"last_synced_at"`
		NextSyncAt   json.RawMessage `json:"next_sync_at"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	if string(raw.LastSyncedAt) == "null" {
		r.LastSyncedAt = time.Time{}
	}
	if string(raw.NextSyncAt) == "null" {
		r.NextSyncAt = time.Time{}
	}
	return nil
}

// RepoMirrorSyncUpdate carries the outcome of a mirror sync attempt to persist in Manager storage.
type RepoMirrorSyncUpdate struct {
	LastSyncedAt        *time.Time
	LastHeadCommit      string
	LastDefaultRef      string
	LastError           string
	DiskBytes           int64
	HasDiskBytes        bool
	ConsecutiveFailures int
	NextSyncAt          *time.Time
	UpdatedAt           time.Time
	ExpectedUpdatedAt   time.Time
}

// RepoMirrorConfigInput is the request body for configuring a per-(machine, repo_id) managed bare mirror.
type RepoMirrorConfigInput struct {
	Enabled             bool `json:"enabled"`
	AutoSync            bool `json:"auto_sync"`
	ManualOnly          bool `json:"manual_only,omitempty"`
	SyncIntervalMinutes int  `json:"sync_interval_minutes,omitempty"`
}

func (in RepoMirrorConfigInput) Normalized() (RepoMirrorConfigInput, error) {
	if (in.AutoSync || in.ManualOnly) && !in.Enabled || in.AutoSync && in.ManualOnly {
		return RepoMirrorConfigInput{}, Problem("invalid")
	}
	interval, err := NormalizeMirrorSyncIntervalMinutes(in.SyncIntervalMinutes)
	in.SyncIntervalMinutes = interval
	return in, err
}
