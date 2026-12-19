// githunk: validates and applies single-file unified diff hunks for git.stage
// (hunk staging, hunk unstaging, and working-tree hunk discard) with fail-closed path,
// symlink, and patch-structure checks.
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// MaxPatchBytes caps a single hunk-apply payload to bound memory and stdin work.
const MaxPatchBytes = 256 << 10

const applyTimeout = 30 * time.Second

// Patch is a validated, normalized single-file unified diff patch ready for git apply.
type Patch struct {
	path  string
	body  string
	hunks int
}

// Path returns the validated POSIX repository-relative file path targeted by the patch.
func (p Patch) Path() string { return p.path }

// Body returns the canonical unified diff text (starting with --- a/<path> / +++ b/<path>).
func (p Patch) Body() string { return p.body }

// Hunks returns the number of validated unified diff hunks in the patch.
func (p Patch) Hunks() int { return p.hunks }

// ApplyArgs returns the git apply argument slice for staging, unstaging, or discarding a hunk.
func ApplyArgs(unstage, discard bool) ([]string, error) {
	if unstage && discard {
		return nil, errors.New("cannot combine unstage and discard")
	}
	switch {
	case discard:
		return []string{"apply", "--reverse", "--recount", "--unidiff-zero", "--whitespace=nowarn", "-"}, nil
	case unstage:
		return []string{"apply", "--cached", "--reverse", "--recount", "--unidiff-zero", "--whitespace=nowarn", "-"}, nil
	default:
		return []string{"apply", "--cached", "--recount", "--unidiff-zero", "--whitespace=nowarn", "-"}, nil
	}
}

// ParseSingleFilePatch strictly validates a single-file unified diff patch targeting an existing
// tracked text file. It rejects multi-file patches, binary/mode/rename/create/delete diffs,
// unsafe paths, and malformed hunk counts, returning a canonical patch body.
func ParseSingleFilePatch(raw string) (Patch, error) {
	if len(raw) == 0 || strings.TrimSpace(raw) == "" {
		return Patch{}, errors.New("empty patch")
	}
	if len(raw) > MaxPatchBytes {
		return Patch{}, fmt.Errorf("patch exceeds %d bytes", MaxPatchBytes)
	}
	if strings.IndexByte(raw, 0) >= 0 {
		return Patch{}, errors.New("patch contains NUL byte")
	}
	trimmed := strings.TrimSuffix(raw, "\n")
	lines := strings.Split(trimmed, "\n")

	var (
		gitPath  string
		oldPath  string
		newPath  string
		sawDiff  bool
		inHeader = true
		hunks    int
		body     []string
	)
	i := 0
	for i < len(lines) && inHeader {
		line := strings.TrimSuffix(lines[i], "\r")
		switch {
		case strings.HasPrefix(line, "diff --git "):
			if sawDiff || oldPath != "" || newPath != "" {
				return Patch{}, errors.New("multi-file patch is not allowed")
			}
			p1, p2, err := parseDiffGitHeader(line)
			if err != nil {
				return Patch{}, err
			}
			if p1 != p2 {
				return Patch{}, errors.New("rename or mismatched diff header paths are not allowed")
			}
			gitPath = p1
			sawDiff = true
			i++
		case strings.HasPrefix(line, "index "):
			i++
		case isForbiddenHeader(line):
			return Patch{}, fmt.Errorf("unsupported patch header: %s", line)
		case strings.HasPrefix(line, "--- "):
			if oldPath != "" {
				return Patch{}, errors.New("duplicate --- header")
			}
			p, err := parseFileHeaderPath(line, "--- a/")
			if err != nil {
				return Patch{}, err
			}
			oldPath = p
			i++
		case strings.HasPrefix(line, "+++ "):
			if oldPath == "" || newPath != "" {
				return Patch{}, errors.New("unexpected +++ header")
			}
			p, err := parseFileHeaderPath(line, "+++ b/")
			if err != nil {
				return Patch{}, err
			}
			newPath = p
			inHeader = false
			i++
		default:
			return Patch{}, fmt.Errorf("unexpected patch header line: %q", line)
		}
	}
	if oldPath == "" || newPath == "" {
		return Patch{}, errors.New("patch missing --- a/ and +++ b/ headers")
	}
	if oldPath != newPath {
		return Patch{}, errors.New("patch old and new paths do not match")
	}
	if gitPath != "" && gitPath != oldPath {
		return Patch{}, errors.New("diff --git header path does not match file headers")
	}
	if err := validateRelPath(oldPath); err != nil {
		return Patch{}, err
	}

	body = append(body, "--- a/"+oldPath, "+++ b/"+oldPath)
	for i < len(lines) {
		rawLine := lines[i]
		header := strings.TrimSuffix(rawLine, "\r")
		if !strings.HasPrefix(header, "@@ ") {
			return Patch{}, fmt.Errorf("expected hunk header, got %q", header)
		}
		oldCount, newCount, err := parseHunkCounts(header)
		if err != nil {
			return Patch{}, err
		}
		body = append(body, header)
		i++

		var seenOld, seenNew int
		for i < len(lines) {
			rawHunk := lines[i]
			check := strings.TrimSuffix(rawHunk, "\r")
			if strings.HasPrefix(check, "@@ ") {
				break
			}
			if check == `\ No newline at end of file` {
				body = append(body, check)
				i++
				continue
			}
			if len(rawHunk) == 0 {
				return Patch{}, errors.New("malformed empty line inside hunk")
			}
			switch rawHunk[0] {
			case ' ':
				seenOld++
				seenNew++
			case '-':
				seenOld++
			case '+':
				seenNew++
			default:
				return Patch{}, fmt.Errorf("unexpected hunk line prefix %q", rawHunk[0])
			}
			body = append(body, rawHunk)
			i++
		}
		if seenOld != oldCount || seenNew != newCount {
			return Patch{}, fmt.Errorf("hunk line count mismatch: got -%d/+%d, header expects -%d/+%d", seenOld, seenNew, oldCount, newCount)
		}
		hunks++
	}
	if hunks == 0 {
		return Patch{}, errors.New("patch contains no hunks")
	}
	return Patch{
		path:  oldPath,
		body:  strings.Join(body, "\n") + "\n",
		hunks: hunks,
	}, nil
}

func isForbiddenHeader(line string) bool {
	for _, prefix := range []string{
		"GIT binary patch",
		"Binary files ",
		"rename from ",
		"rename to ",
		"copy from ",
		"copy to ",
		"old mode ",
		"new mode ",
		"deleted file mode ",
		"new file mode ",
		"similarity index ",
		"dissimilarity index ",
	} {
		if strings.HasPrefix(line, prefix) {
			return true
		}
	}
	return false
}

func parseDiffGitHeader(line string) (string, string, error) {
	rest := strings.TrimPrefix(line, "diff --git ")
	if !strings.HasPrefix(rest, "a/") {
		return "", "", errors.New("invalid diff --git header")
	}
	sep := strings.Index(rest, " b/")
	if sep < 0 {
		return "", "", errors.New("invalid diff --git header")
	}
	p1 := rest[2:sep]
	p2 := rest[sep+3:]
	if p1 == "" || p2 == "" {
		return "", "", errors.New("empty path in diff --git header")
	}
	return p1, p2, nil
}

func parseFileHeaderPath(line, prefix string) (string, error) {
	if !strings.HasPrefix(line, prefix) {
		return "", fmt.Errorf("invalid file header (expected %s): %q", prefix, line)
	}
	p := strings.TrimPrefix(line, prefix)
	if p == "" || p == "/dev/null" {
		return "", errors.New("file creation or deletion patches are not allowed")
	}
	return p, nil
}

func validateRelPath(p string) error {
	if p == "" || strings.HasPrefix(p, "/") || strings.HasPrefix(p, "-") {
		return fmt.Errorf("invalid patch path %q", p)
	}
	if strings.ContainsAny(p, "\\\t\r\n") {
		return fmt.Errorf("invalid characters in patch path %q", p)
	}
	for _, r := range p {
		if r < 0x20 || r == 0x7f {
			return fmt.Errorf("control character in patch path %q", p)
		}
	}
	if strings.HasPrefix(p, `"`) && strings.HasSuffix(p, `"`) {
		return fmt.Errorf("quoted patch paths are not supported: %q", p)
	}
	if pathpkg.Clean(p) != p {
		return fmt.Errorf("non-canonical patch path %q", p)
	}
	for _, seg := range strings.Split(p, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return fmt.Errorf("disallowed path segment %q in %q", seg, p)
		}
	}
	return nil
}

func parseHunkCounts(header string) (int, int, error) {
	rest := strings.TrimPrefix(header, "@@ ")
	end := strings.Index(rest, " @@")
	if end < 0 {
		return 0, 0, fmt.Errorf("malformed hunk header %q", header)
	}
	fields := strings.Fields(rest[:end])
	if len(fields) != 2 || !strings.HasPrefix(fields[0], "-") || !strings.HasPrefix(fields[1], "+") {
		return 0, 0, fmt.Errorf("malformed hunk range in %q", header)
	}
	oldCount, err := parseRangeCount(fields[0][1:])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid old hunk range in %q: %w", header, err)
	}
	newCount, err := parseRangeCount(fields[1][1:])
	if err != nil {
		return 0, 0, fmt.Errorf("invalid new hunk range in %q: %w", header, err)
	}
	return oldCount, newCount, nil
}

func parseRangeCount(spec string) (int, error) {
	startStr, countStr, hasCount := strings.Cut(spec, ",")
	if start, err := strconv.Atoi(startStr); err != nil || start < 0 {
		return 0, errors.New("invalid line number")
	}
	if !hasCount {
		return 1, nil
	}
	count, err := strconv.Atoi(countStr)
	if err != nil || count < 0 {
		return 0, errors.New("invalid line count")
	}
	return count, nil
}

// VerifyContainedPath ensures relPath does not traverse out of root via symlinks and is not itself a symlink.
func VerifyContainedPath(root, relPath string) error {
	if err := validateRelPath(relPath); err != nil {
		return err
	}
	realRoot, err := filepath.EvalSymlinks(root)
	if err != nil {
		return fmt.Errorf("resolve repository root: %w", err)
	}
	target := filepath.Join(root, filepath.FromSlash(relPath))
	if info, err := os.Lstat(target); err == nil {
		if info.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("refusing to patch symlink %q", relPath)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(target)
	realParent, err := filepath.EvalSymlinks(parent)
	if err != nil {
		return fmt.Errorf("resolve parent of %q: %w", relPath, err)
	}
	rel, err := filepath.Rel(realRoot, realParent)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
		return fmt.Errorf("patch path %q escapes repository root", relPath)
	}
	return nil
}

// Apply validates rawPatch, verifies path containment and node path guards, and runs git apply
// via cmdFactory with the normalized patch on stdin.
func Apply(
	ctx context.Context,
	cmdFactory func(context.Context, string, ...string) *exec.Cmd,
	root, rawPatch string,
	paths []string,
	unstage, discard bool,
	guard func(string) error,
) (string, string, error) {
	args, err := ApplyArgs(unstage, discard)
	if err != nil {
		return "", "", err
	}
	patch, err := ParseSingleFilePatch(rawPatch)
	if err != nil {
		return "", "", err
	}
	if len(paths) > 0 && (len(paths) != 1 || paths[0] != patch.Path()) {
		return "", "", errors.New("patch target does not match paths")
	}
	if err := VerifyContainedPath(root, patch.Path()); err != nil {
		return "", "", err
	}
	if guard != nil {
		if err := guard(patch.Path()); err != nil {
			return "", "", err
		}
	}
	runCtx, cancel := context.WithTimeout(ctx, applyTimeout)
	defer cancel()
	cmd := cmdFactory(runCtx, root, args...)
	cmd.Stdin = strings.NewReader(patch.Body())
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		if runCtx.Err() != nil {
			err = fmt.Errorf("git apply timed out after %s", applyTimeout)
		}
		return out.String(), errb.String(), err
	}
	return out.String(), errb.String(), nil
}

// ConflictFiles parses the files git lists under "would be overwritten" or as CONFLICT lines.
func ConflictFiles(out string) []string {
	var files []string
	listing := false
	for _, line := range strings.Split(out, "\n") {
		switch {
		case strings.Contains(line, "would be overwritten"):
			listing = true
		case listing && strings.HasPrefix(line, "\t"):
			files = append(files, strings.TrimSpace(line))
		case strings.HasPrefix(line, "CONFLICT"):
			if _, f, ok := strings.Cut(line, "Merge conflict in "); ok {
				files = append(files, strings.TrimSpace(f))
			}
		default:
			listing = false
		}
	}
	slices.Sort(files)
	return slices.Compact(files)
}
