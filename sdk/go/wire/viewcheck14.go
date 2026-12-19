package wire

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

const (
	// CellStripCellsMost bounds the number of cells in a cell_strip component.
	CellStripCellsMost = 64
	// MatrixGridColumnsMost bounds the number of columns in a matrix_grid component.
	MatrixGridColumnsMost = 16
	// MatrixGridCellsMost bounds the number of cells in a matrix_grid component.
	MatrixGridCellsMost = 256
	// DiagramNodesMost bounds the number of top-level nodes in a diagram component.
	DiagramNodesMost = 128
	// DiagramChildrenMost bounds the number of children in a diagram group node.
	DiagramChildrenMost = 64
	// DiagramDepthMost bounds the recursive group nesting depth in a diagram component.
	DiagramDepthMost = 16
	// DiagramPathMost bounds the length of an SVG path d string.
	DiagramPathMost = 4096
	// FormulaTermsMost bounds the number of top-level terms in a formula component.
	FormulaTermsMost = 32
	// FormulaChildrenMost bounds nested num/den/children arrays in a formula term.
	FormulaChildrenMost = 16
	// FormulaDepthMost bounds recursive nesting depth in a formula component.
	FormulaDepthMost = 8
)

// checkViewV14 validates View-level UI v14 properties (Model, DisplayMode, and Action.Set / Action.ValueBindings).
func checkViewV14(v *View) error {
	if v.DisplayMode != "" && !slices.Contains(ViewDisplayModes, v.DisplayMode) {
		return fmt.Errorf("display_mode: unknown mode %q", v.DisplayMode)
	}
	if err := CheckDataModel(v.Model); err != nil {
		return err
	}
	for _, a := range Actions(v) {
		if err := checkActionV14(a); err != nil {
			return fmt.Errorf("action %s: %w", a.ID, err)
		}
	}
	return nil
}

func checkActionV14(a *Action) error {
	if a == nil {
		return nil
	}
	if len(a.Values)+len(a.ValueBindings) > 8 {
		return errors.New("values: at most 8 entries")
	}
	for k, raw := range a.ValueBindings {
		if err := CheckExprCall(raw); err != nil {
			return fmt.Errorf("values.%s: %w", k, err)
		}
	}
	if a.Set != nil {
		if len(a.Set.AdditionalProperties) == 0 || len(a.Set.AdditionalProperties) > SetActionKeysMost {
			return fmt.Errorf("set: must mutate 1..%d keys", SetActionKeysMost)
		}
		if a.Confirm != "" {
			return errors.New("set: cannot combine with confirm")
		}
		if a.Submit {
			return errors.New("set: cannot combine with submit")
		}
		for k, raw := range a.Set.AdditionalProperties {
			if k == "" || utf8.RuneCountInString(k) > 64 {
				return fmt.Errorf("set.%s: key must be 1..64 characters", k)
			}
			if isForbiddenProtoKey(k) {
				return fmt.Errorf("set.%s: forbidden prototype-chain key", k)
			}
			if err := CheckExprNode(raw); err != nil {
				return fmt.Errorf("set.%s: %w", k, err)
			}
		}
	}
	return nil
}

// checkV14 validates UI v14 components and $expr bindings on both existing and v14 components.
func (p *pageCheck) checkV14(e *Component) error {
	for k, raw := range e.Bindings {
		if err := CheckExprCall(raw); err != nil {
			return fmt.Errorf("%s: %w", k, err)
		}
	}
	if err := checkBadgeV14(e.Badge, "badge"); err != nil {
		return err
	}
	for idx := range e.Badges {
		if err := checkBadgeV14(&e.Badges[idx], fmt.Sprintf("badges[%d]", idx)); err != nil {
			return err
		}
	}
	for idx := range e.Tiles {
		if err := checkBadgeV14(e.Tiles[idx].Badge, fmt.Sprintf("tiles[%d].badge", idx)); err != nil {
			return err
		}
	}
	for idx := range e.Nodes {
		if err := checkBadgeV14(e.Nodes[idx].Badge, fmt.Sprintf("nodes[%d].badge", idx)); err != nil {
			return err
		}
	}
	for idx := range e.Entries {
		if err := checkBadgeV14(e.Entries[idx].Badge, fmt.Sprintf("entries[%d].badge", idx)); err != nil {
			return err
		}
	}
	for idx := range e.Comments {
		if err := checkBadgeV14(e.Comments[idx].Badge, fmt.Sprintf("comments[%d].badge", idx)); err != nil {
			return err
		}
	}
	for idx := range e.Threads {
		for cIdx := range e.Threads[idx].Comments {
			if err := checkBadgeV14(e.Threads[idx].Comments[cIdx].Badge, fmt.Sprintf("threads[%d].comments[%d].badge", idx, cIdx)); err != nil {
				return err
			}
		}
	}
	for idx := range e.Stats {
		for k, raw := range e.Stats[idx].Bindings {
			if err := CheckExprCall(raw); err != nil {
				return fmt.Errorf("stat %d.%s: %w", idx, k, err)
			}
		}
	}
	switch e.Type {
	case ComponentCellStrip:
		return CheckCellStrip(e)
	case ComponentMatrixGrid:
		return CheckMatrixGrid(e)
	case ComponentDiagram:
		return CheckDiagram(e)
	case ComponentFormula:
		return CheckFormula(e)
	case ComponentControlBar:
		return CheckControlBar(e)
	default:
		return nil
	}
}

// CheckCellStrip validates a UI v14 cell_strip component.
func CheckCellStrip(e *Component) error {
	if len(e.Cells) < 1 || len(e.Cells) > CellStripCellsMost {
		return fmt.Errorf("cell_strip: 1..%d cells required", CellStripCellsMost)
	}
	for i := range e.Cells {
		if err := checkCellItem(&e.Cells[i]); err != nil {
			return fmt.Errorf("cells[%d]: %w", i, err)
		}
	}
	return nil
}

// CheckMatrixGrid validates a UI v14 matrix_grid component.
func CheckMatrixGrid(e *Component) error {
	if e.MatrixColumns < 1 || e.MatrixColumns > MatrixGridColumnsMost {
		return fmt.Errorf("matrix_grid: columns must be 1..%d", MatrixGridColumnsMost)
	}
	if len(e.RowLabels) > MatrixGridColumnsMost {
		return fmt.Errorf("matrix_grid: at most %d row_labels", MatrixGridColumnsMost)
	}
	for i, lbl := range e.RowLabels {
		if err := checkBindableStringRaw(lbl, false); err != nil {
			return fmt.Errorf("row_labels[%d]: %w", i, err)
		}
	}
	if len(e.ColLabels) > MatrixGridColumnsMost {
		return fmt.Errorf("matrix_grid: at most %d col_labels", MatrixGridColumnsMost)
	}
	for i, lbl := range e.ColLabels {
		if err := checkBindableStringRaw(lbl, false); err != nil {
			return fmt.Errorf("col_labels[%d]: %w", i, err)
		}
	}
	if len(e.Cells) < 1 || len(e.Cells) > MatrixGridCellsMost {
		return fmt.Errorf("matrix_grid: 1..%d cells required", MatrixGridCellsMost)
	}
	for i := range e.Cells {
		if err := checkCellItem(&e.Cells[i]); err != nil {
			return fmt.Errorf("cells[%d]: %w", i, err)
		}
	}
	return nil
}

func checkCellItem(c *CellItem) error {
	if c.ID != "" && utf8.RuneCountInString(c.ID.String()) > 64 {
		return errors.New("id: at most 64 characters")
	}
	if err := checkBindableStringRaw(c.Label, true); err != nil {
		return fmt.Errorf("label: %w", err)
	}
	if c.Value != nil {
		if err := checkBindableStringRaw(*c.Value, false); err != nil {
			return fmt.Errorf("value: %w", err)
		}
	}
	hasLiteralTone, hasLiteralColor := false, false
	if c.Tone != nil {
		lit, err := checkBindableEnumRaw(*c.Tone, Tones)
		if err != nil {
			return fmt.Errorf("tone: %w", err)
		}
		hasLiteralTone = lit
	}
	if c.Color != nil {
		lit, err := checkBindableEnumRaw(*c.Color, Colors)
		if err != nil {
			return fmt.Errorf("color: %w", err)
		}
		hasLiteralColor = lit
	}
	if hasLiteralTone && hasLiteralColor {
		return errors.New("a tone or a color, not both")
	}
	if c.Active != nil {
		if err := checkBindableBoolRaw(*c.Active); err != nil {
			return fmt.Errorf("active: %w", err)
		}
	}
	if c.WidthRatio != nil {
		if err := checkBindableNumberRaw(*c.WidthRatio); err != nil {
			return fmt.Errorf("width_ratio: %w", err)
		}
	}
	return nil
}

// CheckDiagram validates a UI v14 declarative vector diagram component.
func CheckDiagram(e *Component) error {
	if n := utf8.RuneCountInString(e.Alt); n < 1 || n > 300 {
		return errors.New("diagram: alt must be 1..300 characters")
	}
	if len(e.ViewBox) != 4 {
		return errors.New("diagram: view_box requires [x, y, w, h]")
	}
	for i, v := range e.ViewBox {
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return fmt.Errorf("diagram: view_box[%d] must be finite", i)
		}
	}
	if e.ViewBox[2] <= 0 || e.ViewBox[3] <= 0 {
		return errors.New("diagram: view_box width and height must be positive")
	}
	if e.Aspect != "" && !slices.Contains(ImageAspects, e.Aspect) {
		return fmt.Errorf("diagram: unknown aspect %q", e.Aspect)
	}
	if len(e.DiagramNodes) < 1 || len(e.DiagramNodes) > DiagramNodesMost {
		return fmt.Errorf("diagram: 1..%d nodes required", DiagramNodesMost)
	}
	totalNodes := 0
	for i := range e.DiagramNodes {
		if err := checkDiagramNode(&e.DiagramNodes[i], 1, &totalNodes); err != nil {
			return fmt.Errorf("nodes[%d]: %w", i, err)
		}
	}
	return nil
}

func checkDiagramNode(n *DiagramNode, depth int, total *int) error {
	if depth > DiagramDepthMost {
		return fmt.Errorf("nesting depth exceeds %d", DiagramDepthMost)
	}
	*total++
	if *total > DiagramNodesMost*4 {
		return errors.New("diagram node count limit exceeded")
	}
	if !slices.Contains(DiagramNodeKinds, n.Kind) {
		return fmt.Errorf("unknown kind %q", n.Kind)
	}
	if n.TextAnchor != "" && !slices.Contains(DiagramTextAnchors, n.TextAnchor) {
		return fmt.Errorf("unknown text_anchor %q", n.TextAnchor)
	}
	if n.D != "" {
		if utf8.RuneCountInString(n.D) > DiagramPathMost {
			return fmt.Errorf("d: exceeds %d characters", DiagramPathMost)
		}
		if containsForbiddenDiagramContent(n.D) {
			return errors.New("d: forbidden markup or external reference")
		}
	}
	for name, ptr := range map[string]*BindableNumber{
		"x": n.X, "y": n.Y, "x2": n.X2, "y2": n.Y2,
		"w": n.W, "h": n.H, "r": n.R, "rx": n.Rx,
		"stroke_width": n.StrokeWidth, "opacity": n.Opacity,
	} {
		if ptr != nil {
			if err := checkBindableNumberRaw(*ptr); err != nil {
				return fmt.Errorf("%s: %w", name, err)
			}
		}
	}
	if n.Text != nil {
		if err := checkBindableStringRaw(*n.Text, false); err != nil {
			return fmt.Errorf("text: %w", err)
		}
	}
	fillLitTone, fillLitColor := false, false
	if n.FillTone != nil {
		lit, err := checkBindableEnumRaw(*n.FillTone, Tones)
		if err != nil {
			return fmt.Errorf("fill_tone: %w", err)
		}
		fillLitTone = lit
	}
	if n.FillColor != nil {
		lit, err := checkBindableEnumRaw(*n.FillColor, Colors)
		if err != nil {
			return fmt.Errorf("fill_color: %w", err)
		}
		fillLitColor = lit
	}
	if fillLitTone && fillLitColor {
		return errors.New("fill_tone and fill_color cannot both be set")
	}
	strokeLitTone, strokeLitColor := false, false
	if n.StrokeTone != nil {
		lit, err := checkBindableEnumRaw(*n.StrokeTone, Tones)
		if err != nil {
			return fmt.Errorf("stroke_tone: %w", err)
		}
		strokeLitTone = lit
	}
	if n.StrokeColor != nil {
		lit, err := checkBindableEnumRaw(*n.StrokeColor, Colors)
		if err != nil {
			return fmt.Errorf("stroke_color: %w", err)
		}
		strokeLitColor = lit
	}
	if strokeLitTone && strokeLitColor {
		return errors.New("stroke_tone and stroke_color cannot both be set")
	}
	if len(n.Children) > DiagramChildrenMost {
		return fmt.Errorf("children: at most %d nodes", DiagramChildrenMost)
	}
	for i := range n.Children {
		if err := checkDiagramNode(&n.Children[i], depth+1, total); err != nil {
			return fmt.Errorf("children[%d]: %w", i, err)
		}
	}
	return nil
}

func containsForbiddenDiagramContent(s string) bool {
	low := strings.ToLower(s)
	for _, bad := range []string{"<script", "</script", "foreignobject", "javascript:", "href", "url(", "<", ">"} {
		if strings.Contains(low, bad) {
			return true
		}
	}
	return false
}

// CheckFormula validates a UI v14 structured formula component.
func CheckFormula(e *Component) error {
	if len(e.Terms) < 1 || len(e.Terms) > FormulaTermsMost {
		return fmt.Errorf("formula: 1..%d terms required", FormulaTermsMost)
	}
	for i := range e.Terms {
		if err := checkFormulaTerm(&e.Terms[i], 1); err != nil {
			return fmt.Errorf("terms[%d]: %w", i, err)
		}
	}
	return nil
}

func checkFormulaTerm(t *FormulaTerm, depth int) error {
	if depth > FormulaDepthMost {
		return fmt.Errorf("nesting depth exceeds %d", FormulaDepthMost)
	}
	if !slices.Contains(FormulaTermKinds, t.Kind) {
		return fmt.Errorf("unknown kind %q", t.Kind)
	}
	if t.Text != nil {
		if err := checkBindableStringRaw(*t.Text, false); err != nil {
			return fmt.Errorf("text: %w", err)
		}
	}
	if t.Sub != nil {
		if err := checkBindableStringRaw(*t.Sub, false); err != nil {
			return fmt.Errorf("sub: %w", err)
		}
	}
	if t.Sup != nil {
		if err := checkBindableStringRaw(*t.Sup, false); err != nil {
			return fmt.Errorf("sup: %w", err)
		}
	}
	hasTone, hasColor := false, false
	if t.Tone != nil {
		lit, err := checkBindableEnumRaw(*t.Tone, Tones)
		if err != nil {
			return fmt.Errorf("tone: %w", err)
		}
		hasTone = lit
	}
	if t.Color != nil {
		lit, err := checkBindableEnumRaw(*t.Color, Colors)
		if err != nil {
			return fmt.Errorf("color: %w", err)
		}
		hasColor = lit
	}
	if hasTone && hasColor {
		return errors.New("a tone or a color, not both")
	}
	if len(t.Num) > FormulaChildrenMost || len(t.Den) > FormulaChildrenMost || len(t.Children) > FormulaChildrenMost {
		return fmt.Errorf("nested terms exceed %d", FormulaChildrenMost)
	}
	switch t.Kind {
	case FormulaTermKindFraction:
		if len(t.Num) == 0 || len(t.Den) == 0 {
			return errors.New("fraction requires non-empty num and den")
		}
	case FormulaTermKindGroup:
		if len(t.Children) == 0 {
			return errors.New("group requires non-empty children")
		}
	case FormulaTermKindSymbol, FormulaTermKindOp, FormulaTermKindValue:
		if t.Text == nil {
			return fmt.Errorf("%s requires text", t.Kind)
		}
	}
	for i := range t.Num {
		if err := checkFormulaTerm(&t.Num[i], depth+1); err != nil {
			return fmt.Errorf("num[%d]: %w", i, err)
		}
	}
	for i := range t.Den {
		if err := checkFormulaTerm(&t.Den[i], depth+1); err != nil {
			return fmt.Errorf("den[%d]: %w", i, err)
		}
	}
	for i := range t.Children {
		if err := checkFormulaTerm(&t.Children[i], depth+1); err != nil {
			return fmt.Errorf("children[%d]: %w", i, err)
		}
	}
	return nil
}

// CheckControlBar validates a UI v14 client-local reactive control_bar component.
func CheckControlBar(e *Component) error {
	if !slices.Contains(ControlBarKinds, e.Kind) {
		return fmt.Errorf("control_bar: kind must be pills or slider, got %q", e.Kind)
	}
	if n := utf8.RuneCountInString(e.Bind); n < 1 || n > 64 {
		return errors.New("control_bar: bind must be 1..64 characters")
	}
	if isForbiddenProtoKey(e.Bind) {
		return fmt.Errorf("control_bar: forbidden prototype-chain bind key %q", e.Bind)
	}
	if utf8.RuneCountInString(e.Label) > 80 {
		return errors.New("control_bar: label exceeds 80 characters")
	}
	if utf8.RuneCountInString(e.Unit) > 16 {
		return errors.New("control_bar: unit exceeds 16 characters")
	}
	switch e.Kind {
	case ControlBarKindPills:
		if len(e.Options) < 2 || len(e.Options) > 8 {
			return errors.New("control_bar pills: 2..8 options required")
		}
		for i, opt := range e.Options {
			if n := utf8.RuneCountInString(opt.Label); n < 1 || n > 40 {
				return fmt.Errorf("options[%d].label: must be 1..40 characters", i)
			}
			if err := checkControlBarValue(opt.Value); err != nil {
				return fmt.Errorf("options[%d].value: %w", i, err)
			}
		}
	case ControlBarKindSlider:
		if e.Min == nil || e.Max == nil {
			return errors.New("control_bar slider: min and max are required")
		}
		if math.IsNaN(*e.Min) || math.IsInf(*e.Min, 0) || math.IsNaN(*e.Max) || math.IsInf(*e.Max, 0) {
			return errors.New("control_bar slider: min and max must be finite")
		}
		if *e.Min >= *e.Max {
			return errors.New("control_bar slider: min must be less than max")
		}
		if e.Step != nil {
			if math.IsNaN(*e.Step) || math.IsInf(*e.Step, 0) || *e.Step <= 0 {
				return errors.New("control_bar slider: step must be finite and > 0")
			}
		}
	}
	return nil
}

func checkControlBarValue(raw ControlBarValue) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return errors.New("value is required")
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return err
	}
	switch x := v.(type) {
	case bool:
		return nil
	case string:
		if utf8.RuneCountInString(x) > DataModelStringMost {
			return fmt.Errorf("string exceeds %d characters", DataModelStringMost)
		}
		return nil
	case json.Number:
		f, err := strconv.ParseFloat(x.String(), 64)
		if err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
			return errors.New("non-finite number")
		}
		return nil
	default:
		return errors.New("option value must be string, number, or boolean")
	}
}

func checkBindableStringRaw(raw BindableString, nonEmpty bool) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		if nonEmpty {
			return errors.New("must not be empty")
		}
		return nil
	}
	if trimmed[0] == '{' {
		return CheckExprCall(json.RawMessage(trimmed))
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return errors.New("must be a string or $expr object")
	}
	if nonEmpty && utf8.RuneCountInString(s) < 1 {
		return errors.New("must not be empty")
	}
	if utf8.RuneCountInString(s) > DataModelStringMost {
		return fmt.Errorf("exceeds %d characters", DataModelStringMost)
	}
	return nil
}

func checkBindableNumberRaw(raw BindableNumber) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' {
		return CheckExprCall(json.RawMessage(trimmed))
	}
	var f float64
	if err := json.Unmarshal(trimmed, &f); err != nil || math.IsNaN(f) || math.IsInf(f, 0) {
		return errors.New("must be a finite number or $expr object")
	}
	return nil
}

func checkBindableBoolRaw(raw BindableBoolean) error {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return nil
	}
	if trimmed[0] == '{' {
		return CheckExprCall(json.RawMessage(trimmed))
	}
	var b bool
	if err := json.Unmarshal(trimmed, &b); err != nil {
		return errors.New("must be a boolean or $expr object")
	}
	return nil
}

func checkBindableEnumRaw(raw json.RawMessage, allowed []string) (isLiteral bool, err error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 {
		return false, nil
	}
	if trimmed[0] == '{' {
		return false, CheckExprCall(trimmed)
	}
	var s string
	if err := json.Unmarshal(trimmed, &s); err != nil {
		return false, errors.New("must be an enum string or $expr object")
	}
	if !slices.Contains(allowed, s) {
		return false, fmt.Errorf("unknown value %q", s)
	}
	return true, nil
}

func checkBadgeV14(b *Badge, prefix string) error {
	if b == nil {
		return nil
	}
	for k, raw := range b.Bindings {
		if err := CheckExprCall(raw); err != nil {
			return fmt.Errorf("%s.%s: %w", prefix, k, err)
		}
	}
	return nil
}

func badgeHasV14(b *Badge) bool {
	return b != nil && len(b.Bindings) > 0
}

// HasV14Features reports whether v relies on UI v14 features (View.model, v14 components, Action.set, or $expr bindings).
func HasV14Features(v *View) bool {
	if v == nil {
		return false
	}
	if v.Model != nil && len(v.Model.AdditionalProperties) > 0 {
		return true
	}
	for _, s := range v.Sections {
		for _, e := range s.Items {
			if ComponentSince[e.Type] >= 14 || len(e.Bindings) > 0 {
				return true
			}
			for _, st := range e.Stats {
				if len(st.Bindings) > 0 {
					return true
				}
			}
			if badgeHasV14(e.Badge) {
				return true
			}
			for k := range e.Badges {
				if badgeHasV14(&e.Badges[k]) {
					return true
				}
			}
			for k := range e.Tiles {
				if badgeHasV14(e.Tiles[k].Badge) {
					return true
				}
			}
			for k := range e.Nodes {
				if badgeHasV14(e.Nodes[k].Badge) {
					return true
				}
			}
			for k := range e.Entries {
				if badgeHasV14(e.Entries[k].Badge) {
					return true
				}
			}
			for k := range e.Comments {
				if badgeHasV14(e.Comments[k].Badge) {
					return true
				}
			}
			for k := range e.Threads {
				for m := range e.Threads[k].Comments {
					if badgeHasV14(e.Threads[k].Comments[m].Badge) {
						return true
					}
				}
			}
		}
	}
	for _, a := range Actions(v) {
		if a.Set != nil && len(a.Set.AdditionalProperties) > 0 || len(a.ValueBindings) > 0 {
			return true
		}
	}
	for _, page := range v.Pages {
		p := page
		if HasV14Features(&p) {
			return true
		}
	}
	return false
}

// NeedsV14Fallback reports whether a legacy client at uiVersion < 14 must degrade an assistant card to its
// plain-text fallback because its core interactivity relies on UI v14 reactive state or primitives.
func NeedsV14Fallback(v *View, uiVersion int) bool {
	return uiVersion < 14 && HasV14Features(v)
}
