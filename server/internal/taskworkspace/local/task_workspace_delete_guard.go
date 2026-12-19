package local

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"

	"github.com/nwverse/persona/server/internal/localpath"
	"github.com/nwverse/persona/server/internal/taskworkspace"
	"github.com/nwverse/persona/server/internal/taskworkspace/local/managedworkspace"
)

// Engine workspace deletion resolves native IDs first. Check those physical
// targets against node receipts even when an old client knows only a native ID.
func (n *Service) GuardBackendDeletion(path string) error {
	if n.dir == "" {
		return nil
	}
	control, err := n.ControlDir("task-workspaces")
	if err != nil {
		return err
	}
	entries, err := os.ReadDir(control)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	target := realPath(path)
	stores := filepath.Join(control, managedworkspace.StoreDirectory)
	if localpath.IsInsideOrEqual(target, stores) || localpath.IsInsideOrEqual(stores, target) {
		if _, err := os.Lstat(stores); !errors.Is(err, os.ErrNotExist) {
			return taskworkspace.Failure("resource_conflict", "cleanup", "", "", stores)
		}
	}
	for _, entry := range entries {
		if !entry.IsDir() || entry.Name() == managedworkspace.StoreDirectory {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(control, entry.Name(), "receipt.json"))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		var j journal
		if err = json.Unmarshal(raw, &j); err != nil {
			return err
		}
		for owned, identity := range j.Identities {
			if j.State == "removed" && (j.Cleanup == nil || !slices.Contains(j.Cleanup.RetainedPaths, owned)) {
				continue
			}
			ownedReal := realPath(owned)
			if !localpath.IsInsideOrEqual(target, ownedReal) && !localpath.IsInsideOrEqual(ownedReal, target) {
				continue
			}
			if id, err := FileID(owned); err == nil && id == identity {
				return taskworkspace.Failure("resource_conflict", "cleanup", j.OperationID, "", owned)
			}
		}
	}
	return nil
}
