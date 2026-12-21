package memrecall

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/memorycontrols"
)

type projectAliasGate struct {
	name      string
	memoryLab string
	alias     string
	enabled   bool
}

var projectAliasGates = []projectAliasGate{
	{name: "both unset"},
	{name: "memory lab only", memoryLab: "1"},
	{name: "alias only", alias: "1"},
	{name: "memory lab disabled", memoryLab: "0", alias: "1"},
	{name: "alias disabled", memoryLab: "1", alias: "0"},
	{name: "non-numeric opt-ins", memoryLab: "true", alias: "on"},
	{name: "both enabled", memoryLab: "1", alias: "1", enabled: true},
}

func setProjectAliasGate(t *testing.T, gate projectAliasGate) {
	t.Helper()
	t.Setenv(EnvMemoryLab, gate.memoryLab)
	t.Setenv(memorycontrols.EnvUniqueProjectAlias, gate.alias)
}

func TestProjectAliasEnabled(t *testing.T) {
	if projectAliasEnabled(nil) {
		t.Fatal("nil getenv must keep exact alias resolution disabled")
	}
	for _, gate := range projectAliasGates {
		t.Run(gate.name, func(t *testing.T) {
			got := projectAliasEnabled(func(key string) string {
				switch key {
				case EnvMemoryLab:
					return gate.memoryLab
				case memorycontrols.EnvUniqueProjectAlias:
					return gate.alias
				default:
					return ""
				}
			})
			if got != gate.enabled {
				t.Fatalf("projectAliasEnabled() = %v, want %v", got, gate.enabled)
			}
		})
	}
}

func TestResolveProjectAliasGateBehavior(t *testing.T) {
	alpha := NewKnownProject("proj-alpha", "Alpha Platform", "ab", "alpha-core", "shared-alias", "proj-beta", "Beta Console")
	beta := NewKnownProject("proj-beta", "Beta Console", "beta-ui", "shared-alias", "proj-alpha")
	gamma := NewKnownProject("proj-gamma", "Gamma Console", "workspace", "proj-alpha")
	catalog := []KnownProject{
		alpha,
		NewKnownProject("proj-alpha", "", "ab"),
		beta,
		gamma,
	}
	cases := []struct {
		name       string
		explicit   string
		isLeader   bool
		boundSlug  string
		boundName  string
		bound      []KnownProject
		query      string
		tag        string
		legacySlug string
		legacyName string
		aliasSlug  string
		aliasName  string
	}{
		{
			name: "unique exact short alias", query: "ab",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "exact alias normalization", query: "  AB  ",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "unique exact generic alias", query: "workspace",
			aliasSlug: "proj-gamma", aliasName: "Gamma Console",
		},
		{
			name: "unique exact display name", query: "Alpha Platform",
			legacySlug: "proj-alpha", legacyName: "Alpha Platform",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "unique exact long alias", query: "alpha-core",
			legacySlug: "proj-alpha", legacyName: "Alpha Platform",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "exact slug outranks another project alias", query: "proj-beta",
			aliasSlug: "proj-beta", aliasName: "Beta Console",
		},
		{
			name: "exact slug outranks two aliases", query: "proj-alpha",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "shared exact alias stays unresolved", query: "shared-alias",
		},
		{
			name: "name and alias collision stays unresolved", query: "Beta Console",
		},
		{
			name: "explicit project wins over exact alias", explicit: "proj-beta", query: "ab",
			legacySlug: "proj-beta", aliasSlug: "proj-beta",
		},
		{
			name: "leader binding wins over exact alias", isLeader: true,
			boundSlug: "proj-beta", boundName: "Beta Console", query: "ab",
			legacySlug: "proj-beta", legacyName: "Beta Console",
			aliasSlug: "proj-beta", aliasName: "Beta Console",
		},
		{
			name: "bound project conflict fails closed", bound: []KnownProject{beta}, query: "ab",
			legacySlug: "proj-beta", legacyName: "Beta Console",
		},
		{
			name: "same bound project and exact alias stays unique", bound: []KnownProject{alpha}, query: "ab",
			legacySlug: "proj-alpha", legacyName: "Alpha Platform",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "scoped exact short alias tag", tag: "scope:project:ab",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "two exact slugs stay unresolved", query: "proj-alpha", tag: "scope:project:proj-beta",
		},
		{
			name: "short alias in prose stays unresolved", query: "check ab settings",
		},
		{
			name: "long alias in prose keeps legacy behavior", query: "review alpha-core retries",
			legacySlug: "proj-alpha", legacyName: "Alpha Platform",
			aliasSlug: "proj-alpha", aliasName: "Alpha Platform",
		},
		{
			name: "unknown exact alias stays unresolved", query: "unknown-alias",
		},
		{
			name: "explicit global wins over exact alias", explicit: "global", query: "ab",
		},
	}

	for _, gate := range projectAliasGates {
		t.Run(gate.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					setProjectAliasGate(t, gate)
					ctx := NewProjectContext(tc.bound, tc.query, tc.tag, catalog)
					gotSlug, gotName := ResolveProjectWithContext(tc.explicit, tc.isLeader, tc.boundSlug, tc.boundName, ctx)
					wantSlug, wantName := tc.legacySlug, tc.legacyName
					if gate.enabled {
						wantSlug, wantName = tc.aliasSlug, tc.aliasName
					}
					if gotSlug != wantSlug || gotName != wantName {
						t.Fatalf("ResolveProjectWithContext() = (%q, %q), want (%q, %q)", gotSlug, gotName, wantSlug, wantName)
					}
				})
			}
		})
	}
}

func TestEntryProjectMatchAliasGateBehavior(t *testing.T) {
	cases := []struct {
		name        string
		subjects    []string
		slug        string
		projectName string
		aliases     []string
		legacyScope bool
		legacyMatch bool
		aliasScope  bool
		aliasMatch  bool
	}{
		{
			name: "explicit scope exact alias", subjects: []string{"scope:project:alpha-core"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
			legacyScope: true, aliasScope: true, aliasMatch: true,
		},
		{
			name: "bare exact alias", subjects: []string{"Alpha  Core"},
			slug: "proj-alpha", aliases: []string{"alpha core"},
			aliasMatch: true,
		},
		{
			name: "foreign scope blocks bare alias", subjects: []string{"scope:project:proj-beta", "alpha-core"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
			legacyScope: true, aliasScope: true,
		},
		{
			name: "foreign scope blocks bare slug", subjects: []string{"scope:project:proj-beta", "proj-alpha"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
			legacyScope: true, aliasScope: true,
		},
		{
			name: "foreign scope and foreign alias do not match", subjects: []string{"scope:project:proj-beta", "beta-ui"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
			legacyScope: true, aliasScope: true,
		},
		{
			name: "unscoped foreign alias does not match", subjects: []string{"beta-ui"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
		},
		{
			name: "slug match remains unchanged", subjects: []string{"scope:project:proj-alpha"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
			legacyScope: true, legacyMatch: true, aliasScope: true, aliasMatch: true,
		},
		{
			name: "display name match remains unchanged", subjects: []string{"Alpha Platform"},
			slug: "proj-alpha", projectName: "Alpha Platform", aliases: []string{"alpha-core"},
			legacyMatch: true, aliasMatch: true,
		},
		{
			name: "target alias scope among foreign scopes", subjects: []string{"scope:project:proj-beta", "scope:project:alpha-core"},
			slug: "proj-alpha", aliases: []string{"alpha-core"},
			legacyScope: true, aliasScope: true, aliasMatch: true,
		},
	}

	for _, gate := range projectAliasGates {
		t.Run(gate.name, func(t *testing.T) {
			for _, tc := range cases {
				t.Run(tc.name, func(t *testing.T) {
					setProjectAliasGate(t, gate)
					gotScope, gotMatch := EntryProjectMatch(tc.subjects, tc.slug, tc.projectName, tc.aliases...)
					wantScope, wantMatch := tc.legacyScope, tc.legacyMatch
					if gate.enabled {
						wantScope, wantMatch = tc.aliasScope, tc.aliasMatch
					}
					if gotScope != wantScope || gotMatch != wantMatch {
						t.Fatalf("EntryProjectMatch() = (%v, %v), want (%v, %v)", gotScope, gotMatch, wantScope, wantMatch)
					}
				})
			}
		})
	}
}
