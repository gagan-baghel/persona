package taskapp

import (
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/repository"
)

// MatchTask is the task snapshot indexed for deterministic Inbox URL / issue / PR matching.
type MatchTask struct {
	id        string
	prURL     string
	prs       []string
	title     string
	notes     string
	matchRepo func(repo string) bool
}

// NewMatchTask captures an open task snapshot for InboxTaskIndex.
func NewMatchTask(id, prURL string, prs []string, title, notes string, matchRepo func(repo string) bool) MatchTask {
	return MatchTask{id: id, prURL: prURL, prs: prs, title: title, notes: notes, matchRepo: matchRepo}
}

// MatchItem is the Inbox item snapshot matched against InboxTaskIndex.
type MatchItem struct {
	link, thread string
	prs          []string
	repo         string
	own          uint64
	refs         []string
}

// NewMatchItem extracts the references InboxTaskIndex.Match needs from an Inbox item.
func NewMatchItem(text, repo string, own uint64, rawURL string) MatchItem {
	item := MatchItem{repo: repo, own: own}
	if rawURL != "" {
		ref, kind := InboxLinkRef(rawURL)
		item.link = ref
		if kind == "pull_request" {
			item.prs = []string{ref}
		}
	}
	if repo != "" && own != 0 {
		item.thread = GitHubRef(repo, own)
	}
	if len(item.prs) == 0 {
		item.refs = InboxRefs(text, false)
	}
	return item
}

// InboxTaskIndex finds the open tasks an Inbox item's canonical repository refs name.
type InboxTaskIndex struct {
	bound      map[string][]string        // canonical ref -> open tasks with an authoritative delivery link
	stagePRs   map[string][]string        // PR ref -> open tasks with a persisted stage PR
	byRef      map[string][]string        // issue ref -> open tasks naming it in legacy title/notes
	bare       map[uint64][]MatchTask     // #N -> open tasks naming it bare
	references map[string]map[string]bool // task ID -> refs excluded from routing to it
}

// NewInboxTaskIndex constructs an empty task reference index.
func NewInboxTaskIndex() *InboxTaskIndex {
	return &InboxTaskIndex{
		bound:      map[string][]string{},
		stagePRs:   map[string][]string{},
		byRef:      map[string][]string{},
		bare:       map[uint64][]MatchTask{},
		references: map[string]map[string]bool{},
	}
}

// AddReferences records non-delivery repository links excluded from automatic routing to task id.
func (x *InboxTaskIndex) AddReferences(id string, rows []repository.TaskRepository) {
	for _, row := range rows {
		for _, link := range row.Links {
			if role, _ := repository.NormalizeLinkRole(link.Role); role != repository.LinkRoleDelivery {
				if ref, _ := InboxLinkRef(link.CanonicalURL); ref != "" {
					if x.references[id] == nil {
						x.references[id] = map[string]bool{}
					}
					x.references[id][ref] = true
				}
			}
		}
	}
}

// Add indexes an open task's authoritative delivery bindings and stage PRs, and without a binding its legacy PR/issue
// references.
func (x *InboxTaskIndex) Add(t MatchTask, rows []repository.TaskRepository) {
	x.AddReferences(t.id, rows)
	hasBinding := false
	for _, row := range rows {
		for _, link := range row.Links {
			if role, _ := repository.NormalizeLinkRole(link.Role); role != repository.LinkRoleDelivery || link.Kind != "pull_request" && link.Kind != "issue" {
				continue
			}
			if ref, _ := InboxLinkRef(link.CanonicalURL); ref != "" {
				hasBinding = true
				if !x.references[t.id][ref] && !slices.Contains(x.bound[ref], t.id) {
					x.bound[ref] = append(x.bound[ref], t.id)
				}
			}
		}
	}
	for _, raw := range append([]string{t.prURL}, t.prs...) { // a stage PR is the task's whatever else it is bound to
		if ref, kind := InboxLinkRef(raw); kind == "pull_request" && !x.references[t.id][ref] && !slices.Contains(x.stagePRs[ref], t.id) {
			x.stagePRs[ref] = append(x.stagePRs[ref], t.id)
		}
	}
	if hasBinding {
		return
	}
	for _, ref := range InboxRefs(t.title+"\n"+t.notes, true) {
		if !x.references[t.id][ref] && !slices.Contains(x.byRef[ref], t.id) {
			x.byRef[ref] = append(x.byRef[ref], t.id)
		}
	}
	for _, n := range InboxBareRefs(t.title + "\n" + t.notes) {
		x.bare[n] = append(x.bare[n], t)
	}
}

// ItemIsReference reports whether link or thread is explicitly marked as a non-delivery reference on task id.
func (x *InboxTaskIndex) ItemIsReference(id, link, thread string) bool {
	refs := x.references[id]
	return refs[link] || refs[thread]
}

// IsBound reports whether ref has an authoritative delivery binding to task id.
func (x *InboxTaskIndex) IsBound(ref, id string) bool {
	return slices.Contains(x.bound[ref], id)
}

// IsStagePR reports whether ref is recorded as a stage PR on task id.
func (x *InboxTaskIndex) IsStagePR(ref, id string) bool {
	return slices.Contains(x.stagePRs[ref], id)
}

// HasPRTarget reports whether any open task claims PR ref via delivery binding or stage PR.
func (x *InboxTaskIndex) HasPRTarget(ref string) bool {
	return len(x.bound[ref]) > 0 || len(x.stagePRs[ref]) > 0
}

func (x *InboxTaskIndex) legacyTasksOf(ref, repo string, n uint64) []string {
	ids := slices.Concat(x.stagePRs[ref], x.byRef[ref])
	if repo != "" && n != 0 {
		for _, t := range x.bare[n] {
			if !x.references[t.id][ref] && !slices.Contains(ids, t.id) && t.matchRepo != nil && t.matchRepo(repo) {
				ids = append(ids, t.id)
			}
		}
	}
	return ids
}

// Match finds the unique open task named by item's refs. Saved delivery links take precedence over legacy fields.
// When an issue has no direct match, its repository's closing PRs can link it too.
func (x *InboxTaskIndex) Match(item MatchItem, closes map[string][]uint64) string {
	bound, legacy := map[string]bool{}, map[string]bool{}
	note := func(ref, repo string, n uint64, deliveryOnly bool) {
		for _, id := range x.bound[ref] {
			if !x.ItemIsReference(id, item.link, item.thread) {
				bound[id] = true
			}
		}
		stage := x.stagePRs[ref]
		if !deliveryOnly {
			stage = x.legacyTasksOf(ref, repo, n)
		}
		for _, id := range stage {
			if !x.ItemIsReference(id, item.link, item.thread) {
				legacy[id] = true
			}
		}
	}
	if len(item.prs) > 0 { // a task delivering any of them
		for _, pr := range item.prs {
			note(pr, "", 0, true)
		}
	} else {
		for _, ref := range item.refs {
			note(ref, "", 0, false)
		}
		if item.thread != "" {
			note(item.thread, item.repo, item.own, false)
			if len(bound) == 0 && len(legacy) == 0 {
				for _, closePR := range closes[item.thread] {
					note(GitHubRef(item.repo, closePR), "", 0, true)
				}
			}
		}
	}
	found := bound
	if len(found) == 0 {
		found = legacy
	}
	if len(found) != 1 {
		return ""
	}
	for id := range found {
		return id
	}
	return ""
}

// BoundToRepo reports whether any delivery link on rows belongs to github.com/<repo>.
func BoundToRepo(rows []repository.TaskRepository, repo string) bool {
	return slices.ContainsFunc(rows, func(row repository.TaskRepository) bool {
		return slices.ContainsFunc(row.Links, func(link repository.TaskLink) bool {
			ref, _ := InboxLinkRef(link.CanonicalURL)
			role, _ := repository.NormalizeLinkRole(link.Role)
			return role == repository.LinkRoleDelivery && strings.HasPrefix(ref, "github.com/"+repo+"#")
		})
	})
}

// OutsideTaskScope reports whether an automatically linked Inbox item falls outside taskID's routing scope
// (either marked as a reference on taskID or belonging to a different repository/PR than taskID delivers). prs is what
// the item is about (InboxItemPRs): it fits the task delivering any of them.
func (x *InboxTaskIndex) OutsideTaskScope(taskID, rawURL string, prs []string, repo string, itemNum uint64, taskDone, taskInRepo bool, rows []repository.TaskRepository) bool {
	link, thread := InboxItemRefs(rawURL, repo, itemNum)
	if x.ItemIsReference(taskID, link, thread) {
		return true
	}
	if taskDone {
		return false
	}
	if len(prs) > 0 {
		return !slices.ContainsFunc(prs, func(pr string) bool {
			ref, _ := InboxLinkRef(pr)
			return x.IsBound(ref, taskID) || x.IsStagePR(ref, taskID)
		})
	}
	return repo != "" && !x.IsBound(link, taskID) && !taskInRepo && !BoundToRepo(rows, repo)
}

// MatchWithAcceptedPR matches an Inbox item against open tasks first, falling back to the newest accepted PR task
// when no open task claims that PR reference.
func (x *InboxTaskIndex) MatchWithAcceptedPR(
	entry *InboxTaskLinkEntry,
	closes map[string][]uint64,
	openPR string,
	acceptedPRTaskID func(pr string) string,
) string {
	if id := x.Match(entry.MatchItem(), closes); id != "" {
		return id
	}
	if openPR != "" && acceptedPRTaskID != nil {
		repo, n := entry.Scope()
		if n != 0 && !x.HasPRTarget(GitHubRef(repo, n)) {
			return acceptedPRTaskID(openPR)
		}
	}
	return ""
}

// IndexLinkTasks indexes open tasks for direct matching and completed accepted tasks for PR feedback matching,
// returning lookup maps by task ID and normalized accepted PR URL.
func (x *InboxTaskIndex) IndexLinkTasks(
	count int,
	at func(i int) (id string, doneAt *time.Time, prs []string, match MatchTask),
	repos map[string][]repository.TaskRepository,
	normalizePR func(string) string,
) (acceptedPRTaskID map[string]string) {
	acceptedPRTaskID = map[string]string{}
	acceptedAt := map[string]time.Time{}
	for i := range count {
		id, doneAt, prs, match := at(i)
		rows := repos[id]
		if doneAt != nil {
			x.AddReferences(id, rows)
			for _, u := range x.AcceptedPRRefs(id, prs, normalizePR) {
				if prev, ok := acceptedAt[u]; !ok || doneAt.After(prev) {
					acceptedPRTaskID[u], acceptedAt[u] = id, *doneAt
				}
			}
			continue
		}
		x.Add(match, rows)
	}
	return acceptedPRTaskID
}

// AcceptedPRRefs extracts normalized PR URLs from a completed task that are not reference-only links.
func (x *InboxTaskIndex) AcceptedPRRefs(taskID string, rawPRs []string, normalize func(string) string) []string {
	var out []string
	for _, raw := range rawPRs {
		ref, _ := InboxLinkRef(raw)
		if u := normalize(raw); u != "" && !x.ItemIsReference(taskID, ref, "") {
			out = append(out, u)
		}
	}
	return out
}
