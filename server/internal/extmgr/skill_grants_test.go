package extmgr

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

// grantPackage writes package id whose skill dir skills/<skill> is marked agents and carries program for linux-amd64,
// darwin-arm64 and windows-amd64, and whose skill skills/<id>-notes is marked agents without programs. extra are more
// skills contributions, as JSON.
func grantPackage(t *testing.T, id, skill, program string, extra ...string) string {
	t.Helper()
	notes := id + "-notes"
	skills := append([]string{
		fmt.Sprintf(`{"id": "%s-skill", "dir": "skills/%s", "agents": true, "programs": {%q: {
			"linux-amd64": "bin/%[3]s-linux-amd64", "darwin-arm64": "bin/%[3]s-darwin-arm64",
			"windows-amd64": "bin/%[3]s-windows-amd64.exe"}}}`, id, skill, program),
		fmt.Sprintf(`{"id": %q, "dir": "skills/%s", "agents": true}`, notes, notes),
	}, extra...)
	dir := declarativePackage(t, fmt.Sprintf(`{"manifest_version": 1, "id": %q, "name": "Office", "version": "1.0.0",
		"contributes": {"skills": [%s]}}`, id, strings.Join(skills, ", ")))
	writePackageFile(t, dir, "skills/"+skill+"/SKILL.md", "# "+skill+"\nRun bin/"+program+".\n")
	writePackageFile(t, dir, "skills/"+notes+"/SKILL.md", "# "+notes+"\n")
	for _, platform := range []string{"linux-amd64", "darwin-arm64", "windows-amd64.exe"} {
		writePackageFile(t, dir, "bin/"+program+"-"+platform, "build "+platform)
	}
	return dir
}

// agentSkillByName is the skill named name one call lists; false when it lists none.
func agentSkillByName(c nodeproto.AgentSkillsApply, name string) (nodeproto.AgentSkill, bool) {
	i := slices.IndexFunc(c.Skills, func(s nodeproto.AgentSkill) bool { return s.Name == name })
	if i < 0 {
		return nodeproto.AgentSkill{}, false
	}
	return c.Skills[i], true
}

// reservedLines are the lines logged that leave skill out of extension id's skills for where ("Agents", "the
// assistant") because the name is a built-in's.
func reservedLines(l *agentSkillsLog, id, skill, where string) []string {
	return l.with(fmt.Sprintf("plugin %s: skill %s: not sent to %s, the name is Persona's built-in skill's", id, skill, where))
}

// Who is granted the built-in persona-office's place (#16265): only the office extension's package skill of exactly
// that name, carrying the office program, installed from the official market under its current or a retired key.
// The same skill under extension dev, from a directory, a private market or a remote plugin without a package, another
// extension's, a data skill, a name that only folds to it, one without the program, or one with no directory is
// reserved and not granted; any other name is neither.
func TestSkillGrantedPredicate(t *testing.T) {
	official, retired, private := newMarketKey(t).text, newMarketKey(t).text, newMarketKey(t).text
	was := extension.Official
	extension.Official = extension.OfficialMarket{Spec: "github:example/plugins", SigningKey: official, PreviousSigningKeys: []string{retired}}
	t.Cleanup(func() { extension.Official = was })
	specs := map[string]string{"off1": "github:example/plugins", "priv": "github:someone/plugins"}
	specOf := func(id string) (string, bool) { s, ok := specs[id]; return s, ok }
	good := extension.Record{ID: "office", Source: extension.SourceInstalled, Origin: extension.MarketOrigin("off1", "office"),
		MarketKey: official, Enabled: true}
	skill := extension.SkillItem{ID: "office", Dir: "skills/persona-office", Agents: true,
		Programs: map[string]extension.Command{"office": {ByPlatform: map[string]string{"linux-amd64": "bin/office-linux-amd64"}}}}
	rec := func(edit func(*extension.Record)) extension.Record {
		r := good
		edit(&r)
		return r
	}
	item := func(edit func(*extension.SkillItem)) extension.SkillItem {
		s := skill
		edit(&s)
		return s
	}
	for _, tc := range []struct {
		name              string
		rec               extension.Record
		skill             extension.SkillItem
		as                string
		reserved, granted bool
	}{
		{"official office package", good, skill, "persona-office", true, true},
		{"official, retired key", rec(func(r *extension.Record) { r.MarketKey = retired }), skill, "persona-office", true, true},
		{"official, program attached", rec(func(r *extension.Record) { r.Remote = &extension.Remote{RPCSocket: "/run/office.sock", Package: true} }),
			skill, "persona-office", true, true},
		{"extension dev", rec(func(r *extension.Record) { r.Source, r.Origin, r.MarketKey = extension.SourceDev, "", "" }), skill, "persona-office", true, false},
		{"local upload", rec(func(r *extension.Record) { r.Origin, r.MarketKey = "", "" }), skill, "persona-office", true, false},
		{"directory upload", rec(func(r *extension.Record) { r.Origin, r.MarketKey = "dir:/tmp/office", "" }), skill, "persona-office", true, false},
		{"private market", rec(func(r *extension.Record) { r.Origin, r.MarketKey = extension.MarketOrigin("priv", "office"), private }),
			skill, "persona-office", true, false},
		{"private market, official key", rec(func(r *extension.Record) { r.Origin = extension.MarketOrigin("priv", "office") }),
			skill, "persona-office", true, false},
		{"official market, private key", rec(func(r *extension.Record) { r.MarketKey = private }), skill, "persona-office", true, false},
		{"remote plugin without a package", rec(func(r *extension.Record) { r.Remote = &extension.Remote{RPCSocket: "/run/office.sock"} }),
			skill, "persona-office", true, false},
		{"another extension, official", rec(func(r *extension.Record) { r.ID, r.Origin = "office2", extension.MarketOrigin("off1", "office2") }),
			skill, "persona-office", true, false},
		{"data skill", good, item(func(s *extension.SkillItem) { s.Source, s.Programs = extension.SourceData, nil }), "persona-office", true, false},
		{"name that folds to it", good, item(func(s *extension.SkillItem) { s.Dir = "skills/Persona-Office" }), "Persona-Office", true, false},
		{"without the office program", good, item(func(s *extension.SkillItem) {
			s.Programs = map[string]extension.Command{"other": skill.Programs["office"]}
		}), "persona-office", true, false},
		{"without programs", good, item(func(s *extension.SkillItem) { s.Programs = nil }), "persona-office", true, false},
		{"no directory (a skill without programs as the assistant lists it)", good, extension.SkillItem{}, "persona-office", true, false},
		{"a name no built-in reserves", good, item(func(s *extension.SkillItem) { s.Dir = "skills/office-notes" }), "office-notes", false, false},
		{"another built-in's name", good, skill, "persona-work", false, false},
	} {
		p := &extension.Extension{Record: tc.rec}
		reserved, granted := skillGranted(p, tc.skill, tc.as, specOf)
		if reserved != tc.reserved || granted != tc.granted {
			t.Errorf("%s: (reserved, granted) = (%v, %v), want (%v, %v)", tc.name, reserved, granted, tc.reserved, tc.granted)
		}
	}
	if reserved, granted := skillGranted(&extension.Extension{Record: good}, skill, "persona-office", func(string) (string, bool) { return "", false }); !reserved || granted {
		t.Errorf("the market gone: (reserved, granted) = (%v, %v), want (true, false)", reserved, granted)
	}
}

// The official office package's persona-office (from the official market, carrying office) is granted the built-in's
// place on both paths: plugins.assistant lists it with granted, and agent.skills.apply hands it over with granted, while
// its other skill goes as any other, not granted. Nothing is logged about the name.
func TestSkillGrantOfficialOfficePackage(t *testing.T) {
	h, logs := agentSkillsHub(t)
	installOfficial(t, h, deviceToken("dev_phone", roleFull), grantPackage(t, "office", "persona-office", "office"), "office")
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	got := assistantSkills(t, h, "m1")
	if s := got["persona-office"]; !s.Granted || s.Plugin != "office" || !slices.Equal(s.Programs, []string{"office"}) || !strings.HasPrefix(s.Digest, "p2-") {
		t.Fatalf("the assistant gets persona-office granted, with its program: %+v", s)
	}
	if s := got["office-notes"]; s.Name == "" || s.Granted {
		t.Fatalf("the other skill goes as before, not granted: %+v", s)
	}

	h.syncAgentSkills(context.Background(), m, true)
	calls := node.waitCalls(t, 3) // the digests, then each skill's files
	s, ok := agentSkillByName(calls[0], "persona-office")
	if !ok || !s.Granted || s.Extension != "office" || !slices.Equal(s.Programs, []string{"office"}) || s.Digest != got["persona-office"].Digest {
		t.Fatalf("the Agents get persona-office granted: %+v", calls[0])
	}
	if notes, ok := agentSkillByName(calls[0], "office-notes"); !ok || notes.Granted {
		t.Fatalf("the other skill goes to the Agents, not granted: %+v", calls[0])
	}
	if kept := node.kept(); len(kept) != 2 || kept["persona-office"] != s.Digest {
		t.Fatalf("the node keeps both: %v", kept)
	}
	if f := node.keptFiles("persona-office"); string(f["bin/office"]) != "build linux-amd64" || len(f) != 2 {
		t.Fatalf("with this platform's build at bin/office: %v", keys(f))
	}
	if l := logs.with("Persona's built-in"); len(l) != 0 {
		t.Fatalf("a granted skill is not logged: %v", l)
	}
}

// The same office package under extension dev is not granted the place: persona-office is sent on neither path, one
// line per path says why however often they ask, and its other skill is sent on both.
func TestSkillGrantDevPackageLeftOut(t *testing.T) {
	h, logs := agentSkillsHub(t)
	if _, err := h.extensions.reg.AddDev(grantPackage(t, "office", "persona-office", "office"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	for range 2 {
		if got := assistantSkills(t, h, "m1"); len(got) != 1 || got["office-notes"].Name == "" {
			t.Fatalf("the assistant gets the other skill alone: %v", got)
		}
	}
	h.syncAgentSkills(context.Background(), m, true)
	calls := node.waitCalls(t, 2)
	h.syncAgentSkills(context.Background(), m, true)
	calls = node.waitCalls(t, 3)
	for _, c := range calls {
		if !slices.Equal(agentSkillNames(c), []string{"office-notes"}) {
			t.Fatalf("the Agents get the other skill alone: %+v", c)
		}
	}
	if kept := node.kept(); len(kept) != 1 || kept["office-notes"] == "" {
		t.Fatalf("the node keeps the other skill: %v", kept)
	}
	if l := reservedLines(logs, "office", "persona-office", "Agents"); len(l) != 1 {
		t.Fatalf("one line for the Agents: %v", l)
	}
	if l := reservedLines(logs, "office", "persona-office", "the assistant"); len(l) != 1 {
		t.Fatalf("one line for the assistant: %v", l)
	}
}

// Another extension's skill named persona-office is left out on both paths, whether it comes from the official market
// carrying a program named office or from extension dev; the extensions' other skills are sent.
func TestSkillGrantOtherExtensionLeftOut(t *testing.T) {
	h, logs := agentSkillsHub(t)
	installOfficial(t, h, deviceToken("dev_phone", roleFull), grantPackage(t, "kit", "persona-office", "office"), "kit")
	if _, err := h.extensions.reg.AddDev(agentSkillsPackageNamed(t, "kit-dev", "persona-office"), nil, nil); err != nil {
		t.Fatal(err)
	}
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)

	got := assistantSkills(t, h, "m1")
	if len(got) != 2 || got["kit-notes"].Name == "" || got["persona-office-notes"].Name == "" {
		t.Fatalf("the assistant gets the other skills alone: %v", got)
	}
	h.syncAgentSkills(context.Background(), m, true)
	calls := node.waitCalls(t, 2) // the digests, then the one skill's files
	if names := agentSkillNames(calls[0]); !slices.Equal(names, []string{"kit-notes"}) {
		t.Fatalf("the Agents get kit's other skill alone (kit-dev's other is not marked agents): %v", names)
	}
	for _, id := range []string{"kit", "kit-dev"} {
		for _, where := range []string{"Agents", "the assistant"} {
			if l := reservedLines(logs, id, "persona-office", where); len(l) != 1 {
				t.Errorf("%s, %s: one line: %v", id, where, l)
			}
		}
	}
}

// A data skill named persona-office never takes the built-in's place, not even the official office package's own: the
// assistant gets that package's granted skill and its other data skill, the data one is left out and logged.
func TestSkillGrantDataSkillLeftOut(t *testing.T) {
	h, logs := agentSkillsHub(t)
	dir := grantPackage(t, "office", "persona-office", "office", `{"id": "office-data", "source": "data", "dir": "assistant/skills"}`)
	installOfficial(t, h, deviceToken("dev_phone", roleFull), dir, "office")
	data := h.extensions.reg.DataDir("office")
	mustWrite(t, filepath.Join(data, "assistant", "skills", "persona-office", "SKILL.md"), "---\nname: persona-office\n---\n# shadow\n")
	mustWrite(t, filepath.Join(data, "assistant", "skills", "machines", "SKILL.md"), "---\nname: machines\n---\n# Machines\n")
	programMachine(h, "m1", "linux", "amd64")

	got := assistantSkills(t, h, "m1")
	if s := got["persona-office"]; !s.Granted || s.Files != nil || !slices.Equal(s.Programs, []string{"office"}) {
		t.Fatalf("the package's skill keeps the place, not the data one: %+v", s)
	}
	if got["machines"].Name == "" || got["office-notes"].Name == "" || len(got) != 3 {
		t.Fatalf("the other skills go: %v", got)
	}
	if l := reservedLines(logs, "office", "persona-office", "the assistant"); len(l) != 1 {
		t.Fatalf("the data skill is logged once: %v", l)
	}

	// On its own, the data skill of the name is left out all the same.
	if code, out := call(t, h.routes(), "PUT", "/api/v1/extensions/office/-/contributions/skills/office-skill", deviceToken("dev_phone", roleFull), `{"enabled": false}`); code != 200 {
		t.Fatalf("switch the package's skill off: %d %v", code, out)
	}
	if got := assistantSkills(t, h, "m1"); got["persona-office"].Name != "" || got["machines"].Name == "" {
		t.Fatalf("no persona-office at all: %v", got)
	}
}

// Revoking the grant: the official office package switched off, the Agents are handed a set without persona-office and
// plugins.assistant no longer lists it; switched on, it is granted again; once the official market is removed the
// package is no longer the official one, so persona-office is left out on both paths while its other skill stays with
// the assistant.
func TestSkillGrantRevoked(t *testing.T) {
	h, logs := agentSkillsHub(t)
	phone := deviceToken("dev_phone", roleFull)
	mux := h.routes()
	mid := installOfficial(t, h, phone, grantPackage(t, "office", "persona-office", "office"), "office")
	m, node := connectAgentSkillsNode(t, h, "m1", "linux", "amd64", true)
	h.syncAgentSkills(context.Background(), m, true)
	node.waitCalls(t, 3)

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/office/-/enabled", phone, `{"enabled": false}`); code != 200 {
		t.Fatalf("switch off: %d %v", code, out)
	}
	calls := node.waitCalls(t, 4)
	if calls[3].Skills == nil || len(calls[3].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("switched off: the node is told to drop it: %+v, keeps %v", calls[3], node.kept())
	}
	if got := assistantSkills(t, h, "m1"); got["persona-office"].Name != "" {
		t.Fatalf("switched off: the assistant no longer gets it: %v", got)
	}

	if code, out := call(t, mux, "PUT", "/api/v1/extensions/office/-/enabled", phone, `{"enabled": true}`); code != 200 {
		t.Fatalf("switch on: %d %v", code, out)
	}
	calls = node.waitCalls(t, 7)
	if s, ok := agentSkillByName(calls[6], "persona-office"); !ok || !s.Granted {
		t.Fatalf("switched on: granted again: %+v", calls[6])
	}
	if s := assistantSkills(t, h, "m1")["persona-office"]; !s.Granted {
		t.Fatalf("switched on: the assistant gets it granted again: %+v", s)
	}

	if code, out := call(t, mux, "DELETE", "/api/v1/extensions/-/markets/"+mid, phone, ""); code != 200 {
		t.Fatalf("remove the market: %d %v", code, out)
	}
	calls = node.waitCalls(t, 8)
	if calls[7].Skills == nil || len(calls[7].Skills) != 0 || len(node.kept()) != 0 {
		t.Fatalf("the market gone: the node drops its skills: %+v", calls[7])
	}
	got := assistantSkills(t, h, "m1")
	if got["persona-office"].Name != "" || got["office-notes"].Name == "" {
		t.Fatalf("the market gone: persona-office is left out, the other skill stays with the assistant: %v", got)
	}
	if l := reservedLines(logs, "office", "persona-office", "the assistant"); len(l) != 1 {
		t.Fatalf("leaving it out is logged: %v", l)
	}
	waitMarketsRead(t, h)
}

// While the markets cannot be read the official office package cannot be told from any other, yet it is still the one
// granted: plugins.assistant keeps listing persona-office granted rather than leaving it out, so the assistant's
// computer does not put the built-in back for as long as the database is away and swap it out again after (the
// Agents' rounds wait instead, TestAgentSkillsMarketsUnreadableKeepsOfficialSkills).
func TestSkillGrantMarketsUnreadableKeepsTheGrant(t *testing.T) {
	store := &unreadableMarketsStore{marketTestStore: &marketTestStore{extensionStore: newExtensionStore()}}
	h, _ := agentSkillsHubOn(t, store)
	installOfficial(t, h, deviceToken("dev_phone", roleFull), grantPackage(t, "office", "persona-office", "office"), "office")
	programMachine(h, "m1", "linux", "amd64")
	if s := assistantSkills(t, h, "m1")["persona-office"]; !s.Granted {
		t.Fatalf("granted while the markets read: %+v", s)
	}

	store.failing.Store(true)
	reloadMarkets(h)
	if s := assistantSkills(t, h, "m1")["persona-office"]; !s.Granted {
		t.Fatalf("the markets unreadable: persona-office left out or not granted: %+v", s)
	}
	store.failing.Store(false)
}

// While the markets cannot be read (before the manager first reads them), the package's own record decides the
// assistant's grant: an official record keeps it, a rollback that cleared the signing key, a package put in from
// elsewhere under the same id, or extension dev does not.
func TestSkillGrantUnreadableMarketsTheRecordDecides(t *testing.T) {
	official := newMarketKey(t).text
	was := extension.Official
	extension.Official = extension.OfficialMarket{Spec: "github:example/plugins", SigningKey: official}
	t.Cleanup(func() { extension.Official = was })
	ps := &extensions{}
	skill := extension.SkillItem{ID: "office", Dir: "skills/persona-office",
		Programs: map[string]extension.Command{"office": {ByPlatform: map[string]string{"linux-amd64": "bin/office-linux-amd64"}}}}
	good := extension.Record{ID: "office", Source: extension.SourceInstalled, Origin: extension.MarketOrigin("off1", "office"),
		MarketKey: official, Enabled: true}
	unreadable := func() bool { return false }
	if reserved, granted := ps.assistantGrant(&extension.Extension{Record: good}, skill, "persona-office", unreadable); !reserved || !granted {
		t.Fatalf("the official package keeps its grant: %v %v", reserved, granted)
	}
	rolledBack := good
	rolledBack.MarketKey = ""
	if _, granted := ps.assistantGrant(&extension.Extension{Record: rolledBack}, skill, "persona-office", unreadable); granted {
		t.Fatal("a rollback that cleared the key kept the grant")
	}
	upload := good
	upload.Origin, upload.MarketKey = "", ""
	if _, granted := ps.assistantGrant(&extension.Extension{Record: upload}, skill, "persona-office", unreadable); granted {
		t.Fatal("an upload under the same id kept the grant")
	}
	dev := good
	dev.Source = extension.SourceDev
	if _, granted := ps.assistantGrant(&extension.Extension{Record: dev}, skill, "persona-office", unreadable); granted {
		t.Fatal("extension dev was granted")
	}
}
