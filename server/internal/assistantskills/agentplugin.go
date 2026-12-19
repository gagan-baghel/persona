package assistantskills

import (
	"bytes"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"
)

// The Agents' plugin (claude --plugin-dir, node/agentplugin.go) lives in versioned directories under the node's
// agent-plugin directory, root/<version>/, since #16265. Each is written once and never changed in place: a session
// started with --plugin-dir root/<version> keeps the skills, and the exact script path its no-ask rule names, while a
// newer binary, or a new set of extension skills (agentskills.go), writes the next version beside it. The version is
// the built-ins' hash (builtinVersion) while there are no extension skills, and a hash of both once there are
// (agentPluginVersion). A new start or a resume takes the current one (PluginPath). The current version and the
// pluginKeep - 1 before it are kept; older ones, and the unversioned plugin nodes before #16265 wrote into root itself,
// are removed best-effort.

// pluginManifest is the plugin's .claude-plugin/plugin.json.
const pluginManifest = `{
  "name": "persona",
  "description": "Persona's skills for the agents it starts (docs/assistant/office.md)",
  "version": "%s"
}
`

const (
	pluginVersions = ".persona-plugin-versions" // in root: the versions written there, newest first, one per line
	// pluginKeep is how many versions stay: the current one and those before it, which sessions started earlier still
	// load. More than two since extension skills change more often than the binary (#16265).
	pluginKeep = 3
	// unversionedPlugin stands for the plugin a node before #16265 wrote into root itself, in pluginVersions.
	unversionedPlugin = "."
	// stagingFor is how long a staging directory may stay before WritePlugin takes it for a crashed writer's.
	stagingFor = time.Hour
)

// pluginMu makes each write of the plugin (WritePlugin, ApplyAgentSkills) one step in this process, and the lock on
// pluginLock in root one step among processes (holdPlugin).
var pluginMu sync.Mutex

// pluginLock is the file in root whose lock a writer of the plugin holds: without it, a `personad node doctor --fix`
// that read the store before the node changed it could prune the version the node had just written.
const pluginLock = ".persona-plugin-lock"

// holdPlugin makes root the node's own directory and holds the plugin's locks (pluginMu, pluginLock) until the
// returned function is called.
func holdPlugin(root string) (func(), error) {
	pluginMu.Lock()
	if err := ownRoot(root); err != nil {
		pluginMu.Unlock()
		return nil, err
	}
	unlock, err := lockPluginRoot(filepath.Join(root, pluginLock))
	if err != nil {
		pluginMu.Unlock()
		return nil, err
	}
	return func() { unlock(); pluginMu.Unlock() }, nil
}

// PluginPath is the directory of the current version of the plugin under root: what a start passes to --plugin-dir.
// It is the newest version WritePlugin recorded that is still a directory of its own with this binary's built-ins
// (the current one, unless something removed it); otherwise the built-ins' version, as before there were extension
// skills. It reads a few small files, never the skills.
func PluginPath(root string) string {
	if b, ok := readRegular(filepath.Join(root, pluginVersions)); ok {
		for _, v := range strings.Fields(string(b)) {
			if !pluginVersionName(v) {
				continue
			}
			dir := filepath.Join(root, v)
			if stamp, ok := readRegular(filepath.Join(dir, builtinStamp)); ok && isCopy(dir) && strings.TrimSpace(string(stamp)) == builtinVersion() {
				return dir
			}
		}
	}
	return filepath.Join(root, builtinVersion())
}

// pluginFiles are the files of the plugin version that holds the built-ins and the extension skills, by slash path
// inside its version directory, and those of them written executable.
func pluginFiles(version string, skills []agentPluginSkill) (map[string][]byte, map[string]bool) {
	files := map[string][]byte{
		builtinStamp:                 []byte(builtinVersion() + "\n"),
		".claude-plugin/plugin.json": []byte(fmt.Sprintf(pluginManifest, version)),
	}
	exec := map[string]bool{}
	var extNames, grantedNames, grants []string
	for _, s := range skills {
		extNames = append(extNames, s.name)
		if s.granted {
			grantedNames = append(grantedNames, s.name)
			grants = append(grants, grantEntry{s.name, s.plugin, s.digest}.line())
		}
	}
	if len(grants) > 0 { // the record NoAskPluginPrograms reads; a version without grants has none, as before
		files[grantedVersionFile] = []byte(strings.Join(grants, "\n") + "\n")
	}
	for _, name := range ForAgents {
		if yieldsToExtension(name) && containsFolded(extNames, name) || containsFolded(grantedNames, name) {
			continue // an extension's skill of the name takes its place: one it yields to, or the granted one
		}
		_ = fs.WalkDir(builtin, name, func(p string, d fs.DirEntry, err error) error {
			if err == nil && !d.IsDir() {
				b, _ := fs.ReadFile(builtin, p)
				files["skills/"+p] = b
				exec["skills/"+p] = strings.HasSuffix(p, ".sh")
			}
			return err
		})
	}
	for _, s := range skills {
		for rel, b := range s.files {
			files["skills/"+s.name+"/"+rel] = b
			exec["skills/"+s.name+"/"+rel] = skillExecutable(rel)
		}
	}
	return files, exec
}

// PluginIssues says what differs between root and what WritePlugin would make there, as slash-separated paths under
// root: nil when the current version is in place. "missing" alone when there is no current version; "unversioned" alone
// when only the plugin of a node before #16265 is there; "not a directory <version>" when the current version's path
// is a link or a file, which the node did not write; "not current <version>" when another version is recorded as the
// current one. It reads, never writes.
func PluginIssues(root string) []string {
	skills := keptAgentSkills(root)
	version := agentPluginVersion(skills)
	issues := versionIssues(root, version, skills)
	if len(issues) == 0 {
		if b, ok := readRegular(filepath.Join(root, pluginVersions)); ok {
			if fields := strings.Fields(string(b)); len(fields) == 0 || fields[0] != version {
				issues = append(issues, "not current "+version)
			}
		}
	}
	return issues
}

// versionIssues says what differs between root/version and the plugin version that holds skills.
func versionIssues(root, version string, skills []agentPluginSkill) []string {
	dir := filepath.Join(root, version)
	if _, err := os.Lstat(dir); err != nil {
		if hasUnversionedPlugin(root) {
			return []string{"unversioned"}
		}
		return []string{"missing"}
	}
	if !isCopy(dir) {
		return []string{"not a directory " + version}
	}
	var issues []string
	files, _ := pluginFiles(version, skills)
	for rel, b := range files {
		got, ok := readRegular(filepath.Join(dir, filepath.FromSlash(rel)))
		switch {
		case !ok:
			issues = append(issues, "missing "+version+"/"+rel)
		case !bytes.Equal(got, b):
			issues = append(issues, "differs "+version+"/"+rel)
		}
	}
	slices.Sort(issues)
	return issues
}

// hasUnversionedPlugin: root holds the plugin a node before #16265 wrote there.
func hasUnversionedPlugin(root string) bool {
	_, ok := readRegular(filepath.Join(root, ".claude-plugin", "plugin.json"))
	return ok
}

// WritePlugin makes PluginPath(root) the Claude Code plugin the Agents Persona starts load: the ForAgents built-in
// skills and the extensions' skills kept in the store (agentskills.go) under skills/. It writes the version only when
// it is not in place (versionIssues), staged beside it and renamed in whole, so a session never sees half of one; a
// version already in place is never touched. Then it records the version as the current one and removes the versions
// before the ones it keeps (prunePlugins).
func WritePlugin(root string) error {
	release, err := holdPlugin(root)
	if err != nil {
		return err
	}
	defer release()
	return writePlugin(root)
}

// ownRoot makes root a directory of the node's own: a link or a file there is removed first.
func ownRoot(root string) error {
	if st, err := os.Lstat(root); err == nil && !st.IsDir() {
		if err := os.Remove(root); err != nil { // a link or a file: not the node's directory
			return err
		}
	}
	return os.MkdirAll(root, 0o755)
}

// writePlugin is WritePlugin with the plugin's locks held (holdPlugin).
func writePlugin(root string) error {
	skills := keptAgentSkills(root)
	version := agentPluginVersion(skills)
	if len(versionIssues(root, version, skills)) != 0 {
		if err := writePluginVersion(root, version, skills); err != nil {
			return err
		}
	}
	return prunePlugins(root, version)
}

func writePluginVersion(root, version string, skills []agentPluginSkill) error {
	dir := filepath.Join(root, version)
	tmp, err := os.MkdirTemp(root, ".stage-*")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	if err := os.Chmod(tmp, 0o755); err != nil {
		return err
	}
	files, exec := pluginFiles(version, skills)
	for rel, b := range files {
		out := filepath.Join(tmp, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
			return err
		}
		mode := os.FileMode(0o644)
		if exec[rel] {
			mode = 0o755
		}
		if err := writeFileMode(out, b, mode); err != nil {
			return err
		}
	}
	if _, err := os.Lstat(dir); err == nil {
		if len(versionIssues(root, version, skills)) == 0 {
			return nil // another writer (a node start, doctor --fix) put the same version in meanwhile
		}
		// A damaged or foreign copy of this version: moved aside first, as a running session may still read it.
		old, err := os.MkdirTemp(root, ".old-*")
		if err != nil {
			return err
		}
		_ = os.Remove(old)
		if err := os.Rename(dir, old); err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(old) }()
	}
	return os.Rename(tmp, dir)
}

// prunePlugins records the current version first in root's pluginVersions, with the ones before it after it (pluginKeep
// in all), and removes every other version under root, the unversioned plugin among them once it is not one of those
// kept, and what interrupted writers left. Removal is best-effort: a file in use stays (Windows) until the next time.
func prunePlugins(root, current string) error {
	var written []string
	if b, ok := readRegular(filepath.Join(root, pluginVersions)); ok {
		written = strings.Fields(string(b))
	} else if hasUnversionedPlugin(root) {
		written = []string{unversionedPlugin}
	}
	keep := []string{current}
	for _, v := range written {
		if len(keep) < pluginKeep && !slices.Contains(keep, v) && (v == unversionedPlugin || pluginVersionName(v)) {
			keep = append(keep, v)
		}
	}
	if !slices.Equal(written, keep) {
		if err := writeFileAtomic(filepath.Join(root, pluginVersions), []byte(strings.Join(keep, "\n")+"\n"), 0o644); err != nil {
			return err
		}
	}
	entries, _ := os.ReadDir(root)
	for _, e := range entries {
		name, at := e.Name(), filepath.Join(root, e.Name())
		switch {
		case strings.HasPrefix(name, ".old-"):
			_ = os.RemoveAll(at)
		case strings.HasPrefix(name, ".stage-"):
			if info, err := e.Info(); err == nil && time.Since(info.ModTime()) > stagingFor {
				_ = os.RemoveAll(at)
			}
		case pluginVersionName(name) && !slices.Contains(keep, name):
			_ = os.RemoveAll(at)
		}
	}
	if !slices.Contains(keep, unversionedPlugin) {
		for _, rel := range []string{".claude-plugin", "skills", builtinStamp} {
			_ = os.RemoveAll(filepath.Join(root, rel))
		}
	}
	// What a node before #16265 left beside root when its swap was interrupted.
	_ = os.RemoveAll(root + ".new")
	_ = os.RemoveAll(root + ".old")
	return nil
}

// pluginVersionName: name is a version directory's name, builtinVersion's form (12 lower-case hex digits).
func pluginVersionName(name string) bool {
	return len(name) == 12 && strings.IndexFunc(name, func(r rune) bool { return !(r >= '0' && r <= '9' || r >= 'a' && r <= 'f') }) < 0
}
