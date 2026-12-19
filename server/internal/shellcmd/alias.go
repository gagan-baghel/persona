package shellcmd

import (
	"path/filepath"
	"slices"
	"strings"
)

// Claude Code aliases (docs/assistant/model-config.md "Importing providers from shell aliases"): `alias x="K=V K=V …
// claude [args]"`, quoted either way or not at all, read from the text and never from a shell, so nothing of the
// user's runs. Their env holds keys: a caller never logs it.

// Alias is a claude alias: its name, the variables it sets for claude and the words after claude.
type Alias struct {
	Name     string
	Env      map[string]string
	Args     []string
	ResetEnv bool
}

// Def is one name=value an alias command defines.
type Def struct{ Name, Value string }

// AliasDefs is what alias command words (`alias a=b c=d`) define, in order; a flag (-g) or a lookup (`alias x`)
// defines nothing. None when words are not an alias command.
func AliasDefs(words []string) []Def {
	if len(words) == 0 || words[0] != "alias" {
		return nil
	}
	var out []Def
	for _, w := range words[1:] {
		if name, value, ok := strings.Cut(w, "="); ok && NameRe.MatchString(name) {
			out = append(out, Def{name, value})
		}
	}
	return out
}

// ClaudeAliases is the claude aliases of a shell file (~/.zshrc, ~/.bashrc), in the order they are defined (one
// defined again is where its last definition is, as the shell keeps the last). Lines are split as the shell would
// (Split); one it does not follow is skipped.
func ClaudeAliases(src string) []Alias {
	out := []Alias{}
	for _, l := range Lines(src) {
		t := strings.TrimSpace(l.Text)
		if t == "" || strings.HasPrefix(t, "#") || (!strings.Contains(t, "alias") && !strings.Contains(t, "unalias")) {
			continue
		}
		segs, ok := Split(l.Text)
		if !ok {
			continue
		}
		for _, seg := range segs {
			words := seg.Words
			if len(words) == 0 {
				continue
			}
			if words[0] == "unalias" {
				out = applyUnalias(out, words[1:])
				continue
			}
			for _, d := range AliasDefs(words) {
				out = slices.DeleteFunc(out, func(o Alias) bool { return o.Name == d.Name })
				a, ok := ClaudeCommand(d.Value)
				if !ok {
					continue
				}
				a.Name = d.Name
				out = append(out, a)
			}
		}
	}
	return out
}

func applyUnalias(out []Alias, args []string) []Alias {
	flags := true
	clearAll := false
	var names []string
	for _, a := range args {
		if flags && a == "--" {
			flags = false
			continue
		}
		if flags && strings.HasPrefix(a, "-") && a != "-" {
			if a == "-a" {
				clearAll = true
				continue
			}
			return out
		}
		names = append(names, a)
	}
	if clearAll {
		return out[:0]
	}
	return slices.DeleteFunc(out, func(o Alias) bool { return slices.Contains(names, o.Name) })
}

// ClaudeCommand is an alias's value when one of its commands is claude (by path or not): the variables set in front
// of it (and by an `export` before it in the alias), and its arguments. Name is left empty.
func ClaudeCommand(value string) (Alias, bool) {
	segs, ok := Split(value)
	if !ok {
		return Alias{}, false
	}
	vars := map[string]string{}
	exported := map[string]bool{}
	for _, seg := range segs {
		cmd := seg.Words
		switch {
		case len(cmd) == 0:
			continue
		case cmd[0] == "export":
			for _, w := range cmd[1:] {
				if k, v, ok := strings.Cut(w, "="); ok && AssignRe.MatchString(w) {
					vars[k], exported[k] = v, true
				} else if !strings.Contains(w, "=") && AssignRe.MatchString(w+"=") {
					exported[w] = true
				}
			}
			continue
		case cmd[0] == "unset":
			if names, ok := unsetVarNames(cmd[1:]); ok {
				for _, k := range names {
					delete(vars, k)
					delete(exported, k)
				}
			}
			continue
		case !slices.ContainsFunc(cmd, func(w string) bool { return !AssignRe.MatchString(w) }):
			for _, w := range cmd {
				k, v, _ := strings.Cut(w, "=")
				vars[k] = v
			}
			continue
		}
		env := map[string]string{}
		for k := range exported {
			if v, ok := vars[k]; ok {
				env[k] = v
			}
		}
		i, reset := CommandEnvironment(cmd, env)
		if i < 0 || filepath.Base(cmd[i]) != "claude" {
			continue
		}
		return Alias{Env: env, ResetEnv: reset, Args: slices.Clone(cmd[i+1:])}, true
	}
	return Alias{}, false
}

func unsetVarNames(args []string) ([]string, bool) {
	flags := true
	var names []string
	for _, a := range args {
		if flags && a == "--" {
			flags = false
			continue
		}
		if flags && strings.HasPrefix(a, "-") && a != "-" {
			if a == "-v" {
				continue
			}
			return nil, false
		}
		names = append(names, a)
	}
	return names, true
}
