package memrecall

import (
	"os"
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

// projectAliasResolutionEnabled resolves the saved owner control, or both legacy opt-ins when none is saved.
// Every other legacy value preserves the original project resolution path.
func projectAliasResolutionEnabled() bool {
	return projectAliasEnabled(os.Getenv)
}

func projectAliasEnabled(getenv func(string) string) bool {
	legacy := memorycontrols.ParseLegacyEnv(getenv).UniqueProjectAlias()
	return memorycontrols.UniqueProjectAliasEnabled(legacy)
}

// resolveExactProjectAlias resolves only complete query/tag equality. Exact slugs
// outrank exact names and aliases; ambiguity at the highest matched tier fails closed.
func resolveExactProjectAlias(queryNorm, tagNorm string, catalog []KnownProject) (KnownProject, bool, bool) {
	terms := make(map[string]struct{}, 2)
	for _, text := range []string{queryNorm, tagNorm} {
		if term := NormalizeProject(text); term != "" {
			terms[term] = struct{}{}
		}
	}
	if len(terms) == 0 {
		return KnownProject{}, false, false
	}

	slugMatches := make(map[string]KnownProject)
	for _, p := range catalog {
		slug := NormalizeProject(p.slug)
		if _, ok := terms[slug]; slug != "" && ok {
			recordExactProject(slugMatches, p)
		}
	}
	if len(slugMatches) != 0 {
		return uniqueExactProject(slugMatches)
	}

	aliasMatches := make(map[string]KnownProject)
	for _, p := range catalog {
		matched := false
		if _, ok := terms[normalizeBareName(p.name)]; ok {
			matched = true
		}
		if !matched {
			for _, alias := range p.aliases {
				if _, ok := terms[normalizeBareName(alias)]; ok {
					matched = true
					break
				}
			}
		}
		if matched {
			recordExactProject(aliasMatches, p)
		}
	}
	return uniqueExactProject(aliasMatches)
}

func recordExactProject(matches map[string]KnownProject, p KnownProject) {
	slug := canonicalKnownSlug(p)
	if slug == "" {
		return
	}
	previous, exists := matches[slug]
	if !exists || (strings.TrimSpace(previous.name) == "" && strings.TrimSpace(p.name) != "") {
		matches[slug] = p
	}
}

func uniqueExactProject(matches map[string]KnownProject) (KnownProject, bool, bool) {
	if len(matches) == 0 {
		return KnownProject{}, false, false
	}
	if len(matches) != 1 {
		return KnownProject{}, true, false
	}
	for _, p := range matches {
		return p, true, true
	}
	return KnownProject{}, false, false
}

func normalizedEntryProjectAliases(aliases []string) []string {
	if len(aliases) == 0 || !projectAliasResolutionEnabled() {
		return nil
	}
	seen := make(map[string]struct{}, len(aliases))
	out := make([]string, 0, len(aliases))
	for _, alias := range aliases {
		norm := normalizeBareName(alias)
		if norm == "" || norm == "global" {
			continue
		}
		if _, exists := seen[norm]; exists {
			continue
		}
		seen[norm] = struct{}{}
		out = append(out, norm)
	}
	return out
}

func matchesEntryProjectAlias(value string, aliases []string) bool {
	for _, alias := range aliases {
		if value == alias {
			return true
		}
	}
	return false
}
