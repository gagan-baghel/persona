package kb

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// ResolveEntityID resolves a user- or model-supplied entity identifier to a canonical ID for kb_get (#26414).
//
// In addition to exact IDs, it resolves:
//   - accidental "<kind>/" prefixes (e.g. "chats/lark-123" passed as id for kind="chats")
//   - projects by name, alias, display form, or multi-hop merged_into redirect
//   - topics by name, slug, or alias (via Store.findTopic)
//   - chats and people by source_id (e.g. connector-native IDs without "<source>-") or unique display name
//   - docs, meetings, events and recordings by unique title/name
//
// When resolution fails to find a live target, hint carries an actionable explanation when available (merged_into
// target, trashed project entry, ambiguous matches, or up to three close candidates); otherwise hint is empty so
// callers keep the bare ErrNotFound message. For KindDoc, allowDoc gates candidate visibility (e.g. outward readers
// never see sensitive docs).
func (e *Engine) ResolveEntityID(kind, id string, allowDoc func(id string) bool) (resolved string, hint string) {
	raw := strings.TrimSpace(id)
	if raw == "" {
		return id, ""
	}
	candidate := raw
	if rest, ok := strings.CutPrefix(raw, kind+"/"); ok && strings.TrimSpace(rest) != "" {
		candidate = strings.TrimSpace(rest)
	}

	switch kind {
	case KindProject:
		return e.resolveProjectID(raw, candidate)
	case KindTopic:
		return e.resolveTopicID(raw, candidate)
	case KindChat:
		return e.resolveChatID(raw, candidate)
	case KindPerson:
		return e.resolvePersonID(raw, candidate)
	case KindDoc, KindMeeting, KindEvent:
		return e.resolveItemID(kind, raw, candidate, allowDoc)
	case KindRecording:
		return e.resolveRecordingID(raw, candidate)
	default:
		return raw, ""
	}
}

func (e *Engine) resolveProjectID(raw, candidate string) (string, string) {
	if p, ok := e.Store.Project(raw); ok && p.Live() {
		return p.Slug, ""
	}
	if candidate != raw {
		if p, ok := e.Store.Project(candidate); ok && p.Live() {
			return p.Slug, ""
		}
	}
	lookup := e.ProjectLookup()
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if p := lookup.Find(q); p != nil {
			return p.Slug, ""
		}
	}
	// Follow multi-hop merged_into chains or report a merged_into target that is missing/trashed.
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if target, hint := e.resolveMergedProject(lookup, q); target != "" || hint != "" {
			if target != "" {
				return target, ""
			}
			return raw, hint
		}
	}
	// Check soft-deleted projects in .trash/.
	if hint := e.trashedProjectHint(raw, candidate); hint != "" {
		return raw, hint
	}
	// Fuzzy candidate suggestions among live projects.
	qNorm := normName(candidate)
	if len([]rune(qNorm)) < 2 {
		return raw, ""
	}
	var cands []string
	for _, lp := range lookup.projects {
		p := lp.p
		if !p.Live() {
			continue
		}
		if matchCandidate(qNorm, p.Slug, p.Name, p.Aliases...) {
			cands = append(cands, formatEntityCandidate(p.Slug, p.Name))
		}
	}
	return raw, suggestHint(cands)
}

func (e *Engine) resolveMergedProject(lookup *ProjectLookup, query string) (target, hint string) {
	n := normName(query)
	slug := Slug(query)
	var start *Project
	if p, ok := lookup.Project(query); ok && !p.Live() {
		start = p
	} else {
		for _, lp := range lookup.projects {
			if lp.p.Live() {
				continue
			}
			if lp.p.Slug == slug || (n != "" && (lp.name == n || containsString(lp.aliases, n))) {
				start = preferProject(start, lp.p)
			}
		}
	}
	if start == nil || start.MergedInto == "" {
		return "", ""
	}
	seen := map[string]bool{start.Slug: true}
	cur := start.MergedInto
	for range 8 {
		if seen[cur] {
			break
		}
		seen[cur] = true
		next, ok := lookup.Project(cur)
		if !ok {
			if th := e.trashedProjectHint(cur, cur); th != "" {
				return "", fmt.Sprintf("merged_into %s (%s)", cur, th)
			}
			return "", fmt.Sprintf("merged_into %s (not found)", cur)
		}
		if next.Live() {
			return next.Slug, ""
		}
		if next.MergedInto == "" {
			return "", fmt.Sprintf("merged_into %s", cur)
		}
		cur = next.MergedInto
	}
	return "", fmt.Sprintf("merged_into %s", start.MergedInto)
}

func (e *Engine) trashedProjectHint(raw, candidate string) string {
	queries := uniqueNonEmpty(raw, candidate)
	entries := e.Trash()
	if len(entries) == 0 {
		return ""
	}
	byTrash := e.Store.trashedProjects()
	for _, entry := range entries {
		for _, q := range queries {
			qn, qs := normName(q), Slug(q)
			if entry.Slug == q || entry.Slug == qs || (qn != "" && normName(entry.Name) == qn) {
				return fmt.Sprintf("trashed project (trash id %s, deleted %s)", entry.ID, entry.DeletedAt.Format("2006-01-02"))
			}
			for _, p := range byTrash[entry.ID] {
				if p.Slug == q || p.Slug == qs || (qn != "" && (normName(p.Name) == qn || hasAlias(p, qn))) {
					return fmt.Sprintf("trashed project (trash id %s, deleted %s)", entry.ID, entry.DeletedAt.Format("2006-01-02"))
				}
			}
		}
	}
	return ""
}

func (e *Engine) resolveTopicID(raw, candidate string) (string, string) {
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if fileExists(e.Store.path(KindTopic, q, "meta.json")) {
			return q, ""
		}
	}
	topics := e.Store.Topics()
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if t := e.Store.findTopic(q, topics); t != nil {
			return t.Slug, ""
		}
	}
	qNorm := normName(candidate)
	if len([]rune(qNorm)) < 2 {
		return raw, ""
	}
	var cands []string
	for _, t := range topics {
		if matchCandidate(qNorm, t.Slug, t.Name, t.Aliases...) {
			cands = append(cands, formatEntityCandidate(t.Slug, t.Name))
		}
	}
	return raw, suggestHint(cands)
}

func (e *Engine) resolveChatID(raw, candidate string) (string, string) {
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if fileExists(e.Store.path(KindChat, q, "meta.json")) {
			return q, ""
		}
	}
	chats := e.Store.Chats()
	var bySource, byName []*Chat
	qSafe := SafeID(candidate)
	qNorm := normName(candidate)
	for _, c := range chats {
		if c.SourceID != "" && (c.SourceID == candidate || strings.EqualFold(c.SourceID, candidate) || SafeID(c.SourceID) == qSafe) {
			bySource = append(bySource, c)
			continue
		}
		if qNorm != "" && normName(c.Name) == qNorm {
			byName = append(byName, c)
		}
	}
	if len(bySource) == 1 {
		return bySource[0].ID, ""
	}
	if len(bySource) > 1 {
		return raw, ambiguousHint("source_id", chatCandidates(bySource))
	}
	if len(byName) == 1 {
		return byName[0].ID, ""
	}
	if len(byName) > 1 {
		return raw, ambiguousHint("name", chatCandidates(byName))
	}
	if len([]rune(qNorm)) < 2 {
		return raw, ""
	}
	var cands []string
	for _, c := range chats {
		if matchCandidate(qNorm, c.ID, c.Name, c.SourceID) {
			cands = append(cands, formatEntityCandidate(c.ID, c.Name))
		}
	}
	return raw, suggestHint(cands)
}

func (e *Engine) resolvePersonID(raw, candidate string) (string, string) {
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if fileExists(e.Store.path(KindPerson, q, "meta.json")) {
			return q, ""
		}
	}
	people := e.Store.People()
	var bySource, bySourceActive, byName []*Person
	qSafe := SafeID(candidate)
	qNorm := normName(candidate)
	for _, p := range people {
		if p.SourceID != "" && (p.SourceID == candidate || strings.EqualFold(p.SourceID, candidate) || SafeID(p.SourceID) == qSafe) {
			bySource = append(bySource, p)
			if p.Status != "ignored" {
				bySourceActive = append(bySourceActive, p)
			}
			continue
		}
		if p.Status != "ignored" && qNorm != "" && normName(p.Name) == qNorm {
			byName = append(byName, p)
		}
	}
	if len(bySourceActive) > 0 {
		bySource = bySourceActive
	}
	if len(bySource) == 1 {
		return bySource[0].ID, ""
	}
	if len(bySource) > 1 {
		return raw, ambiguousHint("source_id", personCandidates(bySource))
	}
	if len(byName) == 1 {
		return byName[0].ID, ""
	}
	if len(byName) > 1 {
		return raw, ambiguousHint("name", personCandidates(byName))
	}
	if len([]rune(qNorm)) < 2 {
		return raw, ""
	}
	var cands []string
	for _, p := range people {
		if p.Status == "ignored" {
			continue
		}
		if matchCandidate(qNorm, p.ID, p.Name, p.SourceID) {
			cands = append(cands, formatEntityCandidate(p.ID, p.Name))
		}
	}
	return raw, suggestHint(cands)
}

func (e *Engine) resolveItemID(kind, raw, candidate string, allowDoc func(id string) bool) (string, string) {
	for _, q := range uniqueNonEmpty(raw, candidate) {
		if fileExists(filepath.Join(e.Store.Dir, kind, SafeID(q)+".json")) {
			return q, ""
		}
	}
	items := e.Store.Items(kind)
	var fold meetingFold
	if kind == KindMeeting { // a folded meeting's other entries are its recording's, not another meeting (#28748)
		fold = e.meetingFold(items)
	}
	qNorm := normName(candidate)
	var byTitle []*Item
	var cands []string
	for _, it := range items {
		if strings.TrimSpace(it.Title) == "" || fold.folds(it.ID) {
			continue
		}
		if kind == KindDoc && allowDoc != nil && !allowDoc(it.ID) {
			continue
		}
		if qNorm != "" && normName(it.Title) == qNorm {
			byTitle = append(byTitle, it)
		} else if len([]rune(qNorm)) >= 2 && matchCandidate(qNorm, it.ID, it.Title) {
			cands = append(cands, formatEntityCandidate(it.ID, it.Title))
		}
	}
	if len(byTitle) == 1 {
		return byTitle[0].ID, ""
	}
	if len(byTitle) > 1 {
		out := make([]string, 0, len(byTitle))
		for _, it := range byTitle {
			out = append(out, formatEntityCandidate(it.ID, it.Title))
		}
		return raw, ambiguousHint("title", out)
	}
	return raw, suggestHint(cands)
}

func (e *Engine) resolveRecordingID(raw, candidate string) (string, string) {
	for _, q := range uniqueNonEmpty(raw, candidate) {
		normID, _ := RecordingID(q)
		if _, ok := e.Store.Recording(normID); ok {
			return normID, ""
		}
	}
	recs := e.Store.Recordings()
	qNorm := normName(candidate)
	var byName []*Recording
	var cands []string
	for _, r := range recs {
		name := r.Name
		if name == "" {
			name = r.Title
		}
		if qNorm != "" && (normName(r.Name) == qNorm || normName(r.Title) == qNorm) {
			byName = append(byName, r)
		} else if len([]rune(qNorm)) >= 2 && matchCandidate(qNorm, string(r.ID), name, r.Title) {
			cands = append(cands, formatEntityCandidate(string(r.ID), name))
		}
	}
	if len(byName) == 1 {
		return string(byName[0].ID), ""
	}
	if len(byName) > 1 {
		out := make([]string, 0, len(byName))
		for _, r := range byName {
			out = append(out, formatEntityCandidate(string(r.ID), r.Name))
		}
		return raw, ambiguousHint("name", out)
	}
	return raw, suggestHint(cands)
}

func fileExists(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && !fi.IsDir()
}

func uniqueNonEmpty(vals ...string) []string {
	var out []string
	for _, v := range vals {
		if v == "" || containsString(out, v) {
			continue
		}
		out = append(out, v)
	}
	return out
}

func containsString(list []string, target string) bool {
	for _, s := range list {
		if s == target {
			return true
		}
	}
	return false
}

func matchCandidate(qNorm, id, name string, extra ...string) bool {
	if qNorm == "" {
		return false
	}
	check := func(s string) bool {
		n := normName(s)
		if len([]rune(n)) < 2 {
			return false
		}
		return strings.Contains(n, qNorm) || strings.Contains(qNorm, n)
	}
	if check(id) || check(name) {
		return true
	}
	for _, x := range extra {
		if check(x) {
			return true
		}
	}
	return false
}

func formatEntityCandidate(id, name string) string {
	if name == "" || name == id {
		return id
	}
	return fmt.Sprintf("%s (%s)", id, name)
}

func chatCandidates(chats []*Chat) []string {
	out := make([]string, 0, len(chats))
	for _, c := range chats {
		out = append(out, formatEntityCandidate(c.ID, c.Name))
	}
	return out
}

func personCandidates(people []*Person) []string {
	out := make([]string, 0, len(people))
	for _, p := range people {
		out = append(out, formatEntityCandidate(p.ID, p.Name))
	}
	return out
}

func suggestHint(cands []string) string {
	if len(cands) == 0 {
		return ""
	}
	sort.Strings(cands)
	if len(cands) > 3 {
		cands = cands[:3]
	}
	return "did you mean: " + strings.Join(cands, ", ")
}

func ambiguousHint(field string, cands []string) string {
	sort.Strings(cands)
	if len(cands) > 3 {
		cands = cands[:3]
	}
	return fmt.Sprintf("ambiguous %s; matches: %s", field, strings.Join(cands, ", "))
}
