package assistantskills

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/cases"
	"golang.org/x/text/unicode/norm"

	"github.com/nwverse/persona/server/internal/identity"
)

// Plugin skills (docs/extensions/extensions.md "Assistant"): skills from the hub's plugins, kept on this machine in PluginDir as the hub
// sends them (assistant.prepare) and copied into the assistant's directory like the built-in ones. The user's own
// skill of the same name wins.

// PluginSkill is a plugin's skill as the hub sends it; Files only when this machine does not have its Digest yet.
// Programs name the programs it carries for this machine's platform, each at ProgramFile in Files (#16265); a skill
// with programs has a ProgramSkillDigest and is kept only when its Files hash to it. A hub before them sends none, and
// a node before them ignores the field and keeps the files as they come (bin/ is executable either way).
//
// Granted: the manager grants this skill a built-in's place (skillgrants.go); the node takes it only for the extension
// and programs its own table names. A manager before it sends none, and a node before it ignores the field and keeps
// the built-in.
type PluginSkill struct {
	Name     string            `json:"name"`
	Plugin   string            `json:"plugin"`
	Digest   string            `json:"digest"`
	Files    map[string][]byte `json:"files,omitempty"`
	Programs []string          `json:"programs,omitempty"`
	Granted  bool              `json:"granted,omitempty"`
}

// SkillDigest is the digest of a plugin skill without programs, as the hub has always computed it: its files' names
// and contents, in name order, each name followed by a NUL. It only tells a changed skill from the one kept here: the
// boundary between one file's contents and the next file's name is not marked, so two different sets of files can
// share it (#16265). Kept as it is so that the skills of every hub and node before keep their digests; a skill with
// programs uses ProgramSkillDigest.
func SkillDigest(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	h := sha256.New()
	for _, n := range names {
		h.Write([]byte(n))
		h.Write([]byte{0})
		h.Write(files[n])
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

// programDigestPrefix marks a ProgramSkillDigest, so that it is never mistaken for a SkillDigest.
const programDigestPrefix = "p2-"

// programDigestDomain begins what ProgramSkillDigest hashes.
const programDigestDomain = "persona plugin skill with programs/2\n"

// ProgramSkillDigest is the digest of a plugin skill with programs, on which the node keeps its programs: "p2-" and the
// SHA-256 (in full) of the files encoded so that one set of files has one encoding only: the number of files, then in
// name order each name's length, the name, the contents' length and the contents, every length 8 bytes big-endian.
func ProgramSkillDigest(files map[string][]byte) string {
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	slices.Sort(names)
	h := sha256.New()
	h.Write([]byte(programDigestDomain))
	var n [8]byte
	length := func(l int) {
		binary.BigEndian.PutUint64(n[:], uint64(l))
		h.Write(n[:])
	}
	length(len(names))
	for _, name := range names {
		length(len(name))
		h.Write([]byte(name))
		length(len(files[name]))
		h.Write(files[name])
	}
	return programDigestPrefix + hex.EncodeToString(h.Sum(nil))
}

// ProgramFile is where program name is in a skill on a computer of goos: bin/<name>, bin/<name>.exe on Windows (as
// extension.SkillProgramFile places it).
func ProgramFile(name, goos string) string {
	if goos == "windows" {
		return "bin/" + name + ".exe"
	}
	return "bin/" + name
}

// programsMost is the most programs a plugin skill may carry (extension.SkillProgramsMost).
const programsMost = 2

// validProgramName is a skill program's name as the manifest allows it: a-z0-9-, starting with a letter, at most 32.
func validProgramName(name string) bool {
	if name == "" || len(name) > 32 || name[0] < 'a' || name[0] > 'z' || windowsReserved(name) {
		return false
	}
	return strings.IndexFunc(name, func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9' || r == '-') }) < 0
}

// checkProgramNames holds a skill's programs to what the manifest allows: at most programsMost, each a valid name.
func checkProgramNames(s PluginSkill) error {
	if len(s.Programs) > programsMost {
		return fmt.Errorf("plugin skill %s: more than %d programs", s.Name, programsMost)
	}
	for _, name := range s.Programs {
		if !validProgramName(name) {
			return fmt.Errorf("plugin skill %s: %q is not a program name", s.Name, name)
		}
	}
	return nil
}

// checkProgramFiles holds the files of a skill with programs to what the hub sent: every program at its ProgramFile
// for goos and the files hashing to the skill's ProgramSkillDigest, so a skill whose bytes changed on the way is not
// kept. A digest of another form (a SkillDigest) is refused: it cannot vouch for the bytes. every holds a skill
// without programs to the same (the Agents' skills, ApplyAgentSkills, are all checked).
func checkProgramFiles(s PluginSkill, goos string, every bool) error {
	if (len(s.Programs) == 0 && !every) || s.Files == nil {
		return nil
	}
	if !strings.HasPrefix(s.Digest, programDigestPrefix) {
		return fmt.Errorf("plugin skill %s: digest %s is not a program skill's (%s…)", s.Name, s.Digest, programDigestPrefix)
	}
	for _, name := range s.Programs {
		if _, ok := s.Files[ProgramFile(name, goos)]; !ok {
			return fmt.Errorf("plugin skill %s: program %s is not at %s", s.Name, name, ProgramFile(name, goos))
		}
	}
	if got := ProgramSkillDigest(s.Files); got != s.Digest {
		return fmt.Errorf("plugin skill %s: files hash to %s, not its digest %s", s.Name, got, s.Digest)
	}
	return nil
}

const pluginStamp = ".persona-plugin" // in each plugin skill: "<plugin> <digest>"

// PluginDir is where this machine keeps the plugins' skills (PERSONA_PLUGIN_SKILLS_DIR elsewhere, for tests).
func PluginDir() string {
	if d := identity.Getenv("PERSONA_PLUGIN_SKILLS_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(identity.DataDir(home), "plugin-skills")
}

// validPluginSkillName restricts a plugin skill directory name to a single safe path segment
// that cannot traverse directories, target the root ("/"), collide with dotfiles, contain
// whitespace/controls, or inject delimiters into .persona-extension-skills.
func validPluginSkillName(name string) bool {
	if name == "" || len(name) > 255 || !utf8.ValidString(name) || strings.HasPrefix(name, ".") {
		return false
	}
	if name == "." || name == ".." || filepath.Base(name) != name || strings.TrimRight(name, ". ") != name || windowsReserved(name) {
		return false
	}
	if strings.ContainsAny(name, `/\:,=<>|"?*`) || strings.IndexFunc(name, func(r rune) bool {
		return unicode.IsControl(r) || unicode.IsSpace(r)
	}) >= 0 {
		return false
	}
	return true
}

// validStampField ensures plugin and digest tokens written into .persona-plugin and
// .persona-extension-skills are non-empty and cannot inject delimiters (comma, equals,
// whitespace, or controls).
func validStampField(s string) bool {
	if s == "" || len(s) > 256 || !utf8.ValidString(s) {
		return false
	}
	for _, r := range s {
		if r == ',' || r == '=' || unicode.IsControl(r) || unicode.IsSpace(r) {
			return false
		}
	}
	return true
}

func validPluginRelPath(rel string) (string, error) {
	if rel == "" || strings.HasSuffix(rel, "/") {
		return "", errors.New("not a file path")
	}
	name, err := archivePath(rel)
	if err != nil {
		return "", err
	}
	for _, part := range strings.Split(name, "/") {
		if strings.HasPrefix(strings.ToLower(part), ".persona-") || strings.EqualFold(part, legacyStamp) {
			return "", errors.New("reserved stamp path")
		}
	}
	return name, nil
}

func foldPathKey(p string) string {
	return cases.Fold().String(norm.NFC.String(p))
}

func containsFolded(names []string, target string) bool {
	key := foldPathKey(target)
	for _, name := range names {
		if foldPathKey(name) == key {
			return true
		}
	}
	return false
}

// isPluginCopy reports whether p is a real directory (not a symlink) containing a regular
// pluginStamp file (not a symlink).
func isPluginCopy(p string) bool {
	if !isCopy(p) {
		return false
	}
	st, err := os.Lstat(filepath.Join(p, pluginStamp))
	return err == nil && st.Mode().IsRegular()
}

func readPluginStamp(skillDir string) (string, bool) {
	if !isPluginCopy(skillDir) {
		return "", false
	}
	b, err := os.ReadFile(filepath.Join(skillDir, pluginStamp))
	if err != nil {
		return "", false
	}
	return strings.TrimSpace(string(b)), true
}

func writeFileAtomic(path string, data []byte, perm os.FileMode) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".stamp-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		return err
	}
	if err := f.Chmod(perm); err != nil {
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}

// writeFileMode writes data to path and applies mode explicitly so a restrictive process umask (for example 0077)
// does not strip requested permissions from staged skill files and executables.
func writeFileMode(path string, data []byte, mode os.FileMode) error {
	if err := os.WriteFile(path, data, mode); err != nil {
		return err
	}
	return os.Chmod(path, mode)
}

func validatePluginSkillFiles(s PluginSkill) (map[string][]byte, error) {
	type entry struct {
		spelling string
		dir      bool
		explicit bool
	}
	seen := map[string]entry{}
	validated := make(map[string][]byte, len(s.Files))
	for rel, b := range s.Files {
		name, err := validPluginRelPath(rel)
		if err != nil {
			return nil, fmt.Errorf("plugin skill %s: %q leaves the skill", s.Name, rel)
		}
		parts := strings.Split(name, "/")
		for n := range parts {
			prefix := strings.Join(parts[:n+1], "/")
			isDir := n < len(parts)-1
			explicit := n == len(parts)-1
			key := foldPathKey(prefix)
			if old, ok := seen[key]; ok {
				if old.spelling != prefix || old.dir != isDir || (old.explicit && explicit) {
					return nil, fmt.Errorf("plugin skill %s: conflicting path %q", s.Name, rel)
				}
				explicit = explicit || old.explicit
			}
			seen[key] = entry{prefix, isDir, explicit}
		}
		validated[name] = b
	}
	return validated, nil
}

func stagePluginSkill(dir string, s PluginSkill, files map[string][]byte) error {
	at := filepath.Join(dir, s.Name)
	tmp, err := os.MkdirTemp(dir, ".stage-*")
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	for name, b := range files {
		out := filepath.Join(tmp, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(name, ".sh") || strings.HasPrefix(name, "scripts/") || strings.HasPrefix(name, "bin/") {
			mode = 0o755
		}
		if err := writeFileMode(out, b, mode); err != nil {
			return err
		}
	}
	if err := writeFileMode(filepath.Join(tmp, pluginStamp), []byte(s.Plugin+" "+s.Digest+"\n"), 0o644); err != nil {
		return err
	}
	_ = os.RemoveAll(at)
	if err := os.Rename(tmp, at); err != nil {
		return err
	}
	renamed = true
	return nil
}

// ApplyPlugins makes PluginDir hold exactly the skills listed: those with files are written, those without are kept
// when their digest is the one here, and any other is removed. need are those listed without files that this machine
// does not have (the hub sends them again). A skill with programs whose files do not check (checkProgramFiles) is
// left as it is here and named in err, with need and the other skills applied all the same.
func ApplyPlugins(dir string, skills []PluginSkill) (need []string, err error) {
	// Validate every skill and file path before creating or mutating PluginDir so invalid input
	// has zero side effects and cannot partially modify or destroy existing plugin skills.
	validatedFiles, skip, skipped, err := checkPluginSet(skills, false)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	keepNames := make(map[string]bool, len(skills))
	keepInfos := make([]os.FileInfo, 0, len(skills))
	for idx, s := range skills {
		keepNames[s.Name] = true
		at := filepath.Join(dir, s.Name)
		if skip[idx] {
			if info, err := os.Lstat(at); err == nil {
				keepInfos = append(keepInfos, info)
			}
			continue
		}
		if s.Files == nil {
			if stamp, ok := readPluginStamp(at); !ok || stamp != s.Plugin+" "+s.Digest {
				need = append(need, s.Name)
			}
			if info, err := os.Lstat(at); err == nil {
				keepInfos = append(keepInfos, info)
			}
			continue
		}
		if err := stagePluginSkill(dir, s, validatedFiles[idx]); err != nil {
			return nil, err
		}
		if info, err := os.Lstat(at); err == nil {
			keepInfos = append(keepInfos, info)
		}
	}
	removeUnlisted(dir, keepNames, keepInfos)
	if err := writeGrants(dir, skills); err != nil {
		return need, err
	}
	return need, skipped
}

// checkPluginSet checks a set of plugin skills before anything is changed: every name a name, once (case and Unicode
// form folded), its stamp fields and program names valid, and the paths of the files sent. err refuses the whole set.
// A skill whose files do not check against its digest (checkProgramFiles; every: every skill, not only those with
// programs) is marked in skip and named in skipped: only it is left as it is. files are the validated files by index.
func checkPluginSet(skills []PluginSkill, every bool) (files []map[string][]byte, skip []bool, skipped, err error) {
	seenNames := make(map[string]bool, len(skills))
	files = make([]map[string][]byte, len(skills))
	skip = make([]bool, len(skills))
	var skippedErrs []error
	for idx, s := range skills {
		if !validPluginSkillName(s.Name) {
			return nil, nil, nil, fmt.Errorf("plugin skill %q: not a name", s.Name)
		}
		if !validStampField(s.Plugin) || !validStampField(s.Digest) {
			return nil, nil, nil, fmt.Errorf("plugin skill %q: invalid metadata", s.Name)
		}
		key := foldPathKey(s.Name)
		if seenNames[key] {
			return nil, nil, nil, fmt.Errorf("plugin skill %q: duplicate name", s.Name)
		}
		seenNames[key] = true
		if err := checkProgramNames(s); err != nil {
			return nil, nil, nil, err
		}
		if err := checkProgramFiles(s, runtime.GOOS, every); err != nil {
			// Only this skill is left as it is here (the copy kept, nothing written); the others go on.
			skippedErrs = append(skippedErrs, err)
			skip[idx] = true
			continue
		}
		if s.Files != nil {
			validated, err := validatePluginSkillFiles(s)
			if err != nil {
				return nil, nil, nil, err
			}
			files[idx] = validated
		}
	}
	return files, skip, errors.Join(skippedErrs...), nil
}

// removeUnlisted removes every skill directory in dir that is not one of keepNames, nor the same directory as one kept
// (keepInfos: a hard link or a case variant of its name).
func removeUnlisted(dir string, keepNames map[string]bool, keepInfos []os.FileInfo) {
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if !e.IsDir() || strings.HasPrefix(e.Name(), ".") || keepNames[e.Name()] {
			continue
		}
		at := filepath.Join(dir, e.Name())
		keep := false
		if info, err := os.Lstat(at); err == nil {
			for _, ki := range keepInfos {
				if os.SameFile(info, ki) {
					keep = true
					break
				}
			}
		}
		if !keep {
			_ = os.RemoveAll(at)
		}
	}
}

// pluginNames lists the plugin skills kept here.
func pluginNames(dir string) []string {
	var out []string
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if e.IsDir() && validPluginSkillName(e.Name()) {
			if _, err := os.Stat(filepath.Join(dir, e.Name(), "SKILL.md")); err == nil {
				out = append(out, e.Name())
			}
		}
	}
	return out
}

const pluginsCopied = ".persona-extension-skills" // in the assistant's skills: the plugin skills last copied in, with digests

func safeStampValue(raw string) string {
	s := strings.TrimSpace(raw)
	if len(s) > 512 || !utf8.ValidString(s) || strings.ContainsAny(s, ",=") || strings.IndexFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || (unicode.IsSpace(r) && r != ' ')
	}) >= 0 {
		sum := sha256.Sum256([]byte(s))
		return "sha256:" + hex.EncodeToString(sum[:8])
	}
	return s
}

// installPlugins copies the plugin skills from plugins into dir, except those the user has their own of; one copied
// before and no longer there is removed. The stamp (pluginsCopied) lists only skills that really are copies in dir:
// one a user's link holds is left out, so it is copied once the user's goes (#1635).
func installPlugins(dir, plugins string, mine []string) error {
	builtins := builtinNames()
	viewsGuideKey := foldPathKey(viewsGuideName)
	var want []string
	wantNames := make(map[string]bool)
	wantKeys := make(map[string]bool)
	for _, n := range pluginNames(plugins) {
		key := foldPathKey(n)
		// The granted extension's skill takes a built-in's place, whatever the user has of the name (skillgrants.go).
		if !grantedPlugin(plugins, n) && (containsFolded(mine, n) || (!yieldsToExtension(n) && containsFolded(builtins, n))) {
			continue
		}
		if wantKeys[key] {
			continue
		}
		wantNames[n] = true
		wantKeys[key] = true
		stamp, _ := readPluginStamp(filepath.Join(plugins, n))
		want = append(want, n+"="+safeStampValue(stamp))
	}
	line := strings.Join(want, ",")
	stampFile := filepath.Join(dir, pluginsCopied)
	var old []byte
	stampStat, stampErr := os.Lstat(stampFile)
	if stampErr == nil && stampStat.Mode().IsRegular() {
		old, _ = os.ReadFile(stampFile)
	}
	if (stampErr != nil || stampStat.Mode().IsRegular()) && strings.TrimSpace(string(old)) == line && slices.IndexFunc(want, func(w string) bool {
		n, _, _ := strings.Cut(w, "=")
		return !isCopy(filepath.Join(dir, n))
	}) < 0 && assistantGrantedCopiesHold(dir, plugins) { // a granted copy changed here is copied in again
		return nil
	}
	for _, entry := range strings.Split(strings.TrimSpace(string(old)), ",") {
		n, _, ok := strings.Cut(entry, "=")
		if !ok || !validPluginSkillName(n) {
			continue
		}
		key := foldPathKey(n)
		// With no local command, installBuiltins cannot overwrite a revoked grant. Remove its stamped copy here.
		restored := !builtinRules[n].missingCommand && !yieldsToExtension(n) && containsFolded(builtins, n)
		if wantNames[n] || key == viewsGuideKey || restored {
			continue
		}
		at := filepath.Join(dir, n)
		if isPluginCopy(at) {
			_ = os.RemoveAll(at)
		}
	}
	var copied []string
	for _, w := range want {
		n, _, _ := strings.Cut(w, "=")
		if err := copyDir(filepath.Join(plugins, n), filepath.Join(dir, n)); err != nil {
			return err
		}
		if isCopy(filepath.Join(dir, n)) { // not when a user's link holds the name
			copied = append(copied, w)
		}
	}
	return writeFileAtomic(stampFile, []byte(strings.Join(copied, ",")+"\n"), 0o644)
}

// isCopy: p is a directory of its own, not a link.
func isCopy(p string) bool {
	st, err := os.Lstat(p)
	return err == nil && st.IsDir()
}

// copyDir replaces to with a copy of from.
func copyDir(from, to string) error {
	tmp, err := os.MkdirTemp(filepath.Dir(to), ".stage-*")
	if err != nil {
		return err
	}
	renamed := false
	defer func() {
		if !renamed {
			_ = os.RemoveAll(tmp)
		}
	}()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	err = filepath.WalkDir(from, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, p)
		out := filepath.Join(tmp, rel)
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		if !d.Type().IsRegular() {
			return errors.New(p + ": not a regular file")
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return writeFileMode(out, b, info.Mode().Perm())
	})
	if err != nil {
		return err
	}
	if st, err := os.Lstat(to); err == nil && st.Mode()&os.ModeSymlink != 0 {
		if _, err := os.Stat(to); err == nil {
			return nil // the user's link: theirs wins
		}
		_ = os.Remove(to) // a link to a user's skill that is gone: the plugin's takes the name
	}
	_ = os.RemoveAll(to)
	if err := os.Rename(tmp, to); err != nil {
		return err
	}
	renamed = true
	return nil
}
