package spaceprofile

import (
	"strings"
	"unicode"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

const (
	defaultWorkdirRoot = "work"
	maxWorkdirRootLen  = 120
)

// Slug identifies a space ("" for the main space, or a non-empty space slug). The zero Slug is the main space;
// ParseSlug returns it for empty text.
type Slug struct{ slug string }

// SlugMain is the main space ("").
func SlugMain() Slug { return Slug{} }

// ParseSlug parses raw as a space slug: empty text is the main space; a non-empty slug has no path separators,
// whitespace, or control characters.
func ParseSlug(raw string) (out outcome.Of[Slug, Fail]) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return out.Ok(SlugMain())
	}
	var parts []fail.Invalid
	ok := trimmed == raw &&
		!strings.ContainsAny(trimmed, `/\`) &&
		!strings.ContainsFunc(trimmed, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	parts = wrong(parts, ok, "spaceprofile.slug.invalid", "slug")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(Slug{slug: trimmed})
}

// IsMain reports whether s is the main space.
func (s Slug) IsMain() bool { return s.slug == "" }

// IsSame reports whether s and other name the same space.
func (s Slug) IsSame(other Slug) bool { return s.slug == other.slug }

// Wire is the slug as the wire carries it ("" for the main space). Adapters only.
func (s Slug) Wire() string { return s.slug }

// WorkdirRoot is the relative subdirectory inside a space's directory where agents are permitted to run (by default
// "work"). The zero WorkdirRoot is invalid; ParseWorkdirRoot and WorkdirRootDefault never make one, and every method
// raises a defect on it.
type WorkdirRoot struct{ workdirRoot string }

// WorkdirRootDefault is the compatible default working-directory root ("work") when a space does not configure one.
func WorkdirRootDefault() WorkdirRoot { return WorkdirRoot{workdirRoot: defaultWorkdirRoot} }

// ParseWorkdirRoot parses raw as a relative working-directory root under a space's directory. Empty text resolves to
// the compatible default ("work"); non-empty text must be a clean relative POSIX path without "..", leading "/",
// backslashes, or control characters.
func ParseWorkdirRoot(raw string) (out outcome.Of[WorkdirRoot, Fail]) {
	if raw == "" {
		return out.Ok(WorkdirRootDefault())
	}
	var parts []fail.Invalid
	parts = wrong(parts, validRelativeSubdir(raw) && len(raw) <= maxWorkdirRootLen, "spaceprofile.workdir_root.invalid", "workdirRoot")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(WorkdirRoot{workdirRoot: raw})
}

// IsDefault reports whether r is the default working-directory root ("work").
func (r WorkdirRoot) IsDefault() bool {
	r.known("spaceprofile.WorkdirRoot.IsDefault")
	return r.workdirRoot == defaultWorkdirRoot
}

// IsSame reports whether r and other name the same working-directory root.
func (r WorkdirRoot) IsSame(other WorkdirRoot) bool {
	r.known("spaceprofile.WorkdirRoot.IsSame")
	other.known("spaceprofile.WorkdirRoot.IsSame")
	return r.workdirRoot == other.workdirRoot
}

// Wire is the relative working-directory root as configuration carries it. Adapters only.
func (r WorkdirRoot) Wire() string { return r.workdirRoot }

func (r WorkdirRoot) known(where string) {
	var zero WorkdirRoot
	if r == zero {
		defect.Raise(where, "the zero WorkdirRoot")
	}
}

// RelDir is a space's directory relative to the state directory (for example "tracks/qa-notes" or "health").
// The zero RelDir is invalid; ParseRelDir never makes one, and every method raises a defect on it.
type RelDir struct{ relDir string }

// ParseRelDir parses raw as a clean relative directory under a state directory.
func ParseRelDir(raw string) (out outcome.Of[RelDir, Fail]) {
	var parts []fail.Invalid
	parts = wrong(parts, validRelativeSubdir(raw), "spaceprofile.rel_dir.invalid", "relDir")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(RelDir{relDir: raw})
}

// Wire is the relative directory as stored. Adapters only.
func (d RelDir) Wire() string { return d.relDir }

func (d RelDir) known(where string) {
	var zero RelDir
	if d == zero {
		defect.Raise(where, "the zero RelDir")
	}
}

// DirPath is a cleaned POSIX-normalized directory path. The zero DirPath is invalid; ParseDirPath never makes one, and
// every method raises a defect on it.
type DirPath struct{ dirPath string }

// ParseDirPath parses raw as a non-empty directory path and cleans it into canonical POSIX form.
func ParseDirPath(raw string) (out outcome.Of[DirPath, Fail]) {
	trimmed := strings.TrimSpace(raw)
	var parts []fail.Invalid
	parts = wrong(parts, trimmed != "", "spaceprofile.dir_path.empty", "dirPath")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(DirPath{dirPath: cleanPOSIX(trimmed)})
}

// Wire is the cleaned path. Adapters only.
func (p DirPath) Wire() string { return p.dirPath }

func (p DirPath) known(where string) {
	var zero DirPath
	if p == zero {
		defect.Raise(where, "the zero DirPath")
	}
}

// StateDirName is the single-segment name of a Persona state directory (for example ".persona").
// The zero StateDirName is invalid; ParseStateDirName never makes one, and every method raises a defect on it.
type StateDirName struct{ stateDirName string }

// ParseStateDirName parses raw as a single-segment state directory name.
func ParseStateDirName(raw string) (out outcome.Of[StateDirName, Fail]) {
	var parts []fail.Invalid
	ok := raw != "" && raw != "." && raw != ".." && !strings.ContainsAny(raw, `/\`) &&
		!strings.ContainsFunc(raw, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) })
	parts = wrong(parts, ok, "spaceprofile.state_dir.invalid", "stateDir")
	if len(parts) > 0 {
		return out.Err(invalidParts(parts))
	}
	return out.Ok(StateDirName{stateDirName: raw})
}

// Wire is the state directory segment name. Adapters only.
func (n StateDirName) Wire() string { return n.stateDirName }

func (n StateDirName) known(where string) {
	var zero StateDirName
	if n == zero {
		defect.Raise(where, "the zero StateDirName")
	}
}

// Profile holds the directory, work root and context of a registered space.
// The zero Profile is invalid.
type Profile struct {
	context     Context
	slug        Slug
	dir         RelDir
	workdirRoot WorkdirRoot
}

// NewProfile requires a non-main slug and valid directory and work roots.
func NewProfile(slug Slug, dir RelDir, workdirRoot WorkdirRoot) Profile {
	return NewConfiguredProfile(slug, dir, workdirRoot, Context{})
}

// NewConfiguredProfile binds the effective context and directory policy.
func NewConfiguredProfile(slug Slug, dir RelDir, workdirRoot WorkdirRoot, policy Context) Profile {
	if slug.IsMain() {
		defect.Raise("spaceprofile.NewProfile", "main slug cannot be a space Profile")
	}
	dir.known("spaceprofile.NewProfile")
	workdirRoot.known("spaceprofile.NewProfile")
	return Profile{slug: slug, dir: dir, workdirRoot: workdirRoot, context: policy}
}

// ProfileVisitor is told a Profile's slug, relative directory and working-directory root.
type ProfileVisitor interface {
	VisitProfile(Slug, RelDir, WorkdirRoot, Context)
}

// Accept visits a valid space profile.
func (p Profile) Accept(v ProfileVisitor) {
	p.known("spaceprofile.Profile.Accept")
	v.VisitProfile(p.slug, p.dir, p.workdirRoot, p.context)
}

func (p Profile) known(where string) {
	if p.slug.IsMain() {
		defect.Raise(where, "the zero Profile")
	}
}

// HostLayout is the filesystem layout and registered space profiles used to judge whether a directory may host an
// agent. The zero HostLayout is an empty layout with no custom data directory, no named state directories, and no
// registered profiles.
type HostLayout struct {
	dataDir   opt.Option[DirPath]
	stateDirs []StateDirName
	profiles  []Profile
}

// NewHostLayout constructs a HostLayout from an optional custom data directory, recognized state directory names, and
// registered space profiles. Any zero element in stateDirs or profiles is a defect.
func NewHostLayout(dataDir opt.Option[DirPath], stateDirs []StateDirName, profiles []Profile) HostLayout {
	dataDir.Match(func(p DirPath) { p.known("spaceprofile.NewHostLayout") }, func() {})
	dirs := make([]StateDirName, len(stateDirs))
	for i, d := range stateDirs {
		d.known("spaceprofile.NewHostLayout")
		dirs[i] = d
	}
	profs := make([]Profile, len(profiles))
	for i, p := range profiles {
		p.known("spaceprofile.NewHostLayout")
		profs[i] = p
	}
	return HostLayout{dataDir: dataDir, stateDirs: dirs, profiles: profs}
}

func validRelativeSubdir(dir string) bool {
	if dir == "" || strings.HasPrefix(dir, "/") || strings.Contains(dir, `\`) {
		return false
	}
	if strings.ContainsFunc(dir, unicode.IsControl) || strings.TrimSpace(dir) != dir {
		return false
	}
	clean := cleanPOSIX(dir)
	return clean == dir && clean != "." && clean != ".." && !strings.HasPrefix(clean, "../") && !strings.Contains(clean, "/../")
}
