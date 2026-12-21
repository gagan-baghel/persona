package checkpointrewind

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
)

// TempPrefix is the name prefix of a node's private checkpoint index or object directory.
func TempPrefix(kind string) string {
	return fmt.Sprintf("persona-checkpoint-%s-%d-", kind, os.Getpid())
}

// SeedIndex copies the repository index to a private temporary index so turn capture can reuse Git's stat cache
// without touching the real index.
func SeedIndex(gitDir string) (string, error) {
	f, err := os.CreateTemp(gitDir, TempPrefix("index"))
	if err != nil {
		return "", err
	}
	path := f.Name()
	if err := f.Close(); err != nil {
		_ = os.Remove(path)
		return "", err
	}
	src, err := os.Open(filepath.Join(gitDir, "index"))
	if errors.Is(err, os.ErrNotExist) {
		_ = os.Remove(path)
		return path, nil
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	defer src.Close()
	info, err := src.Stat()
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	dst, err := os.OpenFile(path, os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	_, copyErr := io.Copy(dst, src)
	closeErr := dst.Close()
	if copyErr != nil {
		_ = os.Remove(path)
		return "", copyErr
	}
	if closeErr != nil {
		_ = os.Remove(path)
		return "", closeErr
	}
	_ = os.Chmod(path, info.Mode().Perm())
	_ = os.Chtimes(path, info.ModTime(), info.ModTime())
	return path, nil
}
