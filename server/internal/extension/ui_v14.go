package extension

import (
	"cmp"
	"encoding/json"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
)

// UI version 14: reactive DataModel, $expr bindings, Action.set, display_mode, and five declarative primitives
// (cell_strip, matrix_grid, diagram, formula, control_bar). downgrade14 strips UI v14 state, bindings, and local
// set-only actions recursively across the entire view (including nested tiles, graph nodes, scene pins, map markers,
// crumbs, row/composer actions, badges, view chrome, and detail pages) for apps below version 14 and for native
// stream protocol 1, replacing v14 primitives with quiet plain-text summaries.
func downgrade14(v *View, native bool) {
	if v == nil {
		return
	}
	v.Model = nil
	downgrade14Bindings(v, native)
}

func downgrade14Bindings(v *View, native bool) {
	v.DisplayMode = ""
	if v.Search != nil {
		if kept, setOnly := downgrade14Action(&v.Search.Action); setOnly || kept == nil {
			v.Search = nil
		} else {
			v.Search.Action = *kept
		}
	}
	if v.Filter != nil {
		if kept, setOnly := downgrade14Action(&v.Filter.Action); setOnly || kept == nil {
			v.Filter = nil
		} else {
			v.Filter.Action = *kept
		}
	}
	if v.Tabs != nil {
		if kept, setOnly := downgrade14Action(&v.Tabs.Action); setOnly || kept == nil {
			v.Tabs = nil
		} else {
			v.Tabs.Action = *kept
		}
	}
	if v.Review != nil {
		v.Review.Buttons = downgrade14ComposerButtons(v.Review.Buttons)
		v.Review.Discard, _ = downgrade14Action(v.Review.Discard)
		if len(v.Review.Buttons) == 0 {
			v.Review = nil
		}
	}
	for name, page := range v.Pages {
		p := page
		downgrade14(&p, native)
		v.Pages[name] = p
	}
	for i := range v.Sections {
		s := &v.Sections[i]
		if s.More != nil {
			if kept, setOnly := downgrade14Action(&s.More.Action); setOnly || kept == nil {
				s.More = nil
			} else {
				s.More.Action = *kept
			}
		}
		if s.Link != nil {
			if kept, setOnly := downgrade14Action(&s.Link.Action); setOnly || kept == nil {
				s.Link = nil
			} else {
				s.Link.Action = *kept
			}
		}
		items := make([]UIElem, 0, len(s.Items))
		for _, e := range s.Items {
			// Clear $expr bindings on legacy components, supplying placeholder text if a required field was bound.
			downgrade14ComponentBindings(&e)

			for k := range e.Stats {
				downgrade14Stat(&e.Stats[k])
			}
			downgrade14Badge(e.Badge)
			for k := range e.Badges {
				downgrade14Badge(&e.Badges[k])
			}
			for k := range e.Entries {
				downgrade14Badge(e.Entries[k].Badge)
			}
			for k := range e.Comments {
				downgrade14Badge(e.Comments[k].Badge)
			}
			for k := range e.Threads {
				th := &e.Threads[k]
				th.Reply, _ = downgrade14Action(th.Reply)
				th.Resolve, _ = downgrade14Action(th.Resolve)
				for m := range th.Comments {
					downgrade14Badge(th.Comments[m].Badge)
				}
			}

			if e.Action != nil {
				kept, setOnly := downgrade14Action(e.Action)
				if setOnly {
					if e.Type == wire.ComponentButton || e.Type == wire.ComponentSegmented {
						// A button or segmented control whose sole action was local set has no legacy equivalent.
						continue
					}
					e.Action = nil
				} else {
					e.Action = kept
				}
			}
			if e.Button != nil {
				if kept, setOnly := downgrade14Action(&e.Button.Action); setOnly || kept == nil {
					e.Button = nil
				} else {
					cp := *e.Button
					cp.Action = *kept
					e.Button = &cp
				}
			}
			e.Expand, _ = downgrade14Action(e.Expand)
			e.Load, _ = downgrade14Action(e.Load)
			e.Comment, _ = downgrade14Action(e.Comment)
			e.Reply, _ = downgrade14Action(e.Reply)
			e.Context, _ = downgrade14Action(e.Context)
			e.MarkViewed, _ = downgrade14Action(e.MarkViewed)
			e.Draft, _ = downgrade14Action(e.Draft)
			e.Navigate, _ = downgrade14Action(e.Navigate)

			e.Control = downgrade14RowControl(e.Control)
			e.Actions = downgrade14RowActions(e.Actions)
			if len(e.Buttons) > 0 {
				e.Buttons = downgrade14ComposerButtons(e.Buttons)
				if e.Type == wire.ComponentComposer && len(e.Buttons) == 0 {
					// A composer requires at least one button; omit it if all buttons were local set-only.
					continue
				}
			}
			for k := range e.Crumbs {
				e.Crumbs[k].Action, _ = downgrade14Action(e.Crumbs[k].Action)
			}
			for k := range e.Tiles {
				t := &e.Tiles[k]
				downgrade14Badge(t.Badge)
				t.Action, _ = downgrade14Action(t.Action)
				t.Control = downgrade14RowControl(t.Control)
				t.Actions = downgrade14RowActions(t.Actions)
			}
			for k := range e.Nodes {
				n := &e.Nodes[k]
				downgrade14Badge(n.Badge)
				n.Action, _ = downgrade14Action(n.Action)
			}
			for k := range e.Pins {
				e.Pins[k].Action, _ = downgrade14Action(e.Pins[k].Action)
			}
			for k := range e.Markers {
				e.Markers[k].Action, _ = downgrade14Action(e.Markers[k].Action)
			}

			switch e.Type {
			case wire.ComponentCellStrip:
				summary := cmp.Or(e.Title, e.Caption, cellSummary(e.Cells))
				if summary != "" {
					items = append(items, v14FallbackText(e.Key, summary, native))
				}
			case wire.ComponentMatrixGrid:
				summary := cmp.Or(e.Title, cellSummary(e.Cells))
				if summary != "" {
					items = append(items, v14FallbackText(e.Key, summary, native))
				}
			case wire.ComponentDiagram:
				if e.Alt != "" {
					items = append(items, v14FallbackText(e.Key, e.Alt, native))
				}
			case wire.ComponentFormula:
				summary := cmp.Or(e.Title, e.Caption, "Formula")
				items = append(items, v14FallbackText(e.Key, summary, native))
			case wire.ComponentControlBar:
				// Local reactive control bar is omitted on legacy clients.
				continue
			default:
				items = append(items, e)
			}
		}
		s.Items = items
	}
}

func downgrade14ComponentBindings(e *UIElem) {
	if len(e.Bindings) == 0 {
		return
	}
	switch e.Type {
	case wire.ComponentText, wire.ComponentMarkdown, wire.ComponentCode:
		if e.Text == "" {
			e.Text = "—"
		}
	case wire.ComponentMetric:
		if e.Label == "" {
			e.Label = "—"
		}
		if e.Value == "" {
			e.Value = "—"
		}
	case wire.ComponentProgress:
		if e.Label == "" {
			e.Label = "—"
		}
		if e.Ratio == nil {
			zero := 0.0
			e.Ratio = &zero
		}
	case wire.ComponentRow, wire.ComponentHeader, wire.ComponentEmpty:
		if e.Title == "" {
			e.Title = "—"
		}
	case wire.ComponentButton, wire.ComponentLink:
		if e.Label == "" {
			e.Label = "—"
		}
	}
	e.Bindings = nil
}

func downgrade14Badge(b *wire.Badge) {
	if b == nil || len(b.Bindings) == 0 {
		return
	}
	if b.Text == "" {
		b.Text = "—"
	}
	b.Bindings = nil
}

func downgrade14Stat(st *wire.Stat) {
	if st == nil || len(st.Bindings) == 0 {
		return
	}
	if st.Label == "" {
		st.Label = "—"
	}
	if st.Value == "" {
		st.Value = "—"
	}
	st.Bindings = nil
}

// downgrade14Action strips UI v14 ValueBindings and Set from a. It returns (nil, true) when a was a local
// set-only action with no legacy fallback (reply, open, push, or pop), signaling that the action pointer should
// be cleared or the owning control omitted.
func downgrade14Action(a *wire.Action) (*wire.Action, bool) {
	if a == nil {
		return nil, false
	}
	cp := *a
	cp.ValueBindings = nil
	if cp.Set != nil {
		cp.Set = nil
		if cp.Reply == "" && cp.Open == "" && cp.Push == nil && !cp.Pop {
			return nil, true
		}
	}
	return &cp, false
}

func downgrade14RowControl(ctrl *wire.RowControl) *wire.RowControl {
	if ctrl == nil {
		return nil
	}
	kept, setOnly := downgrade14Action(&ctrl.Action)
	if setOnly || kept == nil {
		return nil
	}
	cp := *ctrl
	cp.Action = *kept
	return &cp
}

func downgrade14RowActions(acts []wire.RowAction) []wire.RowAction {
	if len(acts) == 0 {
		return acts
	}
	out := make([]wire.RowAction, 0, len(acts))
	for _, ra := range acts {
		if kept, setOnly := downgrade14Action(&ra.Action); !setOnly && kept != nil {
			ra.Action = *kept
			out = append(out, ra)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func downgrade14ComposerButtons(btns []wire.ComposerButton) []wire.ComposerButton {
	if len(btns) == 0 {
		return btns
	}
	out := make([]wire.ComposerButton, 0, len(btns))
	for _, b := range btns {
		if kept, setOnly := downgrade14Action(&b.Action); !setOnly && kept != nil {
			b.Action = *kept
			out = append(out, b)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func v14FallbackText(key, text string, native bool) UIElem {
	el := UIElem{Type: wire.ComponentText, Text: clip(text, StringMost), Style: wire.TextStyleSecondary}
	if native && key != "" {
		el.Key = key
	}
	return el
}

func cellSummary(cells []wire.CellItem) string {
	parts := make([]string, 0, min(len(cells), 6))
	for _, c := range cells {
		var s string
		if json.Unmarshal(c.Label, &s) == nil && s != "" {
			parts = append(parts, s)
			if len(parts) >= 6 {
				break
			}
		}
	}
	return strings.Join(parts, " · ")
}
