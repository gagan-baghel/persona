package taskapp

import (
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

type inboxTaskLinkFields struct {
	source, title, preview, context, url, thread string
	prs                                          string // the PRs the item is about, one per line
}

// InboxTaskLinkInputs holds the item fields that determine its parsed refs.
type InboxTaskLinkInputs struct {
	fields inboxTaskLinkFields
	tags   []connectorwire.Tag
}

// NewInboxTaskLinkInputs borrows tags for the lookup or match. The cache copies tags it retains.
func NewInboxTaskLinkInputs(source, title, preview, context, url, thread string, tags []connectorwire.Tag) InboxTaskLinkInputs {
	return InboxTaskLinkInputs{
		fields: inboxTaskLinkFields{source: source, title: title, preview: preview, context: context, url: url, thread: thread},
		tags:   tags,
	}
}

// About records the PRs the item is about (InboxItemPRs): an item about PRs matches a task by them alone, never by an
// issue or number its text names.
func (in InboxTaskLinkInputs) About(prs []string) InboxTaskLinkInputs {
	in.fields.prs = strings.Join(prs, "\n")
	return in
}

func (in InboxTaskLinkInputs) scope() (repo string, number uint64) {
	number = InboxItemNumber(in.fields.source, in.fields.thread)
	if number != 0 {
		repo, _ = ResolveInboxScope(in.fields.source, in.fields.thread, func(visit func(key, value string)) {
			for _, tag := range in.tags {
				visit(tag.Key, tag.Value)
			}
		})
	}
	return repo, number
}

func (in InboxTaskLinkInputs) matchItem(repo string, number uint64) MatchItem {
	f := in.fields
	if f.prs == "" {
		return NewMatchItem(f.title+" "+f.preview+" "+f.context+" "+f.url, repo, number, f.url)
	}
	item := NewMatchItem("", repo, number, f.url)
	item.prs = nil
	for _, pr := range strings.Split(f.prs, "\n") {
		ref, _ := InboxLinkRef(pr)
		item.prs = append(item.prs, ref)
	}
	return item
}

// MatchItem parses a one-off item snapshot for matching.
func (in InboxTaskLinkInputs) MatchItem() MatchItem {
	repo, number := in.scope()
	return in.matchItem(repo, number)
}

// InboxTaskLinkCache retains parsed item refs by ID while all their input fields compare equal.
// Its zero value is ready to use. The caller's Inbox lock protects the cache and its entries.
type InboxTaskLinkCache struct {
	entries map[string]*InboxTaskLinkEntry
}

// InboxTaskLinkEntry lazily parses refs from its saved inputs.
type InboxTaskLinkEntry struct {
	inputs      InboxTaskLinkInputs
	repo        string
	number      uint64
	match       MatchItem
	matchReady  bool
	closes      []string
	closesReady bool
}

// Lookup returns the entry for these inputs, replacing it when any input differs.
func (c *InboxTaskLinkCache) Lookup(id string, inputs InboxTaskLinkInputs) *InboxTaskLinkEntry {
	if entry := c.entries[id]; entry != nil && entry.inputs.fields == inputs.fields && slices.Equal(entry.inputs.tags, inputs.tags) {
		inputs.tags = entry.inputs.tags
		entry.inputs = inputs // Keep the current strings when an item was decoded again with equal text.
		return entry
	}
	inputs.tags = slices.Clone(inputs.tags)
	entry := &InboxTaskLinkEntry{inputs: inputs}
	entry.repo, entry.number = entry.inputs.scope()
	if c.entries == nil {
		c.entries = make(map[string]*InboxTaskLinkEntry)
	}
	c.entries[id] = entry
	return entry
}

// Prune forgets refs for items that are no longer in the Inbox.
func (c *InboxTaskLinkCache) Prune(exists func(id string) bool) {
	for id := range c.entries {
		if !exists(id) {
			delete(c.entries, id)
		}
	}
}

// Scope returns the repository and issue or PR number from the saved inputs.
func (e *InboxTaskLinkEntry) Scope() (string, uint64) { return e.repo, e.number }

// MatchItem returns the parsed item refs for matching against the current task index.
func (e *InboxTaskLinkEntry) MatchItem() MatchItem {
	if !e.matchReady {
		e.match = e.inputs.matchItem(e.repo, e.number)
		e.matchReady = true
	}
	return e.match
}

func (e *InboxTaskLinkEntry) closingIssues() []string {
	if !e.closesReady {
		f := e.inputs.fields
		e.closes = ExtractClosingIssues(e.repo, e.number, f.title+"\n"+f.preview+"\n"+f.context)
		e.closesReady = true
	}
	return e.closes
}

// AddClosingIssues adds this PR's claims to the caller's current closes index.
func (e *InboxTaskLinkEntry) AddClosingIssues(closes map[string][]uint64) {
	if e.number == 0 {
		return
	}
	for _, ref := range e.closingIssues() {
		if !slices.Contains(closes[ref], e.number) {
			closes[ref] = append(closes[ref], e.number)
		}
	}
}
