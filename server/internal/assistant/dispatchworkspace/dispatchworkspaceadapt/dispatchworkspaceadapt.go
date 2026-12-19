package dispatchworkspaceadapt

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistant/dispatchworkspace"
	"github.com/nwverse/persona/server/internal/domainkit/fail"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
	"github.com/nwverse/persona/server/internal/domainkit/outcome"
)

// Record is the raw dispatch facts the manager gathered and, on return, the resolved decision. It is the adapter's
// contract-shaped record: plain strings cross the boundary here and nowhere in the core.
type Record struct {
	CallerSpace   string `json:"caller_space,omitempty"`
	SpaceDir      string `json:"space_dir,omitempty"`
	Cwd           string `json:"cwd,omitempty"`
	Workspace     string `json:"workspace,omitempty"`
	ForeignSpace  string `json:"foreign_space,omitempty"`
	MainAssistant bool   `json:"main_assistant,omitempty"`

	Mode          string `json:"mode,omitempty"`
	Space         string `json:"space,omitempty"`
	TargetSubpath string `json:"target_subpath,omitempty"`
	Failure       string `json:"failure,omitempty"`
}

// Resolve feeds the core the manager's raw facts and maps its decision or first failure back to a Record.
func Resolve(r Record) Record {
	out := r
	out.Mode, out.Space, out.TargetSubpath, out.Failure = "", "", "", ""
	if r.CallerSpace != "" && r.SpaceDir == "" && strings.TrimSpace(r.Cwd) == "" {
		out.Failure = "dispatchworkspace.space_dir_unknown"
		return out
	}
	var caller opt.Option[dispatchworkspace.Space] = opt.None[dispatchworkspace.Space]()
	if r.CallerSpace != "" && r.SpaceDir != "" {
		slug, f := outcome.Unpack(dispatchworkspace.ParseSlug(r.CallerSpace))
		if f != nil {
			return failed(out, f)
		}
		root, f := outcome.Unpack(dispatchworkspace.ParseDirectory(r.SpaceDir))
		if f != nil {
			return failed(out, f)
		}
		caller = opt.Some(dispatchworkspace.NewSpace(slug, root))
	}
	path, f := outcome.Unpack(dispatchworkspace.ParsePath(r.Cwd))
	if f != nil {
		return failed(out, f)
	}
	var foreign dispatchworkspace.Slug
	if r.ForeignSpace != "" {
		foreign, f = outcome.Unpack(dispatchworkspace.ParseSlug(r.ForeignSpace))
		if f != nil {
			return failed(out, f)
		}
	}
	main := dispatchworkspace.ProtectionOrdinary()
	if r.MainAssistant {
		main = dispatchworkspace.ProtectionMainAssistant()
	}
	selection, f := outcome.Unpack(dispatchworkspace.ParseSelection(r.Workspace))
	if f != nil {
		return failed(out, f)
	}
	cwd := dispatchworkspace.NewCwd(path, foreign, main)
	resolution, f := outcome.Unpack(dispatchworkspace.Resolve(caller, cwd, selection))
	if f != nil {
		return failed(out, f)
	}
	scan := resolutionScan{}
	resolution.Accept(&scan)
	out.Mode, out.Space, out.TargetSubpath = scan.mode, scan.space, scan.target
	return out
}

// ValidateSpaceTarget checks a persisted or tool-supplied Space delivery subpath without accepting a new Space slug.
func ValidateSpaceTarget(raw string) Record {
	if _, f := outcome.Unpack(dispatchworkspace.ParseSubpath(raw)); f != nil {
		return failed(Record{}, f)
	}
	return Record{}
}

func failed(out Record, f dispatchworkspace.Fail) Record {
	scan := failureScan{}
	f.Accept(&scan)
	out.Failure = scan.code
	return out
}

type failureScan struct{ code string }

func (v *failureScan) VisitInvalid(code fail.Code, _ fail.Part) {
	if v.code == "" {
		v.code = code.Wire()
	}
}

func (v *failureScan) VisitRefused(code fail.Code) {
	if v.code == "" {
		v.code = code.Wire()
	}
}

func (v *failureScan) VisitMissing(code fail.Code) {
	if v.code == "" {
		v.code = code.Wire()
	}
}

func (v *failureScan) VisitConflict(code fail.Code) {
	if v.code == "" {
		v.code = code.Wire()
	}
}

type resolutionScan struct{ mode, space, target string }

func (v *resolutionScan) VisitProject() { v.mode = "project" }
func (v *resolutionScan) VisitSpace(space dispatchworkspace.Slug, target dispatchworkspace.Subpath) {
	v.mode, v.space, v.target = "space", space.Wire(), target.Wire()
}
func (v *resolutionScan) VisitScratch() { v.mode = "scratch" }
