package taskworkspace

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/repositorywire"
)

type Retention = assistantwire.WorkspaceRetention
type RetentionSetting = assistantwire.WorkspaceRetentionSetting
type ReclaimWindow = assistantwire.WorkspaceReclaimWindow
type MergeProof = repositorywire.WorkspaceMergeProof
type ReclaimClaim = repositorywire.WorkspaceReclaimClaim
type ReclaimRequest = repositorywire.WorkspaceReclaimRequest

const (
	RetentionOff          = assistantwire.WorkspaceRetentionOff
	RetentionImmediate    = assistantwire.WorkspaceRetentionImmediate
	RetentionSettingKey   = assistantwire.WorkspaceRetentionSettingKey
	MaxRetentionHours     = assistantwire.MaxWorkspaceRetentionHours
	ReclaimMethod         = "reclaim"
	ReclaimPreviewMethod  = "reclaim-preview"
	ReclaimSelectedMethod = "reclaim-selected"
)

func RetentionFromLegacy(hours *int) Retention {
	return assistantwire.WorkspaceRetentionFromLegacy(hours)
}

// ReclaimCandidate is a workspace revision tied to one completion.
type ReclaimCandidate struct {
	record   Record
	closedAt time.Time
}

func NewReclaimCandidate(record Record, closedAt time.Time) ReclaimCandidate {
	return ReclaimCandidate{record: record, closedAt: closedAt}
}

func (c ReclaimCandidate) Snapshot() (Record, time.Time) { return c.record, c.closedAt }

// StorageTask is the Manager's view of a receipt's workspace and task.
type StorageTask struct {
	record      *Record
	title       string
	closedAt    time.Time
	reopenEpoch int64
	merges      []MergeProof
}

func NewStorageTask(r *Record, title string, closedAt time.Time, reopenEpoch int64, merges []MergeProof) StorageTask {
	return StorageTask{r, title, closedAt, reopenEpoch, merges}
}

func (s StorageTask) Snapshot() (r *Record, title string, closedAt time.Time, reopenEpoch int64, merges []MergeProof) {
	return s.record, s.title, s.closedAt, s.reopenEpoch, s.merges
}

// ClaimAttempt gives both claim modes their positive Node attempt number.
func ClaimAttempt(r Record) int64 {
	return max(r.ReclaimClaim.Attempt, -r.ReclaimClaim.Attempt)
}
