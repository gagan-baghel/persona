package extension

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestUIVersion14FitAndDowngrade(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("..", "..", "..", "schema", "extension", "examples", "View.v14-matrix-grid.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v14 View
	if err := json.Unmarshal(raw, &v14); err != nil {
		t.Fatal(err)
	}
	slot, _ := Slot("nav_page")
	if _, err := Fit(&v14, slot, 14); err != nil {
		t.Fatalf("Fit at v14 failed: %v", err)
	}
	if v14.Model == nil || v14.DisplayMode != "side_panel" {
		t.Fatalf("Fit at v14 stripped v14 view fields: model=%v display_mode=%q", v14.Model, v14.DisplayMode)
	}
	if len(v14.Sections) != 2 || v14.Sections[1].Items[0].Type != wire.ComponentMatrixGrid {
		t.Fatalf("Fit at v14 altered matrix_grid: %+v", v14.Sections)
	}

	// Downgrade to ui_version 13 must strip Model, DisplayMode, Action.Set, and v14 components cleanly.
	var v13 View
	if err := json.Unmarshal(raw, &v13); err != nil {
		t.Fatal(err)
	}
	if _, err := Fit(&v13, slot, 13); err != nil {
		t.Fatalf("Fit at v13 failed: %v", err)
	}
	if v13.Model != nil || v13.DisplayMode != "" {
		t.Fatalf("Fit at v13 leaked v14 view fields: model=%v display_mode=%q", v13.Model, v13.DisplayMode)
	}
	for _, s := range v13.Sections {
		for _, item := range s.Items {
			if wire.ComponentSince[item.Type] >= 14 {
				t.Fatalf("Fit at v13 leaked v14 component %q", item.Type)
			}
			if item.Action != nil && item.Action.Set != nil {
				t.Fatalf("Fit at v13 leaked Action.Set on %q", item.Type)
			}
		}
	}
}

func TestUIVersion14DowngradeNestedComponents(t *testing.T) {
	exprGet := json.RawMessage(`{"$expr":["get","status"]}`)
	exprVal := json.RawMessage(`{"$expr":["get","selected"]}`)
	setOnly := func(id string) *wire.Action {
		return &wire.Action{
			ID:  id,
			Set: &wire.SetActionTarget{AdditionalProperties: map[string]json.RawMessage{"selected": json.RawMessage(`"a"`)}},
		}
	}
	boundAct := func(id string) *wire.Action {
		return &wire.Action{
			ID:            id,
			Values:        map[string]string{"static": "ok"},
			ValueBindings: map[string]json.RawMessage{"dyn": exprVal},
		}
	}
	boundBadge := func() *wire.Badge {
		return &wire.Badge{
			Bindings: map[string]json.RawMessage{"text": exprGet},
		}
	}
	f := func(v float64) *float64 { return &v }

	buildView := func() View {
		return View{
			Title:       "Nested v14 Downgrade",
			DisplayMode: wire.ViewDisplayModeSidePanel,
			Model: &wire.DataModel{AdditionalProperties: map[string]json.RawMessage{
				"status":   json.RawMessage(`"ready"`),
				"selected": json.RawMessage(`"a"`),
			}},
			Sections: []Section{
				{
					Key:   "nested",
					Title: "Nested holders",
					Items: []UIElem{
						{
							Type:  wire.ComponentHeader,
							Key:   "hdr",
							Title: "Header",
							Badges: []wire.Badge{
								{Bindings: map[string]json.RawMessage{"text": exprGet}},
							},
						},
						{
							Type: wire.ComponentBreadcrumb,
							Key:  "bc",
							Crumbs: []wire.Crumb{
								{Title: "Root", Action: setOnly("crumb_set")},
								{Title: "Sub", Action: boundAct("crumb_bound")},
							},
						},
						{
							Type:  wire.ComponentRow,
							Key:   "row1",
							Title: "Row with actions",
							Control: &wire.RowControl{
								Kind:   wire.RowControlKindSwitch,
								Name:   "sw",
								Action: *setOnly("ctrl_set"),
							},
							Actions: []wire.RowAction{
								{Title: "Local Set", Action: *setOnly("row_set")},
								{Title: "Server Call", Action: *boundAct("row_bound")},
							},
						},
						{
							Type: wire.ComponentGrid,
							Key:  "grid1",
							Tiles: []wire.Tile{
								{
									Key:     "t1",
									Title:   "Tile SetOnly",
									Badge:   boundBadge(),
									Action:  setOnly("tile_set"),
									Control: &wire.RowControl{Kind: wire.RowControlKindSwitch, Name: "tsw", Action: *setOnly("tile_ctrl_set")},
									Actions: []wire.RowAction{
										{Title: "Tile Local", Action: *setOnly("tile_act_set")},
										{Title: "Tile Remote", Action: *boundAct("tile_act_bound")},
									},
								},
								{
									Key:    "t2",
									Title:  "Tile Bound",
									Badge:  &wire.Badge{Text: "Literal", Bindings: map[string]json.RawMessage{"tone": exprGet}},
									Action: boundAct("tile_bound"),
								},
							},
						},
						{
							Type: wire.ComponentGraph,
							Key:  "graph1",
							Nodes: []wire.GraphNode{
								{ID: "n1", Title: "Node 1", Badge: boundBadge(), Action: setOnly("node_set")},
								{ID: "n2", Title: "Node 2", Action: boundAct("node_bound")},
							},
							Edges: []wire.GraphEdge{{From: "n1", To: "n2"}},
						},
						{
							Type: wire.ComponentScene,
							Key:  "scene1",
							Alt:  "Room model",
							Shapes: []wire.SceneShape{
								{Kind: wire.SceneShapeBox, Center: []float64{0, 0}, Size: []float64{2, 2}, Bottom: f(0), Top: f(1)},
							},
							Pins: []wire.ScenePin{
								{ID: "p1", At: []float64{0, 0}, Label: "Lamp", Action: setOnly("pin_set")},
								{ID: "p2", At: []float64{1, 1}, Label: "Fan", Action: boundAct("pin_bound")},
							},
						},
						{
							Type: wire.ComponentMap,
							Key:  "map1",
							Alt:  "Route map",
							Markers: []wire.MapMarker{
								{ID: "m1", Lat: f(35.68), Lon: f(139.76), Label: "Start", Action: setOnly("marker_set")},
								{ID: "m2", Lat: f(35.69), Lon: f(139.77), Label: "End", Action: boundAct("marker_bound")},
							},
						},
						{
							Type: wire.ComponentComposer,
							Key:  "comp_mixed",
							Name: "note",
							Buttons: []wire.ComposerButton{
								{Title: "Local", Action: *setOnly("comp_set")},
								{Title: "Send", Action: *boundAct("comp_bound")},
							},
						},
						{
							Type: wire.ComponentComposer,
							Key:  "comp_only_set",
							Name: "note_set",
							Buttons: []wire.ComposerButton{
								{Title: "Only Local", Action: *setOnly("comp_only_set_act")},
							},
						},
						{
							Type: wire.ComponentFileTree,
							Key:  "tree1",
							Entries: []wire.TreeEntry{
								{Path: "main.go", Badge: boundBadge()},
							},
						},
						{
							Type: wire.ComponentCommentThread,
							Key:  "ct1",
							Comments: []wire.Comment{
								{Author: "alice", Body: "hi", Badge: boundBadge()},
							},
						},
					},
				},
			},
		}
	}

	slot, _ := Slot("nav_page")

	// 1. Legacy client at ui_version 13 keeps grid/graph/scene/map/breadcrumb/composer/row,
	//    and every nested v14 binding and set-only action must be downgraded cleanly.
	v13 := buildView()
	if _, err := Fit(&v13, slot, 13); err != nil {
		t.Fatalf("Fit at v13 failed: %v", err)
	}
	encoded13, err := json.Marshal(&v13)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encoded13), `"$expr"`) {
		t.Fatalf("v13 downgraded JSON leaked $expr: %s", encoded13)
	}
	if wire.HasV14Features(&v13) {
		t.Fatalf("v13 downgraded view still reports HasV14Features=true")
	}
	for _, a := range wire.Actions(&v13) {
		if a.Set != nil || len(a.ValueBindings) > 0 {
			t.Fatalf("v13 downgraded view leaked v14 action fields on %q: %+v", a.ID, a)
		}
	}

	byKey := map[string]UIElem{}
	for _, it := range v13.Sections[0].Items {
		byKey[it.Key] = it
	}
	if _, ok := byKey["comp_only_set"]; ok {
		t.Fatalf("composer with only set-only buttons should have been omitted")
	}
	if got := byKey["hdr"].Badges[0]; got.Text != "—" || len(got.Bindings) > 0 {
		t.Fatalf("header badge not downgraded: %+v", got)
	}
	if got := byKey["bc"].Crumbs; got[0].Action != nil || got[1].Action == nil || len(got[1].Action.ValueBindings) > 0 || got[1].Action.Values["static"] != "ok" {
		t.Fatalf("breadcrumb crumbs not downgraded: %+v", got)
	}
	if got := byKey["row1"]; got.Control != nil || len(got.Actions) != 1 || got.Actions[0].Action.ID != "row_bound" || len(got.Actions[0].Action.ValueBindings) > 0 {
		t.Fatalf("row actions/control not downgraded: %+v", got)
	}
	if got := byKey["grid1"].Tiles; got[0].Action != nil || got[0].Control != nil || got[0].Badge.Text != "—" || len(got[0].Badge.Bindings) > 0 ||
		len(got[0].Actions) != 1 || got[0].Actions[0].Action.ID != "tile_act_bound" || len(got[0].Actions[0].Action.ValueBindings) > 0 ||
		got[1].Badge.Text != "Literal" || len(got[1].Badge.Bindings) > 0 || got[1].Action == nil || len(got[1].Action.ValueBindings) > 0 {
		t.Fatalf("grid tiles not downgraded: %+v", got)
	}
	if got := byKey["graph1"].Nodes; got[0].Action != nil || got[0].Badge.Text != "—" || len(got[0].Badge.Bindings) > 0 ||
		got[1].Action == nil || len(got[1].Action.ValueBindings) > 0 {
		t.Fatalf("graph nodes not downgraded: %+v", got)
	}
	if got := byKey["scene1"].Pins; got[0].Action != nil || got[1].Action == nil || len(got[1].Action.ValueBindings) > 0 {
		t.Fatalf("scene pins not downgraded: %+v", got)
	}
	if got := byKey["map1"].Markers; got[0].Action != nil || got[1].Action == nil || len(got[1].Action.ValueBindings) > 0 {
		t.Fatalf("map markers not downgraded: %+v", got)
	}
	if got := byKey["comp_mixed"].Buttons; len(got) != 1 || got[0].Action.ID != "comp_bound" || len(got[0].Action.ValueBindings) > 0 {
		t.Fatalf("composer buttons not downgraded: %+v", got)
	}
	if got := byKey["tree1"].Entries[0].Badge; got == nil || got.Text != "—" || len(got.Bindings) > 0 {
		t.Fatalf("file_tree entry badge not downgraded: %+v", got)
	}
	if got := byKey["ct1"].Comments[0].Badge; got == nil || got.Text != "—" || len(got.Bindings) > 0 {
		t.Fatalf("comment_thread badge not downgraded: %+v", got)
	}

	// 2. Native stream protocol 1 (native=true even at ui_version=14) must also strip all nested v14 payloads.
	vNative := buildView()
	if _, err := fit(&vNative, slot, 14, "", nil, true); err != nil {
		t.Fatalf("native protocol-1 fit failed: %v", err)
	}
	encodedNative, err := json.Marshal(&vNative)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedNative), `"$expr"`) {
		t.Fatalf("native protocol-1 downgraded JSON leaked $expr: %s", encodedNative)
	}
	for _, a := range wire.Actions(&vNative) {
		if a.Set != nil || len(a.ValueBindings) > 0 {
			t.Fatalf("native protocol-1 downgraded view leaked v14 action fields on %q: %+v", a.ID, a)
		}
	}

	// 3. Detail pages (View.Pages) must be downgraded recursively as well.
	vPages := View{
		Title: "Root",
		Sections: []Section{{
			Items: []UIElem{{Type: wire.ComponentText, Text: "Root"}},
		}},
		Pages: map[string]View{
			"detail": buildView(),
		},
	}
	downgrade14(&vPages, false)
	detail := vPages.Pages["detail"]
	encodedDetail, err := json.Marshal(&detail)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(encodedDetail), `"$expr"`) {
		t.Fatalf("downgraded View.Pages detail leaked $expr: %s", encodedDetail)
	}
	for _, a := range wire.Actions(&detail) {
		if a.Set != nil || len(a.ValueBindings) > 0 {
			t.Fatalf("downgraded View.Pages detail leaked v14 action fields on %q: %+v", a.ID, a)
		}
	}
}
