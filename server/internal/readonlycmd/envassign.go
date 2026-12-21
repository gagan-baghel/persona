// Package readonlycmd classifies shell and command invocations for read-only proofs.
//
// This file holds the pure policy for shell-prefix environment assignments that an
// inbox local read-only Bash proof may attach to an already gate-approved command.
// It has no Node or filesystem dependency: the caller supplies the executable-loading
// name classifier and the secret-path denial predicate.
package readonlycmd

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/shellcmd"
	"mvdan.cc/sh/v3/syntax"
)

const (
	// EnvValueMaxRunes bounds one assignment value.
	EnvValueMaxRunes = 512
	// EnvMaxAssigns bounds the number of prefix assignments on one call.
	EnvMaxAssigns = 16
)

// EnvGuard supplies the host-specific checks the pure assignment policy cannot own.
// Fields are private; construct one with NewEnvGuard.
type EnvGuard struct {
	dangerousName    func(normalizedName string) bool
	secretPathDenied func(rawValue, baseCwd string) bool
}

// NewEnvGuard builds the host-specific predicate set.
func NewEnvGuard(dangerousName func(string) bool, secretPathDenied func(string, string) bool) EnvGuard {
	return EnvGuard{dangerousName: dangerousName, secretPathDenied: secretPathDenied}
}

// NormalizeEnvName canonicalizes an assignment name for policy matching. Shell
// variable names are case-sensitive at execution, but every gate AllowedEnv entry
// is declared uppercase and the dangerous set is uppercase too; comparing the upper
// form closes case-variant bypasses such as "path=..." against PATH.
func NormalizeEnvName(name string) string { return strings.ToUpper(name) }

// validEnvNameRaw accepts a bounded POSIX-ish environment name with original case.
func validEnvNameRaw(name string) bool {
	if len(name) == 0 || len(name) > 128 {
		return false
	}
	for i, r := range name {
		switch {
		case r >= 'A' && r <= 'Z', r >= 'a' && r <= 'z':
		case r == '_':
		case i > 0 && r >= '0' && r <= '9':
		default:
			return false
		}
	}
	return true
}

// StaticAssignSafe is the structural check for one prefix assignment: a simple
// scalar name with a plain literal value. Append (+=), indexed (A[0]=), array
// (A=(...)) assignments, missing values, any expansion/substitution/wildcard in
// the value, and an unquoted tilde in a Bash tilde-expansion position are rejected.
func StaticAssignSafe(a *syntax.Assign) bool {
	if a == nil || a.Name == nil || a.Append || a.Array != nil || a.Index != nil || a.Value == nil {
		return false
	}
	if _, ok := LiteralWord(a.Value); !ok {
		return false
	}
	return !UnquotedTildeExpansion(a.Value)
}

// tildeAtom is one logical character of an assignment word plus whether quoting/escaping makes it literal.
type tildeAtom struct {
	ch      byte
	quoted  bool
	hasChar bool // false for a zero-width quote segment such as '' or ""
}

// tildeWordAtoms flattens the AST word into ordered atoms. Quote nodes (including an empty quoted segment) produce a
// quoted marker so a quoting event inside a tilde prefix is visible even when the quote carries no character.
func tildeWordAtoms(word *syntax.Word) []tildeAtom {
	var atoms []tildeAtom
	var walk func(parts []syntax.WordPart, quoted bool)
	walk = func(parts []syntax.WordPart, quoted bool) {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				for i := 0; i < len(p.Value); i++ {
					if p.Value[i] == '\\' && i+1 < len(p.Value) {
						atoms = append(atoms, tildeAtom{ch: p.Value[i+1], quoted: true, hasChar: true})
						i++
						continue
					}
					atoms = append(atoms, tildeAtom{ch: p.Value[i], quoted: quoted, hasChar: true})
				}
			case *syntax.SglQuoted:
				atoms = append(atoms, tildeAtom{quoted: true})
				for i := 0; i < len(p.Value); i++ {
					atoms = append(atoms, tildeAtom{ch: p.Value[i], quoted: true, hasChar: true})
				}
			case *syntax.DblQuoted:
				atoms = append(atoms, tildeAtom{quoted: true})
				walk(p.Parts, true)
			default:
				// Dynamic parts are already rejected by LiteralWord; mark the segment non-literal.
				atoms = append(atoms, tildeAtom{quoted: true})
			}
		}
	}
	walk(word.Parts, false)
	return atoms
}

// UnquotedTildeExpansion reports whether an assignment value contains a tilde Bash would expand. Per POSIX the
// tilde-prefix runs from an unquoted leading tilde (word start, or immediately after an unquoted colon in a
// PATH-like value) up to the first unquoted '/' or ':' or the word end. If ANY character or quote segment in that
// prefix is quoted/escaped, the prefix is not expanded and the tilde is literal (for example a quoted root name or
// a tilde followed by an empty quoted segment).
func UnquotedTildeExpansion(word *syntax.Word) bool {
	if word == nil {
		return false
	}
	atoms := tildeWordAtoms(word)
	atWordStart, afterColon := true, false
	for i, a := range atoms {
		if a.hasChar && a.ch == '~' && !a.quoted && (atWordStart || afterColon) {
			dirty := false
			for j := i + 1; j < len(atoms); j++ {
				t := atoms[j]
				if t.quoted {
					dirty = true // a quote/escape anywhere in the prefix suppresses expansion
					break
				}
				if t.hasChar && (t.ch == '/' || t.ch == ':') {
					break // clean prefix terminated
				}
			}
			if !dirty {
				return true
			}
		}
		atWordStart = false
		// Any quote segment, even an empty one, breaks the unquoted-colon adjacency that starts a new prefix.
		afterColon = a.hasChar && !a.quoted && a.ch == ':'
	}
	return false
}

// GateAssignsAllowed applies the name/value policy to prefix assignments on a call
// already matched to gate and approved by the outer read-only layers. AllowedEnv is
// matched against the original variable name with exact case, mirroring the lark gate
// parser's case-sensitive match; only the executable-loading and credential checks
// normalize to uppercase so case variants of PATH/LD_*/secrets cannot slip through.
// Every value must be a bounded control-character-free literal that does not name a
// denied secret path when path-like.
func GateAssignsAllowed(assigns []*syntax.Assign, gate proto.CommandGate, baseCwd string, guard EnvGuard) bool {
	if len(assigns) == 0 || len(assigns) > EnvMaxAssigns || len(gate.AllowedEnv) == 0 {
		return false
	}
	allowed := make(map[string]struct{}, len(gate.AllowedEnv))
	for _, name := range gate.AllowedEnv {
		if n := strings.TrimSpace(name); n != "" {
			allowed[n] = struct{}{}
		}
	}
	if len(allowed) == 0 {
		return false
	}
	credential := make(map[string]struct{}, len(gate.Secret)+2)
	for _, name := range gate.Secret {
		if n := strings.TrimSpace(name); n != "" {
			credential[NormalizeEnvName(n)] = struct{}{}
		}
	}
	for _, name := range []string{gate.BaseEnv, gate.SocketEnv} {
		if n := strings.TrimSpace(name); n != "" {
			credential[NormalizeEnvName(n)] = struct{}{}
		}
	}
	for _, a := range assigns {
		if !StaticAssignSafe(a) {
			return false
		}
		rawName := a.Name.Value
		if !validEnvNameRaw(rawName) {
			return false
		}
		if _, ok := allowed[rawName]; !ok {
			return false
		}
		name := NormalizeEnvName(rawName)
		if guard.dangerousName != nil && guard.dangerousName(name) {
			return false
		}
		if _, secret := credential[name]; secret {
			return false
		}
		value, ok := LiteralWord(a.Value)
		if !ok || !SafeEnvLiteral(value) {
			return false
		}
		if EnvValuePathLike(value) && guard.secretPathDenied != nil && guard.secretPathDenied(value, baseCwd) {
			return false
		}
	}
	return true
}

// SafeEnvLiteral bounds an assignment value and excludes control characters
// (newlines, NUL, tabs and other C0/C1 controls) that could smuggle extra shell state.
func SafeEnvLiteral(value string) bool {
	if value == "" || len([]rune(value)) > EnvValueMaxRunes {
		return false
	}
	for _, r := range value {
		if unicode.IsControl(r) {
			return false
		}
	}
	return true
}

// EnvValuePathLike reports whether a value could be interpreted as a filesystem
// path, so it must pass the credential/sensitive-path guard.
func EnvValuePathLike(value string) bool {
	return strings.ContainsAny(value, `/\`) || strings.HasPrefix(value, "~") || strings.HasPrefix(value, ".")
}

// LiteralWords converts AST words into plain strings, failing closed on any dynamic
// part, trailing escape, NUL byte, unquoted glob metacharacter (*, ?, [), or unquoted
// brace expansion ({, }).
func LiteralWords(args []*syntax.Word) ([]string, bool) {
	out := make([]string, len(args))
	for i, arg := range args {
		w, ok := LiteralWord(arg)
		if !ok {
			return nil, false
		}
		out[i] = w
	}
	return out, true
}

// LiteralWord extracts a plain static word value, failing closed on expansions,
// substitutions, arithmetic, glob/brace metacharacters and NUL bytes.
func LiteralWord(word *syntax.Word) (string, bool) {
	if word == nil {
		return "", false
	}
	var out strings.Builder
	var walk func(parts []syntax.WordPart, inDblQuotes bool) bool
	walk = func(parts []syntax.WordPart, inDblQuotes bool) bool {
		for _, part := range parts {
			switch p := part.(type) {
			case *syntax.Lit:
				if !inDblQuotes && HasUnescapedGlobOrBrace(p.Value) {
					return false
				}
				if shellcmd.WriteUnescapedLiteral(&out, p.Value, inDblQuotes) {
					return false
				}
			case *syntax.SglQuoted:
				if p.Dollar || inDblQuotes {
					return false
				}
				out.WriteString(p.Value)
			case *syntax.DblQuoted:
				if p.Dollar || inDblQuotes {
					return false
				}
				if !walk(p.Parts, true) {
					return false
				}
			default:
				return false
			}
		}
		return true
	}
	if !walk(word.Parts, false) {
		return "", false
	}
	val := out.String()
	if strings.ContainsRune(val, 0) {
		return "", false
	}
	return val, true
}

// HasUnescapedGlobOrBrace reports an unescaped shell glob or brace metacharacter.
func HasUnescapedGlobOrBrace(s string) bool {
	for i := 0; i < len(s); i++ {
		if s[i] == '\\' {
			i++
			continue
		}
		switch s[i] {
		case '*', '?', '[', ']', '{', '}':
			return true
		}
	}
	return false
}
