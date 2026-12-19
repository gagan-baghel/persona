package projection

import (
	"cmp"
	"slices"
	"strconv"
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type blockerRef struct {
	key          string
	kind         assistantwire.TodoSharedBlockerKind
	label        string
	url          string
	targetTodoID wireids.TodoID
	targetStatus assistantwire.TodoBlockerTargetStatus
}

// SharedBlockers groups open tasks by a prerequisite to-do, PR, issue or external wait target.
// Only groups with Count >= 2 are emitted, ordered deterministically by Count descending then Key ascending.
// Closed (Done / Cancelled) and Someday tasks are excluded.
func SharedBlockers(list []Facts, views []assistantwire.TodoSummary) []assistantwire.TodoSharedBlocker {
	if len(list) == 0 || len(views) == 0 {
		return nil
	}
	type group struct {
		ref   blockerRef
		todos map[wireids.TodoID]bool
	}
	groups := map[string]*group{}
	for i := range list {
		f := &list[i]
		if f.ID == "" || i >= len(views) || !isOpen(views[i]) {
			continue
		}
		refs := extractTaskBlockers(f, views[i])
		for _, ref := range refs {
			g := groups[ref.key]
			if g == nil {
				g = &group{ref: ref, todos: map[wireids.TodoID]bool{}}
				groups[ref.key] = g
			} else if ref.label != "" && (g.ref.label == "" || ref.label < g.ref.label) {
				// Pick lexicographically smallest display label across matching tasks so output is order-independent.
				g.ref.label = ref.label
			}
			g.todos[wireids.TodoID(f.ID)] = true
		}
	}
	var out []assistantwire.TodoSharedBlocker
	for _, g := range groups {
		if len(g.todos) < 2 {
			continue
		}
		ids := make([]wireids.TodoID, 0, len(g.todos))
		for id := range g.todos {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		out = append(out, assistantwire.TodoSharedBlocker{
			Key:          g.ref.key,
			Kind:         g.ref.kind,
			Label:        g.ref.label,
			URL:          g.ref.url,
			TodoIds:      ids,
			Count:        len(ids),
			TargetTodoID: g.ref.targetTodoID,
			TargetStatus: g.ref.targetStatus,
		})
	}
	if len(out) == 0 {
		return nil
	}
	slices.SortFunc(out, func(a, b assistantwire.TodoSharedBlocker) int {
		return cmp.Or(cmp.Compare(b.Count, a.Count), strings.Compare(a.Key, b.Key))
	})
	return out
}

func extractTaskBlockers(f *Facts, v assistantwire.TodoSummary) []blockerRef {
	var refs []blockerRef
	add := func(ref blockerRef, ok bool) {
		if ok {
			refs = append(refs, ref)
		}
	}

	if sv := f.Supervision; sv != nil && sv.State == reviewParked && sv.Parked != nil {
		if target := sv.Parked.TargetTodo; target != nil {
			refs = append(refs, todoBlockerRef(target.ID, target.Title, target.Status))
		} else if ev := sv.Parked.Evidence; ev != nil {
			if strings.TrimSpace(ev.URL) != "" {
				add(normalizeBlockerURL(ev.URL))
			} else {
				add(normalizeExternalBlocker(ev.Target))
			}
		}
	}
	for _, b := range f.ActiveBlockers {
		if b.TargetTitle != "" {
			id := wireids.TodoID(strings.TrimSpace(b.TargetRef))
			refs = append(refs, todoBlockerRef(id, b.TargetTitle, b.TargetStatus))
		} else {
			add(normalizeExternalBlocker(b.TargetRef))
		}
	}

	if v.Phase != assistantwire.TodoPhaseReady && v.Phase != assistantwire.TodoPhaseWorking {
		if f.PRURL != "" && (f.PRStatus == nil || f.PRStatus.State == "" || f.PRStatus.State == prOpen) {
			add(normalizeBlockerURL(f.PRURL))
		}
		if f.PRStatus != nil && f.PRStatus.URL != "" && f.PRStatus.State == prOpen {
			add(normalizeBlockerURL(f.PRStatus.URL))
		}
		for _, pr := range f.OtherPRs {
			if pr.URL != "" && pr.State == prOpen {
				add(normalizeBlockerURL(pr.URL))
			}
		}
	}
	return refs
}

func todoBlockerRef(id wireids.TodoID, title string, status assistantwire.TodoBlockerTargetStatus) blockerRef {
	ref := blockerRef{
		key:          string(assistantwire.TodoSharedBlockerKindTodo) + ":" + id.String(),
		kind:         assistantwire.TodoSharedBlockerKindTodo,
		label:        title,
		targetStatus: status,
	}
	if status != "" {
		ref.targetTodoID = id
	}
	return ref
}

// ExternalBlockerDisplay returns the same label and URL for an individual wait as for a shared blocker.
func ExternalBlockerDisplay(raw string) (label, url string) {
	ref, _ := normalizeExternalBlocker(raw)
	return ref.label, ref.url
}

func normalizeExternalBlocker(raw string) (blockerRef, bool) {
	if ref, ok := normalizeBlockerURL(raw); ok {
		return ref, true
	}
	return normalizeBlockerTarget(raw)
}

func normalizeBlockerURL(raw string) (blockerRef, bool) {
	raw = strings.TrimSpace(raw)
	if raw == "" || strings.ContainsAny(raw, " \t\r\n") {
		return blockerRef{}, false
	}
	if i := strings.IndexAny(raw, "#?"); i >= 0 {
		raw = raw[:i]
	}
	sep := strings.Index(raw, "://")
	if sep <= 0 {
		return blockerRef{}, false
	}
	scheme := strings.ToLower(raw[:sep])
	if scheme != "http" && scheme != "https" {
		return blockerRef{}, false
	}
	rest := raw[sep+3:]
	host := rest
	path := ""
	if slash := strings.IndexByte(rest, '/'); slash >= 0 {
		host = rest[:slash]
		path = rest[slash:]
	}
	host = strings.ToLower(host)
	if host == "" || strings.Contains(host, "@") {
		return blockerRef{}, false
	}
	trimmedPath := strings.TrimRight(path, "/")
	segs := splitNonEmpty(trimmedPath)

	// GitHub / Gitea style PR or Issue: /<owner>/<repo>/(pull|issues)/<num>
	if len(segs) >= 4 && isPositiveInt(segs[3]) {
		owner := strings.ToLower(segs[0])
		repo := strings.ToLower(segs[1])
		num := segs[3]
		switch strings.ToLower(segs[2]) {
		case "pull":
			canonical := scheme + "://" + host + "/" + owner + "/" + repo + "/pull/" + num
			return blockerRef{
				key:   string(assistantwire.TodoSharedBlockerKindPullRequest) + ":" + canonical,
				kind:  assistantwire.TodoSharedBlockerKindPullRequest,
				label: owner + "/" + repo + "#" + num,
				url:   canonical,
			}, true
		case "issues":
			canonical := scheme + "://" + host + "/" + owner + "/" + repo + "/issues/" + num
			return blockerRef{
				key:   string(assistantwire.TodoSharedBlockerKindIssue) + ":" + canonical,
				kind:  assistantwire.TodoSharedBlockerKindIssue,
				label: owner + "/" + repo + "#" + num,
				url:   canonical,
			}, true
		}
	}

	// GitLab style MR or Issue: /<group...>/<repo>/-/(merge_requests|issues)/<num>
	for i := 2; i+2 < len(segs); i++ {
		if segs[i] != "-" || !isPositiveInt(segs[i+2]) {
			continue
		}
		repoPath := strings.ToLower(strings.Join(segs[:i], "/"))
		num := segs[i+2]
		switch strings.ToLower(segs[i+1]) {
		case "merge_requests":
			canonical := scheme + "://" + host + "/" + repoPath + "/-/merge_requests/" + num
			return blockerRef{
				key:   string(assistantwire.TodoSharedBlockerKindPullRequest) + ":" + canonical,
				kind:  assistantwire.TodoSharedBlockerKindPullRequest,
				label: repoPath + "!" + num,
				url:   canonical,
			}, true
		case "issues":
			canonical := scheme + "://" + host + "/" + repoPath + "/-/issues/" + num
			return blockerRef{
				key:   string(assistantwire.TodoSharedBlockerKindIssue) + ":" + canonical,
				kind:  assistantwire.TodoSharedBlockerKindIssue,
				label: repoPath + "#" + num,
				url:   canonical,
			}, true
		}
	}

	canonical := scheme + "://" + host + trimmedPath
	label := host + trimmedPath
	return blockerRef{
		key:   "url:" + canonical,
		kind:  assistantwire.TodoSharedBlockerKindExternalTarget,
		label: label,
		url:   canonical,
	}, true
}

func normalizeBlockerTarget(raw string) (blockerRef, bool) {
	collapsed := strings.Join(strings.Fields(raw), " ")
	if collapsed == "" {
		return blockerRef{}, false
	}
	norm := strings.ToLower(collapsed)
	return blockerRef{
		key:   "target:" + norm,
		kind:  assistantwire.TodoSharedBlockerKindExternalTarget,
		label: collapsed,
	}, true
}

func splitNonEmpty(path string) []string {
	trimmed := strings.Trim(path, "/")
	if trimmed == "" {
		return nil
	}
	return strings.Split(trimmed, "/")
}

func isPositiveInt(s string) bool {
	if s == "" {
		return false
	}
	n, err := strconv.Atoi(s)
	return err == nil && n > 0
}
