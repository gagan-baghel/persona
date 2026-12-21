package assistantskills

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// No-ask scripts (#16265): a built-in skill's script that the assistant or an Agent Persona starts runs without a card
// on the phone. The rule is Claude Code's own --allowedTools for that process, at the exact path the node wrote the
// script to (node/agentplugin.go). It is issued only for a copy that is still the node's: a link at that path, or
// anything other than the bytes this binary carries, would hand the rule to code the node did not write — a user's
// skill of the same name linked over the built-in did exactly that.

// NoAskScripts are the absolute paths of the built-in scripts under skills that may run without asking. skills is a
// directory this package writes built-ins into: an assistant's .claude/skills (Sync) or a plugin's skills/ (WritePlugin).
// A script is listed only when the node wrote its skill there (the directory's stamp names it) and the copy is intact
// (builtinCopyIntact); otherwise the call asks like any other. It reads, never writes.
func NoAskScripts(skills string) []string {
	var out []string
	for _, name := range slices.Sorted(maps.Keys(builtinRules)) {
		rule := builtinRules[name]
		if rule.missingCommand || len(rule.noAsk) == 0 || !wroteBuiltin(skills, name) || !builtinCopyIntact(skills, name) {
			continue
		}
		for _, rel := range rule.noAsk {
			out = append(out, filepath.Join(skills, name, filepath.FromSlash(rel)))
		}
	}
	return out
}

// wroteBuiltin says whether the built-in skill name in skills is one this package put there: the assistant's stamp
// lists it (installBuiltins), or skills is a plugin's and the plugin's stamp is this binary's (WritePlugin).
func wroteBuiltin(skills, name string) bool {
	if stamp, ok := readRegular(filepath.Join(skills, builtinStamp)); ok && slices.Contains(installedNames(stamp), name) {
		return true
	}
	if filepath.Base(skills) != "skills" || !slices.Contains(ForAgents, name) {
		return false
	}
	stamp, ok := readRegular(filepath.Join(filepath.Dir(skills), builtinStamp))
	return ok && strings.TrimSpace(string(stamp)) == builtinVersion()
}

// builtinCopyIntact says whether skills/name is the node's copy of the built-in skill: skills and the skill are
// directories of their own (no link), and each of its no-ask scripts is a regular file reached through no link, with
// the bytes this binary carries.
func builtinCopyIntact(skills, name string) bool {
	if !isCopy(skills) || !isCopy(filepath.Join(skills, name)) {
		return false
	}
	for _, rel := range builtinRules[name].noAsk {
		want, err := fs.ReadFile(builtin, path.Join(name, rel))
		if err != nil {
			return false
		}
		at := filepath.Join(skills, name)
		parts := strings.Split(rel, "/")
		for _, dir := range parts[:len(parts)-1] {
			if at = filepath.Join(at, dir); !isCopy(at) {
				return false
			}
		}
		got, ok := readRegular(filepath.Join(at, parts[len(parts)-1]))
		if !ok || !bytes.Equal(got, want) {
			return false
		}
	}
	return true
}

// readRegular reads p when it is a regular file, not a link.
func readRegular(p string) ([]byte, bool) {
	st, err := os.Lstat(p)
	if err != nil || !st.Mode().IsRegular() {
		return nil, false
	}
	b, err := os.ReadFile(p)
	return b, err == nil
}
