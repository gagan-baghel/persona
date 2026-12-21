package local

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/proto"
)

const (
	worktreeReadMaxFiles      = 8
	worktreeReadMaxFileBytes  = 64 << 10  // 64 KiB per file
	worktreeReadMaxTotalBytes = 192 << 10 // 192 KiB across all files
)

func (n *Service) WorktreeReadTracked(ctx context.Context, p proto.WorktreeReadTrackedParams) (proto.WorktreeReadTrackedResult, error) {
	if strings.TrimSpace(p.Cwd) == "" {
		return proto.WorktreeReadTrackedResult{}, errors.New("worktree required: empty cwd")
	}
	if len(p.Paths) == 0 {
		return proto.WorktreeReadTrackedResult{}, errors.New("no context files requested")
	}
	if len(p.Paths) > worktreeReadMaxFiles {
		return proto.WorktreeReadTrackedResult{}, fmt.Errorf("too many context files: max %d", worktreeReadMaxFiles)
	}
	id, err := n.host.GitIdentity(ctx, p.Cwd)
	if err != nil {
		return proto.WorktreeReadTrackedResult{}, fmt.Errorf("worktree required: %w", err)
	}
	if !id.IsRepo || id.Root == "" {
		return proto.WorktreeReadTrackedResult{}, errors.New("worktree required: cwd is not a git worktree")
	}
	if err := n.host.OffLimits(id.Root); err != nil {
		return proto.WorktreeReadTrackedResult{}, err
	}
	if err := n.host.OffLimitsResolved(id.Root); err != nil {
		return proto.WorktreeReadTrackedResult{}, err
	}

	cleanPaths, err := validateTrackedPaths(p.Paths)
	if err != nil {
		return proto.WorktreeReadTrackedResult{}, err
	}

	// Verify 100% of requested paths are git-tracked via literal pathspecs and "--" option termination.
	lsArgs := append([]string{"--literal-pathspecs", "ls-files", "-z", "--cached", "--"}, cleanPaths...)
	out, err := Git(ctx, id.Root, lsArgs...)
	if err != nil {
		return proto.WorktreeReadTrackedResult{}, err
	}
	tracked := make(map[string]bool, len(cleanPaths))
	for _, entry := range strings.Split(out, "\x00") {
		if entry != "" {
			tracked[entry] = true
		}
	}
	for _, rel := range cleanPaths {
		if !tracked[rel] {
			return proto.WorktreeReadTrackedResult{}, fmt.Errorf("file is not git-tracked: %s", rel)
		}
	}

	maxFile := p.MaxFileBytes
	if maxFile <= 0 || maxFile > worktreeReadMaxFileBytes {
		maxFile = worktreeReadMaxFileBytes
	}
	maxTotal := p.MaxTotalBytes
	if maxTotal <= 0 || maxTotal > worktreeReadMaxTotalBytes {
		maxTotal = worktreeReadMaxTotalBytes
	}

	root, err := os.OpenRoot(id.Root)
	if err != nil {
		return proto.WorktreeReadTrackedResult{}, fmt.Errorf("open worktree root: %w", err)
	}
	defer func() { _ = root.Close() }()

	files := make([]proto.WorktreeTrackedFile, 0, len(cleanPaths))
	totalRead := 0
	for _, rel := range cleanPaths {
		osRel := filepath.FromSlash(rel)
		if err := n.host.GuardRepoPath(id.Root, osRel); err != nil {
			return proto.WorktreeReadTrackedResult{}, fmt.Errorf("path refused (%s): %w", rel, err)
		}
		absCandidate := filepath.Join(id.Root, osRel)
		if err := n.host.OffLimits(absCandidate); err != nil {
			return proto.WorktreeReadTrackedResult{}, fmt.Errorf("path refused (%s): %w", rel, err)
		}
		if err := n.host.OffLimitsResolved(absCandidate); err != nil {
			return proto.WorktreeReadTrackedResult{}, fmt.Errorf("path refused (%s): %w", rel, err)
		}
		leafInfo, err := VerifyNoSymlinkSegments(root, rel)
		if err != nil {
			return proto.WorktreeReadTrackedResult{}, err
		}
		remaining := maxTotal - totalRead
		allowed := min(maxFile, max(remaining, 0))
		item, err := ReadBoundedTrackedFile(root, rel, osRel, allowed, leafInfo)
		if err != nil {
			return proto.WorktreeReadTrackedResult{}, err
		}
		totalRead += item.BytesRead
		files = append(files, item)
	}
	return proto.WorktreeReadTrackedResult{
		Root:   id.Root,
		Origin: id.Origin,
		Files:  files,
	}, nil
}

func validateTrackedPaths(rawPaths []string) ([]string, error) {
	seen := make(map[string]bool, len(rawPaths))
	out := make([]string, 0, len(rawPaths))
	for _, raw := range rawPaths {
		if raw == "" {
			return nil, errors.New("empty context file path")
		}
		if strings.ContainsAny(raw, "\x00\r\n\\") {
			return nil, fmt.Errorf("invalid context file path: %q", raw)
		}
		if strings.HasPrefix(raw, "/") || strings.HasPrefix(raw, ":") || filepath.IsAbs(raw) || (len(raw) >= 2 && raw[1] == ':') {
			return nil, fmt.Errorf("path must be repository-relative: %q", raw)
		}
		cleaned := path.Clean(raw)
		if cleaned != raw || cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
			return nil, fmt.Errorf("path must be normalized relative path: %q", raw)
		}
		for _, seg := range strings.Split(cleaned, "/") {
			if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
				return nil, fmt.Errorf("forbidden path segment in %q", raw)
			}
		}
		if !seen[cleaned] {
			seen[cleaned] = true
			out = append(out, cleaned)
		}
	}
	return out, nil
}

func VerifyNoSymlinkSegments(root *os.Root, rel string) (os.FileInfo, error) {
	parts := strings.Split(rel, "/")
	cur := ""
	var leaf os.FileInfo
	for i, seg := range parts {
		if cur == "" {
			cur = seg
		} else {
			cur = filepath.Join(cur, seg)
		}
		fi, err := root.Lstat(cur)
		if err != nil {
			return nil, fmt.Errorf("stat %s: %w", rel, err)
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("symlinks are not allowed: %s", rel)
		}
		if i < len(parts)-1 {
			if !fi.IsDir() {
				return nil, fmt.Errorf("parent is not a directory: %s", rel)
			}
		} else {
			if !fi.Mode().IsRegular() {
				return nil, fmt.Errorf("not a regular file: %s", rel)
			}
			leaf = fi
		}
	}
	if leaf == nil {
		return nil, fmt.Errorf("not a regular file: %s", rel)
	}
	return leaf, nil
}

func ReadBoundedTrackedFile(root *os.Root, rel, osRel string, allowed int, expected os.FileInfo) (proto.WorktreeTrackedFile, error) {
	f, err := root.Open(osRel)
	if err != nil {
		return proto.WorktreeTrackedFile{}, fmt.Errorf("open %s: %w", rel, err)
	}
	defer func() { _ = f.Close() }()
	fi, err := f.Stat()
	if err != nil {
		return proto.WorktreeTrackedFile{}, fmt.Errorf("stat %s: %w", rel, err)
	}
	if !fi.Mode().IsRegular() {
		return proto.WorktreeTrackedFile{}, fmt.Errorf("not a regular file: %s", rel)
	}
	if expected != nil && !os.SameFile(expected, fi) {
		return proto.WorktreeTrackedFile{}, fmt.Errorf("file identity changed during open: %s", rel)
	}
	raw, err := io.ReadAll(io.LimitReader(f, int64(allowed)+1))
	if err != nil {
		return proto.WorktreeTrackedFile{}, fmt.Errorf("read %s: %w", rel, err)
	}
	if bytes.IndexByte(raw, 0) >= 0 {
		return proto.WorktreeTrackedFile{}, fmt.Errorf("binary file not allowed: %s", rel)
	}
	truncated := len(raw) > allowed
	buf := raw
	if truncated {
		buf = TrimPartialRune(raw[:allowed])
	}
	sum := sha256.Sum256(buf)
	return proto.WorktreeTrackedFile{
		Path:      rel,
		Content:   string(buf),
		SHA256:    hex.EncodeToString(sum[:]),
		BytesRead: len(buf),
		Truncated: truncated,
	}, nil
}

func TrimPartialRune(b []byte) []byte {
	for i := 0; i < 4 && len(b) > 0; i++ {
		if utf8.Valid(b) {
			return b
		}
		b = b[:len(b)-1]
	}
	return b
}
