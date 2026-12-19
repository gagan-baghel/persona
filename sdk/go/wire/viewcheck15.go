package wire

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"
)

// Tone validates semantic role colors against the values defined by the View schema.
// Existing fields continue to carry role colors as strings.
type Tone string

func (tone Tone) Valid() bool {
	return slices.Contains(Tones, string(tone))
}

func checkComponentV15(e *Component, model *DataModel) error {
	if err := checkVisibleV15(e.Visible, model); err != nil {
		return fmt.Errorf("visible: %w", err)
	}
	if e.Type == ComponentTable {
		return checkTableStylesV15(e)
	}
	return nil
}

func checkVisibleV15(visible *BindableBoolean, model *DataModel) error {
	if visible == nil {
		return nil
	}
	raw := bytes.TrimSpace(*visible)
	if len(raw) == 0 || raw[0] != '{' {
		return checkBindableBoolRaw(*visible)
	}
	arr, err := parseExprCall(raw)
	if err != nil {
		return err
	}
	nodes := 0
	if err := checkExprArray(arr, 1, &nodes, false); err != nil {
		return err
	}
	return checkVisibleModelKeys(arr, model, false)
}

// checkVisibleModelKeys uses the validated expression tree to check the root of every get call.
// Once a root is declared, its properties and array indices may vary with the local state.
func checkVisibleModelKeys(value any, model *DataModel, inMapItem bool) error {
	switch v := value.(type) {
	case []any:
		op := v[0]
		args := v[1:]
		if op == ExprOpGet {
			path, ok := args[0].(string)
			if !ok {
				return errors.New("get requires a literal model key")
			}
			if path == "$item" {
				if !inMapItem {
					return errors.New("get can only read $item inside map")
				}
			} else {
				key, _, _ := strings.Cut(path, ".")
				if model == nil {
					return fmt.Errorf("get references undeclared model key %q", key)
				}
				if _, declared := model.AdditionalProperties[key]; !declared {
					return fmt.Errorf("get references undeclared model key %q", key)
				}
			}
		}
		for i, arg := range args {
			if err := checkVisibleModelKeys(arg, model, inMapItem || op == ExprOpMap && i == 1); err != nil {
				return err
			}
		}
	case map[string]any:
		for _, arg := range v {
			if err := checkVisibleModelKeys(arg, model, inMapItem); err != nil {
				return err
			}
		}
	}
	return nil
}

func checkGraphV15(e *Component, nodes map[string]bool, edges map[[2]string]bool) error {
	for i, edge := range e.Edges {
		if utf8.RuneCountInString(edge.Label) > 40 {
			return fmt.Errorf("edges[%d].label: at most 40 characters", i)
		}
		if edge.Tone != "" && !Tone(edge.Tone).Valid() {
			return fmt.Errorf("edges[%d].tone: unknown tone %q", i, edge.Tone)
		}
	}
	if len(e.Steps) > 20 {
		return errors.New("steps: at most 20 entries")
	}
	for i, step := range e.Steps {
		if err := checkGraphStepV15(step, nodes, edges); err != nil {
			return fmt.Errorf("steps[%d]: %w", i, err)
		}
	}
	return nil
}

func checkGraphStepV15(step GraphStep, nodes map[string]bool, edges map[[2]string]bool) error {
	if strings.TrimSpace(step.Title) == "" || utf8.RuneCountInString(step.Title) > 120 {
		return errors.New("title: 1 to 120 characters required")
	}
	if utf8.RuneCountInString(step.Detail) > 500 {
		return errors.New("detail: at most 500 characters")
	}
	if len(step.Nodes) > 60 || len(step.Edges) > 120 {
		return errors.New("a step has at most 60 nodes and 120 edges")
	}
	seenNodes := make(map[string]bool, len(step.Nodes))
	for _, node := range step.Nodes {
		if !nodes[node] {
			return fmt.Errorf("nodes: unknown node %q", node)
		}
		if seenNodes[node] {
			return fmt.Errorf("nodes: node %q occurs twice", node)
		}
		seenNodes[node] = true
	}
	seenEdges := make(map[[2]string]bool, len(step.Edges))
	for _, edge := range step.Edges {
		pair := [2]string{edge.From, edge.To}
		if !edges[pair] {
			return fmt.Errorf("edges: unknown edge from %q to %q", edge.From, edge.To)
		}
		if seenEdges[pair] {
			return fmt.Errorf("edges: edge from %q to %q occurs twice", edge.From, edge.To)
		}
		seenEdges[pair] = true
	}
	return nil
}

func checkTableStylesV15(e *Component) error {
	seen := make(map[[2]int]bool, len(e.CellStyles))
	for i, style := range e.CellStyles {
		if style.Row < 0 || style.Row >= len(e.Rows) || style.Col < 0 || style.Col >= len(e.Columns) {
			return fmt.Errorf("cell_styles[%d]: cell (%d, %d) is out of bounds", i, style.Row, style.Col)
		}
		cell := [2]int{style.Row, style.Col}
		if seen[cell] {
			return fmt.Errorf("cell_styles[%d]: cell (%d, %d) occurs twice", i, style.Row, style.Col)
		}
		seen[cell] = true
		if style.Tone == "" && style.Badge == nil {
			return fmt.Errorf("cell_styles[%d]: a tone or badge is required", i)
		}
		if style.Tone != "" && !Tone(style.Tone).Valid() {
			return fmt.Errorf("cell_styles[%d].tone: unknown tone %q", i, style.Tone)
		}
		if badge := style.Badge; badge != nil {
			if err := checkTableBadgeV15(badge); err != nil {
				return fmt.Errorf("cell_styles[%d].badge: %w", i, err)
			}
		}
	}
	return nil
}

func checkTableBadgeV15(badge *Badge) error {
	if strings.TrimSpace(badge.Text) == "" && len(badge.Bindings["text"]) == 0 {
		return errors.New("text: a label is required")
	}
	if (badge.Tone != "" || len(badge.Bindings["tone"]) > 0) && (badge.Color != "" || len(badge.Bindings["color"]) > 0) {
		return errors.New("a badge has a tone or a color, not both")
	}
	return checkBadgeV14(badge, "badge")
}
