package wire

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

func TestCheckViewV15Visibility(t *testing.T) {
	cases := []struct {
		name    string
		visible BindableBoolean
		valid   bool
	}{
		{"false", BindableBoolean(`false`), true},
		{"true", BindableBoolean(`true`), true},
		{"local filter", BindableBoolean(`{"$expr":["eq",["get","selected"],"open"]}`), true},
		{"nested model path", BindableBoolean(`{"$expr":["get","settings.show"]}`), true},
		{"declared null key", BindableBoolean(`{"$expr":["eq",["get","unset"],null]}`), true},
		{"local map item", BindableBoolean(`{"$expr":["eq",["len",["map",["get","items"],["get","$item","status"]]],1]}`), true},
		{"constant condition", BindableBoolean(`{"$expr":["not",false]}`), true},
		{"undeclared root", BindableBoolean(`{"$expr":["get","missing.show"]}`), false},
		{"undeclared lookup branch", BindableBoolean(`{"$expr":["lookup","open",{"closed":["get","missing"]},false]}`), false},
		{"dynamic root", BindableBoolean(`{"$expr":["get",["get","selected"]]}`), false},
		{"map item outside map body", BindableBoolean(`{"$expr":["map",["get","$item"],true]}`), false},
		{"forbidden prototype path", BindableBoolean(`{"$expr":["get","settings.constructor"]}`), false},
		{"unknown operator", BindableBoolean(`{"$expr":["run","selected"]}`), false},
		{"missing path", BindableBoolean(`{"$expr":["get"]}`), false},
		{"string", BindableBoolean(`"true"`), false},
		{"null", BindableBoolean(`null`), false},
	}
	model := &DataModel{AdditionalProperties: ExtraJSON{
		"selected": json.RawMessage(`"open"`),
		"settings": json.RawMessage(`{"show":true}`),
		"items":    json.RawMessage(`[{"status":"open"}]`),
		"unset":    nil,
	}}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			view := View{Model: model, Fallback: "Showing open items.", Sections: []Section{
				{Visible: &tc.visible, Items: []Component{{Type: ComponentText, Text: "Open items"}}},
			}}
			if err := CheckView(&view); (err == nil) != tc.valid {
				t.Errorf("section visible: valid = %v, got %v", tc.valid, err)
			}
			view.Sections[0].Visible = nil
			view.Sections[0].Items[0].Visible = &tc.visible
			if err := CheckAssistantView(&view); (err == nil) != tc.valid {
				t.Errorf("component visible: valid = %v, got %v", tc.valid, err)
			}
		})
	}
}

func TestCheckAssistantViewV15VisibilityUsesPageModel(t *testing.T) {
	root := View{
		Fallback: "One option is available.",
		Model:    &DataModel{AdditionalProperties: ExtraJSON{"show": json.RawMessage("true")}},
		Sections: []Section{},
	}
	visible := BindableBoolean(`{"$expr":["get","show"]}`)
	detail := View{Sections: []Section{{Visible: &visible, Items: []Component{}}}}
	root.Pages = map[string]View{"detail": detail}
	if err := CheckAssistantView(&root); err == nil {
		t.Fatal("detail page used a model key declared only in the root view")
	}
	detail.Model = root.Model
	root.Pages["detail"] = detail
	if err := CheckAssistantView(&root); err != nil {
		t.Fatal(err)
	}
}

func TestCheckViewV15Graph(t *testing.T) {
	cases := []struct {
		name   string
		change func(*Component)
	}{
		{"long edge label", func(e *Component) { e.Edges[0].Label += "é" }},
		{"unknown edge tone", func(e *Component) { e.Edges[0].Tone = "violet" }},
		{"too many steps", func(e *Component) { e.Steps = slices.Repeat(e.Steps, 21) }},
		{"empty step title", func(e *Component) { e.Steps[0].Title = "" }},
		{"long step title", func(e *Component) { e.Steps[0].Title += "é" }},
		{"long step detail", func(e *Component) { e.Steps[0].Detail += "é" }},
		{"unknown step node", func(e *Component) { e.Steps[0].Nodes[0] = "missing" }},
		{"repeated step node", func(e *Component) { e.Steps[0].Nodes[0] = "check" }},
		{"unknown directed edge", func(e *Component) { e.Steps[0].Edges[0] = GraphStepEdge{From: "check", To: "queue"} }},
		{"repeated step edge", func(e *Component) { e.Steps[0].Edges = slices.Repeat(e.Steps[0].Edges, 2) }},
		{"too many step nodes", func(e *Component) { e.Steps[0].Nodes = slices.Repeat([]string{"queue"}, 61) }},
		{"too many step edges", func(e *Component) { e.Steps[0].Edges = slices.Repeat(e.Steps[0].Edges, 121) }},
	}
	graph := func() Component {
		return Component{
			Type:  ComponentGraph,
			Nodes: []GraphNode{{ID: "queue", Title: "Queue"}, {ID: "check", Title: "Check"}},
			Edges: []GraphEdge{{From: "queue", To: "check", Label: strings.Repeat("é", 40), Tone: TonePositive}},
			Steps: []GraphStep{{
				Title: strings.Repeat("é", 120), Detail: strings.Repeat("é", 500),
				Nodes: []string{"queue", "check"}, Edges: []GraphStepEdge{{From: "queue", To: "check"}},
			}},
		}
	}
	view := View{Sections: []Section{{Items: []Component{graph()}}}}
	if err := CheckView(&view); err != nil {
		t.Fatalf("valid graph: %v", err)
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			item := graph()
			tc.change(&item)
			view.Sections[0].Items[0] = item
			if err := CheckView(&view); err == nil {
				t.Error("CheckView accepted an invalid graph")
			}
			if err := CheckGraph(&item); err == nil {
				t.Error("CheckGraph accepted an invalid graph")
			}
		})
	}
}

func TestCheckViewV15TableStyles(t *testing.T) {
	validStyles := []TableCellStyle{
		{Row: 0, Col: 0, Tone: ToneNeutral},
		{Row: 0, Col: 1, Badge: &Badge{Text: "Verified", Tone: TonePositive}},
	}
	table := Component{
		Type: ComponentTable, Sortable: true,
		Columns: []TableColumn{{Title: "Batch"}, {Title: "Check"}},
		Rows:    [][]string{{"B", "Complete"}}, CellStyles: validStyles,
	}
	view := View{Fallback: "Batch B passed.", Sections: []Section{{Items: []Component{table}}}}
	raw, err := json.Marshal(&view)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParseAssistantView(raw); err != nil {
		t.Fatalf("valid table with indexes at zero did not round-trip: %v", err)
	}

	for _, tc := range []struct {
		name   string
		styles []TableCellStyle
	}{
		{"duplicate coordinates", []TableCellStyle{validStyles[0], validStyles[0]}},
		{"row out of bounds", []TableCellStyle{{Row: 1, Tone: ToneCaution}}},
		{"column out of bounds", []TableCellStyle{{Col: 2, Tone: ToneCaution}}},
		{"negative row", []TableCellStyle{{Row: -1, Tone: ToneCaution}}},
		{"negative column", []TableCellStyle{{Col: -1, Tone: ToneCaution}}},
		{"empty style", []TableCellStyle{{}}},
		{"unknown tone", []TableCellStyle{{Tone: "violet"}}},
		{"empty badge", []TableCellStyle{{Badge: &Badge{}}}},
		{"badge tone and color", []TableCellStyle{{Badge: &Badge{Text: "Tested", Tone: TonePositive, Color: ColorGreen}}}},
		{"badge tone binding and color", []TableCellStyle{{Badge: &Badge{
			Text: "Tested", Color: ColorGreen, Bindings: ExprBindings{"tone": json.RawMessage(`{"$expr":["if",true,"positive","neutral"]}`)},
		}}}},
		{"invalid badge expression", []TableCellStyle{{Badge: &Badge{
			Bindings: ExprBindings{"text": json.RawMessage(`{"$expr":["unknown"]}`)},
		}}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			view.Sections[0].Items[0].CellStyles = tc.styles
			if err := CheckView(&view); err == nil {
				t.Fatal("accepted invalid cell style")
			}
		})
	}
}
