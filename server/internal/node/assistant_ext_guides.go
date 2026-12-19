package node

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/nodeproto"
)

const (
	extGuidesSkillDir     = "persona-ext-guides"
	extGuidesRefSubdir    = "references"
	extGuidesMarkerFile   = ".persona-ext-guides-managed"
	extGuidesMarkerHeader = "# Managed by Persona: persona-ext-guides"
)

var extGuidesRuntimeDirs = []string{".claude", ".agents"}

// syncExtensionGuideFiles materializes managed 1-hop extension guide reference files under both
// <cwd>/.claude/skills/persona-ext-guides/references/<file> and
// <cwd>/.agents/skills/persona-ext-guides/references/<file>.
//
// When guides is empty, previously managed reference files and empty managed directories are cleaned up
// without touching unmanaged user files or symlinks.
// Any invalid filename, symlink, unmanaged directory/file conflict, or I/O error fails closed so the
// caller falls back cleanly to full inline instructions without modifying user-owned files.
func syncExtensionGuideFiles(cwd string, guides []nodeproto.ExtensionGuideFile) error {
	if cwd == "" {
		return fmt.Errorf("empty assistant directory")
	}
	if len(guides) == 0 {
		return cleanupExtensionGuideFiles(cwd)
	}
	wanted, sortedNames, err := validateExtensionGuides(guides)
	if err != nil {
		return err
	}
	// Pre-validate every runtime root before writing anything so a conflict in .agents never leaves
	// partial writes in .claude.
	existingManaged := make(map[string]map[string]bool, len(extGuidesRuntimeDirs))
	for _, rt := range extGuidesRuntimeDirs {
		managed, err := inspectExtensionGuideRoot(cwd, rt, wanted)
		if err != nil {
			return err
		}
		existingManaged[rt] = managed
	}

	markerBytes := formatExtGuidesMarker(sortedNames)
	for _, rt := range extGuidesRuntimeDirs {
		skillDir := filepath.Join(cwd, rt, "skills", extGuidesSkillDir)
		refDir := filepath.Join(skillDir, extGuidesRefSubdir)
		if err := os.MkdirAll(refDir, 0o700); err != nil {
			return err
		}
		// Write or update managed marker first (or keep existing union until stale files are removed)
		// so ownership is always recorded on disk.
		unionNames := mergeSortedNames(sortedNames, existingManaged[rt])
		if err := writeIfChanged(filepath.Join(skillDir, extGuidesMarkerFile), formatExtGuidesMarker(unionNames)); err != nil {
			return err
		}
		for _, name := range sortedNames {
			if err := writeIfChanged(filepath.Join(refDir, name), []byte(wanted[name])); err != nil {
				return err
			}
		}
		for oldName := range existingManaged[rt] {
			if _, keep := wanted[oldName]; keep {
				continue
			}
			oldPath := filepath.Join(refDir, oldName)
			fi, err := os.Lstat(oldPath)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if fi.Mode()&os.ModeSymlink != 0 || !fi.Mode().IsRegular() {
				return fmt.Errorf("refusing to remove non-regular extension guide %s", oldPath)
			}
			if err := os.Remove(oldPath); err != nil && !errors.Is(err, os.ErrNotExist) {
				return err
			}
		}
		if err := writeIfChanged(filepath.Join(skillDir, extGuidesMarkerFile), markerBytes); err != nil {
			return err
		}
	}
	return nil
}

func cleanupExtensionGuideFiles(cwd string) error {
	var firstErr error
	for _, rt := range extGuidesRuntimeDirs {
		if err := cleanupExtensionGuideRoot(cwd, rt); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

func cleanupExtensionGuideRoot(cwd, rt string) error {
	if err := ensureNoSymlinkPrefix(cwd, rt, "skills"); err != nil {
		return err
	}
	skillDir := filepath.Join(cwd, rt, "skills", extGuidesSkillDir)
	fi, err := os.Lstat(skillDir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if fi.Mode()&os.ModeSymlink != 0 || !fi.IsDir() {
		return nil // unmanaged user file or symlink: never touch
	}
	markerPath := filepath.Join(skillDir, extGuidesMarkerFile)
	managed, ok, err := readExtGuidesMarker(markerPath)
	if err != nil || !ok {
		return err // missing or unrecognized marker: unmanaged user directory, leave untouched
	}
	refDir := filepath.Join(skillDir, extGuidesRefSubdir)
	if rfi, err := os.Lstat(refDir); err == nil && rfi.Mode()&os.ModeSymlink == 0 && rfi.IsDir() {
		for name := range managed {
			if !validExtGuideFileName(name) {
				continue
			}
			p := filepath.Join(refDir, name)
			if efi, lerr := os.Lstat(p); lerr == nil && efi.Mode()&os.ModeSymlink == 0 && efi.Mode().IsRegular() {
				if rerr := os.Remove(p); rerr != nil && !errors.Is(rerr, os.ErrNotExist) {
					return rerr
				}
			}
		}
		_ = os.Remove(refDir) // succeeds only if empty
	}
	if err := os.Remove(markerPath); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	_ = os.Remove(skillDir) // succeeds only if empty
	return nil
}

func inspectExtensionGuideRoot(cwd, rt string, wanted map[string]string) (map[string]bool, error) {
	if err := ensureNoSymlinkPrefix(cwd, rt, "skills"); err != nil {
		return nil, err
	}
	skillDir := filepath.Join(cwd, rt, "skills", extGuidesSkillDir)
	fi, err := os.Lstat(skillDir)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]bool{}, nil
	}
	if err != nil {
		return nil, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, fmt.Errorf("extension guides path %s is a symlink", skillDir)
	}
	if !fi.IsDir() {
		return nil, fmt.Errorf("extension guides path %s is not a directory", skillDir)
	}
	markerPath := filepath.Join(skillDir, extGuidesMarkerFile)
	managed, ok, err := readExtGuidesMarker(markerPath)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, fmt.Errorf("extension guides directory %s is not managed by Persona", skillDir)
	}
	refDir := filepath.Join(skillDir, extGuidesRefSubdir)
	rfi, err := os.Lstat(refDir)
	if errors.Is(err, os.ErrNotExist) {
		return managed, nil
	}
	if err != nil {
		return nil, err
	}
	if rfi.Mode()&os.ModeSymlink != 0 || !rfi.IsDir() {
		return nil, fmt.Errorf("extension guides references path %s is not a regular directory", refDir)
	}
	for name := range wanted {
		target := filepath.Join(refDir, name)
		tfi, terr := os.Lstat(target)
		if errors.Is(terr, os.ErrNotExist) {
			continue
		}
		if terr != nil {
			return nil, terr
		}
		if tfi.Mode()&os.ModeSymlink != 0 {
			return nil, fmt.Errorf("extension guide file %s is a symlink", target)
		}
		if !tfi.Mode().IsRegular() {
			return nil, fmt.Errorf("extension guide file %s is not a regular file", target)
		}
		if !managed[name] {
			return nil, fmt.Errorf("extension guide file %s already exists and is not managed by Persona", target)
		}
	}
	return managed, nil
}

func ensureNoSymlinkPrefix(base string, parts ...string) error {
	cur := base
	for _, p := range parts {
		cur = filepath.Join(cur, p)
		fi, err := os.Lstat(cur)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("path %s is a symlink", cur)
		}
		if !fi.IsDir() {
			return fmt.Errorf("path %s is not a directory", cur)
		}
	}
	return nil
}

func validateExtensionGuides(guides []nodeproto.ExtensionGuideFile) (map[string]string, []string, error) {
	wanted := make(map[string]string, len(guides))
	names := make([]string, 0, len(guides))
	for _, g := range guides {
		if !validExtGuideFileName(g.FileName) {
			return nil, nil, fmt.Errorf("invalid extension guide file name %q", g.FileName)
		}
		if _, dup := wanted[g.FileName]; dup {
			return nil, nil, fmt.Errorf("duplicate extension guide file name %q", g.FileName)
		}
		wanted[g.FileName] = g.Content
		names = append(names, g.FileName)
	}
	slices.Sort(names)
	return wanted, names, nil
}

func validExtGuideFileName(name string) bool {
	if len(name) <= 3 || !strings.HasSuffix(name, ".md") {
		return false
	}
	if strings.HasPrefix(name, ".") || strings.Contains(name, "..") ||
		strings.ContainsAny(name, `/\`) || strings.ContainsRune(name, 0) ||
		filepath.Base(name) != name {
		return false
	}
	stem := strings.TrimSuffix(name, ".md")
	if stem == "" {
		return false
	}
	for _, r := range stem {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '.' || r == '_' || r == '-') {
			return false
		}
	}
	return true
}

func readExtGuidesMarker(markerPath string) (map[string]bool, bool, error) {
	fi, err := os.Lstat(markerPath)
	if errors.Is(err, os.ErrNotExist) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	if fi.Mode()&os.ModeSymlink != 0 {
		return nil, false, fmt.Errorf("extension guides marker %s is a symlink", markerPath)
	}
	if !fi.Mode().IsRegular() {
		return nil, false, fmt.Errorf("extension guides marker %s is not a regular file", markerPath)
	}
	raw, err := os.ReadFile(markerPath)
	if err != nil {
		return nil, false, err
	}
	lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
	if len(lines) == 0 || strings.TrimSpace(lines[0]) != extGuidesMarkerHeader {
		return nil, false, nil
	}
	managed := make(map[string]bool, max(0, len(lines)-1))
	for _, line := range lines[1:] {
		name := strings.TrimSpace(line)
		if name != "" && validExtGuideFileName(name) {
			managed[name] = true
		}
	}
	return managed, true, nil
}

func formatExtGuidesMarker(names []string) []byte {
	var b strings.Builder
	b.WriteString(extGuidesMarkerHeader)
	b.WriteByte('\n')
	for _, name := range names {
		b.WriteString(name)
		b.WriteByte('\n')
	}
	return []byte(b.String())
}

func mergeSortedNames(a []string, b map[string]bool) []string {
	seen := make(map[string]bool, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for s := range b {
		if !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	slices.Sort(out)
	return out
}
