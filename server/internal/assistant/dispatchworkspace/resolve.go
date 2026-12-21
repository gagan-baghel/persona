package dispatchworkspace

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

const defaultSpaceOutput = "outputs"

// Space is the Space conversation's slug and its directory on the target host. The zero Space is unknown; NewSpace
// makes one from parsed values.
type Space struct {
	slug Slug
	root Directory
}

// NewSpace is a caller Space whose directory on the host is known.
func NewSpace(slug Slug, root Directory) Space { return Space{slug: slug, root: root} }

// Cwd is the caller's raw working-directory hint plus the privacy classification the adapter obtained from identity.
// The zero Cwd is an omitted cwd with no special classification.
type Cwd struct {
	path       Path
	slug       Slug
	protection Protection
}

// NewCwd is a cwd hint. foreign is the other Space identity when identity already recognized the path, zero when it
// did not; main says whether the path is a main-assistant control directory.
func NewCwd(path Path, foreign Slug, main Protection) Cwd {
	return Cwd{path: path, slug: foreign, protection: main}
}

// cwdRequirement records whether the caller explicitly chose to work in place.
type cwdRequirement struct{ explicitNone bool }

// Selection is the requested workspace mode. The zero Selection is an omitted workspace, which means automatic.
type Selection struct {
	selection Mode
	cwd       cwdRequirement
}

// ParseSelection parses the workspace spellings task_plan and agent_start accept. "space" is accepted as an explicit
// request for the caller's own Space; the caller, not the model, supplies its slug.
func ParseSelection(raw string) (out outcome.Of[Selection, Fail]) {
	switch strings.TrimSpace(raw) {
	case "", "space":
		return out.Ok(Selection{selection: ModeAuto()})
	case "none":
		return out.Ok(Selection{selection: ModeAuto(), cwd: cwdRequirement{explicitNone: true}})
	case "scratch":
		return out.Ok(Selection{selection: ModeScratch()})
	case "new", "existing", "backend", "container":
		return out.Ok(Selection{selection: ModeProject()})
	default:
		return out.Err(invalidParts(wrong(nil, false, "dispatchworkspace.selection.unknown", "workspace")))
	}
}

// Resolution is the one decision shared by task_plan, task start admission and agent_start. The zero Resolution is
// no decision; Accept raises a defect on it. Its mode is project, space or scratch; only a space Resolution carries
// a slug and a delivery subpath.
type Resolution struct {
	mode    Mode
	slug    Slug
	subpath Subpath
}

// ResolutionVisitor is told the resolved mode and, for a Space, its slug and target subpath.
type ResolutionVisitor interface {
	VisitProject()
	VisitSpace(space Slug, target Subpath)
	VisitScratch()
}

// Accept tells v the resolution; the zero Resolution is a defect.
func (r Resolution) Accept(v ResolutionVisitor) {
	if r.mode.mode == 0 {
		defect.Raise("dispatchworkspace.Resolution.Accept", "the zero Resolution")
	}
	switch r.mode.mode {
	case 2, 1: // both auto and project can only have been resolved to project
		v.VisitProject()
	case 3:
		v.VisitSpace(r.slug, r.subpath)
	case 4:
		v.VisitScratch()
	}
}

// Resolve applies the dispatch workspace truth table.
//
// Explicit "none" requires a cwd. A Space caller can omit both to use the default output directory.
// Explicit directories keep their location after caller admission. Another Space and
// main-assistant directories are refused. Scratch cannot take a cwd. External directories stay projects.
func Resolve(caller opt.Option[Space], cwd Cwd, selection Selection) (out outcome.Of[Resolution, Fail]) {
	if cwd.protection.IsMain() {
		return out.Err(reject("dispatchworkspace.cwd.main_assistant", "cwd"))
	}
	space, inSpace := Space{}, false
	caller.Match(func(s Space) { space, inSpace = s, true }, func() {})
	if cwd.slug != (Slug{}) {
		if !inSpace || cwd.slug != space.slug {
			return out.Err(reject("dispatchworkspace.cwd.cross_space", "cwd"))
		}
	}
	raw := cwd.path.path
	empty := strings.TrimSpace(raw) == ""
	if empty && selection.cwd.explicitNone {
		return out.Err(reject("dispatchworkspace.none_requires_cwd", "cwd"))
	}
	if selection.selection == ModeScratch() {
		if !empty {
			return out.Err(reject("dispatchworkspace.scratch_with_cwd", "cwd"))
		}
		return out.Ok(Resolution{mode: ModeScratch()})
	}
	if !inSpace {
		if empty && selection.selection == ModeAuto() {
			return out.Err(reject("dispatchworkspace.cwd.required", "cwd"))
		}
		return out.Ok(Resolution{mode: ModeProject()})
	}
	if empty {
		if selection.selection != ModeAuto() {
			return out.Ok(Resolution{mode: ModeProject()})
		}
		return spaceResolution(space)
	}
	if climbsFrom(raw, space.root.directory) {
		return out.Err(reject("dispatchworkspace.subpath.parent", "cwd"))
	}
	// Retain control-file protection for direct callers. The profile owns
	// admission, including custom working roots and state directory aliases.
	if rel, inside := relativeWithin(raw, space.root.directory); inside {
		if rel == "" {
			return out.Err(reject("dispatchworkspace.subpath.control", "cwd"))
		}
		return outcome.Map(ParseSubpath(rel), func(Subpath) Resolution { return Resolution{mode: ModeProject()} })
	}
	return out.Ok(Resolution{mode: ModeProject()})
}

func spaceResolution(space Space) (out outcome.Of[Resolution, Fail]) {
	target, f := outcome.Unpack(ParseSubpath(defaultSpaceOutput))
	if f != nil {
		return out.Err(f)
	}
	return out.Ok(Resolution{mode: ModeSpace(), slug: space.slug, subpath: target})
}

func reject(code, part string) Fail {
	return invalidParts(wrong(nil, false, code, part))
}

// relativeWithin reports cwd's clean relative path below root. The comparison ignores case and slash direction for
// Windows volumes, but the returned prefix comes from the cleaned cwd itself.
func relativeWithin(cwd, root string) (string, bool) {
	c, r := cleanSlash(cwd), cleanSlash(root)
	if c == "" || r == "" {
		return "", false
	}
	equal := c == r
	if windowsPath(c) {
		equal = strings.EqualFold(c, r)
	}
	if equal {
		return "", true
	}
	prefix := r + "/"
	if windowsPath(c) {
		if len(c) <= len(prefix) || !strings.EqualFold(c[:len(prefix)], prefix) {
			return "", false
		}
	} else if !strings.HasPrefix(c, prefix) {
		return "", false
	}
	return c[len(prefix):], true
}

func insideSpace(cwd, root string) bool {
	rel, inside := relativeWithin(cwd, root)
	return inside && !strings.HasPrefix(rel, "../")
}

func climbsFrom(cwd, root string) bool {
	raw := strings.ReplaceAll(strings.TrimSpace(cwd), `\`, "/")
	prefix := ""
	for _, segment := range strings.Split(raw, "/") {
		if segment == ".." {
			if insideSpace(prefix, root) {
				return true
			}
		}
		switch {
		case prefix == "" && strings.HasPrefix(raw, "/"):
			prefix = "/" + segment
		case prefix == "":
			prefix = segment
		case prefix == "/":
			prefix = "/" + segment
		default:
			prefix += "/" + segment
		}
	}
	return false
}

func cleanSlash(p string) string {
	p = strings.ReplaceAll(strings.TrimSpace(p), `\`, "/")
	if p == "" {
		return ""
	}
	return cleanPOSIX(p)
}

func windowsPath(p string) bool {
	p = cleanSlash(p)
	return strings.HasPrefix(p, "//") || len(p) >= 2 && p[1] == ':'
}
