package local

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	repository "github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

// The caller holds both operation locks. A worktree user can run Git outside
// those locks, so leave its temporary pack files alone until the workspace is idle.
func (e *Executor) reapPrivateGitTemps(r *taskworkspace.Instance) {
	common := e.privateCommonDir(r.RepoID)
	if r.Input.Local != nil || r.WorkspaceOrigin() != repository.WorkspaceOriginLegacyPrivate || r.CommonDir != common {
		return
	}
	id := e.journal.Identities[common]
	if id == "" || len(e.locks) < 2 || e.journal.InFlight || len(e.journal.Uses) != 0 {
		return
	}
	control, err := e.n.ControlDir("task-workspaces")
	if err != nil || e.path != filepath.Join(control, taskworkspace.Hash(e.journal.WorkspaceID), "receipt.json") ||
		e.n.agentRunsIn(e.journal.Plan.RootPath) {
		return
	}
	if err := reapWorkspaceGitTemps(common, id); err != nil && !errors.Is(err, fs.ErrNotExist) && e.n.logger != nil {
		e.n.logger.Printf("task workspace: temporary Git receive cleanup: %v", err)
	}
}

func reapWorkspaceGitTemps(common, id string) error {
	if err := managedworkspace.NoLinks(common); err != nil {
		return err
	}
	repo, err := os.OpenRoot(common)
	if err != nil {
		return err
	}
	defer repo.Close()
	// Attest the open directory itself in case the path changed during open.
	if opened, err := workspaceRootID(repo); err != nil || opened != id {
		return errors.New("private Git directory identity changed")
	}
	objects, err := openWorkspaceGitSubdir(repo, "objects")
	if err != nil {
		return err
	}
	defer objects.Close()

	cleanupErr := reapWorkspacePackTemps(objects)
	entries, err := fs.ReadDir(objects.FS(), ".")
	if err != nil {
		return errors.Join(cleanupErr, err)
	}
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() && (strings.HasPrefix(name, "incoming-") || strings.HasPrefix(name, "tmp_objdir-incoming-")) {
			// RemoveAll unlinks nested symlinks without following them.
			if err := objects.RemoveAll(name); err != nil {
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
	}
	return cleanupErr
}

func reapWorkspacePackTemps(objects *os.Root) error {
	pack, err := openWorkspaceGitSubdir(objects, "pack")
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer pack.Close()
	entries, err := fs.ReadDir(pack.FS(), ".")
	if err != nil {
		return err
	}
	var cleanupErr error
	for _, entry := range entries {
		if entry.Type().IsRegular() && workspaceTempPackName(entry.Name()) {
			if err := pack.Remove(entry.Name()); err != nil && !errors.Is(err, fs.ErrNotExist) {
				cleanupErr = errors.Join(cleanupErr, err)
			}
		}
	}
	return cleanupErr
}

func workspaceTempPackName(name string) bool {
	switch filepath.Ext(name) {
	case ".pack", ".idx", ".bitmap", ".mtimes", ".rev", ".keep", ".promisor":
		return false
	}
	for _, prefix := range []string{"tmp_pack_", "tmp_idx_", "tmp_bitmap_", "tmp_mtimes_", "tmp_rev_", "tmp_obj_"} {
		if strings.HasPrefix(name, prefix) {
			return true
		}
	}
	return false
}

func openWorkspaceGitSubdir(parent *os.Root, name string) (*os.Root, error) {
	info, err := parent.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("invalid private Git object directory")
	}
	dir, err := parent.OpenRoot(name)
	if err != nil {
		return nil, err
	}
	if opened, err := dir.Stat("."); err != nil || !os.SameFile(info, opened) {
		dir.Close()
		return nil, errors.New("private Git object directory changed")
	}
	return dir, nil
}
