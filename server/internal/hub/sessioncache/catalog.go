package sessioncache

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/sessionlist"
)

// CatalogWait is how long a catalog waits for computers to say what repository a directory holds, before it
// answers with what it knows (Pending).
const CatalogWait = 1500 * time.Millisecond

// OriginFresh is how long a computer's answer about a directory is used before it is asked again; OriginRetry how
// long after an ask that got no answer (the computer offline, a timeout).
const (
	OriginFresh = 30 * time.Minute
	OriginRetry = time.Minute
	// OriginAskTimeout bounds one ask; OriginAsks is how many run on one computer at once (each is a few git commands
	// there).
	OriginAskTimeout = 8 * time.Second
	OriginAsks       = 3
	// OriginsKept bounds the remembered directories; past it, the ones no catalog used for OriginFresh go.
	OriginsKept = 4096
)

// Origin answer codes (the hub's originAnswer values), kept as plain ints so the library adds no named-primitive
// ratchet count.
const (
	OriginUnanswered  = iota // the computer was not reached
	OriginSaid               // it said what the directory holds
	OriginUnsupported        // its node does not know identity_only
)

// Catalog is the catalog of a paged runtime list (catalog=1): the projects and the spaces its sessions are in,
// counted over the same filtered rows as counts=1. A project is a repository wherever it is checked out: the
// directories whose computers name the same network origin are one project, each listed as a place. A directory
// without one (no repository, no remote, a computer that does not say) goes by its folder's name. A space is one
// computer's, named as its rows name it, in the folder most of them are in. Reading it changes nothing a page, a
// count or a push is built from.
type catalog struct {
	Revision string `json:"revision"`
	Total    int    `json:"total"`
	// Pending: some directories' computers were still being asked what repository they hold when this was written.
	// Those directories go by their folder's name here; a read a moment later has them by their repository.
	Pending  bool             `json:"pending,omitempty"`
	Projects []catalogProject `json:"projects"`
	Spaces   []catalogSpace   `json:"spaces"`
}

// Catalog is the exported alias the hub root names.
type Catalog = catalog

// CatalogProject is one project. ID is "git:<origin>" for a repository with a network remote, its origin lowercased
// (hosts and most forges ignore case), and "dir:<folder name>" lowercased otherwise; Origin is the remote as the
// computer spelled it, without credentials. Places are its directories, the ones a place= filter takes. The rows in
// no directory are the last project, with an empty ID and name, a place with an empty path for each of their computers.
type catalogProject struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Origin string `json:"origin,omitempty"`
	Total  int    `json:"total"`
	// NeedsYou: how many of them need the user, by the state the list filters by (the folded one with roots=1).
	NeedsYou int            `json:"needs_you,omitempty"`
	Places   []catalogPlace `json:"places"`
}

// CatalogProject is the exported alias.
type CatalogProject = catalogProject

// CatalogPlace is one directory of a project: Path is the rows' project attribute there (repo_root, else
// workspace_cwd, else cwd), which with MachineID is what the project filter and place= select by.
type catalogPlace struct {
	MachineID string `json:"machine_id"`
	Path      string `json:"path"`
	Total     int    `json:"total"`
	NeedsYou  int    `json:"needs_you,omitempty"`
}

// CatalogPlace is the exported alias.
type CatalogPlace = catalogPlace

// CatalogSpace is one computer's space: ID is the rows' group attribute there (space_id, else workspace_id), which
// with MachineID is what space= selects by. Path is the folder its rows are in (workspace_cwd, else cwd), omitted when
// none says. Role is "home" when a kept row says the space is the computer's home space (its space_role), so clients
// name it My terminals without reading its label. A computer's rows in no space come last, with an empty ID, name
// and path.
type catalogSpace struct {
	MachineID string              `json:"machine_id"`
	ID        string              `json:"id"`
	Name      string              `json:"name"`
	Path      string              `json:"path,omitempty"`
	Role      proto.PaneSpaceRole `json:"role,omitempty"`
	Total     int                 `json:"total"`
	NeedsYou  int                 `json:"needs_you,omitempty"`
}

// CatalogSpace is the exported alias.
type CatalogSpace = catalogSpace

// spaceAttr is what a space's kept rows say of it: its name, its folder and its role. The name stays
// unexported so the library's exported-record ratchet is unchanged; SpaceAttr is the exported alias.
type spaceAttr struct {
	Name string
	Path string
	Role proto.PaneSpaceRole
}

// SpaceAttr is the exported alias the hub root names.
type SpaceAttr = spaceAttr

// folderTally counts a space's rows by folder, keeping the folders in the order the rows came.
type folderTally struct {
	Rows  map[string]int
	Order []string
}

// FolderTally is the exported alias.
type FolderTally = folderTally

// Add records one row's folder.
func (t *folderTally) Add(dir string) {
	if t.Rows == nil {
		t.Rows = map[string]int{}
	}
	if t.Rows[dir] == 0 {
		t.Order = append(t.Order, dir)
	}
	t.Rows[dir]++
}

// Most is the folder most of the rows are in, the first of them among equals; "" for none.
func (t *folderTally) Most() string {
	best := ""
	for _, dir := range t.Order {
		if t.Rows[dir] > t.Rows[best] {
			best = dir
		}
	}
	return best
}

// FolderName is the last folder of a path as its computer wrote it: a Windows computer separates with backslashes
// (and takes slashes too), any other with slashes only. A path that is only a root is its own name.
func FolderName(path string) string {
	separators := "/"
	if proto.WindowsPath(path) {
		separators = `/\`
	}
	trimmed := strings.TrimRight(path, separators)
	if at := strings.LastIndexAny(trimmed, separators); at >= 0 {
		trimmed = trimmed[at+1:]
	}
	if trimmed == "" {
		return path
	}
	return trimmed
}

// ProjectOf is the project a directory belongs to: its repository when its computer named a network origin, else
// its folder's name.
func ProjectOf(path, origin string) (id, name string) {
	if origin != "" {
		name = origin
		if at := strings.LastIndexByte(origin, '/'); at >= 0 && at < len(origin)-1 {
			name = origin[at+1:]
		}
		return "git:" + strings.ToLower(origin), name
	}
	name = FolderName(path)
	return "dir:" + strings.ToLower(name), name
}

// LastIfEmpty orders an entry with an empty id (the rows without the attribute) after every other.
func LastIfEmpty(a, b string) int {
	switch {
	case a == "" && b != "":
		return 1
	case a != "" && b == "":
		return -1
	}
	return 0
}

// spaceRow is one machine row the catalog attributes are read from, in the order the hub visits machines and
// their listed then archived rows. Archived marks the archived pass (the second folder tally).
type spaceRow struct {
	MachineID    string
	SpaceID      string
	WorkspaceID  string
	SpaceName    string
	SpaceRole    proto.SessionSpaceRole
	WorkspaceCwd string
	Cwd          string
	Archived     bool
}

// SpaceRow is the exported alias the hub root builds.
type SpaceRow = spaceRow

// CollectSpaceAttrs reads what the supplied rows say of each counted space. Its name: the first named row of a
// space, in machine list order, then among the archived rows told apart. Its folder (workspace_cwd, else cwd): the
// one most of its listed rows are in, the first in the list's order among equals; the archived rows' only when no
// listed row says one.
func CollectSpaceAttrs(rows []spaceRow, counted map[sessionlist.Place]sessionlist.PlaceCount) map[sessionlist.Place]SpaceAttr {
	attrs := map[sessionlist.Place]spaceAttr{}
	folders := map[sessionlist.Place]*[2]folderTally{} // the listed rows' folders, then the archived rows'
	for _, r := range rows {
		p := sessionlist.Place{Machine: r.MachineID, Key: cmp.Or(r.SpaceID, r.WorkspaceID)}
		if p.Key == "" {
			continue
		}
		if _, ok := counted[p]; !ok {
			continue
		}
		if a := attrs[p]; a.Name == "" && r.SpaceName != "" {
			a.Name = r.SpaceName
			attrs[p] = a
		}
		if a := attrs[p]; a.Role == "" && r.SpaceRole != proto.SessionSpaceOrdinary {
			a.Role = r.SpaceRole.PaneSpaceRole()
			attrs[p] = a
		}
		if dir := cmp.Or(r.WorkspaceCwd, r.Cwd); dir != "" {
			tally := folders[p]
			if tally == nil {
				tally = &[2]folderTally{}
				folders[p] = tally
			}
			if r.Archived {
				tally[1].Add(dir)
			} else {
				tally[0].Add(dir)
			}
		}
	}
	for p, tally := range folders {
		a := attrs[p]
		a.Path = cmp.Or(tally[0].Most(), tally[1].Most())
		attrs[p] = a
	}
	return attrs
}

// BuildCatalog aggregates the filtered PlaceCounts into projects and spaces with the supplied origins and space
// attributes. seen reports whether a machine is inside the caller's visibility scope; origins maps each place to
// its known repository origin ("" for none/unknown); attrs is CollectSpaceAttrs' result.
func BuildCatalog(counts sessionlist.PlaceCounts, seen func(mid string) bool,
	origins map[sessionlist.Place]string, attrs map[sessionlist.Place]SpaceAttr) Catalog {
	out := Catalog{Revision: counts.Revision, Projects: []CatalogProject{}, Spaces: []CatalogSpace{}}
	for p, n := range counts.Project {
		if !seen(p.Machine) {
			continue
		}
		out.Total += n.Total
	}
	// The rows in no directory are a project of their own, under the empty id.
	projects := map[string]*catalogProject{}
	for p, n := range counts.Project {
		if !seen(p.Machine) {
			continue
		}
		id := ""
		if p.Key != "" {
			id, _ = ProjectOf(p.Key, origins[p])
		}
		project := projects[id]
		if project == nil {
			project = &catalogProject{ID: id}
			projects[id] = project
		}
		project.Total += n.Total
		project.NeedsYou += n.NeedsYou
		project.Places = append(project.Places, CatalogPlace{MachineID: p.Machine, Path: p.Key, Total: n.Total, NeedsYou: n.NeedsYou})
	}
	for _, project := range projects {
		slices.SortFunc(project.Places, func(a, b CatalogPlace) int {
			return cmp.Or(cmp.Compare(b.Total, a.Total), cmp.Compare(a.MachineID, b.MachineID), cmp.Compare(a.Path, b.Path))
		})
		if project.ID != "" {
			// Its directories can spell the remote or the folder in different cases (Notes and notes are one
			// project): the name and the origin are as its busiest directory has them.
			first := sessionlist.Place{Machine: project.Places[0].MachineID, Key: project.Places[0].Path}
			project.Origin = origins[first]
			_, project.Name = ProjectOf(first.Key, project.Origin)
		}
		out.Projects = append(out.Projects, *project)
	}
	slices.SortFunc(out.Projects, func(a, b CatalogProject) int {
		return cmp.Or(LastIfEmpty(a.ID, b.ID), cmp.Compare(b.Total, a.Total),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.ID, b.ID))
	})

	for p, n := range counts.Group {
		if !seen(p.Machine) {
			continue
		}
		space := CatalogSpace{MachineID: p.Machine, ID: p.Key, Total: n.Total, NeedsYou: n.NeedsYou}
		if p.Key != "" {
			space.Name = cmp.Or(attrs[p].Name, p.Key)
			space.Path, space.Role = attrs[p].Path, attrs[p].Role
		}
		out.Spaces = append(out.Spaces, space)
	}
	slices.SortFunc(out.Spaces, func(a, b CatalogSpace) int {
		return cmp.Or(LastIfEmpty(a.ID, b.ID), cmp.Compare(b.Total, a.Total),
			cmp.Compare(strings.ToLower(a.Name), strings.ToLower(b.Name)), cmp.Compare(a.MachineID, b.MachineID), cmp.Compare(a.ID, b.ID))
	})
	return out
}

// OriginAsker asks one computer for a directory's repository identity and returns the origin and an Origin* code.
type OriginAsker func(ctx context.Context, p sessionlist.Place) (origin string, answer int)

// OriginBook remembers what repository each directory holds, as its computer last said (git.status with
// identity_only, the node's gitIdentity). It is a cache the hub may lose at any time: a catalog asks again.
// Nothing on a list, count or push path reads it.
type originBook struct {
	mu      sync.Mutex
	entries map[sessionlist.Place]*originEntry
	// slots holds, per computer, a token for each ask running there.
	slots map[string]chan struct{}
	// silent: computers whose node answered without an identity (one from before identity_only): not asked again
	// until then.
	silent map[string]time.Time
	// Now is the clock and Wait what a catalog waits in place of CatalogWait, for tests.
	Now  func() time.Time
	Wait time.Duration
}

// OriginBook is the exported alias the Hub owns as a value field.
type OriginBook = originBook

type originEntry struct {
	// origin is the network origin the computer last named; "" for none (no repository, no remote, a local remote).
	origin string
	// answered: the computer said what the directory holds at least once; until then a catalog waits for the ask.
	answered bool
	// until: not asked again before this.
	until time.Time
	// asking is closed when the ask now out ends; nil when none is.
	asking chan struct{}
	used   time.Time
}

func (o *originBook) clock() time.Time {
	if o.Now != nil {
		return o.Now()
	}
	return time.Now()
}

// OriginsOf is each place's repository origin as known now ("" for none or not known). The computers of the places
// never answered for (or answered for a while ago) are asked via ask; it waits up to CatalogWait for the answers
// never had before. pending: some of those were still out at the end.
func (o *originBook) OriginsOf(ctx context.Context, places []sessionlist.Place, ask OriginAsker) (origins map[sessionlist.Place]string, pending bool) {
	now := o.clock()
	wait := cmp.Or(o.Wait, CatalogWait)
	var first []chan struct{}
	o.mu.Lock()
	if o.entries == nil {
		o.entries, o.slots, o.silent = map[sessionlist.Place]*originEntry{}, map[string]chan struct{}{}, map[string]time.Time{}
	}
	for _, p := range places {
		e := o.entries[p]
		if e == nil {
			e = &originEntry{}
			o.entries[p] = e
		}
		e.used = now
		if e.asking == nil && !now.Before(e.until) && !now.Before(o.silent[p.Machine]) {
			e.asking = make(chan struct{})
			slot := o.slots[p.Machine]
			if slot == nil {
				slot = make(chan struct{}, OriginAsks)
				o.slots[p.Machine] = slot
			}
			go o.ask(p, e, slot, ask)
		}
		if e.asking != nil && !e.answered {
			first = append(first, e.asking)
		}
	}
	o.pruneLocked(now)
	o.mu.Unlock()

	if len(first) > 0 {
		timer := time.NewTimer(wait)
		defer timer.Stop()
	waiting:
		for _, done := range first {
			select {
			case <-done:
			case <-timer.C:
				break waiting
			case <-ctx.Done():
				break waiting
			}
		}
	}
	origins = make(map[sessionlist.Place]string, len(places))
	o.mu.Lock()
	defer o.mu.Unlock()
	for _, p := range places {
		if e := o.entries[p]; e != nil {
			origins[p] = e.origin
			pending = pending || (e.asking != nil && !e.answered)
		}
	}
	return origins, pending
}

// pruneLocked drops the directories no catalog used lately once there are too many; one being asked stays.
func (o *originBook) pruneLocked(now time.Time) {
	if len(o.entries) <= OriginsKept {
		return
	}
	for p, e := range o.entries {
		if e.asking == nil && now.Sub(e.used) > OriginFresh {
			delete(o.entries, p)
		}
	}
}

// WaitForAsks waits until no origin ask started by the book is still out, or ctx is done. It supports the hub
// root's integration tests that drive the book through a fake node; production code waits on individual asks via
// OriginsOf.
func (o *originBook) WaitForAsks(ctx context.Context) bool {
	for {
		o.mu.Lock()
		var done []chan struct{}
		for _, e := range o.entries {
			if e.asking != nil {
				done = append(done, e.asking)
			}
		}
		o.mu.Unlock()
		if len(done) == 0 {
			return true
		}
		for _, ch := range done {
			select {
			case <-ch:
			case <-ctx.Done():
				return false
			}
		}
	}
}

// ask asks p's computer what repository the directory holds and records the answer. An ask that got no answer
// (offline, timed out) keeps what the computer said before and is tried again after OriginRetry.
func (o *originBook) ask(p sessionlist.Place, e *originEntry, slot chan struct{}, ask OriginAsker) {
	slot <- struct{}{}
	// The slot is given back once the answer is recorded: the next ask of this computer then sees what this one found.
	defer func() { <-slot }()
	o.mu.Lock()
	quiet := o.clock().Before(o.silent[p.Machine]) // an ask ahead of this one found the node does not answer these
	o.mu.Unlock()
	origin, answer := "", OriginUnanswered
	if !quiet && ask != nil {
		origin, answer = ask(context.Background(), p)
	}
	now := o.clock()
	o.mu.Lock()
	defer o.mu.Unlock()
	switch answer {
	case OriginSaid:
		e.origin, e.answered, e.until = origin, true, now.Add(OriginFresh)
	case OriginUnsupported:
		// Its other directories are not asked either: an older node answers this with a whole status each time.
		o.silent[p.Machine] = now.Add(OriginFresh)
		e.answered, e.until = true, now.Add(OriginFresh)
	default:
		e.until = now.Add(OriginRetry)
	}
	close(e.asking)
	e.asking = nil
}

// RepositoryOriginAsk is the hub's OriginAsker implementation: it resolves the machine and calls git.status.
// It lives in the root because it touches *Machine and the RPC transport; this helper documents the expected
// classification shared with the book.
func ClassifyRepositoryCall(err error, identity proto.RepositoryIdentity, versionOK bool, origin string) (string, int) {
	if err != nil {
		// The node's own refusal (the directory is gone, it cannot be read) is an answer: nothing is there to name.
		var refused *rpc.Error
		if errors.As(err, &refused) {
			return "", OriginSaid
		}
		return "", OriginUnanswered
	}
	if !versionOK || identity.Version != 1 {
		return "", OriginUnsupported
	}
	if strings.HasPrefix(origin, "file:") {
		return "", OriginSaid
	}
	return origin, OriginSaid
}
