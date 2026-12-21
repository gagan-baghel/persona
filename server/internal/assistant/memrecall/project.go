package memrecall

import (
	"cmp"
	"slices"
	"strings"
	"unicode/utf8"
)

// ProjectScopePrefix marks project-scoped subject tags ("scope:project:<slug>")
// on memory-extension entries.
const ProjectScopePrefix = "scope:project:"

const bareProjectPrefix = "project:"

// genericProjectNames supplements EntityStopwords with generic workspace/architecture
// words that must never auto-bind a non-leader conversation to a project.
var genericProjectNames = map[string]bool{
	"runtime": true, "workspace": true, "repo": true, "repository": true,
	"backend": true, "frontend": true, "mobile": true, "platform": true,
	"infra": true, "common": true, "shared": true, "internal": true,
	"public": true, "private": true, "local": true, "remote": true,
	"staging": true, "production": true, "prod": true, "dev": true,
}

// KnownProject describes one live project from the hub's project registry for
// non-leader single-project resolution. All fields are unexported; construct via
// NewKnownProject.
type KnownProject struct {
	slug    string
	name    string
	aliases []string
}

// NewKnownProject constructs a KnownProject with its canonical slug, optional display
// name, and optional aliases.
func NewKnownProject(slug, name string, aliases ...string) KnownProject {
	return KnownProject{slug: slug, name: name, aliases: aliases}
}

// ProjectContext carries optional non-leader context signals for ResolveProjectWithContext:
// projects explicitly bound to the session (from workspace path, workspace mentions, or
// task/side-chat binding), the single-turn user query text, the recall tag, and the known
// live project catalog. All fields are unexported; construct via NewProjectContext.
type ProjectContext struct {
	bound   []KnownProject
	query   string
	tag     string
	catalog []KnownProject
}

// NewProjectContext constructs a ProjectContext for non-leader single-project resolution.
func NewProjectContext(bound []KnownProject, query, tag string, catalog []KnownProject) ProjectContext {
	return ProjectContext{bound: bound, query: query, tag: tag, catalog: catalog}
}

// NormalizeProject canonicalizes a project identifier by trimming whitespace,
// stripping any leading "scope:project:" or "project:" prefixes, collapsing internal
// whitespace, and lowercasing. Empty values and the sentinel "global" return "".
func NormalizeProject(raw string) string {
	s := stripProjectPrefixes(raw)
	if s == "" || s == "global" {
		return ""
	}
	return s
}

// IsExplicitGlobalProject reports whether raw explicitly names the "global" sentinel
// (with or without leading "scope:project:" / "project:" prefixes), used to let
// non-leader callers explicitly opt out of single-project auto-resolution.
func IsExplicitGlobalProject(raw string) bool {
	return stripProjectPrefixes(raw) == "global"
}

func stripProjectPrefixes(raw string) string {
	s := strings.TrimSpace(raw)
	for {
		low := strings.ToLower(s)
		switch {
		case strings.HasPrefix(low, ProjectScopePrefix):
			s = strings.TrimSpace(s[len(ProjectScopePrefix):])
		case strings.HasPrefix(low, bareProjectPrefix):
			s = strings.TrimSpace(s[len(bareProjectPrefix):])
		default:
			return normalizeBareName(s)
		}
	}
}

func normalizeBareName(raw string) string {
	return strings.ToLower(strings.Join(strings.Fields(strings.TrimSpace(raw)), " "))
}

// EntryProjectMatch is the single source of truth for project-scope matching shared by
// leader bound-project memory and decisions_query recall:
//
//   - hasProjectScope is true iff subjects carries at least one non-empty
//     "scope:project:<X>" marker.
//   - When hasProjectScope is true: matchesProject is true iff at least one
//     "scope:project:<X>" marker equals projectSlug or projectName (preventing entries
//     explicitly scoped to another project from bleeding in via bare subject mentions).
//   - When hasProjectScope is false: matchesProject is true iff a bare subject equals
//     projectSlug or projectName exactly; entries with no project scope remain global
//     (hasProjectScope == false) so decisions_query preserves them without exclusion.
//   - Optional projectAliases are exact alternatives only when the unique
//     project alias control is enabled.
func EntryProjectMatch(subjects []string, projectSlug, projectName string, projectAliases ...string) (hasProjectScope, matchesProject bool) {
	normSlug := NormalizeProject(projectSlug)
	normName := normalizeBareName(projectName)
	if normName == normSlug {
		normName = ""
	}
	normAliases := normalizedEntryProjectAliases(projectAliases)

	prefixMatched := false
	bareMatched := false
	for _, raw := range subjects {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if len(trimmed) >= len(ProjectScopePrefix) && strings.EqualFold(trimmed[:len(ProjectScopePrefix)], ProjectScopePrefix) {
			scoped := NormalizeProject(trimmed[len(ProjectScopePrefix):])
			if scoped == "" {
				continue
			}
			hasProjectScope = true
			if (normSlug != "" && scoped == normSlug) || (normName != "" && scoped == normName) || matchesEntryProjectAlias(scoped, normAliases) {
				prefixMatched = true
			}
			continue
		}
		bare := normalizeBareName(trimmed)
		if bare == "" {
			continue
		}
		if (normSlug != "" && bare == normSlug) || (normName != "" && bare == normName) || matchesEntryProjectAlias(bare, normAliases) {
			bareMatched = true
		}
	}
	if hasProjectScope {
		return true, prefixMatched
	}
	return false, bareMatched
}

// ResolveProject determines the effective (slug, displayName) filter for decisions_query:
//   - A non-empty explicitProject always takes precedence (when it matches a leader's
//     boundSlug, boundName is also retained for exact bare-name matching).
//   - When explicitProject is empty, a leader conversation falls back to its bound
//     direction project; main chat and non-leader/unbound sessions return ("", "").
func ResolveProject(explicitProject string, isLeader bool, boundSlug, boundName string) (slug, name string) {
	if exp := NormalizeProject(explicitProject); exp != "" {
		if isLeader && NormalizeProject(boundSlug) == exp {
			return exp, strings.TrimSpace(boundName)
		}
		return exp, ""
	}
	if !isLeader {
		return "", ""
	}
	if bSlug := NormalizeProject(boundSlug); bSlug != "" {
		return bSlug, strings.TrimSpace(boundName)
	}
	if bName := strings.TrimSpace(boundName); bName != "" {
		return NormalizeProject(bName), bName
	}
	return "", ""
}

// ResolveProjectWithContext extends ResolveProject for non-leader conversations while
// preserving explicitProject and leader behavior unchanged:
//   - A non-empty explicitProject or a leader conversation always delegates directly to
//     ResolveProject.
//   - For non-leader conversations with no explicitProject, it gathers distinct known
//     projects hit by explicit session bindings (workspace path, @workspace mention, or
//     task/side-chat binding) and by the single-turn query or recall tag against the
//     known live project catalog.
//   - It returns the project ONLY when exactly one distinct project is matched. Zero
//     matches or two or more distinct projects strictly fail open to ("", "").
func ResolveProjectWithContext(explicitProject string, isLeader bool, boundSlug, boundName string, ctx ProjectContext) (slug, name string) {
	if isLeader || NormalizeProject(explicitProject) != "" || IsExplicitGlobalProject(explicitProject) {
		return ResolveProject(explicitProject, isLeader, boundSlug, boundName)
	}

	catalogBySlug := make(map[string]KnownProject, len(ctx.catalog))
	for _, p := range ctx.catalog {
		s := canonicalKnownSlug(p)
		if s == "" {
			continue
		}
		if _, exists := catalogBySlug[s]; !exists {
			catalogBySlug[s] = p
		}
	}

	matched := map[string]string{}
	record := func(p KnownProject) {
		s := canonicalKnownSlug(p)
		if s == "" {
			return
		}
		display := strings.TrimSpace(p.name)
		if display == "" {
			if cp, ok := catalogBySlug[s]; ok {
				display = strings.TrimSpace(cp.name)
			}
		}
		if prev, ok := matched[s]; !ok || (prev == "" && display != "") {
			matched[s] = display
		}
	}

	for _, b := range ctx.bound {
		record(b)
	}

	queryNorm := normalizeBareName(ctx.query)
	tagNorm := normalizeBareName(ctx.tag)
	explicitTagSlug := ""
	if strings.HasPrefix(tagNorm, ProjectScopePrefix) || strings.HasPrefix(tagNorm, bareProjectPrefix) {
		explicitTagSlug = NormalizeProject(tagNorm)
	}

	exactMatched := false
	if projectAliasResolutionEnabled() {
		if p, found, unique := resolveExactProjectAlias(queryNorm, tagNorm, ctx.catalog); found {
			if !unique {
				return "", ""
			}
			record(p)
			exactMatched = true
		}
	}

	if !exactMatched && (queryNorm != "" || tagNorm != "") {
		for _, p := range ctx.catalog {
			s := canonicalKnownSlug(p)
			if s == "" {
				continue
			}
			if explicitTagSlug != "" && explicitTagSlug == s {
				record(p)
				continue
			}
			if projectMatchesText(p, queryNorm) || projectMatchesText(p, tagNorm) {
				record(p)
			}
		}
	}

	if len(matched) != 1 {
		return "", ""
	}
	for s, display := range matched {
		return s, display
	}
	return "", ""
}

func canonicalKnownSlug(p KnownProject) string {
	if s := NormalizeProject(p.slug); s != "" {
		return s
	}
	return NormalizeProject(p.name)
}

func projectMatchesText(p KnownProject, textNorm string) bool {
	if textNorm == "" {
		return false
	}
	if s := NormalizeProject(p.slug); isSpecificProjectTerm(s) && matchProjectTerm(textNorm, s) {
		return true
	}
	if n := normalizeBareName(p.name); isSpecificProjectTerm(n) && matchProjectTerm(textNorm, n) {
		return true
	}
	for _, a := range p.aliases {
		if norm := normalizeBareName(a); isSpecificProjectTerm(norm) && matchProjectTerm(textNorm, norm) {
			return true
		}
	}
	return false
}

func isSpecificProjectTerm(term string) bool {
	if term == "" || term == "global" || EntityStopwords[term] || genericProjectNames[term] {
		return false
	}
	if isASCIIString(term) {
		return len(term) >= 3 && HasASCIILetter(term)
	}
	return utf8.RuneCountInString(term) >= 2 && containsLetter(term)
}

func isProjectIdentByte(b byte) bool {
	return isASCIIAlnum(b) || b == '-' || b == '_'
}

func matchProjectTerm(textNorm, term string) bool {
	if term == "" || len(term) > len(textNorm) {
		return false
	}
	checkLeft := isProjectIdentByte(term[0])
	checkRight := isProjectIdentByte(term[len(term)-1])
	if !checkLeft && !checkRight {
		return strings.Contains(textNorm, term)
	}
	start := 0
	for {
		idx := strings.Index(textNorm[start:], term)
		if idx < 0 {
			return false
		}
		pos := start + idx
		end := pos + len(term)
		leftOK := !checkLeft || pos == 0 || !isProjectIdentByte(textNorm[pos-1])
		rightOK := !checkRight || end == len(textNorm) || !isProjectIdentByte(textNorm[end])
		if leftOK && rightOK {
			return true
		}
		start = pos + 1
	}
}

// SelectProjectEntries filters items whose subject tags match (projectSlug, projectName)
// via EntryProjectMatch and are not already in dedup, returning them ordered by rank DESC
// then original slice index DESC (so higher-rank and newer entries win).
func SelectProjectEntries[T any](
	items []T,
	projectSlug, projectName string,
	dedup *TurnDedup,
	fields func(T) (id, normText string, tags []string, rank int),
) []T {
	type hit struct {
		item  T
		rank  int
		order int
	}
	var hits []hit
	for idx, item := range items {
		id, norm, tags, rank := fields(item)
		if dedup.Has(id, norm) {
			continue
		}
		if _, ok := EntryProjectMatch(tags, projectSlug, projectName); ok {
			hits = append(hits, hit{item: item, rank: rank, order: idx})
		}
	}
	slices.SortStableFunc(hits, func(x, y hit) int {
		if c := cmp.Compare(y.rank, x.rank); c != 0 {
			return c
		}
		return cmp.Compare(y.order, x.order)
	})
	out := make([]T, len(hits))
	for i, h := range hits {
		out[i] = h.item
	}
	return out
}
