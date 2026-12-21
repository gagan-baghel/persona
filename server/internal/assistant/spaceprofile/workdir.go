package spaceprofile

import (
	"strings"

	"github.com/nwverse/persona/server/internal/domainkit/defect"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

const (
	healthSpaceSlug = "health"
	assistantBase   = "assistant"
	tracksBase      = "tracks"
)

// WorkdirVerdict is the single unified verdict for whether a directory may host an agent.
// The zero WorkdirVerdict is invalid; only its constructors make one, and every method raises a defect on it.
type WorkdirVerdict struct{ workdirVerdict uint8 }

// WorkdirVerdictAllow allows starting an agent in the directory (either outside assistant/space directories, or inside
// a space's configured working-directory root such as "<space dir>/work/").
func WorkdirVerdictAllow() WorkdirVerdict { return WorkdirVerdict{workdirVerdict: 1} }

// WorkdirVerdictRejectAssistant refuses the assistant's own conversation directory.
func WorkdirVerdictRejectAssistant() WorkdirVerdict { return WorkdirVerdict{workdirVerdict: 2} }

// WorkdirVerdictRejectSpaceRoot refuses a space's own conversation directory (it hosts assistant conversations, not
// agents).
func WorkdirVerdictRejectSpaceRoot() WorkdirVerdict { return WorkdirVerdict{workdirVerdict: 3} }

// WorkdirVerdictRejectOutsideSpaceWorkdir refuses a subdirectory inside a space that lies outside that space's
// permitted working-directory root (for example "<space dir>/scratch" when the workdir root is "work").
func WorkdirVerdictRejectOutsideSpaceWorkdir() WorkdirVerdict {
	return WorkdirVerdict{workdirVerdict: 4}
}

// WorkdirVerdictRejectCrossSpace refuses access outside the caller's space.
func WorkdirVerdictRejectCrossSpace() WorkdirVerdict { return WorkdirVerdict{workdirVerdict: 5} }

// WorkdirVerdictVisitor is told the working-directory verdict.
type WorkdirVerdictVisitor interface {
	VisitAllow()
	VisitRejectAssistant()
	VisitRejectSpaceRoot()
	VisitRejectCrossSpace()
	VisitRejectOutsideSpaceWorkdir()
}

// Accept tells v which verdict x represents; the zero WorkdirVerdict is a defect.
func (x WorkdirVerdict) Accept(v WorkdirVerdictVisitor) {
	switch x.workdirVerdict {
	case 1:
		v.VisitAllow()
	case 2:
		v.VisitRejectAssistant()
	case 3:
		v.VisitRejectSpaceRoot()
	case 5:
		v.VisitRejectCrossSpace()
	case 4:
		v.VisitRejectOutsideSpaceWorkdir()
	default:
		defect.Raise("spaceprofile.WorkdirVerdict.Accept", "the zero WorkdirVerdict")
	}
}

// Allows reports whether the directory may host an agent.
func (x WorkdirVerdict) Allows() bool {
	x.known("spaceprofile.WorkdirVerdict.Allows")
	return x == WorkdirVerdictAllow()
}

// Rejected reports whether the directory is refused as an agent working directory.
func (x WorkdirVerdict) Rejected() bool {
	x.known("spaceprofile.WorkdirVerdict.Rejected")
	return x != WorkdirVerdictAllow()
}

func (x WorkdirVerdict) known(where string) {
	var zero WorkdirVerdict
	if x == zero {
		defect.Raise(where, "the zero WorkdirVerdict")
	}
}

// JudgeAgentWorkdir decides whether cwd may host an agent under layout.
//
// Rules (unified across a2a_send, agent_start, task_plan, and continuation):
//   - Assistant home directories and all their descendants are refused.
//   - A space directory itself (<state>/health, <state>/tracks/<slug>, or a registered profile's DirName) is always
//     refused because it hosts assistant conversations.
//   - Subdirectories inside a space are permitted if and only if they fall under that space's configured WorkdirRoot
//     (defaulting to "work", i.e. "<space dir>/work" or "<space dir>/work/...").
//   - Any directory outside assistant and space directories is permitted.
func JudgeAgentWorkdir(cwd DirPath, layout HostLayout) WorkdirVerdict {
	return classifyWorkdir(cwd, layout).verdict
}

// WorkdirDecision pairs directory ownership with the admission verdict.
// The zero WorkdirDecision is invalid and Accept raises a defect on it.
type WorkdirDecision struct {
	owner   Slug
	verdict WorkdirVerdict
}

// WorkdirDecisionVisitor consumes both facts from the same classification.
type WorkdirDecisionVisitor interface {
	VisitWorkdir(Slug, WorkdirVerdict)
}

func (d WorkdirDecision) Accept(v WorkdirDecisionVisitor) {
	d.verdict.known("spaceprofile.WorkdirDecision.Accept")
	v.VisitWorkdir(d.owner, d.verdict)
}

// JudgeAgentWorkdirForCaller compares logical space identities across state directory aliases.
func JudgeAgentWorkdirForCaller(cwd DirPath, caller Slug, layout HostLayout) WorkdirDecision {
	d := classifyWorkdir(cwd, layout)
	if !d.owner.IsMain() && !d.owner.IsSame(caller) {
		d.verdict = WorkdirVerdictRejectCrossSpace()
	}
	return d
}

func classifyWorkdir(cwd DirPath, layout HostLayout) WorkdirDecision {
	cwd.known("spaceprofile.JudgeAgentWorkdir")
	clean := cwd.dirPath
	data := opt.Fold(layout.dataDir, func(p DirPath) string { return p.dirPath }, func() string { return "" })
	if isAssistantRootDir(clean, data, layout.stateDirs) {
		return WorkdirDecision{SlugMain(), WorkdirVerdictRejectAssistant()}
	}
	for _, prof := range layout.profiles {
		rel := prof.dir.relDir
		if data != "" {
			dir := pathJoin(data, rel)
			if isSameOrDescendant(clean, dir) {
				return WorkdirDecision{prof.slug, judgeInsideSpace(clean, dir, prof.workdirRoot)}
			}
		}
		if dir, ok := matchUnderStateDir(clean, layout.stateDirs, rel); ok {
			return WorkdirDecision{prof.slug, judgeInsideSpace(clean, dir, prof.workdirRoot)}
		}
	}
	if dir, slug, ok := findDefaultSpaceDir(clean, data, layout.stateDirs); ok {
		return WorkdirDecision{Slug{slug: slug}, judgeInsideSpace(clean, dir, workdirRootForSlug(layout.profiles, slug))}
	}
	return WorkdirDecision{SlugMain(), WorkdirVerdictAllow()}
}

func judgeInsideSpace(clean, spaceDir string, root WorkdirRoot) WorkdirVerdict {
	if clean == spaceDir {
		return WorkdirVerdictRejectSpaceRoot()
	}
	allowedRoot := pathJoin(spaceDir, root.workdirRoot)
	if isSameOrDescendant(clean, allowedRoot) {
		// Check relative components after matching either state directory name.
		for _, part := range strings.Split(strings.TrimPrefix(clean, spaceDir+"/"), "/") {
			switch strings.ToLower(part) {
			case ".space", ".claude", ".agents", "claude.md", "agents.md", "space.md":
				return WorkdirVerdictRejectOutsideSpaceWorkdir()
			}
		}
		return WorkdirVerdictAllow()
	}
	return WorkdirVerdictRejectOutsideSpaceWorkdir()
}

func workdirRootForSlug(profiles []Profile, slug string) WorkdirRoot {
	for _, prof := range profiles {
		if prof.slug.slug == slug {
			return prof.workdirRoot
		}
	}
	return WorkdirRootDefault()
}

func isSameOrDescendant(candidate, root string) bool {
	return candidate == root || strings.HasPrefix(candidate, root+"/")
}

func isStateDirName(name string, stateDirs []StateDirName) bool {
	for _, d := range stateDirs {
		if strings.EqualFold(d.stateDirName, name) {
			return true
		}
	}
	return false
}

func isStateRoot(dir, dataClean string, stateDirs []StateDirName) bool {
	if dataClean != "" && strings.EqualFold(dir, dataClean) {
		return true
	}
	return isStateDirName(pathBase(dir), stateDirs)
}

func matchUnderStateDir(clean string, stateDirs []StateDirName, rel string) (string, bool) {
	// Walk ancestors of clean; if an ancestor's base is a recognized state dir, check <ancestor>/<rel>.
	for cur := clean; ; {
		if isStateDirName(pathBase(cur), stateDirs) {
			spaceDir := pathJoin(cur, rel)
			if isSameOrDescendant(clean, spaceDir) {
				return spaceDir, true
			}
		}
		parent := pathDir(cur)
		if parent == cur {
			return "", false
		}
		cur = parent
	}
}

func isAssistantRootDir(clean, dataClean string, stateDirs []StateDirName) bool {
	for dir := clean; ; dir = pathDir(dir) {
		parent := pathDir(dir)
		if parent == dir {
			return false
		}
		// Reserve the entire manager prefix, including future suffix formats.
		name := strings.ToLower(pathBase(dir))
		if (name == assistantBase || strings.HasPrefix(name, assistantBase+"-m-")) && isStateRoot(parent, dataClean, stateDirs) {
			return true
		}
	}
}

func findDefaultSpaceDir(clean, dataClean string, stateDirs []StateDirName) (spaceDir, slug string, ok bool) {
	for cur := clean; ; {
		base := pathBase(cur)
		parent := pathDir(cur)
		if isManagerDirName(base, healthSpaceSlug) && isStateRoot(parent, dataClean, stateDirs) {
			return cur, healthSpaceSlug, true
		}
		if validTrackSlug(base) && isManagerDirName(pathBase(parent), tracksBase) && isStateRoot(pathDir(parent), dataClean, stateDirs) {
			return cur, base, true
		}
		if parent == cur {
			return "", "", false
		}
		cur = parent
	}
}

func isManagerDirName(name, base string) bool {
	if name == base {
		return true
	}
	hex, ok := strings.CutPrefix(name, base+"-m-")
	return ok && hex != "" && strings.Trim(hex, "0123456789abcdef") == ""
}

func validTrackSlug(slug string) bool {
	switch slug {
	case "main", healthSpaceSlug, assistantBase, "guest", "spaces", tracksBase:
		return false
	}
	if len(slug) < 2 || len(slug) > 32 || slug[0] < 'a' || slug[0] > 'z' {
		return false
	}
	for _, r := range slug[1:] {
		if (r < 'a' || r > 'z') && (r < '0' || r > '9') && r != '-' {
			return false
		}
	}
	return true
}

// cleanPOSIX normalizes a POSIX path (matching path.Clean) using only the computing standard library.
func cleanPOSIX(p string) string {
	if p == "" {
		return "."
	}
	rooted := p[0] == '/'
	parts := strings.Split(p, "/")
	out := make([]string, 0, len(parts))
	for _, seg := range parts {
		switch seg {
		case "", ".":
			continue
		case "..":
			if len(out) > 0 && out[len(out)-1] != ".." {
				out = out[:len(out)-1]
			} else if !rooted {
				out = append(out, "..")
			}
		default:
			out = append(out, seg)
		}
	}
	if len(out) == 0 {
		if rooted {
			return "/"
		}
		return "."
	}
	if rooted {
		return "/" + strings.Join(out, "/")
	}
	return strings.Join(out, "/")
}

func pathBase(p string) string {
	if p == "" {
		return "."
	}
	for len(p) > 0 && p[len(p)-1] == '/' {
		p = p[:len(p)-1]
	}
	if i := strings.LastIndexByte(p, '/'); i >= 0 {
		p = p[i+1:]
	}
	if p == "" {
		return "/"
	}
	return p
}

func pathDir(p string) string {
	i := strings.LastIndexByte(p, '/')
	if i < 0 {
		return "."
	}
	if i == 0 {
		return "/"
	}
	return cleanPOSIX(p[:i])
}

func pathJoin(a, b string) string {
	if a == "" {
		return cleanPOSIX(b)
	}
	if b == "" {
		return cleanPOSIX(a)
	}
	return cleanPOSIX(a + "/" + b)
}
