package localpath

import (
	"io"
	"os"
	"path/filepath"
)

// WriteAtomic replaces path whole with what r reads: a reader sees the old file or the new one. The new one is written
// to a temp file of its own in the same folder (0600), so two writers of one path do not share it and the rename never
// crosses file systems.
func WriteAtomic(path string, r io.Reader) error {
	f, err := os.CreateTemp(filepath.Dir(path), "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = io.Copy(f, r)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		os.Remove(tmp)
	}
	return err
}
