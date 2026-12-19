package kb

import (
	"path/filepath"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/kb/kblexicon"
)

const uncategorizedTopicKey = "\x00uncategorized"

func (e *Engine) lexicon() *kblexicon.Lexicon {
	if e == nil {
		return kblexicon.Builtin()
	}
	e.lexiconOnce.Do(func() {
		dir := e.LexiconDir
		if dir == "" && e.Store != nil && !e.Store.ReadOnly() {
			dir = e.Store.Dir
		}
		path := ""
		if dir != "" {
			path = filepath.Join(dir, ".lexicon.json")
		}
		e.lexiconLoader = kblexicon.NewLoader(path, e.Logf)
	})
	return e.lexiconLoader.Get()
}

// Lexicon returns the current alias and domain snapshot.
func (e *Engine) Lexicon() *kblexicon.Lexicon { return e.lexicon() }

// ReloadLexicon forces a lexicon stat/read. It is useful after an external edit and in tests.
func (e *Engine) ReloadLexicon() *kblexicon.Lexicon {
	_ = e.lexicon()
	return e.lexiconLoader.Reload()
}

// EntityCandidates looks up a name or alias in the joint project/topic/person index. The requested kind is ranked
// first; other kinds remain available so kb_get can point at a differently typed entity.
func (e *Engine) EntityCandidates(query, preferredKind string, limit int) []kblexicon.Candidate {
	if e == nil || e.Store == nil {
		return nil
	}
	query = strings.TrimSpace(query)
	if rest, ok := strings.CutPrefix(query, preferredKind+"/"); ok {
		query = strings.TrimSpace(rest)
	}
	var entities []kblexicon.Entity
	for _, p := range e.Store.Projects() {
		if p == nil || !p.Live() || p.Status == "ignored" {
			continue
		}
		entities = append(entities, kblexicon.NewEntity(
			KindProject, p.Slug, p.Name, p.Slug, p.Aliases,
		))
	}
	for _, t := range e.Store.Topics() {
		if t == nil {
			continue
		}
		entities = append(entities, kblexicon.NewEntity(
			KindTopic, t.Slug, t.Name, t.Slug, t.Aliases,
		))
	}
	for _, p := range e.Store.People() {
		if p == nil || p.Status == "ignored" {
			continue
		}
		entities = append(entities, kblexicon.NewEntity(KindPerson, p.ID, p.Name, "", nil))
	}
	index := kblexicon.NewIndex(e.lexicon(), entities)
	candidates := index.Lookup(query)
	slices.SortStableFunc(candidates, func(a, b kblexicon.Candidate) int {
		aPreferred, bPreferred := a.Kind() == preferredKind, b.Kind() == preferredKind
		if aPreferred != bPreferred {
			if aPreferred {
				return -1
			}
			return 1
		}
		return 0
	})
	if limit <= 0 {
		limit = 3
	}
	return candidates[:min(limit, len(candidates))]
}

// topicDomainGroup is one read-time domain (or top-level ancestor when no domains are configured). Its fields are
// private so grouping adds no exported-field record to the legacy kb package.
type topicDomainGroup struct {
	domain        kblexicon.Domain
	ancestor      string
	uncategorized bool
	topics        []Entry
}

// AncestorTitle is the top-level ancestor's display title for ancestor fallback.
func (g topicDomainGroup) AncestorTitle() string { return g.ancestor }

// IsUncategorized reports the fallback group with no ancestor or domain match.
func (g topicDomainGroup) IsUncategorized() bool { return g.uncategorized }

// HasDomain reports whether this is a configured domain group.
func (g topicDomainGroup) HasDomain() bool { return g.domain.ID() != "" }

// DomainDisplayName selects a configured domain name for lang.
func (g topicDomainGroup) DomainDisplayName(lang string) string {
	return g.domain.DisplayName(lang)
}

// Entries are the topic rows in their original ranked order.
func (g topicDomainGroup) Entries() []Entry { return g.topics }

// GroupTopicsByDomain groups the already ranked and filtered topic entries without changing their order. Domain
// definitions are read-time views; the topic tree and stored metadata are not modified.
func (e *Engine) GroupTopicsByDomain(items []Entry) []topicDomainGroup {
	if len(items) == 0 {
		return nil
	}
	var topics []*Topic
	if e.Store != nil {
		topics = e.Store.Topics()
	}
	bySlug := make(map[string]*Topic, len(topics))
	for _, t := range topics {
		if t != nil {
			bySlug[t.Slug] = t
		}
	}
	lex := e.lexicon()
	if len(lex.Domains()) == 0 {
		return groupTopicsByAncestor(items, bySlug)
	}

	domains := lex.Domains()
	groups := make([]topicDomainGroup, len(domains)+1)
	for i, domain := range domains {
		groups[i].domain = domain
	}
	groups[len(domains)].uncategorized = true
	domainIndex := make(map[string]int, len(domains))
	for i, domain := range domains {
		if _, exists := domainIndex[domain.ID()]; !exists {
			domainIndex[domain.ID()] = i
		}
	}
	for _, item := range items {
		t := bySlug[item.ID]
		var root *Topic
		if t != nil {
			root = topTopicAncestor(t, bySlug)
		}
		var domain kblexicon.Domain
		var matched bool
		if root != nil {
			domain, matched = lex.MatchAncestor(root.Name, root.Aliases)
		}
		if !matched && t != nil {
			domain, matched = lex.ClassifyTopic(t.Name, t.Aliases, t.Note)
		}
		if !matched {
			groups[len(domains)].topics = append(groups[len(domains)].topics, item)
			continue
		}
		i, ok := domainIndex[domain.ID()]
		if !ok {
			groups[len(domains)].topics = append(groups[len(domains)].topics, item)
			continue
		}
		groups[i].topics = append(groups[i].topics, item)
	}
	out := make([]topicDomainGroup, 0, len(groups))
	for _, group := range groups {
		if len(group.topics) > 0 {
			out = append(out, group)
		}
	}
	return out
}

func groupTopicsByAncestor(items []Entry, bySlug map[string]*Topic) []topicDomainGroup {
	var out []topicDomainGroup
	byKey := make(map[string]int)
	for _, item := range items {
		t := bySlug[item.ID]
		root := (*Topic)(nil)
		if t != nil {
			root = topTopicAncestor(t, bySlug)
		}
		key, title := uncategorizedTopicKey, ""
		if root != nil {
			key = "ancestor:" + root.Slug
			title = root.Name
			if title == "" {
				title = root.Slug
			}
		}
		i, ok := byKey[key]
		if !ok {
			i = len(out)
			byKey[key] = i
			out = append(out, topicDomainGroup{ancestor: title, uncategorized: root == nil})
		}
		out[i].topics = append(out[i].topics, item)
	}
	return out
}

func topTopicAncestor(t *Topic, bySlug map[string]*Topic) *Topic {
	seen := make(map[string]bool)
	for t != nil && t.Parent != "" && !seen[t.Slug] {
		seen[t.Slug] = true
		parent, ok := bySlug[t.Parent]
		if !ok || parent == nil {
			break
		}
		t = parent
	}
	return t
}
