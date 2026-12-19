package node

import (
	"path/filepath"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// parseAgyProxyShellOverride inspects a bare `agy` shell alias or function definition and returns validated proxy
// environment overrides only when the wrapper is strictly a static proxy-only passthrough to `agy`.
//
// In POSIX shells, an alias expands before a function of the same name: if an `agy` alias is present, it is
// authoritative (a non-proxy alias fails closed without falling back to any `agy` function).
func parseAgyProxyShellOverride(aliases, agyFuncDef string) (map[string]string, bool) {
	if rawWords, hasAlias := findAliasRecord(aliases, agyAgent); hasAlias {
		args, env, envUnknown, ok := agyAliasArgs(rawWords)
		if !ok || envUnknown || len(args) != 0 {
			return nil, false
		}
		return validateAgyProxyEnv(env)
	}
	return parseAgyProxyFunction(agyFuncDef)
}

func findAliasRecord(aliases, target string) ([]string, bool) {
	for _, rec := range strings.Split(aliases, "\x1e") {
		fields := strings.Split(rec, "\x1f")
		if len(fields) >= 2 && fields[0] == target {
			return fields[1 : len(fields)-1], true
		}
	}
	return nil, false
}

// parseAgyProxyFunction parses the output of `whence -f agy` (zsh) or `declare -f agy` (bash) using a real shell AST
// parser and accepts only:
//   - a single FuncDecl named "agy" whose body is a Block of zero or more literal `export KEY=VAL` statements followed
//     by one final CallExpr invoking `agy` (via optional `command`/`exec`/`noglob`/`env`) with exact `"$@"` forwarding
//     and no extra flags, redirects, pipelines, branches, or dynamic expansions;
//   - every env override is a validated standard proxy variable.
func parseAgyProxyFunction(def string) (map[string]string, bool) {
	def = strings.TrimSpace(def)
	if def == "" || len(def) > scriptMaxSize {
		return nil, false
	}
	tree, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(def), "")
	if err != nil || len(tree.Stmts) != 1 {
		return nil, false
	}
	fnStmt := tree.Stmts[0]
	if fnStmt.Background || fnStmt.Coprocess || fnStmt.Negated || len(fnStmt.Redirs) != 0 {
		return nil, false
	}
	fn, ok := fnStmt.Cmd.(*syntax.FuncDecl)
	if !ok || fn.Name == nil || fn.Name.Value != agyAgent || fn.Body == nil || len(fn.Body.Redirs) != 0 {
		return nil, false
	}
	block, ok := fn.Body.Cmd.(*syntax.Block)
	if !ok || len(block.Stmts) == 0 {
		return nil, false
	}

	env := map[string]string{}
	for _, stmt := range block.Stmts[:len(block.Stmts)-1] {
		if stmt.Background || stmt.Coprocess || stmt.Negated || len(stmt.Redirs) != 0 {
			return nil, false
		}
		decl, ok := stmt.Cmd.(*syntax.DeclClause)
		if !ok || decl.Variant == nil || decl.Variant.Value != "export" || len(decl.Args) == 0 {
			return nil, false
		}
		for _, a := range decl.Args {
			if !collectStaticAssign(env, a) {
				return nil, false
			}
		}
	}

	last := block.Stmts[len(block.Stmts)-1]
	if last.Background || last.Coprocess || last.Negated || len(last.Redirs) != 0 {
		return nil, false
	}
	call, ok := last.Cmd.(*syntax.CallExpr)
	if !ok || len(call.Args) == 0 {
		return nil, false
	}
	for _, a := range call.Assigns {
		if !collectStaticAssign(env, a) {
			return nil, false
		}
	}

	args := call.Args
	for len(args) > 0 {
		w, ok := staticWordLiteral(args[0])
		if !ok {
			return nil, false
		}
		switch w {
		case "command", "exec", "noglob":
			args = args[1:]
			if w == "command" && len(args) > 0 {
				if next, ok := staticWordLiteral(args[0]); ok && next == "--" {
					args = args[1:]
				}
			}
		case "env":
			args = args[1:]
			for len(args) > 0 {
				aw, ok := staticWordLiteral(args[0])
				if !ok {
					return nil, false
				}
				if aw == "--" {
					args = args[1:]
					break
				}
				if strings.HasPrefix(aw, "-") {
					return nil, false // reject env -i / -u / etc.
				}
				if k, v, hasEq := strings.Cut(aw, "="); hasEq && k != "" {
					env[k] = v
					args = args[1:]
					continue
				}
				break
			}
		default:
			goto donePrefix
		}
	}
donePrefix:
	if len(args) != 2 {
		return nil, false
	}
	cmdWord, ok := staticWordLiteral(args[0])
	if !ok || filepath.Base(cmdWord) != agyAgent {
		return nil, false
	}
	if launcherQuotedParam(args[1]) != "@" {
		return nil, false
	}
	return validateAgyProxyEnv(env)
}

func collectStaticAssign(dst map[string]string, a *syntax.Assign) bool {
	if a == nil || a.Name == nil || a.Name.Value == "" || a.Naked || a.Append || a.Index != nil || a.Array != nil {
		return false
	}
	if a.Value == nil {
		dst[a.Name.Value] = ""
		return true
	}
	val, ok := staticWordLiteral(a.Value)
	if !ok {
		return false
	}
	dst[a.Name.Value] = val
	return true
}

func staticWordLiteral(word *syntax.Word) (string, bool) {
	if word == nil {
		return "", false
	}
	var b strings.Builder
	for _, part := range word.Parts {
		switch p := part.(type) {
		case *syntax.Lit:
			if strings.ContainsAny(p.Value, "$`") {
				return "", false
			}
			b.WriteString(p.Value)
		case *syntax.SglQuoted:
			b.WriteString(p.Value)
		case *syntax.DblQuoted:
			if p.Dollar {
				return "", false
			}
			for _, sub := range p.Parts {
				lit, ok := sub.(*syntax.Lit)
				if !ok {
					return "", false
				}
				b.WriteString(lit.Value)
			}
		default:
			return "", false
		}
	}
	return b.String(), true
}

// validateAgyProxyEnv enforces that raw contains only standard proxy environment variables with validated values,
// includes at least one concrete proxy URL, and preserves loopbackNoProxy in NO_PROXY/no_proxy.
func validateAgyProxyEnv(raw map[string]string) (map[string]string, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	out := make(map[string]string, len(raw)+2)
	hasProxyURL := false
	noProxy := loopbackNoProxy
	for k, v := range raw {
		switch k {
		case "HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy", "ALL_PROXY", "all_proxy":
			valid := validateShellProxyURL(v)
			if valid == "" {
				return nil, false
			}
			out[k] = valid
			hasProxyURL = true
		case "NO_PROXY", "no_proxy":
			trimmed := strings.TrimSpace(v)
			if trimmed != "" {
				if hasUnsafeASCII(trimmed) {
					return nil, false
				}
				sanitized := sanitizeShellNoProxy(trimmed)
				if sanitized == "" {
					return nil, false
				}
				noProxy = mergeNoProxy(noProxy, sanitized)
			}
		default:
			return nil, false
		}
	}
	if !hasProxyURL {
		return nil, false
	}
	out["NO_PROXY"] = noProxy
	out["no_proxy"] = noProxy
	return out, true
}
