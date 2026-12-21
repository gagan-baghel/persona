package extension

import (
	"fmt"
	"slices"
	"strings"
	"testing"
)

// A side panel is a page the web opens beside any page: drawn full size, a stack of its own, never a push's target,
// and shown before install as a new place the extension draws.
func TestSidePanelSlot(t *testing.T) {
	base := mustParse(t)(with(t, func(m map[string]any) {
		m["contributes"] = map[string]any{"ui": []any{map[string]any{"id": "shelf", "title": "书架", "placement": "nav_page"}}}
	}))
	panel := mustParse(t)(with(t, func(m map[string]any) {
		m["contributes"] = map[string]any{"ui": []any{
			map[string]any{"id": "shelf", "title": "书架", "placement": "nav_page"},
			map[string]any{"id": "reader", "title": "边看边读", "placement": "side_panel"},
		}}
	}))
	slot, ok := Slot("side_panel")
	if !ok || slot.Size != SizeFull || !slot.Shown || slot.Badge || slot.Context != "" {
		t.Fatalf("side panel slot: %+v", slot)
	}
	if !StackPage("side_panel") || FullPage("side_panel") || !SidePanel("side_panel") || SidePanel("nav_page") {
		t.Fatal("a side panel holds its own pages but is not a page a push opens")
	}
	if !slices.Contains(panel.Surfaces(), "side_panel") || Digest(base) == Digest(panel) {
		t.Fatal("a side panel is a new place in the app, needing consent")
	}
	for _, permission := range []any{Explain(panel), Added(base, panel)} {
		if !strings.Contains(fmt.Sprint(permission), "网页版任意页面旁的右侧栏，切换页面时保持打开") {
			t.Fatalf("missing side panel explanation: %v", permission)
		}
	}
	// a full page's fields and controls fit a side panel
	field := &View{Sections: []Section{{Items: []UIElem{
		{Type: "field", Name: "answer", Label: "回答", Kind: "text"},
		{Type: "button", Title: "下一页", Action: &UIAction{ID: "next"}},
	}}}}
	if _, err := Fit(field, slot, UIVersion); err != nil {
		t.Fatal(err)
	}
}

func TestSidePanelRefusesPageOnlyFields(t *testing.T) {
	for name, item := range map[string]map[string]any{
		"icon":       {"id": "p", "title": "边栏", "placement": "side_panel", "icon": "doc"},
		"opens":      {"id": "p", "title": "边栏", "placement": "side_panel", "opens": "shelf"},
		"web_bundle": {"id": "p", "title": "边栏", "placement": "side_panel", "web_bundle": map[string]any{"tier": "static", "entry": "index.html", "files": []any{}}},
	} {
		raw := with(t, func(m map[string]any) {
			m["contributes"] = map[string]any{"ui": []any{map[string]any{"id": "shelf", "title": "书架", "placement": "nav_page"}, item}}
		})
		if _, err := Parse(raw); err == nil {
			t.Errorf("%s: a side panel with a page's field was accepted", name)
		}
	}
}
