package extension

import (
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/i18n"
)

// skillAgentsManifest is a manifest with the given skills contributions (each a JSON object) at the given version.
func skillAgentsManifest(t *testing.T, version string, skills ...string) *Manifest {
	t.Helper()
	m, err := Parse([]byte(`{"manifest_version": 1, "id": "docs", "name": "Docs", "version": "` + version + `", "contributes": {"skills": [` + strings.Join(skills, ", ") + `]}}`))
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// skillAgentsLine is the "skills_agents" line in lines, if there is one.
func skillAgentsLine(lines []PermissionLine) (PermissionLine, bool) {
	i := slices.IndexFunc(lines, func(l PermissionLine) bool { return l.Key == "skills_agents" })
	if i < 0 {
		return PermissionLine{}, false
	}
	return lines[i], true
}

// agentSkillIDsOf are the ids of m's skills for the Agents on every computer, in manifest order.
func agentSkillIDsOf(m *Manifest) []string {
	var out []string
	for _, s := range m.AgentSkills() {
		out = append(out, s.ID)
	}
	return out
}

// A skill marked agents parses, and Manifest.AgentSkills lists only those (an explicit "agents": false is a skill
// only the assistant gets); agents on a skill from the data directory is refused, naming agents (#16265).
func TestSkillAgentsParse(t *testing.T) {
	m := skillAgentsManifest(t, "1.0.0",
		`{"id": "docs", "dir": "skills/docs", "agents": true}`,
		`{"id": "plain", "dir": "skills/plain"}`,
		`{"id": "off", "dir": "skills/off", "agents": false}`,
		`{"id": "notes", "title": "Notes", "dir": "skills/notes", "agents": true, "programs": {"notes": {"linux-amd64": "bin/notes-linux-amd64"}}}`,
		`{"id": "written", "dir": "skills", "source": "data"}`)
	if got := agentSkillIDsOf(m); !slices.Equal(got, []string{"docs", "notes"}) {
		t.Fatal("only skills marked agents, never a data one:", got)
	}
	if len(m.Skills()) != 5 {
		t.Fatal("every skill is still the assistant's:", len(m.Skills()))
	}

	doc := `{"manifest_version": 1, "id": "docs", "name": "Docs", "version": "1.0.0", "contributes": {"skills": [{"id": "x", "dir": "skills", "source": "data", "agents": true}]}}`
	if _, err := Parse([]byte(doc)); err == nil || !strings.Contains(err.Error(), "agents") {
		t.Fatal("agents with source data must be refused, naming agents:", err)
	}
	none := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs", "agents": false}`)
	if got := none.AgentSkills(); len(got) != 0 {
		t.Fatal(`"agents": false gives the Agents nothing:`, got)
	}
}

// The consent digest holds the skills marked agents as sorted ids: a manifest without any keeps exactly the digest it
// had (agents false or absent, or no skills at all), marking a skill changes it, and the order of skills does not.
func TestSkillAgentsDigest(t *testing.T) {
	without := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs"}`, `{"id": "notes", "dir": "skills/notes"}`)
	off := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs", "agents": false}`, `{"id": "notes", "dir": "skills/notes", "agents": false}`)
	bare, err := Parse([]byte(`{"manifest_version": 1, "id": "docs", "name": "Docs", "version": "1.0.0", "contributes": {"themes": [{"id": "t", "name": "T", "light": {"accent": "#112233"}, "dark": {"accent": "#DDEEFF"}}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if Digest(without) != Digest(off) || Digest(without) != Digest(bare) {
		t.Fatal("without agents the digest is what it was:", Digest(without), Digest(off), Digest(bare))
	}

	one := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`, `{"id": "notes", "dir": "skills/notes"}`)
	both := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`, `{"id": "notes", "dir": "skills/notes", "agents": true}`)
	swapped := skillAgentsManifest(t, "1.0.0", `{"id": "notes", "dir": "skills/notes", "agents": true}`, `{"id": "docs", "dir": "skills/docs", "agents": true}`)
	if Digest(without) == Digest(one) || Digest(one) == Digest(both) {
		t.Fatal("marking a skill agents must change the digest")
	}
	if Digest(both) != Digest(swapped) {
		t.Fatal("the digest must not depend on the order of skills")
	}
}

// An upgrade asks again only when it gives the Agents a skill they did not have: a skill newly marked agents or a new
// skill marked agents does; keeping the same one or taking agents away does not.
func TestSkillAgentsMorePermissions(t *testing.T) {
	installed := func(x *Manifest) *Extension {
		return &Extension{Record: Record{ID: x.ID, Granted: x.Permissions, GrantedDigest: Digest(x)}, Manifest: x, Full: x}
	}
	plain := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs"}`)
	marked := skillAgentsManifest(t, "1.1.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`)
	same := skillAgentsManifest(t, "1.2.0", `{"id": "docs", "title": "Docs", "dir": "skills/docs", "agents": true}`)
	added := skillAgentsManifest(t, "1.2.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`, `{"id": "notes", "dir": "skills/notes", "agents": true}`)
	addedPlain := skillAgentsManifest(t, "1.2.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`, `{"id": "notes", "dir": "skills/notes"}`)

	if !MorePermissions(installed(plain), marked) {
		t.Fatal("marking an existing skill agents must ask again")
	}
	if !MorePermissions(installed(marked), added) {
		t.Fatal("a new skill marked agents must ask again")
	}
	if MorePermissions(installed(marked), same) {
		t.Fatal("keeping the same skill for the Agents must not ask again")
	}
	if MorePermissions(installed(marked), addedPlain) {
		t.Fatal("a new skill only the assistant gets must not ask again")
	}
	if MorePermissions(installed(marked), plain) {
		t.Fatal("taking agents away must not ask again")
	}
}

// Install shows a "skills_agents" line naming each skill by its title (its id without one) in en, zh-Hans and ja;
// an upgrade shows the "more" line naming only the skills the Agents did not have.
func TestSkillAgentsExplainAndAdded(t *testing.T) {
	plain := skillAgentsManifest(t, "1.0.0", `{"id": "docs", "dir": "skills/docs"}`, `{"id": "notes", "title": "Field Notes", "dir": "skills/notes"}`)
	one := skillAgentsManifest(t, "1.1.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`, `{"id": "notes", "title": "Field Notes", "dir": "skills/notes"}`)
	both := skillAgentsManifest(t, "1.2.0", `{"id": "docs", "dir": "skills/docs", "agents": true}`, `{"id": "notes", "title": "Field Notes", "dir": "skills/notes", "agents": true}`)

	if _, ok := skillAgentsLine(Explain(plain)); ok {
		t.Fatal("no skills_agents line without agents:", Explain(plain))
	}
	seen := map[string]i18n.Lang{}
	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		line, ok := skillAgentsLine(ExplainWith(lang, both, nil))
		if !ok || line.Title == "" || line.Detail == "" || !strings.Contains(line.Detail, "docs") ||
			!strings.Contains(line.Detail, "Field Notes") ||
			strings.Contains(line.Title+line.Detail, "extension-permissions.") || strings.Contains(line.Detail, "{names}") {
			t.Errorf("%s install line: %+v", lang, line)
		}
		if line.Title != i18n.T(lang, "extension-permissions.skills_agents_title") {
			t.Errorf("%s install title: %q", lang, line.Title)
		}
		if other, dup := seen[line.Title+line.Detail]; dup {
			t.Errorf("%s reads the same as %s: %+v", lang, other, line)
		}
		seen[line.Title+line.Detail] = lang
	}

	for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
		more, ok := skillAgentsLine(AddedWith(lang, one, both, nil))
		if !ok || more.Title != i18n.T(lang, "extension-permissions.skills_agents_more_title") ||
			!strings.Contains(more.Detail, "Field Notes") || strings.Contains(more.Detail, "docs") {
			t.Errorf("%s upgrade line names only the new skill: %+v", lang, more)
		}
	}
	if first, ok := skillAgentsLine(AddedWith(i18n.En, plain, one, nil)); !ok || !strings.Contains(first.Detail, "docs") || strings.Contains(first.Detail, "Field Notes") {
		t.Fatalf("newly marked skill on upgrade: %+v", first)
	}
	for _, c := range []struct {
		what   string
		old, m *Manifest
	}{{"unchanged", both, both}, {"agents taken away", both, plain}} {
		if line, ok := skillAgentsLine(AddedWith(i18n.En, c.old, c.m, nil)); ok {
			t.Errorf("%s: no skills_agents line on upgrade, got %+v", c.what, line)
		}
	}
}
