package kb

import (
	"errors"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Agent placements: which projects one Agent session works for, said by something that knows better than the
// session's directory does (an extension, through PUT /api/v1/kb/agent-projects/<machine>~<session>).
//
// The default stays what it was: an Agent belongs to the projects whose code directories hold its working directory
// (ProjectsForDir). That cannot tell sessions apart when every one of them runs in the same directory. A placement
// names the projects for one session and replaces the directory answer for it, in the project's timeline (the line
// each finished turn adds) and in the project's list of Agents. A session without a placement, or whose placed
// projects are all gone, gets the directory answer as before.
//
// The placements are one file, projects/.agent-projects.json (a dot file, so listings and search skip it), kept to
// the newest agentPlacementsMost.

// KindAgentProjects is the kind the placements are read and written under in the knowledge base's routes.
const KindAgentProjects = "agent-projects"

// agentPlacementsMost bounds the file: the oldest placements go first.
const agentPlacementsMost = 5000

type agentPlacements struct {
	mu     sync.Mutex
	loaded bool
	byKey  map[string]kbwire.AgentPlacement
}

func (s *Store) agentPlacementsPath() string {
	return filepath.Join(s.Dir, KindProject, ".agent-projects.json")
}

func agentPlacementKey(machine, session string) string { return machine + "~" + session }

// AgentPlacementID is the id a session's placement goes by in the routes ("<machine>~<session>").
func AgentPlacementID(machine, session string) string { return agentPlacementKey(machine, session) }

// SplitAgentPlacementID is the machine and session of a placement id; false when it names neither.
func SplitAgentPlacementID(id string) (machine, session string, ok bool) {
	machine, session, ok = strings.Cut(id, "~")
	machine, session = strings.TrimSpace(machine), strings.TrimSpace(session)
	return machine, session, ok && machine != "" && session != ""
}

// placements returns s's placements, read from the file the first time (the store keeps them in memory). The caller
// must not hold its mutex.
func (s *Store) placements() *agentPlacements {
	ap := &s.agentPlaced
	ap.mu.Lock()
	defer ap.mu.Unlock()
	if !ap.loaded {
		var list []kbwire.AgentPlacement
		_, _ = readJSON(s.agentPlacementsPath(), &list)
		ap.byKey = make(map[string]kbwire.AgentPlacement, len(list))
		for _, p := range list {
			if p.MachineID != "" && p.SessionID != "" && len(p.Projects) > 0 {
				ap.byKey[agentPlacementKey(string(p.MachineID), string(p.SessionID))] = p
			}
		}
		ap.loaded = true
	}
	return ap
}

// AgentPlacements lists the placements, newest first.
func (e *Engine) AgentPlacements() []kbwire.AgentPlacement {
	ap := e.Store.placements()
	ap.mu.Lock()
	out := make([]kbwire.AgentPlacement, 0, len(ap.byKey))
	for _, p := range ap.byKey {
		out = append(out, p)
	}
	ap.mu.Unlock()
	sort.Slice(out, func(i, j int) bool {
		if !out[i].Updated.Equal(out[j].Updated) {
			return out[i].Updated.After(out[j].Updated)
		}
		return agentPlacementKey(string(out[i].MachineID), string(out[i].SessionID)) < agentPlacementKey(string(out[j].MachineID), string(out[j].SessionID))
	})
	return out
}

// AgentPlacement is the placement of one session, if it has one.
func (e *Engine) AgentPlacement(machine, session string) (kbwire.AgentPlacement, bool) {
	if machine == "" || session == "" {
		return kbwire.AgentPlacement{}, false
	}
	ap := e.Store.placements()
	ap.mu.Lock()
	defer ap.mu.Unlock()
	p, ok := ap.byKey[agentPlacementKey(machine, session)]
	return p, ok
}

// HasAgentPlacements says whether any session is placed in project slug, counting the placements that name a project
// since merged into it.
func (e *Engine) HasAgentPlacements(slug string) bool {
	ap := e.Store.placements()
	ap.mu.Lock()
	var named []string
	for _, p := range ap.byKey {
		for _, s := range p.Projects {
			if !slices.Contains(named, s) {
				named = append(named, s)
			}
		}
	}
	ap.mu.Unlock()
	if slices.Contains(named, slug) {
		return true
	}
	for _, s := range named {
		if p, ok := e.liveProject(s); ok && p.Slug == slug {
			return true
		}
	}
	return false
}

// PlaceAgent says which projects (slugs, names or aliases) the session works for; none removes its placement, which
// puts it back under the projects of its directory. A project that does not exist is an error and changes nothing.
// A merged project stands for the one it was merged into. Returns the slugs kept.
func (e *Engine) PlaceAgent(machine, session string, projects []string) ([]string, error) {
	if machine == "" || session == "" {
		return nil, errors.New("agent placement: machine and session are required")
	}
	if e.Store.ReadOnly() {
		return nil, errors.New("knowledge base is read-only")
	}
	// Under applyMu, as a project's deletion is: a placement cannot name a project that is going away.
	e.Store.applyMu.Lock()
	defer e.Store.applyMu.Unlock()
	var slugs []string
	for _, ref := range projects {
		ref = strings.TrimSpace(ref)
		if ref == "" {
			continue
		}
		p, ok := e.placedProject(ref)
		if !ok {
			return nil, ErrNotFound
		}
		if !slices.Contains(slugs, p.Slug) {
			slugs = append(slugs, p.Slug)
		}
	}
	ap := e.Store.placements()
	ap.mu.Lock()
	defer ap.mu.Unlock()
	key := agentPlacementKey(machine, session)
	if len(slugs) == 0 {
		if _, ok := ap.byKey[key]; !ok {
			return nil, nil
		}
		delete(ap.byKey, key)
	} else {
		ap.byKey[key] = kbwire.AgentPlacement{MachineID: wireids.MachineID(machine), SessionID: wireids.SessionID(session), Projects: slugs, Updated: time.Now().UTC()}
	}
	if err := ap.save(e.Store.agentPlacementsPath()); err != nil {
		return nil, err
	}
	return slugs, nil
}

// save writes the placements, the newest agentPlacementsMost of them. The caller holds mu.
func (ap *agentPlacements) save(path string) error {
	list := make([]kbwire.AgentPlacement, 0, len(ap.byKey))
	for _, p := range ap.byKey {
		list = append(list, p)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Updated.After(list[j].Updated) })
	for len(list) > agentPlacementsMost {
		last := list[len(list)-1]
		delete(ap.byKey, agentPlacementKey(string(last.MachineID), string(last.SessionID)))
		list = list[:len(list)-1]
	}
	return writeJSON(path, list)
}

// unplaceProjects takes slugs (a project being deleted and those merged into it) out of every placement, so that a
// later project taking one of the slugs does not inherit the sessions. It returns what each placement lost, by
// placement id, for the trash entry; a placement left with no project is removed.
func (s *Store) unplaceProjects(slugs []string) (map[string][]string, error) {
	ap := s.placements()
	ap.mu.Lock()
	defer ap.mu.Unlock()
	var lost map[string][]string
	for key, p := range ap.byKey {
		var keep, gone []string
		for _, slug := range p.Projects {
			if slices.Contains(slugs, slug) {
				gone = append(gone, slug)
			} else {
				keep = append(keep, slug)
			}
		}
		if len(gone) == 0 {
			continue
		}
		if lost == nil {
			lost = map[string][]string{}
		}
		lost[key] = gone
		if len(keep) == 0 {
			delete(ap.byKey, key)
			continue
		}
		p.Projects = keep
		ap.byKey[key] = p
	}
	if lost == nil {
		return nil, nil
	}
	return lost, ap.save(s.agentPlacementsPath())
}

// replaceProjects gives the placements back what unplaceProjects took (a restored project), except to a session
// placed anew since then: that later word stands.
func (s *Store) replaceProjects(lost map[string][]string, since time.Time) error {
	if len(lost) == 0 {
		return nil
	}
	ap := s.placements()
	ap.mu.Lock()
	defer ap.mu.Unlock()
	changed := false
	for key, slugs := range lost {
		p, ok := ap.byKey[key]
		if ok && p.Updated.After(since) {
			continue
		}
		if !ok {
			machine, session, valid := SplitAgentPlacementID(key)
			if !valid {
				continue
			}
			p = kbwire.AgentPlacement{MachineID: wireids.MachineID(machine), SessionID: wireids.SessionID(session), Updated: since}
		}
		for _, slug := range slugs {
			if !slices.Contains(p.Projects, slug) {
				p.Projects = append(p.Projects, slug)
				changed = true
			}
		}
		ap.byKey[key] = p
	}
	if !changed {
		return nil
	}
	return ap.save(s.agentPlacementsPath())
}

// placedProject finds the live project ref names, the way every other reference to a project is resolved: its slug,
// else its name or an alias by FindProject's rules (a name beats an alias, then the most recently updated). A merged
// one leads to the project it was merged into.
func (e *Engine) placedProject(ref string) (*Project, bool) {
	if p, ok := e.liveProject(ref); ok {
		return p, true
	}
	if _, ok := e.Store.Project(ref); ok {
		return nil, false // the slug of a project that leads nowhere live
	}
	if p := e.FindProject(ref); p != nil && p.Live() {
		return p, true
	}
	return nil, false
}

// liveProject is the live project slug stands for: itself, or the end of its chain of merges, however long.
func (e *Engine) liveProject(slug string) (*Project, bool) {
	p, ok := e.Store.Project(slug)
	seen := map[string]bool{}
	for ok && !p.Live() && p.MergedInto != "" && !seen[p.Slug] {
		seen[p.Slug] = true
		p, ok = e.Store.Project(p.MergedInto)
	}
	if !ok || !p.Live() {
		return nil, false
	}
	return p, true
}

// ProjectsForAgent returns the projects the session on machine working in dir belongs to: the ones it was placed in
// (PlaceAgent) when any of them still exists, else the projects whose code directories hold dir (ProjectsForDir).
func (e *Engine) ProjectsForAgent(machine, session, dir string) []*Project {
	if pl, ok := e.AgentPlacement(machine, session); ok {
		var out []*Project
		for _, slug := range pl.Projects {
			if p, ok := e.liveProject(slug); ok && !slices.ContainsFunc(out, func(o *Project) bool { return o.Slug == p.Slug }) {
				out = append(out, p)
			}
		}
		if len(out) > 0 {
			return out
		}
	}
	return e.ProjectsForDir(machine, dir)
}
