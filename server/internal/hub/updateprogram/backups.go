package updateprogram

import "github.com/nwverse/persona/server/internal/update"

// Development backup browse DTOs. These mirror the root HTTP helper shapes byte for byte; the JSON tags and the
// embedded tree's field order are the wire contract of /api/v1/hub/update/backup-scope and backup_entries. The
// underlying structs are unexported and the names below are aliases, so the application package adds no
// exported-field record.

// BackupBrowseEntry is one row in a development backup tree.
type BackupBrowseEntry = backupBrowseEntry

type backupBrowseEntry struct {
	Name                string `json:"name"`
	Path                string `json:"path"`
	Kind                string `json:"kind"`
	Size                *int64 `json:"size,omitempty"`
	FileCount           *int64 `json:"file_count,omitempty"`
	Included            bool   `json:"included"`
	HubVersionCoupled   bool   `json:"hub_version_coupled"`
	Category            string `json:"category"`
	PurposeKey          string `json:"purpose_key"`
	Purpose             string `json:"purpose"`
	HasChildren         bool   `json:"has_children"`
	HasNestedExclusions bool   `json:"has_nested_exclusions"`
}

// BackupTree is a browsed backup directory.
type BackupTree = backupTree

type backupTree struct {
	Path        string `json:"path"`
	Parent      string `json:"parent"`
	Breadcrumbs []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"breadcrumbs"`
	Entries []BackupBrowseEntry `json:"entries"`
}

// BackupScope is a backup tree plus the policy version.
type BackupScope = backupScope

type backupScope struct {
	backupTree
	PolicyVersion int `json:"policy_version"`
}

// BackupEntries is a backup tree plus the selected backup metadata.
type BackupEntries = backupEntries

type backupEntries struct {
	backupTree
	Backup struct {
		update.DevelopmentVersion
		PolicyVersion int `json:"policy_version,omitempty"`
	} `json:"backup"`
}
