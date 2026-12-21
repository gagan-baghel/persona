package inboxpolicy

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// Fail-closed sentinels the node resolver maps its own off-limits / link-loop errors to. The
// engine denies immediately when resolution reports either.
var (
	ErrOffLimits    = errors.New("path is off limits")
	ErrTooManyLinks = errors.New("too many symbolic links")
)

// Resolver follows symlinks for one absolute path, mirroring the node root's Node.realPath.
type Resolver func(path string) (real string, err error)

// OffLimits reports whether an already-resolved candidate is forbidden.
type OffLimits func(path string) error

// Engine is the node-independent Inbox policy decision core. The node root supplies the
// filesystem/security boundary it owns (home, resolution, off-limits and the assembled deny
// pattern lists); the rule orchestration itself lives here so it is testable without a Node.
// Its fields are unexported and built through NewEngine with Option values, so the package
// adds no exported-field record.
type Engine struct {
	// home is the node home used for "~" expansion.
	home string
	// resolve follows symlinks like Node.realPath. Must not be nil in production.
	resolve Resolver
	// offLimits mirrors Node.offLimits. Must not be nil in production.
	offLimits OffLimits
	// secretPatterns returns the current slash-normalized credential deny patterns.
	secretPatterns func() []string
	// agyRoots returns the Antigravity data roots for the own-steps exception.
	agyRoots func() []string
	// memoryPatterns returns the shared-memory deny patterns for the given session cwds.
	memoryPatterns func(cwds ...string) []string
}

// Option configures an Engine at construction.
type Option func(*Engine)

// WithHome sets the node home used for "~" expansion.
func WithHome(home string) Option { return func(e *Engine) { e.home = home } }

// WithResolver sets the symlink resolver.
func WithResolver(resolve Resolver) Option { return func(e *Engine) { e.resolve = resolve } }

// WithOffLimits sets the resolved-path off-limits checker.
func WithOffLimits(offLimits OffLimits) Option { return func(e *Engine) { e.offLimits = offLimits } }

// WithSecretPatterns supplies the credential deny patterns.
func WithSecretPatterns(secretPatterns func() []string) Option {
	return func(e *Engine) { e.secretPatterns = secretPatterns }
}

// WithAgyRoots supplies the Antigravity data roots.
func WithAgyRoots(agyRoots func() []string) Option { return func(e *Engine) { e.agyRoots = agyRoots } }

// WithMemoryPatterns supplies the shared-memory deny patterns.
func WithMemoryPatterns(memoryPatterns func(cwds ...string) []string) Option {
	return func(e *Engine) { e.memoryPatterns = memoryPatterns }
}

// NewEngine builds an Engine from the supplied boundary options.
func NewEngine(opts ...Option) *Engine {
	e := &Engine{}
	for _, opt := range opts {
		opt(e)
	}
	return e
}

// ResolveBaseDir expands and resolves a base directory for payload cwd/path fields. bad is true
// when a relative/escaping candidate must fail closed.
func (e *Engine) ResolveBaseDir(raw, fallbackBase string) ([]string, bool) {
	if raw == "" {
		return nil, false
	}
	uncleanedList, bad := UncleanedCandidates(raw, fallbackBase, e.home)
	if bad {
		return nil, true
	}
	var out []string
	add := func(cand string) {
		if cand != "" && !slices.Contains(out, cand) {
			out = append(out, cand)
		}
	}
	for _, uncleaned := range uncleanedList {
		clean := cleanPath(uncleaned)
		if !isAbs(uncleaned) || !isAbs(clean) {
			return nil, true
		}
		add(uncleaned)
		add(clean)
		for _, probe := range []string{uncleaned, clean} {
			if real, err := e.resolve(probe); err != nil {
				if errors.Is(err, ErrOffLimits) || errors.Is(err, ErrTooManyLinks) {
					return nil, true
				}
				add(real)
			} else {
				add(real)
			}
		}
	}
	return out, false
}

// SecretPathDeniedFor reports whether rawPath (or its resolved symlink target) refers to a
// credential/secret path that origin:inbox conversations must never read or modify. own grants
// a conversation its own spilled tool outputs; recursive applies directory-ancestor checks.
func (e *Engine) SecretPathDeniedFor(own OwnSteps, rawPath, baseCwd string, recursive bool) bool {
	if rawPath == "" {
		return false
	}
	uncleanedList, bad := UncleanedCandidates(rawPath, baseCwd, e.home)
	if bad {
		return true
	}
	var candidates []string
	for _, uncleaned := range uncleanedList {
		clean := cleanPath(uncleaned)
		if !isAbs(uncleaned) || !isAbs(clean) {
			return true
		}
		for _, c := range OriginalAndResolved(clean) {
			if !slices.Contains(candidates, c) {
				candidates = append(candidates, c)
			}
		}
		// Resolve symlinks on the UNCLEANED path first so symlink + ".." cannot escape lexical cleaning.
		for _, probe := range []string{uncleaned, clean} {
			if real, err := e.resolve(probe); err != nil {
				if errors.Is(err, ErrOffLimits) || errors.Is(err, ErrTooManyLinks) {
					return true
				}
				if real != "" && !slices.Contains(candidates, real) {
					candidates = append(candidates, real)
				}
			} else if real != "" && !slices.Contains(candidates, real) {
				candidates = append(candidates, real)
			}
		}
	}
	patterns := e.secretPatterns()
	open := OpenOwnSteps(own, candidates, e.agyRoots())
	for _, cand := range candidates {
		if errors.Is(e.offLimits(cand), ErrOffLimits) {
			return true
		}
		if recursive && SensitiveVirtualRoot(cand) {
			return true
		}
		for _, pat := range patterns {
			if slices.Contains(open, lowerTrimSlash(pat)) {
				continue
			}
			if DenyPatternMatches(cand, pat) {
				return true
			}
			if recursive && PathIsAncestorOfPattern(cand, pat) {
				return true
			}
		}
	}
	return false
}

// RuntimePermissionSecretDeniedFor decides the hard-deny for a non-Bash tool call carrying file
// paths, cwds or globs. Malformed or deeply nested payloads fail closed.
func (e *Engine) RuntimePermissionSecretDeniedFor(own OwnSteps, toolName string, toolInput json.RawMessage, baseCwd string) bool {
	isBash := strings.EqualFold(strings.TrimSpace(toolName), "bash") || strings.EqualFold(strings.TrimSpace(toolName), "run_command")
	if isBash {
		return false
	}
	fileOrSearch := IsFileOrSearchTool(toolName)
	recursive := IsRecursiveSearchTool(toolName)
	baseDirs, badBase := e.ResolveBaseDir(baseCwd, "")
	if badBase {
		return true
	}
	var v any
	if strings.TrimSpace(string(toolInput)) == "" {
		if recursive {
			return len(baseDirs) == 0 || e.SecretPathDeniedFor(own, baseCwd, baseCwd, true)
		}
		return false
	}
	if err := json.Unmarshal(toolInput, &v); err != nil {
		return true // fail closed on malformed tool input in inbox mode
	}
	var paths, cwds, patterns []string
	if overflow := CollectToolPaths(v, 0, &paths, &cwds, &patterns, IsContentSearchTool(toolName), IsTextEditTool(toolName)); overflow {
		return true // fail closed on deeply nested payloads
	}
	if !fileOrSearch && len(paths) == 0 && len(cwds) == 0 && len(patterns) == 0 {
		return false
	}
	fallbackBases := cloneStrings(baseDirs)
	if len(fallbackBases) == 0 {
		fallbackBases = []string{baseCwd}
	}
	searchCwds := []string{}
	addBase := func(dst *[]string, cand string) {
		if cand != "" && !slices.Contains(*dst, cand) {
			*dst = append(*dst, cand)
		}
	}
	for _, c := range cwds {
		if c == "" {
			continue
		}
		for _, fb := range fallbackBases {
			if e.SecretPathDeniedFor(own, c, fb, recursive) {
				return true
			}
			resolved, bad := e.ResolveBaseDir(c, fb)
			if bad {
				return true
			}
			for _, r := range resolved {
				addBase(&searchCwds, r)
			}
		}
	}
	for _, b := range baseDirs {
		addBase(&searchCwds, b)
	}
	if len(searchCwds) == 0 {
		searchCwds = []string{""}
	}
	if recursive && len(paths) == 0 {
		if len(baseDirs) == 0 && len(cwds) == 0 {
			return true // fail closed when recursive search omits both path and cwd
		}
		for _, c := range searchCwds {
			for _, fb := range fallbackBases {
				if c != "" && e.SecretPathDeniedFor(own, c, fb, true) {
					return true
				}
			}
		}
	}
	patternBases := cloneStrings(searchCwds)
	for _, p := range paths {
		for _, c := range searchCwds {
			if e.SecretPathDeniedFor(own, p, c, recursive) {
				return true
			}
			resolved, bad := e.ResolveBaseDir(p, c)
			if bad {
				return true
			}
			for _, r := range resolved {
				addBase(&patternBases, r)
			}
		}
	}
	for _, pat := range patterns {
		prefix, denied := PatternCheck(pat)
		if denied {
			return true
		}
		if prefix != "" {
			for _, b := range patternBases {
				if e.SecretPathDeniedFor(own, prefix, b, true) {
					return true
				}
			}
		}
	}
	return false
}

// SharedMemoryPath reports whether rawPath resolves into one of the shared auto-memory
// directories for the base/session cwds.
func (e *Engine) SharedMemoryPath(rawPath, baseCwd string, sessionCwds ...string) bool {
	if rawPath == "" {
		return false
	}
	uncleanedList, _ := UncleanedCandidates(rawPath, baseCwd, e.home)
	if len(uncleanedList) == 0 {
		return false
	}
	var candidates []string
	for _, uncleaned := range uncleanedList {
		clean := cleanPath(uncleaned)
		for _, c := range OriginalAndResolved(clean) {
			if !slices.Contains(candidates, c) {
				candidates = append(candidates, c)
			}
		}
		for _, probe := range []string{uncleaned, clean} {
			if real, err := e.resolve(probe); err == nil && real != "" && !slices.Contains(candidates, real) {
				candidates = append(candidates, real)
			}
		}
	}
	cwds := append(cloneStrings(sessionCwds), baseCwd)
	patterns := e.memoryPatterns(cwds...)
	for _, cand := range candidates {
		for _, pat := range patterns {
			if DenyPatternMatches(cand, pat) {
				return true
			}
		}
	}
	return false
}

// RuntimePermissionMemoryDenied decides the shared-memory write/access guard for a non-Bash
// tool call. Bash is handled by the command gate; malformed payloads do not deny here (the
// secret guard owns fail-closed parsing).
func (e *Engine) RuntimePermissionMemoryDenied(toolName string, toolInput json.RawMessage, baseCwd, sessionCwd string) bool {
	isBash := strings.EqualFold(strings.TrimSpace(toolName), "bash") || strings.EqualFold(strings.TrimSpace(toolName), "run_command")
	if isBash {
		return false
	}
	if strings.TrimSpace(string(toolInput)) == "" {
		return false
	}
	var v any
	if err := json.Unmarshal(toolInput, &v); err != nil {
		return false
	}
	var paths, cwds, patterns []string
	if CollectToolPaths(v, 0, &paths, &cwds, &patterns, false, IsTextEditTool(toolName)) {
		return false
	}
	bases := []string{}
	if baseCwd != "" {
		bases = append(bases, baseCwd)
	}
	for _, c := range cwds {
		if e.SharedMemoryPath(c, baseCwd, sessionCwd) {
			return true
		}
		if resolved, bad := e.ResolveBaseDir(c, baseCwd); !bad {
			for _, r := range resolved {
				if r != "" && !slices.Contains(bases, r) {
					bases = append(bases, r)
				}
			}
		}
	}
	if len(bases) == 0 {
		bases = []string{""}
	}
	for _, p := range paths {
		for _, b := range bases {
			if e.SharedMemoryPath(p, b, sessionCwd) {
				return true
			}
		}
	}
	return false
}
