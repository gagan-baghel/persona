package node

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/node/workspace"
	"github.com/nwverse/persona/server/internal/proto"
)

// The pure zip-unpack core (entry-name validation, bounded staging, collision
// validation, exclusive placement and merge) converged into node/workspace in
// W8-1a (#33387). These lowercase shims keep the upload write path and the
// white-box writeguard tests on the original root names; finishUnpack stays
// here because it owns the *uploads / *upload state and retirement closure.

func errUnsafeEntry(name string) error { return workspace.ErrUnsafeEntry(name) }

func zipEntryPath(name string) (string, bool) { return workspace.ZipEntryPath(name) }

func zipEntryPathForOS(name string, windows bool) (string, bool) {
	return workspace.ZipEntryPathForOS(name, windows)
}

func unpackStaging(zipPath, dir string) (staging string, files, skipped int, err error) {
	return workspace.UnpackStaging(zipPath, dir)
}

func validateUnpacked(staging, target string, merging bool, check func(string) error) error {
	return workspace.ValidateUnpacked(staging, target, merging, check)
}

func placeUnpacked(staging, dir, name, conflict string, check func(string) error) (string, error) {
	return workspace.PlaceUnpacked(staging, dir, name, conflict, check)
}

func verifyMergeParents(target, parent string) error {
	return workspace.VerifyMergeParents(target, parent)
}

func mergeUnpacked(staging, target string, check func(string) error) error {
	return workspace.MergeUnpacked(staging, target, check)
}

// finishUnpack unpacks a folder's zip (an upload begun with unpack) under the upload's name in its folder, by its
// conflict policy. Like publish it is the commit point: an abort that came first wins, one that comes later changes
// nothing.
func (u *uploads) finishUnpack(id string, up *upload) (proto.UploadedFile, error) {
	part := up.f.Name()
	dir := filepath.Dir(part)
	staging, files, skipped, err := unpackStaging(part, dir)
	if err != nil {
		return proto.UploadedFile{}, err
	}
	defer os.RemoveAll(staging) // gone once placed; left only by a failure (or what a merge did not take)
	up.mu.Lock()
	defer up.mu.Unlock()
	if up.retired {
		return proto.UploadedFile{}, errUploadRetired
	}
	placed, err := placeUnpacked(staging, dir, up.name, up.conflict, up.check)
	if err != nil {
		return proto.UploadedFile{}, err
	}
	u.retireLocked(id, up)
	return proto.UploadedFile{Path: filepath.Join(up.shown, filepath.Base(placed)), Size: up.size, Files: files, Skipped: skipped}, nil
}
