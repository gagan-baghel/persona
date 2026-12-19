package assistant

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxcontext"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/i18n"
)

// An item's parent (#2128, docs/assistant/inbox.md "Relationships: parents and children"): what the item grew out of, so a thing that started in a chat, became
// a todo and went to a few agents reads as one line. The parent is another item, a todo, an Agent session or a personal
// Agent session; it comes from the event it continues, from its connector (InboxThing.Parent) or from the user. Persona
// only keeps it, lists it and links to it: nothing guesses one, and todos keep no tree of their own
// (docs/assistant/todos.md "Design trade-offs").

// The kinds of parent.
const (
	ParentInbox   = "inbox"
	ParentTodo    = "todo"
	ParentSession = "session" // id "<machine>/<session>", a coding Agent's conversation
	ParentAgent   = "agent"   // id "<agent source>:<sessionKey>", a personal Agent's session
)

// Who set a parent: a user's is never replaced by one that comes on its own; a connector's replaces continues.
const (
	ParentByContinues = "continues"
	ParentByConnector = "connector"
	ParentByUser      = "user"
)

// maxParentDepth is how many parents up an item may sit (its parent's parent… counted); maxParentID bounds an id.
const (
	maxParentDepth = 8
	maxParentID    = 256
)

type InboxParent struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	By   string `json:"by,omitempty"`
}

var (
	errParentKind  = i18n.ErrEnglish("inbox-errors.parent_kind")
	errParentID    = i18n.ErrEnglish("inbox-errors.parent_id")
	errParentCycle = i18n.ErrEnglish("inbox-errors.parent_cycle")
	errParentDeep  = i18n.ErrEnglish("inbox-errors.parent_deep")
)

func checkParentRef(kind, id string) error {
	return inboxcontext.CheckParentRef(kind, id, maxParentID, errParentKind, errParentID)
}

// thingParent is the parent a connector gave a thing, nil when it gave none or one that does not hold up.
func thingParent(t connector.InboxThing) *InboxParent {
	if t.Parent == nil || checkParentRef(t.Parent.Kind, t.Parent.ID) != nil {
		return nil
	}
	return &InboxParent{Kind: t.Parent.Kind, ID: t.Parent.ID, By: ParentByConnector}
}

// offerParent gives it p unless what it has outranks p (the user's beats a connector's beats continues). An inbox
// parent that would make a cycle or sit it too deep is dropped. Under b.mu.
func (b *inboxBook) offerParent(it *InboxItem, p *InboxParent) {
	if p == nil {
		return
	}
	if cur := it.Parent; cur != nil && (cur.By == ParentByUser || (cur.By == ParentByConnector && p.By == ParentByContinues)) {
		return
	}
	if p.Kind == ParentInbox && b.parentFits(it.ID, p.ID) != nil {
		return
	}
	it.Parent = p
	if p.Kind == ParentInbox { // grown out of another chat / source's item: related across atoms (inbox_events.go)
		relate(it, b.items[p.ID])
	}
}

// parentFits says whether item id may hang under the item parent: not itself or one of its own descendants, and
// with its ancestors within maxParentDepth. Under b.mu.
func (b *inboxBook) parentFits(id, parent string) error {
	return inboxcontext.CheckParentFits(id, parent, maxParentDepth, func(cur string) (string, string, bool) {
		if up := b.items[cur]; up != nil && up.Parent != nil {
			return up.Parent.Kind, up.Parent.ID, true
		}
		return "", "", false
	}, errParentCycle, errParentDeep)
}

// setInboxParent is the user's PUT on an item's parent: p, or nil to take it off.
func (s *Service) setInboxParent(ctx context.Context, id string, p *InboxParent) (InboxItem, int, error) {
	b := &s.inbox
	b.mu.Lock()
	it, ok := b.items[id]
	if !ok {
		b.mu.Unlock()
		return InboxItem{}, http.StatusNotFound, errNoInboxItem
	}
	if p != nil {
		if err := checkParentRef(p.Kind, p.ID); err != nil {
			b.mu.Unlock()
			return InboxItem{}, http.StatusBadRequest, err
		}
		if p.Kind == ParentInbox {
			if _, ok := b.items[p.ID]; !ok {
				b.mu.Unlock()
				return InboxItem{}, http.StatusNotFound, errNoInboxItem
			}
			if err := b.parentFits(id, p.ID); err != nil {
				b.mu.Unlock()
				return InboxItem{}, http.StatusConflict, err
			}
		}
		p = &InboxParent{Kind: p.Kind, ID: p.ID, By: ParentByUser}
	}
	// Keep the old parent so a failed write puts it back: the answer must not say moved while the row did not.
	prevParent := it.Parent
	it.Parent = p
	gen := b.touched(id)
	out := it.listed()
	b.mu.Unlock()
	failed := s.saveInboxUndo(ctx, []*InboxItem{it}, func(failed map[string]bool) {
		// Restore only when no concurrent move (even a same-valued unlink) landed; otherwise leave it.
		if failed[id] && b.items[id] == it && b.mark[id] == gen && it.Parent == p {
			it.Parent = prevParent
		}
	})
	if failed[id] {
		return InboxItem{}, http.StatusInternalServerError, errInboxNotPersisted
	}
	return out, http.StatusOK, nil
}

// InboxTree is a node's line: its ancestors (nearest first; the last may be a todo's or a session's reference with no
// item) and the items right under it, oldest first.
type InboxTree struct {
	Node      InboxParent   `json:"node"`
	Item      *InboxItem    `json:"item,omitempty"` // the node itself when it is an item
	Ancestors []InboxTreeUp `json:"ancestors"`
	Children  []InboxItem   `json:"children"`
}

// InboxTreeUp is one ancestor: an item (Item set) or the todo / session / personal Agent / gone item a chain ends on
// (Item nil).
type InboxTreeUp struct {
	InboxParent
	Item *InboxItem `json:"item,omitempty"`
}

func (s *Service) inboxTree(kind, id string) (InboxTree, error) {
	if err := checkParentRef(kind, id); err != nil {
		return InboxTree{}, err
	}
	b := &s.inbox
	b.mu.Lock()
	defer b.mu.Unlock()
	t := InboxTree{Node: InboxParent{Kind: kind, ID: id}, Ancestors: []InboxTreeUp{}, Children: []InboxItem{}}
	if kind == ParentInbox {
		it, ok := b.items[id]
		if !ok {
			return InboxTree{}, errNoInboxItem
		}
		c := it.listed()
		t.Item = &c
		for p, n := it.Parent, 0; p != nil && n < maxParentDepth+1; n++ {
			up := InboxTreeUp{InboxParent: *p}
			next := (*InboxParent)(nil)
			if p.Kind == ParentInbox {
				if x, ok := b.items[p.ID]; ok && x.ID != id {
					c := x.listed()
					up.Item, next = &c, x.Parent
				}
			}
			t.Ancestors = append(t.Ancestors, up)
			p = next
		}
	}
	b.each(func(x *InboxItem) {
		if x.Parent != nil && x.Parent.Kind == kind && x.Parent.ID == id && x.ID != id {
			t.Children = append(t.Children, x.listed())
		}
	})
	inboxcontext.SortTreeChildren(t.Children, func(it InboxItem) time.Time { return it.StartedAt }, func(it InboxItem) string { return it.ID })
	return t, nil
}

func (s *Service) inboxParentRoutes() {
	// PUT {kind, id} sets the item's parent; null or {} takes it off. (No DELETE: it would clash with
	// DELETE /api/v1/inbox/mutes/{id}.)
	s.handle("PUT /api/v1/inbox/{id}/parent", func(w http.ResponseWriter, r *http.Request) {
		inboxcontext.ServeSetInboxParent(inboxVisGate(s), w, r,
			func(p *InboxParent) (string, string) { return p.Kind, p.ID }, s.setInboxParent)
	})
	s.handle("GET /api/v1/inbox/tree/{kind}/{id...}", func(w http.ResponseWriter, r *http.Request) {
		inboxcontext.ServeInboxTree(inboxVisGate(s), w, r, s.inboxTree,
			func(t InboxTree, visCfg *assistantwire.InboxVisibilityConfig, allowed map[string]bool) (InboxTree, bool) {
				b := &s.inbox
				b.mu.Lock()
				defer b.mu.Unlock()
				ok, children, ancestors := inboxcontext.FilterInboxTree(
					t.Item != nil, t.Item != nil && inboxVisibilityAllowedLocked(b, t.Item, visCfg, allowed),
					t.Children, func(it *InboxItem) bool { return inboxVisibilityAllowedLocked(b, it, visCfg, allowed) },
					t.Ancestors, func(up *InboxTreeUp) bool {
						return up.Item == nil || inboxVisibilityAllowedLocked(b, up.Item, visCfg, allowed)
					})
				t.Children, t.Ancestors = children, ancestors
				return t, ok
			},
			func(w http.ResponseWriter, r *http.Request, t InboxTree) bool {
				var others []*InboxItem
				if t.Item != nil {
					others = append(others, t.Item)
				}
				for _, a := range t.Ancestors {
					if a.Item != nil {
						others = append(others, a.Item)
					}
				}
				return s.projectInboxItems(w, r, t.Children, others...)
			},
			func(err error) bool { return errors.Is(err, errNoInboxItem) })
	})
}
