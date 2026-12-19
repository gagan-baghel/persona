package assistantskills

import (
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// The extensions' skills for Agents (skills[].agents, docs/extensions/extensions.md "Skills for Agents on every
// computer", #16265): the manager sends them to every computer (agent.skills.apply), the node keeps them in the store
// below the Agents' plugin root, and WritePlugin puts them in the plugin beside the built-in ones. The store is
// changed in place, one skill at a time, so no session ever loads it: a session loads a version of the plugin, which is
// written once and never changed (agentplugin.go). Every skill there is checked against its ProgramSkillDigest when it
// arrives and again when a version is built from it, so what an Agent loads is byte for byte what the manager sent.

// agentSkillsStore is the store's directory under the plugin root. prunePlugins leaves it: it is not a version's name.
const agentSkillsStore = "extension-skills"

// agentPluginSkill is one extension skill as a version of the plugin holds it: kept in the store and checked.
type agentPluginSkill struct {
	name, plugin, digest string
	files                map[string][]byte // slash path inside the skill → contents, the store's stamp left out
	granted              bool              // it takes a built-in's place (skillgrants.go)
}

// agentSkillsIncoming is where the files of a round wait under the plugin root until it is complete: the store changes
// only then, all at once (ApplyAgentSkills), so nothing that builds a version from it (a hub connection, doctor --fix)
// ever sees half a round. prunePlugins leaves it: it is not a version's name.
const agentSkillsIncoming = "extension-skills.incoming"

// ApplyAgentSkills takes one call of a manager's round: the whole set of skills, files for some of them. Files that
// come wait in the incoming directory, each skill held to its ProgramSkillDigest. need are the listed skills that are
// neither in the store nor waiting with that digest (or whose copy no longer hashes to it). Once a call leaves nothing
// needed, the round is complete: the waiting copies replace the store's, the skills not listed leave it, and the plugin
// version they make is written (writePlugin), one per round. Until then the store, and the version sessions start
// with, stay as they were, so a round that stops halfway changes nothing an Agent loads. skipped names the skills whose
// files did not check: each stays as it was in the store, the others go on. err is a failure that stopped it (the set
// refused as a whole before any change, or a write that failed).
func ApplyAgentSkills(root string, skills []PluginSkill) (need []string, skipped, err error) {
	release, err := holdPlugin(root)
	if err != nil {
		return nil, nil, err
	}
	defer release()
	files, skip, skipped, err := checkPluginSet(skills, true)
	if err != nil {
		return nil, nil, err
	}
	store, incoming := filepath.Join(root, agentSkillsStore), filepath.Join(root, agentSkillsIncoming)
	for _, dir := range []string{store, incoming} {
		if err := ownRoot(dir); err != nil { // a link there is not the node's: never written through
			return nil, nil, err
		}
	}
	// What waits is only what this set lists, at its digest: copies an earlier round left that no longer match go.
	listed := make(map[string]string, len(skills))
	for _, s := range skills {
		listed[s.Name] = s.Plugin + " " + s.Digest
	}
	entries, _ := os.ReadDir(incoming)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") && e.IsDir() {
			continue // a staging directory of stagePluginSkill's
		}
		if stamp, ok := readPluginStamp(filepath.Join(incoming, e.Name())); !ok || stamp != listed[e.Name()] {
			_ = os.RemoveAll(filepath.Join(incoming, e.Name()))
		}
	}
	for idx, s := range skills {
		switch {
		case skip[idx]:
		case s.Files != nil:
			if err := stagePluginSkill(incoming, s, files[idx]); err != nil {
				return nil, skipped, err
			}
		case !holdsCopy(store, s) && !holdsCopy(incoming, s):
			need = append(need, s.Name)
		}
	}
	if len(need) > 0 {
		return need, skipped, nil
	}
	keepNames := make(map[string]bool, len(skills))
	keepInfos := make([]os.FileInfo, 0, len(skills))
	for idx, s := range skills {
		keepNames[s.Name] = true
		at := filepath.Join(store, s.Name)
		if !skip[idx] && holdsCopy(incoming, s) {
			_ = os.RemoveAll(at)
			if err := os.Rename(filepath.Join(incoming, s.Name), at); err != nil {
				return nil, skipped, err
			}
		}
		if info, err := os.Lstat(at); err == nil {
			keepInfos = append(keepInfos, info)
		}
	}
	removeUnlisted(store, keepNames, keepInfos)
	if err := writeGrants(store, skills); err != nil {
		return nil, skipped, err
	}
	_ = os.RemoveAll(incoming)
	// The version is built from the store as it is now: every skill is checked again there (keptAgentSkills), so a
	// skill that does not hash to its digest never goes in.
	return nil, skipped, writePlugin(root)
}

// holdsCopy says whether dir keeps a copy of s at its digest: stamped with its extension and digest, and hashing to it.
func holdsCopy(dir string, s PluginSkill) bool {
	at := filepath.Join(dir, s.Name)
	stamp, ok := readPluginStamp(at)
	return ok && stamp == s.Plugin+" "+s.Digest && copyHashesTo(at, s.Digest)
}

// CheckPluginSkillFiles says whether a computer takes files (slash path → contents) as skill name's: every path one it
// may write, no two the same once case and Unicode form are folded. A skill it would not take makes the computer refuse
// the whole call, so the manager leaves it out before sending.
func CheckPluginSkillFiles(name string, files map[string][]byte) error {
	_, err := validatePluginSkillFiles(PluginSkill{Name: name, Files: files})
	return err
}

// AgentSkillNames are the extension skills the current plugin under root holds (for doctor and tests).
func AgentSkillNames(root string) []string {
	var out []string
	for _, s := range keptAgentSkills(root) {
		out = append(out, s.name)
	}
	return out
}

// keptAgentSkills are the store's skills that go into the plugin, in name order: each with its stamp, a ProgramSkillDigest
// its files hash to, and a name no built-in keeps for itself (the built-in wins unless it yields to an extension,
// yieldsToExtension, as in the assistant's directory, or the store's record grants this copy its place, skillgrants.go). A skill that fails any of it is left out, not repaired here:
// the manager's next agent.skills.apply asks for it again (copyHashesTo).
func keptAgentSkills(root string) []agentPluginSkill {
	store := filepath.Join(root, agentSkillsStore)
	if !isCopy(store) {
		return nil
	}
	builtins := builtinNames()
	grants := readGrants(filepath.Join(store, skillGrantsFile))
	var out []agentPluginSkill
	for _, name := range pluginNames(store) {
		at := filepath.Join(store, name)
		grant, granted := grantFor(grants, name)
		granted = granted && grantedCopy(at, grant, true)
		if !granted && !yieldsToExtension(name) && containsFolded(builtins, name) {
			continue
		}
		stamp, ok := readPluginStamp(at)
		if !ok {
			continue
		}
		plugin, digest, ok := strings.Cut(stamp, " ")
		if !ok || !validStampField(plugin) || !strings.HasPrefix(digest, programDigestPrefix) {
			continue
		}
		files, ok := copyFiles(at)
		if !ok || ProgramSkillDigest(files) != digest {
			continue
		}
		out = append(out, agentPluginSkill{name: name, plugin: plugin, digest: digest, files: files, granted: granted})
	}
	slices.SortFunc(out, func(a, b agentPluginSkill) int { return strings.Compare(a.name, b.name) })
	return out
}

// agentPluginVersion names the plugin version that holds the built-ins and skills: the built-ins' version alone when
// there are no extension skills (so a node without any keeps the plugin it always had), otherwise 12 hex digits of
// the ProgramSkillDigest of the built-ins' version and each skill's name, extension and digest (and whether it is
// granted a built-in's place).
func agentPluginVersion(skills []agentPluginSkill) string {
	if len(skills) == 0 {
		return builtinVersion()
	}
	parts := map[string][]byte{"builtin": []byte(builtinVersion())}
	for _, s := range skills {
		parts["skills/"+s.name] = []byte(s.plugin + " " + s.digest)
		if s.granted {
			parts["skills/"+s.name] = append(parts["skills/"+s.name], " granted"...)
		}
	}
	return ProgramSkillDigest(parts)[len(programDigestPrefix):][:12]
}

// copyFiles reads a skill's copy at: every file below it by slash path, the stamp left out. false when the copy is
// not a directory of its own, or holds anything but directories and regular files (a link).
func copyFiles(at string) (map[string][]byte, bool) {
	if !isCopy(at) {
		return nil, false
	}
	files := map[string][]byte{}
	ok := true
	_ = filepath.WalkDir(at, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			ok = false
			return err
		}
		if d.IsDir() {
			return nil
		}
		if !d.Type().IsRegular() {
			ok = false
			return fs.SkipAll
		}
		rel, _ := filepath.Rel(at, p)
		rel = filepath.ToSlash(rel)
		if rel == pluginStamp {
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			ok = false
			return err
		}
		files[rel] = b
		return nil
	})
	return files, ok
}

// copyHashesTo says whether the skill's copy at hashes to digest, a ProgramSkillDigest.
func copyHashesTo(at, digest string) bool {
	files, ok := copyFiles(at)
	return ok && strings.HasPrefix(digest, programDigestPrefix) && ProgramSkillDigest(files) == digest
}

// ValidPluginSkillName says whether name may name a plugin skill on a computer (a single safe path segment): a set
// with one that is not is refused as a whole there, so the manager leaves such a skill out before sending.
func ValidPluginSkillName(name string) bool { return validPluginSkillName(name) }

// PluginSkillKey is name as a computer tells skill names apart (case and Unicode form folded): two skills of a set
// with the same key are refused there, so the manager keeps the first.
func PluginSkillKey(name string) string { return foldPathKey(name) }

// skillExecutable says whether a file of an extension's skill (slash path inside it) is written executable, as
// stagePluginSkill writes it: scripts and programs.
func skillExecutable(rel string) bool {
	return strings.HasSuffix(rel, ".sh") || strings.HasPrefix(rel, "scripts/") || strings.HasPrefix(rel, "bin/")
}
