package ext

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nwverse/persona/sdk/go/wire"
)

// Pages pushed for apps before UI version 3 (docs/extensions/extensions.md "Declarative UI" "Compatibility"): they do not know push and pop and
// call ui.action with the action's id instead. Here an action that pushes gets an id of its own when the view goes to
// such an app, and that ui.action draws the pushed page in place of this one; a result's push draws the page, a pop
// the page as it is first drawn. The program writes push and pop once, for every app.

// pushVersion is the UI version that brought push and pop.
const pushVersion = 3

const pushPrefix = "ext.push."

// pushes remembers the pushes behind the ids given to older apps (a few hundred, the newest).
type pushes struct {
	mu    sync.Mutex
	next  int
	byID  map[string]wire.Push
	order []string
}

func (p *pushes) put(push wire.Push) string {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.byID == nil {
		p.byID = map[string]wire.Push{}
	}
	p.next++
	id := pushPrefix + strconv.Itoa(p.next)
	p.byID[id] = push
	p.order = append(p.order, id)
	if len(p.order) > 512 {
		delete(p.byID, p.order[0])
		p.order = p.order[1:]
	}
	return id
}

func (p *pushes) get(id string) (wire.Push, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	push, ok := p.byID[id]
	return push, ok
}

// older: the app draws a UI version before push and pop.
func older(r *UIRequest) bool { return r.UIVersion > 0 && r.UIVersion < pushVersion }

// forOlder gives each action that pushes an id of its own, for an older app (which calls ui.action with it), and
// returns the view to send. The program's view stays as it was: a program may keep a view or an action and draw it
// for every app, newer ones included, from several requests at once. Only the sections, components and actions that
// get an id are copied; a view with no action that pushes comes back as it is.
func (s *server) forOlder(v *wire.View, contribution string) *wire.View {
	if v == nil {
		return nil
	}
	fix := func(a *wire.Action) *wire.Action { // a copy with the id, or nil
		if a == nil || a.Push == nil {
			return nil
		}
		push := *a.Push
		if push.UI == "" {
			push.UI = contribution
		}
		cp := *a
		cp.ID = s.pushes.put(push)
		return &cp
	}
	out := v
	for i := range v.Sections {
		var items []wire.Component
		for j := range v.Sections[i].Items {
			c := &v.Sections[i].Items[j]
			action := fix(c.Action)
			var button *wire.EmptyButton
			if c.Button != nil {
				if a := fix(&c.Button.Action); a != nil {
					b := *c.Button
					b.Action = *a
					button = &b
				}
			}
			if action == nil && button == nil {
				continue
			}
			if items == nil {
				items = slices.Clone(v.Sections[i].Items)
			}
			if action != nil {
				items[j].Action = action
			}
			if button != nil {
				items[j].Button = button
			}
		}
		if items == nil {
			continue
		}
		if out == v {
			cp := *v
			cp.Sections = slices.Clone(v.Sections)
			out = &cp
		}
		out.Sections[i].Items = items
	}
	return out
}

// render draws the page of contribution with state for r's app.
func (s *server) render(ctx context.Context, r *UIRequest, contribution, state string) (*wire.View, error) {
	page, ok := s.prog.UI[contribution]
	if !ok || page.Render == nil {
		return nil, NoContribution(contribution)
	}
	q := *r
	q.Contribution, q.State, q.Action, q.Values = contribution, state, "", nil
	v, err := page.Render(ctx, &q)
	if err == nil && older(r) {
		v = s.forOlder(v, contribution)
	}
	return v, err
}

// olderAction answers an older app's tap on an action that pushes: the pushed page, in place of this one.
func (s *server) olderAction(ctx context.Context, r *UIRequest) (*wire.ActionResult, bool, error) {
	if !strings.HasPrefix(r.Action, pushPrefix) {
		return nil, false, nil
	}
	push, ok := s.pushes.get(r.Action)
	if !ok { // the program restarted since: draw this page again
		v, err := s.render(ctx, r, r.Contribution, r.State)
		return &wire.ActionResult{View: v}, true, err
	}
	v, err := s.render(ctx, r, push.UI, push.State)
	return &wire.ActionResult{View: v}, true, err
}

// olderResult turns a result's push or pop into a view an older app can draw.
func (s *server) olderResult(ctx context.Context, r *UIRequest, res *wire.ActionResult) (*wire.ActionResult, error) {
	switch {
	case res == nil:
		return nil, nil
	case res.Push != nil:
		ui := res.Push.UI
		if ui == "" {
			ui = r.Contribution
		}
		v, err := s.render(ctx, r, ui, res.Push.State)
		return &wire.ActionResult{View: v, Toast: res.Toast}, err
	case res.Pop:
		v, err := s.render(ctx, r, r.Contribution, "")
		return &wire.ActionResult{View: v, Toast: res.Toast}, err
	}
	if v := s.forOlder(res.View, r.Contribution); v != res.View { // the program's result stays as it was too
		out := *res
		out.View = v
		return &out, nil
	}
	return res, nil
}

// Open is an action that opens a page on top of this one: ui.render of ui ("" this one) with state (EncodeState of
// the program's own), title shown until it is drawn. id names it for ui.action in apps before UI version 3 (the
// SDK answers those itself).
func Open(id, ui string, state any, title string) *wire.Action {
	return &wire.Action{ID: id, Push: &wire.Push{UI: ui, State: EncodeState(state), Title: title}}
}
