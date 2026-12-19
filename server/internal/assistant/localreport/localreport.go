// Package localreport reads a bounded text report (Markdown/plain text) strictly inside a
// directory on the manager's own computer. It mirrors localimage's os.Root containment (so
// neither ".." nor a symlink leads out of the allowed root) but validates text content instead
// of image magic bytes.
//
//persona:layer library
package localreport

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

// MaxBytes is the largest report read here (2 MiB).
const MaxBytes = 2 << 20

// AllowedExt reports whether name is a supported text report extension.
func AllowedExt(name string) bool {
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".txt":
		return true
	default:
		return false
	}
}

// Read reads a text report strictly contained inside root. It returns the path relative to
// root, the UTF-8 bytes and a stable code (invalid_path, invalid_format, too_large, not_found,
// local_unreadable).
func Read(root, relOrAbs string) (string, []byte, string, error) {
	cleanRoot := filepath.Clean(root)
	realRoot, err := filepath.EvalSymlinks(cleanRoot)
	if err != nil {
		return "", nil, "invalid_path", fmt.Errorf("report root unavailable: %w", err)
	}
	rel, ok := resolveRelUnderRoot(cleanRoot, realRoot, relOrAbs)
	if !ok {
		return "", nil, "invalid_path", errors.New("report path escapes allowed root")
	}
	if !AllowedExt(rel) {
		return "", nil, "invalid_format", errors.New("report must be .md, .markdown or .txt")
	}

	dirRoot, err := os.OpenRoot(realRoot)
	if err != nil {
		return "", nil, "invalid_path", fmt.Errorf("report root unavailable: %w", err)
	}
	defer dirRoot.Close()

	fi, err := dirRoot.Stat(rel)
	if err != nil {
		if isRootEscapeError(err) {
			return "", nil, "invalid_path", errors.New("symlink target escapes allowed root")
		}
		return "", nil, localReadCode(err), err
	}
	if !fi.Mode().IsRegular() {
		return "", nil, "invalid_path", errors.New("report path is not a regular file")
	}
	if fi.Size() <= 0 {
		return "", nil, "invalid_format", errors.New("report file is empty")
	}
	if fi.Size() > MaxBytes {
		return "", nil, "too_large", fmt.Errorf("report exceeds %d MiB limit", MaxBytes>>20)
	}

	f, err := openRootFile(dirRoot, rel)
	if err != nil {
		if isRootEscapeError(err) {
			return "", nil, "invalid_path", errors.New("symlink target escapes allowed root")
		}
		return "", nil, localReadCode(err), err
	}
	defer f.Close()

	ofi, err := f.Stat()
	if err != nil {
		return "", nil, localReadCode(err), err
	}
	if !ofi.Mode().IsRegular() {
		return "", nil, "invalid_path", errors.New("report path is not a regular file")
	}
	if ofi.Size() > MaxBytes {
		return "", nil, "too_large", fmt.Errorf("report exceeds %d MiB limit", MaxBytes>>20)
	}

	data, err := io.ReadAll(io.LimitReader(f, MaxBytes+1))
	if err != nil {
		return "", nil, localReadCode(err), err
	}
	if len(data) == 0 {
		return "", nil, "invalid_format", errors.New("report file is empty")
	}
	if len(data) > MaxBytes {
		return "", nil, "too_large", fmt.Errorf("report exceeds %d MiB limit", MaxBytes>>20)
	}
	if !validText(data) {
		return "", nil, "invalid_format", errors.New("report is not valid UTF-8 text")
	}
	return rel, data, "", nil
}

// validText rejects NUL bytes and invalid UTF-8 so a binary file cannot be served as Markdown.
func validText(data []byte) bool {
	if bytes.IndexByte(data, 0) >= 0 {
		return false
	}
	return utf8.Valid(data)
}

func resolveRelUnderRoot(cleanRoot, realRoot, relOrAbs string) (string, bool) {
	isStrictRel := func(rel string) bool {
		return rel != "" && rel != "." && rel != ".." &&
			!strings.HasPrefix(rel, ".."+string(filepath.Separator)) &&
			!filepath.IsAbs(rel)
	}
	if !filepath.IsAbs(relOrAbs) {
		rel := filepath.Clean(filepath.FromSlash(relOrAbs))
		return rel, isStrictRel(rel)
	}
	cleaned := filepath.Clean(relOrAbs)
	if rel, err := filepath.Rel(realRoot, cleaned); err == nil && isStrictRel(rel) {
		return rel, true
	}
	if cleanRoot != realRoot {
		if rel, err := filepath.Rel(cleanRoot, cleaned); err == nil && isStrictRel(rel) {
			return rel, true
		}
	}
	if dir, err := filepath.EvalSymlinks(filepath.Dir(cleaned)); err == nil {
		if rel, err := filepath.Rel(realRoot, filepath.Join(dir, filepath.Base(cleaned))); err == nil && isStrictRel(rel) {
			return rel, true
		}
	}
	return "", false
}

// WithinRoot reports whether relOrAbs names a location strictly inside root without opening
// the file or evaluating the target. Symlink escapes are not cleared by this lexical check;
// Read still refuses them through os.Root.
func WithinRoot(root, relOrAbs string) bool {
	cleanRoot := filepath.Clean(root)
	_, ok := resolveRelUnderRoot(cleanRoot, cleanRoot, relOrAbs)
	return ok
}

func openRootFile(root *os.Root, rel string) (*os.File, error) {
	return root.Open(rel)
}

func localReadCode(err error) string {
	if errors.Is(err, os.ErrNotExist) {
		return "not_found"
	}
	return "local_unreadable"
}

func isRootEscapeError(err error) bool {
	if err == nil {
		return false
	}
	if errors.Is(err, os.ErrInvalid) {
		return true
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "escapes from parent") || strings.Contains(msg, "path escapes")
}
