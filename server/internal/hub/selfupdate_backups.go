package hub

import (
	"context"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/update"
)

// The helper selects and labels metadata. The HTTP adapter exposes only these
// fields, so recovery manifests and private helper data stay on the Hub.
type developmentBackupBrowseEntry struct {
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

type developmentBackupTree struct {
	Path        string `json:"path"`
	Parent      string `json:"parent"`
	Breadcrumbs []struct {
		Name string `json:"name"`
		Path string `json:"path"`
	} `json:"breadcrumbs"`
	Entries []developmentBackupBrowseEntry `json:"entries"`
}

type developmentBackupScope struct {
	developmentBackupTree
	PolicyVersion int `json:"policy_version"`
}

type developmentBackupEntries struct {
	developmentBackupTree
	Backup struct {
		update.DevelopmentVersion
		PolicyVersion int `json:"policy_version,omitempty"`
	} `json:"backup"`
}

func (u *updater) developmentBackupReadErr() error {
	if !u.selectedDevelopment() {
		return i18n.Err("hub-selfupdate.err_development_config")
	}
	return u.developmentUnavailableErr()
}

func (u *updater) developmentBackups(ctx context.Context) ([]update.DevelopmentVersion, error) {
	if err := u.developmentBackupReadErr(); err != nil {
		return nil, err
	}
	var out struct {
		Backups []update.DevelopmentVersion `json:"backups"`
	}
	if err := u.runDevelopment(ctx, "backups", map[string]any{"runtime": u.h.cfg.dir}, &out, nil); err != nil {
		return nil, err
	}
	if out.Backups == nil {
		out.Backups = []update.DevelopmentVersion{}
	}
	return out.Backups, nil
}

func (u *updater) browseDevelopmentBackup(ctx context.Context, operation, path, id string, out any) error {
	if err := u.developmentBackupReadErr(); err != nil {
		return err
	}
	input := map[string]any{"runtime": u.h.cfg.dir, "path": path}
	if operation == "backup_scope" {
		input["hub_database"] = u.h.cfg.DatabaseURL
		if path == "" {
			target, err := u.target()
			if err != nil {
				return i18n.Err("http-status.conflict")
			}
			programs, err := developmentRecoveryPrograms(target)
			if err != nil {
				return i18n.Err("http-status.conflict")
			}
			input["executables"], input["node_directory"], input["from_version"] = programs, identity.NodeBinaryDir(), u.h.version
		}
	} else {
		input["backup_id"] = id
	}
	cfg := u.developmentRequestConfig()
	if err := u.devRun(ctx, cfg, filepath.Join(u.dir, "development"), operation, input, out, nil, nil); err != nil {
		return i18n.Err("http-status.conflict")
	}
	return nil
}

// Explicit program rollback uses the same installer, idle wait and confirmation.
// Database dumps and history archives are never inputs to installation.
func (u *updater) beginDevelopmentRestore(ctx context.Context, id string) error {
	if err := u.admitUpdate(); err != nil {
		return err
	}
	u.mu.Lock()
	if !u.developmentLocked() {
		u.mu.Unlock()
		return i18n.Err("hub-selfupdate.err_development_config")
	}
	if err := u.developmentUnavailableErr(); err != nil {
		u.mu.Unlock()
		return err
	}
	if u.checking || u.updateActiveLocked() {
		u.mu.Unlock()
		return errUpdateBusy
	}
	if u.adoptionUnresolved() {
		u.mu.Unlock()
		return i18n.Err("hub-selfupdate.err_development_recovery")
	}
	u.checking = true // reserves source and candidate while reading snapshot metadata
	u.opGen++
	u.mu.Unlock()
	versions, err := u.developmentBackups(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	u.checking = false
	if err != nil {
		return err
	}
	var chosen *update.DevelopmentVersion
	for i := range versions {
		if versions[i].ID == id {
			chosen = &versions[i]
			break
		}
	}
	if chosen == nil {
		return i18n.Err("hub-selfupdate.err_development_backup")
	}
	prev := u.settings.DevelopmentAuto
	u.settings.DevelopmentAuto = false
	if err := u.saveLocked(ctx); err != nil {
		u.settings.DevelopmentAuto = prev
		return err
	}
	r := &update.Published{
		Manifest:    &update.Manifest{Version: chosen.Version, Build: chosen.Build, Commit: chosen.Commit, Edition: u.h.build.Edition.Marker()},
		Development: &update.DevelopmentCandidate{Branch: "main", Commit: chosen.Commit, BackupID: chosen.ID, UpdatedAt: chosen.UpdatedAt},
	}
	u.discardDevelopmentStageLocked(r)
	u.carryPreflightLocked(r)
	u.release = r
	u.running, u.now = true, false
	u.nowBy = upgradeRequester{}
	u.opGen++
	u.reserveDevelopmentLocked(ctx)
	u.setLocked("applying_backup", "", "")
	go u.installCandidate(ctx, false, r, nil)
	return nil
}
