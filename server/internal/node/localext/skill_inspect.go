package localext

import (
	"cmp"
	"context"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	SkillInspectFileLimit = 256 << 10
	skillInspectMaxFiles  = 100
	skillInspectMaxVisits = 512
)

// OpenInRoot opens path inside an os.Root without blocking or following links
// (the node supplies its platform-specific implementation).
type OpenInRoot func(root *os.Root, path string) (*os.File, error)

// InspectDiskSkill walks a skill directory that is already canonicalized and
// fills out with the files and the requested active file. It is the pure,
// read-only half of the skills.inspect node RPC; the *Node method resolves the
// skill directory and the catalog.
func InspectDiskSkill(ctx context.Context, dir, file string, out *assistantwire.SkillInspection, openInRoot OpenInRoot) {
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return
	}
	root, err := os.OpenRoot(realDir)
	if err != nil {
		return
	}
	defer root.Close()
	open := func(name string) (fs.File, error) {
		real, err := filepath.EvalSymlinks(filepath.Join(realDir, filepath.FromSlash(name)))
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(realDir, real)
		if err != nil || !assistantwire.ValidSkillInspectFile(filepath.ToSlash(rel)) {
			return nil, fs.ErrPermission
		}
		if st, err := root.Lstat(rel); err != nil || !st.Mode().IsRegular() {
			return nil, fs.ErrPermission
		}
		// Root keeps the open confined even if a path changes after canonicalization.
		return openInRoot(root, rel)
	}
	InspectSkillFiles(ctx, root.FS(), open, file, out)
}

// InspectSkillFiles enumerates a bounded skill file tree and reads the active
// file as UTF-8 text.
func InspectSkillFiles(ctx context.Context, files fs.FS, open func(string) (fs.File, error), file string, out *assistantwire.SkillInspection) {
	add := func(path string) bool {
		content, size, ok := ReadSkillText(open, path)
		if !ok {
			return false
		}
		out.Files = append(out.Files, assistantwire.SkillInspectFile{Path: path, SizeBytes: size})
		out.TotalBytes += size
		if path == file {
			out.Status = assistantwire.SkillInspectReady
			out.ActiveFile, out.Content, out.ContentBytes = path, string(content), size
			out.Truncated = int64(len(content)) < size
		}
		return true
	}
	if !add(assistantwire.SkillInspectEntry) {
		return
	}
	const refs = assistantwire.SkillInspectRefs
	if st, err := fs.Lstat(files, refs); err != nil || !st.IsDir() {
		return
	}
	visits := 0
	_ = fs.WalkDir(files, refs, func(path string, entry fs.DirEntry, err error) error {
		if ctx.Err() != nil || len(out.Files) == skillInspectMaxFiles || visits == skillInspectMaxVisits {
			return fs.SkipAll
		}
		visits++
		if err != nil || path == refs {
			return nil
		}
		if !assistantwire.ValidSkillInspectFile(path) {
			if entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if entry.Type().IsRegular() || entry.Type()&fs.ModeSymlink != 0 {
			add(path)
		}
		return nil
	})
	slices.SortFunc(out.Files[1:], func(a, b assistantwire.SkillInspectFile) int { return cmp.Compare(a.Path, b.Path) })
}

// ReadSkillText reads one bounded file and rejects binary/control content.
func ReadSkillText(open func(string) (fs.File, error), path string) ([]byte, int64, bool) {
	f, err := open(path)
	if err != nil {
		return nil, 0, false
	}
	defer f.Close()
	st, err := f.Stat()
	if err != nil || !st.Mode().IsRegular() {
		return nil, 0, false
	}
	raw, err := io.ReadAll(io.LimitReader(f, SkillInspectFileLimit))
	if err != nil {
		return nil, 0, false
	}
	size := int64(len(raw))
	if len(raw) == SkillInspectFileLimit {
		size = max(size, st.Size())
	}
	for offset := 0; offset < len(raw); {
		r, width := utf8.DecodeRune(raw[offset:])
		if r == utf8.RuneError && width == 1 {
			if size > int64(len(raw)) && !utf8.FullRune(raw[offset:]) {
				return raw[:offset], size, true
			}
			return nil, 0, false
		}
		if unicode.IsControl(r) && r != '\n' && r != '\r' && r != '\t' && r != '\f' {
			return nil, 0, false
		}
		offset += width
	}
	return raw, size, true
}
