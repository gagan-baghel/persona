// Package assistantskills puts the assistant's skills in its directory (<assistant dir>/.claude/skills,
// docs/operations/hub-update.md "Skills move out of the binary"): the user's own, kept in ~/.persona/skills/<name> on the machine that runs
// the assistant and linked in, and the built-in ones this binary carries, copied in. Built-in skills are only those
// Persona may redistribute (persona-office, personad office's): a copied one, like an extension's skill a user put
// there by hand, lives in the user's space. Updates do not overwrite it. Explicit Web ZIP imports may add a new
// name there; their narrow Undo moves only an unchanged new installation to hidden recovery.
package assistantskills

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/template"

	"github.com/nwverse/persona/server/internal/identity"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

//go:embed all:builtin
var embedded embed.FS

// builtin is the skills this binary carries: one directory each under builtin/ (its README is not one).
var builtin, _ = fs.Sub(embedded, "builtin")

// Redistributable is every built-in skill and why Persona may ship it (TestBuiltinsAreRedistributable).
var Redistributable = map[string]string{
	workGuideName:       "Persona’s own Assistant work management guide",
	MachineOpsSkillName: "Persona's opt-in read-only machine diagnostics guide (docs/server/machines.md)",
	officeSkillName:     "Persona's own (personad office's skill, docs/assistant/office.md)",
	settingsSkillName:   "Persona's own Settings v2 guide",
	viewsGuideName:      "Persona's own rich-view construction guide (docs/assistant/assistant-views.md)",
}

// ForAgents are the built-in skills the agents Persona starts get too, as the plugin WritePlugin makes (the
// assistant gets the selected built-ins in its directory). Only for the agents Persona starts: nothing goes into a
// machine's own Claude or Codex skills, so sessions the user starts themselves are left as they are (#1300).
var ForAgents = []string{officeSkillName}

// Requires are the built-in skills that need a connector of the hub signed in (its id): put in while it is, taken
// out once it is not (the hub says which are with assistant.prepare). None now: Telegram's skill, the one that did,
// comes with its extension (#1704), as a plugin skill (plugins.go).
var Requires = map[string]string{}

// Selection is the manager's provisioning state for one Assistant directory.
type Selection struct {
	Connectors        []string
	WorkGuide         bool
	WorkGuideFeatures nodeproto.WorkGuideFeatures
	MachineOps        bool
	SettingsSkill     bool
}

// builtinRule is how one built-in skill shares its name with an extension's skill and the user's (#16265). A built-in
// with no row takes the defaults: the user's skill of its name wins, an extension's skill of its name is not copied in.
type builtinRule struct {
	// selected, when set, makes the built-in opt-in: it goes in only while the Selection asks for it, and a directory
	// or link already at its name is never replaced by a link to the user's skill (its copy has its own marker).
	selected func(Selection) bool
	// yields: while this machine keeps an extension's skill of the same name (PluginDir), the assistant gets that one
	// and not the built-in (yieldsToExtension).
	yields bool
	// missingCommand keeps the name reserved for a grant when this node lacks the built-in command.
	missingCommand bool
	// noAsk are the skill's scripts (slash paths inside it) that run without a card on the phone, at the exact path
	// the node wrote them to and only while that copy is still the node's (NoAskScripts). Such a built-in keeps its
	// name: a user's skill of that name is never linked over it, so it cannot inherit the rule (reserved).
	noAsk []string
	// grant names the one extension whose skill of this name takes the built-in's place once the manager grants it
	// (skillgrants.go): nil for every other built-in.
	grant *skillGrant
}

// skillGrant is a built-in skill's place granted to one extension package (#16265): the manager grants it only to
// that extension's package from the official market (extmgr officialPackage), and the node takes the grant only for
// the extension and programs named here, so neither the manifest nor the manager alone can widen it. Its programs run
// without a card on the phone, at the exact path the node wrote them to, only while that copy hashes to the digest
// the grant names (NoAskPrograms).
type skillGrant struct {
	extension string
	programs  []string
}

// officeSkillName is personad office's skill (docs/assistant/office.md).
const officeSkillName = "persona-office"

// officeExtension is the extension whose persona-office skill takes the built-in's place (the official office package,
// docs/assistant/office.md "From the office extension").
const officeExtension = "office"

// builtinRules are the built-ins that do not take the defaults. Read through the predicates below, never by name.
var builtinRules = map[string]builtinRule{
	workGuideName:       {selected: func(s Selection) bool { return s.WorkGuide }, yields: true},
	MachineOpsSkillName: {selected: func(s Selection) bool { return s.MachineOps }, yields: true},
	officeSkillName:     {noAsk: []string{"scripts/office.sh"}, grant: &skillGrant{extension: officeExtension, programs: []string{"office"}}},
}

// BindBuiltinCommands runs once at node startup after command registration. Only the built-in
// script needs the local command. A granted package brings its own executable.
func BindBuiltinCommands(has func(string) bool) {
	if !has("office") {
		rule := builtinRules[officeSkillName]
		rule.missingCommand = true
		builtinRules[officeSkillName] = rule
		ForAgents = slices.DeleteFunc(ForAgents, func(name string) bool { return name == officeSkillName })
	}
}

// yieldsToExtension says whether the built-in skill name gives way to an extension's skill of exactly that name: the
// built-in is not put in while one is kept here, and the extension's is copied in instead. Any other built-in name is
// the built-in's alone, an extension's skill of that name (or of a case variant) is never copied in.
func yieldsToExtension(name string) bool { return builtinRules[name].yields }

// optIn says whether the built-in skill name goes in only when the Selection asks for it.
func optIn(name string) bool { return builtinRules[name].selected != nil }

// reserved says whether the user's skill of the name is kept from replacing the built-in (it has no-ask scripts).
func reserved(name string) bool { return len(builtinRules[name].noAsk) > 0 }

// wanted says whether the built-in skill name goes in with the connectors signed in.
func (s Selection) wanted(name string) bool {
	if builtinRules[name].missingCommand {
		return false
	}
	if yieldsToExtension(name) && slices.Contains(pluginNames(PluginDir()), name) {
		return false
	}
	if grantedPlugin(PluginDir(), name) {
		return false // the granted extension's skill takes its place (skillgrants.go)
	}
	if rule := builtinRules[name]; rule.selected != nil {
		return rule.selected(s)
	}
	need, ok := Requires[name]
	return !ok || slices.Contains(s.Connectors, need)
}

const (
	// Codex can discover both native skill roots. One canonical file keeps a single catalog entry.
	runtimeGuideLink        = "../../.claude/skills/" + workGuideName
	workGuideName           = "persona-work"
	settingsSkillName       = "persona-settings"
	settingsSkillLink       = "../../.claude/skills/" + settingsSkillName
	settingsSkillMarker     = ".persona-settings-managed"
	viewsGuideName          = "persona-views"
	viewsGuideOwnershipFile = ".persona-managed"
	viewsGuideOwnershipLink = ".persona-views-managed"
	// MachineOpsSkillName is the built-in opt-in read-only machine diagnostics skill (#13053).
	MachineOpsSkillName  = "persona-machine-ops"
	machineOpsDigestFile = ".persona-machine-ops-digest"
	builtinStamp         = ".persona-builtin" // the built-in skills last copied in
	legacyStamp          = ".persona-skills"  // what older personad binaries left next to their copies
)

// ErrSkillConflict is returned when an opt-in skill directory already exists and is not managed by Persona.
var ErrSkillConflict = errors.New("a local persona-machine-ops skill already exists and is not managed by Persona")

// UserDir is the user's skill space: ~/.persona/skills (PERSONA_SKILLS_DIR elsewhere, for tests).
func UserDir() string {
	if d := identity.Getenv("PERSONA_SKILLS_DIR"); d != "" {
		return d
	}
	home, _ := os.UserHomeDir()
	return filepath.Join(identity.DataDir(home), "skills")
}

// Skill is one skill the assistant gets.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Source      string `json:"source"` // user | builtin | plugin
}

// builtinNames lists the names shared by the legacy skill inventory and plugin rules.
func builtinNames() []string { return embeddedBuiltinNames(false) }

func embeddedBuiltinNames(includeSettings bool) []string {
	var out []string
	entries, _ := fs.ReadDir(builtin, ".")
	for _, e := range entries {
		if e.IsDir() && (includeSettings || e.Name() != settingsSkillName) {
			out = append(out, e.Name())
		}
	}
	return out
}

// assistantBuiltinNames makes the settings guide available without claiming a name already in use.
func (s Selection) assistantBuiltinNames(mine []string) []string {
	return embeddedBuiltinNames(s.SettingsSkill && !containsFolded(mine, settingsSkillName) &&
		!containsFolded(pluginNames(PluginDir()), settingsSkillName))
}

// userNames lists the skills in the user's space: directories with a SKILL.md, not hidden.
func userNames(user string) []string {
	var out []string
	entries, _ := os.ReadDir(user)
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		if st, err := os.Stat(filepath.Join(user, e.Name(), "SKILL.md")); err == nil && !st.IsDir() {
			out = append(out, e.Name())
		}
	}
	return out
}

// Sync makes dir (<assistant dir>/.claude/skills) hold the user's skills, as links into user, and the built-in ones
// the user has none of, as copies: those that need a connector (Requires) only while it is among connectors, the hub's
// signed in. A link into user whose skill is gone is removed; a directory the user put in dir themselves is left
// alone. logf reports what changed.
func Sync(dir, user string, selection Selection, logf func(string, ...any)) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	migrate(dir, user, logf)
	mine := userNames(user)
	if err := installBuiltins(dir, mine, selection); err != nil {
		return err
	}
	if err := installPlugins(dir, PluginDir(), mine); err != nil {
		return err
	}
	for _, name := range mine {
		target := filepath.Join(user, name)
		at := filepath.Join(dir, name)
		if reserved(name) {
			// Its scripts run without asking at this path (NoAskScripts): the user's skill of the name would take the
			// rule over with it (#16265). The built-in copy stays (installBuiltins); theirs is not linked in.
			if cur, err := os.Readlink(at); err == nil && cur == target {
				_ = os.Remove(at) // linked by an older personad while the built-in was not wanted
			}
			logf("assistant skills: %s is Persona's built-in skill; %s is not linked over it", name, target)
			continue
		}
		if cur, err := os.Readlink(at); err == nil {
			if cur == target || optIn(name) {
				continue
			}
			_ = os.Remove(at)
		} else if st, err := os.Lstat(at); err == nil && st.IsDir() {
			if optIn(name) || (name == viewsGuideName && !ownsViewsGuide(dir)) || !slices.Contains(builtinNames(), name) {
				logf("assistant skills: %s is a directory of its own in %s; %s is not linked over it", name, dir, target)
				continue
			}
			_ = os.RemoveAll(at) // a built-in copy: the user's skill of that name wins
		}
		if err := os.Symlink(target, at); err != nil {
			return err
		}
	}
	// Links into the user's space whose skill is gone.
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		at := filepath.Join(dir, e.Name())
		target, err := os.Readlink(at)
		if err != nil || filepath.Dir(target) != filepath.Clean(user) || slices.Contains(mine, e.Name()) {
			continue
		}
		_ = os.Remove(at)
	}
	return nil
}

// migrate moves the skills an older personad copied into dir (the stamp says it did: every real directory there but
// the built-in ones) into the user's space, once: the user keeps them, and Sync links them back.
func migrate(dir, user string, logf func(string, ...any)) {
	if _, err := os.Stat(filepath.Join(dir, legacyStamp)); err != nil {
		return
	}
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		name := e.Name()
		if !e.IsDir() || strings.HasPrefix(name, ".") || (!optIn(name) && slices.Contains(builtinNames(), name)) {
			continue // a link (the user's), a stamp, or what installBuiltins puts in
		}
		if _, err := os.Stat(filepath.Join(dir, name, pluginStamp)); err == nil {
			continue // an extension's skill (installPlugins): it stays the extension's
		}
		from, to := filepath.Join(dir, name), filepath.Join(user, name)
		if _, err := os.Stat(to); err == nil {
			_ = os.RemoveAll(from) // the user's space has its own: the old copy goes, Sync links theirs
			continue
		}
		if err := os.MkdirAll(user, 0o755); err != nil {
			logf("assistant skills: move %s to %s: %v", name, user, err)
			return
		}
		if err := os.Rename(from, to); err != nil {
			logf("assistant skills: move %s to %s: %v", name, user, err)
			return
		}
		logf("assistant skills: moved %s to %s (skills are no longer in personad)", name, to)
	}
	_ = os.Remove(filepath.Join(dir, legacyStamp))
}

// builtinVersion identifies the legacy inventory used for Agents and assistants without the settings guide.
func builtinVersion() string { return embeddedBuiltinVersion(false) }

func embeddedBuiltinVersion(includeSettings bool) string {
	h := sha256.New()
	_ = fs.WalkDir(builtin, ".", func(p string, d fs.DirEntry, err error) error {
		// A node without the command must never reuse a plugin version containing its script.
		if builtinRules[p].missingCommand || p == settingsSkillName && !includeSettings {
			return fs.SkipDir
		}
		if err == nil && !d.IsDir() {
			b, _ := fs.ReadFile(builtin, p)
			h.Write([]byte(p))
			h.Write(b)
		}
		return err
	})
	return hex.EncodeToString(h.Sum(nil))[:12]
}

func installedNames(stamp []byte) []string {
	if fields := strings.Fields(string(stamp)); len(fields) == 2 {
		return strings.Split(fields[1], ",")
	}
	return nil
}

// WorkGuideInstalled distinguishes our managed guide from a user's or an extension's same-name skill.
func WorkGuideInstalled(dir string) bool {
	stamp, _ := os.ReadFile(filepath.Join(dir, builtinStamp))
	return slices.Contains(installedNames(stamp), workGuideName) && ownsWorkGuide(dir, stamp) && workGuideFilePresent(dir)
}

// WorkGuideReady reports whether the assistant workspace can use compact instructions in both runtimes.
func WorkGuideReady(cwd string) bool {
	return cwd != "" && WorkGuideInstalled(filepath.Join(cwd, ".claude", "skills")) &&
		WorkGuideInstalled(filepath.Join(cwd, ".agents", "skills"))
}

// ViewsGuideReady reports whether both native skill roots contain the managed rich-view guide. The marker inside the
// skill and its ownership file beside it must be the same inode: copying and editing the directory therefore revokes
// readiness instead of transferring Persona's ownership. The legacy shared stamp deliberately omits persona-views so
// an older node cannot remove it as an unknown built-in. A cached same-name extension also disables compact selection:
// an older node may copy that cache over the guide before this node can restore its full-instruction fallback. The
// user's source directory is checked directly too: after a restart, the fallback runs without a connector-wide sync,
// so a stale managed copy must not hide a newly added personal guide.
func ViewsGuideReady(cwd string) bool {
	if cwd == "" || filePresent(filepath.Join(UserDir(), viewsGuideName, "SKILL.md")) || slices.Contains(pluginNames(PluginDir()), viewsGuideName) {
		return false
	}
	for _, runtime := range []string{".claude", ".agents"} {
		if !viewsGuideInstalled(filepath.Join(cwd, runtime, "skills")) {
			return false
		}
	}
	return true
}

func viewsGuideInstalled(dir string) bool {
	return ownsViewsGuide(dir) && filePresent(filepath.Join(dir, viewsGuideName, "SKILL.md"))
}

func ownsViewsGuide(dir string) bool {
	inside, err := os.Stat(filepath.Join(dir, viewsGuideName, viewsGuideOwnershipFile))
	if err != nil || !inside.Mode().IsRegular() {
		return false
	}
	outside, err := os.Stat(filepath.Join(dir, viewsGuideOwnershipLink))
	return err == nil && outside.Mode().IsRegular() && os.SameFile(inside, outside)
}

const guideDigestFile = ".persona-work-digest"

func filePresent(path string) bool {
	st, err := os.Stat(path)
	return err == nil && st.Mode().IsRegular()
}

func codexSkillDir(dir string) bool {
	return filepath.Base(dir) == "skills" && filepath.Base(filepath.Dir(dir)) == ".agents"
}

// A directory-wide stamp outlives a user's replacement of one of its entries. Check
// the exact Codex link or the canonical copy's recorded tree before touching either.
func ownsWorkGuide(dir string, stamp []byte) bool {
	at := filepath.Join(dir, workGuideName)
	if codexSkillDir(dir) {
		link, err := os.Readlink(at)
		return err == nil && link == filepath.FromSlash(runtimeGuideLink)
	}
	st, err := os.Lstat(at)
	if err != nil || !st.IsDir() {
		return false
	}
	if saved, err := os.ReadFile(filepath.Join(dir, guideDigestFile)); err == nil {
		hash, err := importTree(context.Background(), at)
		return err == nil && hash == strings.TrimSpace(string(saved))
	}
	// Earlier installations only recorded the combined embedded version. Rebuild
	// it with this on-disk guide, including extra files, before adopting the copy.
	version, _, _ := strings.Cut(string(stamp), " ")
	h := sha256.New()
	write := func(source fs.FS, path string, entry fs.DirEntry) error {
		if !entry.Type().IsRegular() {
			return fs.ErrInvalid
		}
		info, err := entry.Info()
		if err != nil || info.Size() > MaxImportFile {
			return fs.ErrInvalid
		}
		data, err := fs.ReadFile(source, path)
		if err != nil {
			return err
		}
		h.Write([]byte(path))
		h.Write(data)
		return nil
	}
	err = fs.WalkDir(builtin, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if path == settingsSkillName {
			return fs.SkipDir // stamps that predate the per-guide digest did not include the settings guide
		}
		if path == workGuideName {
			src := os.DirFS(dir)
			err := fs.WalkDir(src, path, func(p string, d fs.DirEntry, err error) error {
				if err != nil || d.IsDir() {
					return err
				}
				return write(src, p, d)
			})
			if err != nil {
				return err
			}
			return fs.SkipDir
		}
		if entry.IsDir() {
			return nil
		}
		return write(builtin, path, entry)
	})
	return err == nil && version == hex.EncodeToString(h.Sum(nil))[:12]
}

func workGuideFilePresent(dir string) bool {
	st, err := os.Stat(filepath.Join(dir, workGuideName, "SKILL.md"))
	return err == nil && st.Mode().IsRegular()
}

// SettingsSkillReady reports whether the workspace has Persona's managed settings guide for Claude.
func SettingsSkillReady(cwd string) bool {
	return settingsSkillInstalled(filepath.Join(cwd, ".claude", "skills"))
}

func settingsSkillInstalled(dir string) bool {
	return ownsSettingsSkill(dir) && filePresent(filepath.Join(dir, settingsSkillName, "SKILL.md"))
}

func ownsSettingsSkill(dir string) bool {
	at := filepath.Join(dir, settingsSkillName)
	if codexSkillDir(dir) {
		link, err := os.Readlink(at)
		return err == nil && link == filepath.FromSlash(settingsSkillLink)
	}
	marker, err := os.Lstat(filepath.Join(at, settingsSkillMarker))
	return err == nil && marker.Mode().IsRegular() && isCopy(at)
}

// installBuiltins copies the built-in skills into dir, except those the user has their own of and those whose
// connector is not signed in; the stamp (version and what was copied) skips an identical install and lets a copy no
// longer carried, or no longer wanted, be removed.
func installBuiltins(dir string, mine []string, selection Selection) error {
	stamp := filepath.Join(dir, builtinStamp)
	old, _ := os.ReadFile(stamp)
	installed := installedNames(old)
	ownsGuide := slices.Contains(installed, workGuideName) && ownsWorkGuide(dir, old)
	ownsOps := slices.Contains(installed, MachineOpsSkillName) && ownsManagedMachineOps(dir)
	ownsSettings := ownsSettingsSkill(dir)
	var guideLink, settingsLink string
	if codexSkillDir(dir) {
		guideLink = filepath.FromSlash(runtimeGuideLink)
		settingsLink = filepath.FromSlash(settingsSkillLink)
		selection.SettingsSkill = selection.SettingsSkill && settingsSkillInstalled(filepath.Dir(filepath.Join(dir, settingsLink)))
		if selection.WorkGuide {
			selection.WorkGuide = WorkGuideInstalled(filepath.Dir(filepath.Join(dir, guideLink)))
			// Older nodes drop unknown names from their inventory but leave symlinks.
			// Reclaim only the exact alias to a verified, managed canonical guide.
			if selection.WorkGuide && !ownsGuide {
				ownsGuide = ownsWorkGuide(dir, old)
			}
		}
	}
	var names []string
	for _, n := range selection.assistantBuiltinNames(mine) {
		if n == workGuideName && !ownsGuide {
			// An upgrade may find a handwritten skill here. Leave it in place.
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if n == MachineOpsSkillName && !ownsOps {
			// Leave a handwritten or user-managed persona-machine-ops directory untouched.
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if n == viewsGuideName && !ownsViewsGuide(dir) {
			// This built-in is new to an upgrading node. An existing unmarked path is not a copy this binary owns.
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if n == settingsSkillName && !ownsSettings {
			if _, err := os.Lstat(filepath.Join(dir, n)); err == nil {
				continue
			} else if !os.IsNotExist(err) {
				return err
			}
		}
		if (!slices.Contains(mine, n) || reserved(n)) && selection.wanted(n) {
			names = append(names, n)
		}
	}
	// Older binaries remove names in this shared stamp that their own inventory does not know. Keep the always-on
	// views guide out of it so a downgrade cannot delete the skill a compact resumed prompt still references.
	stampNames := slices.DeleteFunc(slices.Clone(names), func(n string) bool { return n == viewsGuideName })
	wantSettings := slices.Contains(names, settingsSkillName)
	if ownsSettings && !wantSettings {
		// The in-directory marker or exact link still identifies a copy if writing the shared stamp failed.
		if err := os.RemoveAll(filepath.Join(dir, settingsSkillName)); err != nil {
			return err
		}
	}
	version := embeddedBuiltinVersion(wantSettings)
	if guideLink == "" && slices.Contains(names, workGuideName) {
		// The canonical guide changes with availability. Codex reads it through its existing link.
		features := selection.WorkGuideFeatures
		version += fmt.Sprintf("/%t,%t,%t", features.TasksKernel, features.PersonalTodos, features.TaskWorkspace)
	}
	want := version + " " + strings.Join(stampNames, ",")
	if strings.TrimSpace(string(old)) == want {
		workOK := !slices.Contains(names, workGuideName)
		if !workOK {
			target, _ := os.Readlink(filepath.Join(dir, workGuideName))
			workOK = target == guideLink && workGuideFilePresent(dir) && (guideLink != "" || filePresent(filepath.Join(dir, guideDigestFile)))
		}
		opsOK := !slices.Contains(names, MachineOpsSkillName) || (ownsManagedMachineOps(dir) && filePresent(filepath.Join(dir, MachineOpsSkillName, "SKILL.md")))
		viewsOK := !slices.Contains(names, viewsGuideName) || viewsGuideInstalled(dir)
		settingsOK := !wantSettings || (ownsSettings && filePresent(filepath.Join(dir, settingsSkillName, "SKILL.md")))
		// A no-ask built-in is written again when its copy is no longer the node's (a link, an edited script).
		grantsOK := !slices.ContainsFunc(names, func(n string) bool { return reserved(n) && !(wroteBuiltin(dir, n) && builtinCopyIntact(dir, n)) })
		if workOK && opsOK && viewsOK && settingsOK && grantsOK {
			return nil
		}
	}
	for _, n := range installed {
		if n == viewsGuideName || n == settingsSkillName {
			continue // ownership of these guides is independent of the shared stamp
		}
		if fs.ValidPath(n) && n != "." && filepath.Base(n) == n && !slices.Contains(names, n) {
			if n == workGuideName && !ownsGuide {
				continue
			}
			if n == MachineOpsSkillName && !ownsOps {
				continue
			}
			at := filepath.Join(dir, n)
			target, _ := os.Readlink(at)
			managedLink := n == workGuideName && guideLink != "" && target == guideLink
			if st, err := os.Lstat(at); err == nil && (st.IsDir() || managedLink) {
				if err := os.RemoveAll(at); err != nil {
					return err
				}
			}
		}
	}
	for _, name := range names {
		tmp := filepath.Join(dir, "."+name+".new")
		_ = os.RemoveAll(tmp)
		var link string
		switch name {
		case workGuideName:
			link = guideLink
		case settingsSkillName:
			link = settingsLink
		}
		if link != "" {
			if err := os.Symlink(link, tmp); err != nil {
				return err
			}
		} else if err := copyBuiltin(name, tmp, selection.WorkGuideFeatures); err != nil {
			return err
		}
		if name == viewsGuideName {
			if err := writeFileMode(filepath.Join(tmp, viewsGuideOwnershipFile), []byte("managed by Persona\n"), 0o644); err != nil {
				return err
			}
		}
		if name == settingsSkillName && link == "" {
			if err := writeFileMode(filepath.Join(tmp, settingsSkillMarker), []byte("managed by Persona\n"), 0o644); err != nil {
				return err
			}
		}
		final := filepath.Join(dir, name)
		_ = os.RemoveAll(final)
		if err := os.Rename(tmp, final); err != nil {
			return err
		}
		if name == viewsGuideName {
			owner := filepath.Join(dir, viewsGuideOwnershipLink)
			if err := os.Remove(owner); err != nil && !os.IsNotExist(err) {
				return err
			}
			if err := os.Link(filepath.Join(final, viewsGuideOwnershipFile), owner); err != nil {
				return err
			}
		}
	}
	if guideLink == "" && slices.Contains(names, workGuideName) {
		digest, err := importTree(context.Background(), filepath.Join(dir, workGuideName))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, guideDigestFile), []byte(digest+"\n"), 0o600); err != nil {
			return err
		}
	} else if err := os.Remove(filepath.Join(dir, guideDigestFile)); err != nil && !os.IsNotExist(err) {
		return err
	}
	if slices.Contains(names, MachineOpsSkillName) {
		digest, err := importTree(context.Background(), filepath.Join(dir, MachineOpsSkillName))
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(dir, machineOpsDigestFile), []byte(digest+"\n"), 0o600); err != nil {
			return err
		}
	} else if ownsOps {
		if err := os.Remove(filepath.Join(dir, machineOpsDigestFile)); err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	return writeFileAtomic(stamp, []byte(want+"\n"), 0o644) // replaces a link there instead of writing through it
}

// copyBuiltin writes the built-in skill into dir, with the work guide tailored to the manager's tools.
func copyBuiltin(name, dir string, features nodeproto.WorkGuideFeatures) error {
	return fs.WalkDir(builtin, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		out := filepath.Join(dir, strings.TrimPrefix(p, name))
		if d.IsDir() {
			return os.MkdirAll(out, 0o755)
		}
		b, err := fs.ReadFile(builtin, p)
		if err != nil {
			return err
		}
		if name == workGuideName && strings.HasSuffix(p, ".md") {
			t, err := template.New(p).Parse(string(b))
			if err != nil {
				return err
			}
			var rendered bytes.Buffer
			if err := t.Execute(&rendered, features); err != nil {
				return err
			}
			b = rendered.Bytes()
		}
		mode := os.FileMode(0o644)
		if strings.HasSuffix(p, ".sh") {
			mode = 0o755
		}
		return writeFileMode(out, b, mode)
	})
}

// sharedSkills selects the name and source once for both the inventory and inspection.
func sharedSkills(user string, selection Selection) []Skill {
	out := []Skill{}
	mine := slices.DeleteFunc(userNames(user), reserved) // Sync does not link those in
	for _, n := range mine {
		out = append(out, Skill{Name: n, Source: "user"})
	}
	for _, n := range selection.assistantBuiltinNames(mine) {
		if !slices.Contains(mine, n) && selection.wanted(n) {
			out = append(out, Skill{Name: n, Source: "builtin"})
		}
	}
	for _, n := range pluginNames(PluginDir()) {
		if grantedPlugin(PluginDir(), n) || !slices.Contains(mine, n) && (yieldsToExtension(n) || !slices.Contains(builtinNames(), n)) {
			out = append(out, Skill{Name: n, Source: "plugin"})
		}
	}
	return out
}

// List is the user's, built-in and extension skills the assistant gets on this machine.
func List(user string, selection Selection) []Skill {
	out := sharedSkills(user, selection)
	for i, skill := range out {
		_, embedded, dir := skill.location(user)
		var data []byte
		if embedded != nil {
			data, _ = fs.ReadFile(embedded, "SKILL.md")
		} else {
			data, _ = os.ReadFile(filepath.Join(dir, "SKILL.md"))
		}
		out[i].Description = description(string(data))
	}
	return out
}

// MachineOpsSkillStatus reports whether the opt-in persona-machine-ops skill is installed in Dir.
type MachineOpsSkillStatus struct {
	Name      string `json:"name"`
	Dir       string `json:"dir"`
	Path      string `json:"path"`
	Installed bool   `json:"installed"`
	Managed   bool   `json:"managed"`
	Conflict  bool   `json:"conflict,omitempty"`
	Version   string `json:"version"`
}

func resolveMachineOpsDir(baseDir string) string {
	if strings.TrimSpace(baseDir) == "" {
		return UserDir()
	}
	return filepath.Clean(baseDir)
}

// ownsManagedMachineOps reports whether baseDir/persona-machine-ops is an unmodified Persona-managed copy.
func ownsManagedMachineOps(baseDir string) bool {
	at := filepath.Join(baseDir, MachineOpsSkillName)
	st, err := os.Lstat(at)
	if err != nil || !st.IsDir() {
		return false
	}
	saved, err := os.ReadFile(filepath.Join(baseDir, machineOpsDigestFile))
	if err != nil {
		return false
	}
	hash, err := importTree(context.Background(), at)
	return err == nil && hash == strings.TrimSpace(string(saved))
}

// MachineOpsStatus inspects whether persona-machine-ops is installed in baseDir (default UserDir).
func MachineOpsStatus(baseDir string) (MachineOpsSkillStatus, error) {
	dir := resolveMachineOpsDir(baseDir)
	at := filepath.Join(dir, MachineOpsSkillName)
	status := MachineOpsSkillStatus{
		Name:    MachineOpsSkillName,
		Dir:     dir,
		Path:    at,
		Version: builtinVersion(),
	}
	_, err := os.Lstat(at)
	if errors.Is(err, os.ErrNotExist) {
		return status, nil
	}
	if err != nil {
		return status, err
	}
	status.Installed = true
	if ownsManagedMachineOps(dir) && filePresent(filepath.Join(at, "SKILL.md")) {
		status.Managed = true
	} else {
		status.Conflict = true
	}
	return status, nil
}

// InstallMachineOps explicitly installs or refreshes the opt-in persona-machine-ops skill in baseDir
// (default UserDir). It refuses to overwrite an existing user-authored or modified skill of the same name.
func InstallMachineOps(baseDir string) (MachineOpsSkillStatus, error) {
	dir := resolveMachineOpsDir(baseDir)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return MachineOpsSkillStatus{}, err
	}
	status, err := MachineOpsStatus(dir)
	if err != nil {
		return status, err
	}
	if status.Conflict {
		return status, ErrSkillConflict
	}
	tmp := filepath.Join(dir, "."+MachineOpsSkillName+".new")
	_ = os.RemoveAll(tmp)
	if err := copyBuiltin(MachineOpsSkillName, tmp, nodeproto.WorkGuideFeatures{}); err != nil {
		_ = os.RemoveAll(tmp)
		return status, err
	}
	digest, err := importTree(context.Background(), tmp)
	if err != nil {
		_ = os.RemoveAll(tmp)
		return status, err
	}
	final := filepath.Join(dir, MachineOpsSkillName)
	if status.Installed {
		if err := os.RemoveAll(final); err != nil {
			_ = os.RemoveAll(tmp)
			return status, err
		}
	}
	if err := os.Rename(tmp, final); err != nil {
		_ = os.RemoveAll(tmp)
		return status, err
	}
	if err := os.WriteFile(filepath.Join(dir, machineOpsDigestFile), []byte(digest+"\n"), 0o600); err != nil {
		return status, err
	}
	return MachineOpsStatus(dir)
}

// UninstallMachineOps removes a Persona-managed persona-machine-ops installation from baseDir
// (default UserDir). It refuses to delete a user-authored or locally modified skill of the same name.
func UninstallMachineOps(baseDir string) (MachineOpsSkillStatus, error) {
	dir := resolveMachineOpsDir(baseDir)
	status, err := MachineOpsStatus(dir)
	if err != nil {
		return status, err
	}
	if !status.Installed {
		_ = os.Remove(filepath.Join(dir, machineOpsDigestFile))
		return status, nil
	}
	if status.Conflict {
		return status, ErrSkillConflict
	}
	if err := os.RemoveAll(status.Path); err != nil {
		return status, err
	}
	if err := os.Remove(filepath.Join(dir, machineOpsDigestFile)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return status, err
	}
	return MachineOpsStatus(dir)
}

// description is the `description:` of a SKILL.md's front matter (a folded `>` or `|` one joined on one line).
func description(md string) string {
	// ZIP imports accept real YAML (including quoted keys/escapes and block scalars).
	// Preserve the historical permissive reader for older hand-written manifests.
	if _, desc, err := importMetadata([]byte(md)); err == nil {
		return strings.Join(strings.Fields(desc), " ")
	}
	sc := bufio.NewScanner(strings.NewReader(md))
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return ""
	}
	var folded []string
	inDesc := false
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			break
		}
		if inDesc {
			if strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t") {
				folded = append(folded, strings.TrimSpace(line))
				continue
			}
			break
		}
		if v, ok := strings.CutPrefix(line, "description:"); ok {
			v = strings.TrimSpace(v)
			if v == ">" || v == "|" || v == ">-" || v == "|-" || v == "" {
				inDesc = true
				continue
			}
			return strings.Trim(v, `"'`)
		}
	}
	return strings.Join(folded, " ")
}
