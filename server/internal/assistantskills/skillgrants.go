package assistantskills

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
)

// Granted skills (#16265, docs/assistant/office.md "From the office extension"): a built-in skill whose rule names a
// grant (builtinRules) gives its place to that one extension's skill of the same name once the manager grants it. The
// manager decides (an official market package, extmgr officialPackage) and says so with PluginSkill.Granted /
// nodeproto.AgentSkill.Granted; the node takes a grant only for the extension and programs its own table names, keeps
// a record of what it took beside the copies (never inside a skill, whose digest covers every file), and lets the
// granted programs run without a card only at the exact path it wrote, while the copy there still hashes to the
// granted digest (NoAskPrograms). Without a grant the built-in keeps its name: no other extension's skill, no data
// skill and no user's skill takes it.

// skillGrantsFile is the record of the grants taken, in a directory of plugin skills (PluginDir, the Agents' store) and
// in a version of the Agents' plugin (grantedVersionFile): one line "<name> <extension> <digest>" each.
const skillGrantsFile = ".persona-skill-grants"

// grantedVersionFile is skillGrantsFile as a version of the Agents' plugin carries it, beside its skills/.
const grantedVersionFile = ".persona-grants"

// grantEntry is one grant the node took: skill name, its extension and the digest of the copy granted.
type grantEntry struct{ name, plugin, digest string }

func (e grantEntry) line() string { return e.name + " " + e.plugin + " " + e.digest }

// grantOf is the grant of the built-in skill named exactly name; nil when it has none.
func grantOf(name string) *skillGrant { return builtinRules[name].grant }

// SkillGrant says whether name is, once case and Unicode form are folded, the name of a built-in skill another
// extension may be granted: then skill is the built-in's own name, extension the one extension that may take it and
// programs those of its programs that run without asking. Every other extension's skill of that name is left out
// (extmgr), as is a data skill of it.
func SkillGrant(name string) (skill, extension string, programs []string, ok bool) {
	key := foldPathKey(name)
	for n, rule := range builtinRules {
		if rule.grant != nil && foldPathKey(n) == key {
			return n, rule.grant.extension, slices.Clone(rule.grant.programs), true
		}
	}
	return "", "", nil, false
}

// grantTaken says whether the node takes the grant s carries: the manager granted it, the node's table names s's
// extension for s's exact name, s carries every program the table names, and its digest is a ProgramSkillDigest.
func grantTaken(s PluginSkill) bool {
	g := grantOf(s.Name)
	if !s.Granted || g == nil || s.Plugin != g.extension || !strings.HasPrefix(s.Digest, programDigestPrefix) {
		return false
	}
	for _, p := range g.programs {
		if !slices.Contains(s.Programs, p) {
			return false
		}
	}
	return true
}

// writeGrants records in dir (a directory of plugin skills, or the Agents' store) the grants skills carry that the node
// takes (grantTaken), for the copy dir keeps: the granted digest once dir holds that copy (stamped with it); until
// then (its files not here yet, or skipped) the grant recorded before, while dir still holds the copy it names, so an
// update keeps the granted skill in its place until the new copy lands. With none the record goes.
func writeGrants(dir string, skills []PluginSkill) error {
	path := filepath.Join(dir, skillGrantsFile)
	before := readGrants(path)
	var lines []string
	for _, s := range skills {
		if !grantTaken(s) {
			continue
		}
		stamp, _ := readPluginStamp(filepath.Join(dir, s.Name))
		if stamp == s.Plugin+" "+s.Digest {
			lines = append(lines, grantEntry{s.Name, s.Plugin, s.Digest}.line())
		} else if e, ok := grantFor(before, s.Name); ok && e.plugin == s.Plugin && stamp == e.plugin+" "+e.digest {
			lines = append(lines, e.line())
		}
	}
	if len(lines) == 0 {
		if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	slices.Sort(lines)
	return writeFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644)
}

// readGrants reads a record of grants: only regular files, only lines whose name has a grant naming that extension.
func readGrants(path string) []grantEntry {
	b, ok := readRegular(path)
	if !ok {
		return nil
	}
	var out []grantEntry
	for _, line := range strings.Split(string(b), "\n") {
		f := strings.Fields(line)
		if len(f) != 3 || !validPluginSkillName(f[0]) || !validStampField(f[1]) || !validStampField(f[2]) {
			continue
		}
		if g := grantOf(f[0]); g != nil && g.extension == f[1] && strings.HasPrefix(f[2], programDigestPrefix) {
			out = append(out, grantEntry{f[0], f[1], f[2]})
		}
	}
	return out
}

// grantFor is the record's grant of name, if any.
func grantFor(entries []grantEntry, name string) (grantEntry, bool) {
	i := slices.IndexFunc(entries, func(e grantEntry) bool { return e.name == name })
	if i < 0 {
		return grantEntry{}, false
	}
	return entries[i], true
}

// grantedCopyShape is grantedCopy without the hash: a directory of its own, the stamp when stamped, and every program a
// regular file.
func grantedCopyShape(at string, e grantEntry, stamped bool) bool {
	g := grantOf(e.name)
	if g == nil || !isCopy(at) {
		return false
	}
	if stamped {
		if stamp, ok := readPluginStamp(at); !ok || stamp != e.plugin+" "+e.digest {
			return false
		}
	}
	for _, p := range g.programs {
		if st, err := os.Lstat(filepath.Join(at, filepath.FromSlash(ProgramFile(p, runtime.GOOS)))); err != nil || !st.Mode().IsRegular() {
			return false
		}
	}
	return true
}

// grantedCopy says whether at holds the copy e granted: a directory of its own (no link), with a plugin stamp naming
// e's extension and digest when stamped (a copy in a directory of plugin skills or the assistant's; a version of the
// Agents' plugin carries none), every program of the grant a regular file at its ProgramFile, and its files hashing
// to e's digest.
func grantedCopy(at string, e grantEntry, stamped bool) bool {
	return grantedCopyShape(at, e, stamped) && copyHashesTo(at, e.digest)
}

// grantedPlugin says whether the directory of plugin skills plugins keeps a granted copy of name: its record grants
// it, and the copy there is the one granted. It runs with every Sync (each message), so the copy's hash is checked
// through copyHashCache; a no-ask rule never relies on that (noAskPrograms hashes the files).
func grantedPlugin(plugins, name string) bool {
	e, ok := grantFor(readGrants(filepath.Join(plugins, skillGrantsFile)), name)
	return ok && grantedCopyCached(filepath.Join(plugins, name), e, true)
}

// grantedCopyCached is grantedCopy with the hash of a copy whose files did not change since it was last found to hash
// to e's digest taken from copyHashCache.
func grantedCopyCached(at string, e grantEntry, stamped bool) bool {
	sig, ok := copySignature(at)
	if !ok {
		return false
	}
	key := at + "\x00" + e.digest
	if was, ok := copyHashCache.Load(key); ok && was == sig {
		return grantedCopyShape(at, e, stamped)
	}
	if !grantedCopy(at, e, stamped) {
		return false
	}
	copyHashCache.Store(key, sig)
	return true
}

// copyHashCache remembers, by copy and digest, the signature (copySignature) of a copy last found to hash to the
// digest: a copy whose signature is the same is not read and hashed again.
var copyHashCache sync.Map

// copySignature is what a copy at holds as its files' metadata say: each entry's slash path, mode, size and
// modification time, in walk order. false when at is not a directory of its own or cannot be walked.
func copySignature(at string) (string, bool) {
	if !isCopy(at) {
		return "", false
	}
	var b strings.Builder
	err := filepath.WalkDir(at, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(at, p)
		fmt.Fprintf(&b, "%s\x00%o\x00%d\x00%d\n", filepath.ToSlash(rel), info.Mode(), info.Size(), info.ModTime().UnixNano())
		return nil
	})
	return b.String(), err == nil
}

// noAskPrograms are the absolute paths of the granted programs under skills that may run without asking: for each
// grant record names, the copy at skills/<name> is the one granted (grantedCopy), skills itself is a directory of its
// own, and each program is a regular file there. It reads, never writes.
func noAskPrograms(skills, record string, stamped bool) []string {
	if !isCopy(skills) {
		return nil
	}
	var out []string
	for _, e := range readGrants(record) {
		at := filepath.Join(skills, e.name)
		if !grantedCopy(at, e, stamped) {
			continue
		}
		for _, p := range grantOf(e.name).programs {
			out = append(out, filepath.Join(at, filepath.FromSlash(ProgramFile(p, runtime.GOOS))))
		}
	}
	slices.Sort(out)
	return out
}

// NoAskAssistantPrograms are the granted programs in the assistant's skills (an assistant's .claude/skills, Sync) that
// may run without asking: those the plugin skills' record grants (PluginDir), whose copy in skills is still the one
// granted.
func NoAskAssistantPrograms(skills string) []string {
	return noAskPrograms(skills, filepath.Join(PluginDir(), skillGrantsFile), true)
}

// AssistantGrantedCopiesHold says whether every granted copy the plugin skills' record names is in skills (an
// assistant's skills, Sync) as granted, by copyHashCache: Sync copies a changed one in again.
func assistantGrantedCopiesHold(skills, plugins string) bool {
	for _, e := range readGrants(filepath.Join(plugins, skillGrantsFile)) {
		if grantedCopyCached(filepath.Join(plugins, e.name), e, true) && !grantedCopyCached(filepath.Join(skills, e.name), e, true) {
			return false
		}
	}
	return true
}

// NoAskKey says, cheaply, what the no-ask rules of the assistant whose skills are skills would be now: the built-ins'
// scripts (NoAskScripts) and the granted programs as copyHashCache finds them. A running assistant whose key changed
// starts again with the rules of now (node instructionsStale).
func NoAskKey(skills string) string {
	parts := NoAskScripts(skills)
	if isCopy(skills) {
		for _, e := range readGrants(filepath.Join(PluginDir(), skillGrantsFile)) {
			if grantedCopyCached(filepath.Join(skills, e.name), e, true) {
				parts = append(parts, "program "+filepath.Join(skills, e.name)+" "+e.digest)
			}
		}
	}
	return strings.Join(parts, "\n")
}

// NoAskPluginPrograms are the granted programs in the version of the Agents' plugin at version that may run without
// asking: those the version's record grants, whose copy under its skills/ still hashes to the granted digest.
func NoAskPluginPrograms(version string) []string {
	return noAskPrograms(filepath.Join(version, "skills"), filepath.Join(version, grantedVersionFile), false)
}
