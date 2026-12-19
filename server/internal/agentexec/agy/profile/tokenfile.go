package profile

import (
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/osproc"
)

// MaxTokenFileSize bounds a sign-in file read whole: agy's own token files are a few kilobytes.
const MaxTokenFileSize = 1 << 20

// ReadPrivateFile reads the regular file at the absolute path source when it is the user's own and private (no group
// or other permission bits where the system has POSIX modes). It refuses a symlink, a file larger than
// MaxTokenFileSize, and one replaced between the look and the open.
func ReadPrivateFile(source string) ([]byte, error) {
	if !filepath.IsAbs(source) {
		return nil, errors.New("agy-profile: the token file needs an absolute path")
	}
	dir, err := os.OpenRoot(filepath.Dir(source))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	name := filepath.Base(source)
	info, err := dir.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("agy-profile: the token file must be a regular file, not a symlink")
	}
	if osproc.PosixFileMode && (!osproc.OwnedByMe(info) || info.Mode().Perm()&0o077 != 0) {
		return nil, errors.New("agy-profile: the token file must be yours and private (mode 0600)")
	}
	file, err := dir.OpenFile(name, readNoFollow, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	if opened, err := file.Stat(); err != nil || !os.SameFile(info, opened) {
		return nil, errors.New("agy-profile: the token file changed while it was read")
	}
	contents, err := io.ReadAll(io.LimitReader(file, MaxTokenFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(contents) > MaxTokenFileSize {
		return nil, errors.New("agy-profile: the token file is too large")
	}
	return contents, nil
}

// ReplaceFile replaces name in root with contents through a 0600 staging file and a rename, so a reader sees the old
// file or the new one, never a part. A symlink at name is replaced, never followed. Writers to one name share its
// staging file, so the caller holds a lock across them (the profile's sign-in lock).
func ReplaceFile(root *os.Root, name string, contents []byte) error {
	stage := "." + name + ".import"
	if err := root.Remove(stage); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	file, err := root.OpenFile(stage, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		return err
	}
	defer root.Remove(stage)
	_, err = file.Write(contents)
	if err == nil {
		err = file.Sync()
	}
	if err := errors.Join(err, file.Close()); err != nil {
		return err
	}
	return root.Rename(stage, name)
}
