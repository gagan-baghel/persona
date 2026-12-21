package visualevidence

import (
	"errors"
	"path"
	"strings"
	"unicode"
)

// ValidateImagePathSyntax enforces strict syntactic path hygiene before any path is stored or
// read: no NUL/control characters, no URL schemes, no home-directory "~" expansion, no ".."
// traversal segments across "/" or "\", and only supported raster image extensions
// (.png, .jpg, .jpeg, .webp, .gif, .bmp). It is pure and performs no filesystem access.
func ValidateImagePathSyntax(raw string) (string, error) {
	p := strings.TrimSpace(raw)
	if p == "" {
		return "", errors.New("path is empty")
	}
	if len(p) > PathMaxBytes {
		return "", errors.New("path is too long")
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f || unicode.IsControl(r) {
			return "", errors.New("path contains control characters")
		}
	}
	if strings.HasPrefix(p, "~") {
		return "", errors.New("home-relative ('~') image paths are not allowed")
	}
	lower := strings.ToLower(p)
	for _, scheme := range []string{"http://", "https://", "file://", "javascript:", "data:"} {
		if strings.HasPrefix(lower, scheme) {
			return "", errors.New("path must be a file path, not a URL")
		}
	}
	if strings.ContainsRune(p, '\\') {
		return "", errors.New("path must use forward slashes without backslashes")
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == ".." {
			return "", errors.New("path traversal ('..') is not allowed")
		}
	}
	switch strings.ToLower(path.Ext(p)) {
	case ".png", ".jpg", ".jpeg", ".webp", ".gif", ".bmp":
	default:
		return "", errors.New("path must reference a PNG, JPEG, WebP, GIF, or BMP image")
	}
	return p, nil
}

// StrictlyUnderAny reports whether cleanAbs is a strict descendant of one of allowedRoots
// (the root itself and "/" are not allowed).
func StrictlyUnderAny(cleanAbs string, allowedRoots []string) bool {
	if !strings.HasPrefix(cleanAbs, "/") {
		return false
	}
	for _, root := range allowedRoots {
		if root == "" || root == "/" {
			continue
		}
		prefix := strings.TrimRight(root, "/") + "/"
		if strings.HasPrefix(cleanAbs, prefix) && len(cleanAbs) > len(prefix) {
			return true
		}
	}
	return false
}
