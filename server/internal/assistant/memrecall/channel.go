package memrecall

import (
	"cmp"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/lazyre"
)

// Only the query parser accepts external channel names. The zero value
// uses automatic routing for callers that omit the channel.
type channel struct{ name string }

var (
	routeAuto     = channel{}
	routeWork     = channel{"work"}
	routePortrait = channel{"portrait"}
	routeLife     = channel{"life"}
	routePeople   = channel{"people"}
	routeAll      = channel{"all"}
)

func (c channel) personal() bool { return c == routePortrait || c == routeLife || c == routePeople }

type Query struct {
	domain   string
	layers   []string
	tag      string
	channel  channel
	personal bool
	inferred channel
}

func (q Query) WithFilters(domain string, layers []string) Query {
	q.domain, q.layers = domain, slices.Clone(layers)
	return q
}
func (q Query) Domain() string   { return q.domain }
func (q Query) Layers() []string { return slices.Clone(q.layers) }

func Automatic(tag string) Query { return Query{tag: tag} }

func ParseQuery(tag, requested string, personal, projectScoped bool) (Query, bool) {
	q := Query{tag: tag, personal: personal}
	switch requested {
	case "", "auto":
	case routeWork.name, routePortrait.name, routeLife.name, routePeople.name, routeAll.name:
		q.channel = channel{requested}
	default:
		return Query{}, false
	}
	if projectScoped && q.channel.personal() {
		return Query{}, false
	}
	return q, true
}

func (q Query) Tag() string { return q.tag }

// Resolve only explicit projects for personal and all-channel searches.
func (q Query) NeedsProject(project string) bool {
	return q.channel == routeAuto || q.channel == routeWork || NormalizeProject(project) != ""
}

func folded(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func intent(tag string) channel {
	switch tag {
	case "personal", "portrait", "profile", "persona", "user profile", "个人", "画像", "用户侧写", "用户画像", "我的画像", "我是谁", "兴趣", "价值观", "個人", "プロフィール", "ユーザー像": // i18n-ignore
		return routePortrait
	case "life", "personal life", "生活", "日常生活", "暮らし": // i18n-ignore
		return routeLife
	case "people", "人物", "人际关系", "人間関係": // i18n-ignore
		return routePeople
	}
	return routeAuto
}

func (q Query) terms() (terms, spaces []string) {
	for _, term := range UniqueQueryTerms(q.tag) {
		if strings.HasPrefix(term, "space:") {
			spaces = append(spaces, term)
		} else {
			terms = append(terms, term)
		}
	}
	return
}

func (q Query) route(slug, name string, terms []string) channel {
	if q.channel != routeAuto {
		return q.channel
	}
	if NormalizeProject(slug) != "" || strings.TrimSpace(name) != "" {
		return routeWork
	}
	if c := intent(strings.Join(terms, " ")); c != routeAuto {
		return c
	}
	if len(terms) > 1 {
		if c := intent(terms[0]); c != routeAuto {
			return c
		}
	}
	if q.personal {
		return routePortrait
	}
	return q.inferred
}

var spaceSelector = lazyre.New(`^space:[a-z0-9][a-z0-9-]{0,63}$`)

func (e RecallEntry) WithOrigin(space string) RecallEntry {
	e.origin = folded(space)
	return e
}

func matchesSpace(term, origin string, tags []string) bool {
	term = folded(term)
	return spaceSelector.MatchString(term) && (folded(origin) == strings.TrimPrefix(term, "space:") || slices.ContainsFunc(tags, func(tag string) bool { return folded(tag) == term }))
}

// InSpace supplies a default only for browsing the current space. An explicit
// search can cross tracks. A resolved project takes precedence over this hint.
func (q Query) InSpace(space string, known bool, entries []RecallEntry) Query {
	selector := "space:" + folded(space)
	if !known || !spaceSelector.MatchString(selector) || q.channel != routeAuto || q.personal {
		return q
	}
	terms, spaces := q.terms()
	if len(terms) != 0 || len(spaces) > 1 || len(spaces) == 1 && spaces[0] != selector {
		return q
	}
	var life, portrait, work int
	for _, e := range entries {
		if !matchesSpace(selector, e.origin, e.tags) {
			continue
		}
		switch {
		case slices.Contains(e.tags, "track:work"):
			work++
		case slices.Contains(e.tags, "track:life"):
			life++
		case slices.Contains(e.tags, "track:portrait"):
			portrait++
		}
	}
	if life+portrait > work {
		q.inferred = routePortrait
		if life >= portrait {
			q.inferred = routeLife
		}
	}
	return q
}

type channelHit struct {
	selected                        SelectedEntry
	hits, exact, subjects, priority int
}

func compareChannelHits(a, b channelHit) int {
	// The term count is constant per query, so all full matches sort before partial ones.
	return cmp.Or(cmp.Compare(b.hits, a.hits), cmp.Compare(b.exact, a.exact), cmp.Compare(b.subjects, a.subjects), cmp.Compare(b.priority, a.priority), cmp.Compare(b.selected.entry.rank, a.selected.entry.rank))
}

func (c channel) priority(e RecallEntry, portrait, life bool) int {
	if !c.personal() {
		return 0
	}
	person := folded(e.facet) == "people" || strings.HasPrefix(strings.TrimPrefix(folded(e.rawID), memoryExtensionIDPrefix), "person:")
	if c == routePortrait && portrait || c == routeLife && life || c == routePeople && person {
		return 2
	}
	if portrait || life || person {
		return 1
	}
	return 0
}

// Select keeps ordinary searches on the existing summary gate, including its
// lone-match exception. Personal channels share the full rendered byte budget.
func (q Query) Select(snr bool, entries []RecallEntry, slug, name string, ledger *TurnRecallLedger, session string, budget int, norm func(string) string) []SelectedEntry {
	if budget <= 0 || len(entries) == 0 {
		return nil
	}
	terms, spaces := q.terms()
	c := q.route(slug, name, terms)
	if c.personal() {
		if intent(strings.Join(terms, " ")) == c {
			terms = nil
		} else if len(terms) > 1 && intent(terms[0]) == c {
			terms = terms[1:]
		}
	}
	ranked := c.personal() || c == routeAll || len(spaces) > 0 && len(terms) == 0
	hasProject := NormalizeProject(slug) != "" || strings.TrimSpace(name) != ""
	var filtered []RecallEntry
	var candidates []channelHit
	for _, e := range entries {
		if slices.ContainsFunc(spaces, func(s string) bool { return !matchesSpace(s, e.origin, e.tags) }) {
			continue
		}
		layer := ClassifyLayer(e.rawID, e.facet)
		portrait := layer == LayerSummary || slices.Contains(e.tags, "track:portrait")
		life := slices.Contains(e.tags, "track:life")
		work := slices.Contains(e.tags, "track:work")
		if c == routeWork && (portrait || life && !work) {
			continue
		}
		if !ranked {
			filtered = append(filtered, e)
			continue
		}
		scoped, same := EntryProjectMatch(e.tags, slug, name)
		if c.personal() && (scoped || work) {
			continue
		}
		if !c.personal() && hasProject && scoped && !same {
			continue
		}
		hits, subjects, exact, _ := e.score(terms)
		if len(terms) > 0 && hits == 0 {
			continue
		}
		tier := ComputeMatchTier(hits, subjects, exact, len(terms), same)
		if len(spaces) > 0 && len(terms) == 0 {
			tier = MatchTierStrong
		}
		candidates = append(candidates, channelHit{selected: SelectedEntry{entry: e, layer: layer, matchTier: tier}, hits: hits, exact: exact, subjects: subjects, priority: c.priority(e, portrait, life)})
	}
	if !ranked {
		return SelectRecallOrRecent(snr, filtered, strings.Join(terms, " "), slug, name, ledger, session, budget, norm)
	}
	slices.SortStableFunc(candidates, compareChannelHits)
	return packChannel(candidates, ledger, session, budget, norm)
}

func packChannel(candidates []channelHit, ledger *TurnRecallLedger, session string, budget int, norm func(string) string) []SelectedEntry {
	if norm == nil {
		norm = defaultNormText
	}
	var out []SelectedEntry
	pickedIDs, pickedNorms := map[string]bool{}, map[string]bool{}
	ledger.selectAndCommitWithSubjects(session, func(delivered func(string, string, []string) bool, commit func(string, string)) {
		for _, hit := range candidates {
			e := hit.selected.entry
			if len(e.text) > budget || pickedIDs[e.id] {
				continue
			}
			n := norm(e.text)
			if pickedNorms[n] || delivered(e.id, n, recallEntrySubjects(e)) {
				continue
			}
			out = append(out, hit.selected)
			budget -= len(e.text)
			if e.id != "" {
				pickedIDs[e.id] = true
			}
			if n != "" {
				pickedNorms[n] = true
			}
			commit(e.id, n)
		}
	})
	return out
}
