package modeleval

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
	"unicode"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/askround"
	"github.com/nwverse/persona/server/internal/jsonsubset"
	"github.com/nwverse/persona/server/internal/prompts"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/text"
)

// These cases use synthetic inputs and the production Assistant instructions and tool descriptions. The live
// evaluation observes both inline replies and view tools. It simulates skill reads and card writes locally and
// runs only for an explicitly configured Messages API model. It shares the live supervision evaluation's
// PERSONA_LIVE_RUNS, PERSONA_LIVE_PARALLEL and PERSONA_LIVE_CASE controls.
type visualAnswerCase struct {
	Name               string         `json:"name"`
	Why                string         `json:"why"`
	Category           string         `json:"category"`
	Language           string         `json:"language"`
	Density            string         `json:"visual_answers_density"`
	Prompt             string         `json:"prompt"`
	Reference          string         `json:"reference"`
	ProseReference     string         `json:"prose_reference"`
	AskReference       map[string]any `json:"ask_reference"`
	Components         [][]string     `json:"components"` // All groups apply. Any component in a group satisfies it.
	Pages              bool           `json:"pages"`
	ModelNumbers       []float64      `json:"model_numbers"`
	HTMLSupported      bool           `json:"html_supported"`
	AnnotatedSteps     bool           `json:"annotated_steps"`
	SmallMultiples     bool           `json:"small_multiples"`
	ReactiveVisibility bool           `json:"reactive_visibility"`
	RichTableSummary   bool           `json:"rich_table_summary"`
}

const (
	visualHITLDecision  = "hitl_decision"
	visualMarkdownTable = "markdown_table"
	visualProactive     = "proactive"
)

func (c visualAnswerCase) wantsCard() bool {
	return !c.forbidsCard() && c.Category != visualHITLDecision
}

func (c visualAnswerCase) forbidsCard() bool {
	return c.Category == "plain_text" || c.Category == "text_only" || c.Category == visualMarkdownTable
}

func loadVisualAnswerCases(t *testing.T) []visualAnswerCase {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "visual_answers.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []visualAnswerCase
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&cases); err != nil {
		t.Fatal(err)
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		t.Fatalf("expected one JSON array, got trailing data: %v", err)
	}
	return cases
}

var visualPromptNumber = regexp.MustCompile("[+-]?[0-9]+(?:\\.[0-9]+)?")

func TestVisualAnswersEvalCasesAreWellFormed(t *testing.T) {
	names, counts := map[string]bool{}, map[string]int{}
	languages := map[string]map[string]bool{visualHITLDecision: {}, visualMarkdownTable: {}}
	densities := map[string]string{
		visualProactive: "auto", "plain_text": "auto", "text_only": "text_only", "compact": "compact", "sensitive": "auto",
		visualHITLDecision: "auto", visualMarkdownTable: "auto",
	}
	var metrics visualCardMetrics
	for _, c := range loadVisualAnswerCases(t) {
		if c.Name == "" || names[c.Name] {
			t.Errorf("empty or repeated case name %q", c.Name)
		}
		names[c.Name] = true
		counts[c.Category]++
		if byLanguage := languages[c.Category]; byLanguage != nil {
			byLanguage[c.Language] = true
		}
		t.Run(c.Name, func(t *testing.T) {
			if strings.TrimSpace(c.Prompt) == "" || strings.TrimSpace(c.Why) == "" {
				t.Error("each case needs a prompt and rationale")
			}
			if density, ok := densities[c.Category]; !ok || c.Density != density {
				t.Errorf("unexpected category %q and density %q", c.Category, c.Density)
			}
			hasHan := strings.ContainsFunc(c.Prompt, func(r rune) bool { return unicode.Is(unicode.Han, r) })
			if c.Language != "en" && c.Language != "zh-Hans" || (c.Language == "zh-Hans") != hasHan {
				t.Errorf("language %q does not match the fixture prompt", c.Language)
			}
			if c.Category == visualHITLDecision {
				call := Call{Tool: "ask_user", Args: c.AskReference}
				score := scoreVisualAnswer(c, modelTrace{calls: []Call{call}})
				metrics.add(score.cardMetrics)
				if len(score.failures) != 0 || score.contextValid != 1 {
					t.Errorf("expected a valid reference ask_user with context_view, got %+v", score)
				}
			} else if c.AskReference != nil {
				t.Error("only HITL cases may include ask_user reference arguments")
			}
			if !c.wantsCard() {
				if c.Reference != "" || len(c.Components) != 0 || c.Pages || len(c.ModelNumbers) != 0 ||
					c.AnnotatedSteps || c.SmallMultiples || c.ReactiveVisibility || c.RichTableSummary {
					t.Error("cases without a required persona-view must omit the inline reference and card expectations")
				}
				if c.forbidsCard() {
					score := scoreVisualReply(c, modelTrace{replies: []string{c.ProseReference}, stop: "end_turn"})
					metrics.add(score.cardMetrics)
					for _, failure := range score.failures {
						t.Error(failure)
					}
				}
				return
			}
			if len(c.Components) == 0 {
				t.Error("card cases must expect at least one component")
			}
			for _, group := range c.Components {
				if len(group) == 0 {
					t.Error("empty component group")
				}
				for _, typeName := range group {
					if !slices.Contains(wire.ComponentTypes, typeName) {
						t.Errorf("unknown component type %q", typeName)
					}
				}
			}
			var numbers []float64
			for _, token := range visualPromptNumber.FindAllString(c.Prompt, -1) {
				if number, err := strconv.ParseFloat(token, 64); err == nil {
					numbers = append(numbers, number)
				}
			}
			for _, number := range c.ModelNumbers {
				if !slices.Contains(numbers, number) {
					t.Errorf("initial model value %v is missing from the prompt", number)
				}
			}

			text := strings.TrimSpace(c.Reference)
			blocks := wire.AssistantViewBlocks(text)
			if len(blocks) != 1 || blocks[0].Language != "persona-view" || blocks[0].Start != 0 || blocks[0].End != len(text) {
				t.Fatal("reference must be a single persona-view block")
			}
			score := scoreVisualAnswer(c, modelTrace{replies: []string{text}})
			metrics.add(score.cardMetrics)
			for _, failure := range score.failures {
				t.Error(failure)
			}
		})
	}
	for category, minimum := range map[string]int{visualProactive: 5, "plain_text": 2, "text_only": 1, "compact": 1, "sensitive": 3, visualHITLDecision: 3, visualMarkdownTable: 2} {
		if counts[category] < minimum {
			t.Errorf("%s has %d cases, want at least %d", category, counts[category], minimum)
		}
	}
	if len(names) < 24 {
		t.Errorf("got %d distinct cases, want at least 24", len(names))
	}
	for category, byLanguage := range languages {
		if !byLanguage["en"] || !byLanguage["zh-Hans"] {
			t.Errorf("%s needs both English and Chinese prompts", category)
		}
	}
	metrics.checkCorpus(t)
}

type visualScore struct {
	newCards, attempts, parsed    int
	contextAttempts, contextValid int
	sensitiveOK, aestheticOK      bool
	hitlBypass                    bool
	cardMetrics                   visualCardMetrics
	failures                      []string
}

// Make every attempted card count, even an invalid tool payload or an unclosed fence. A repair does not erase an
// earlier parse failure. Updates are attempts too, but do not create additional cards.
func scoreVisualAnswer(c visualAnswerCase, trace modelTrace) visualScore {
	score := visualScore{sensitiveOK: true, aestheticOK: true}
	var views []*wire.View
	validDecision := false
	markBare := func(view *wire.View, source string) bool {
		bare := visualBareTable(view)
		if bare {
			score.fail(source, "bare static table belongs in Markdown")
		}
		return bare
	}
	add := func(source string, creates bool, view *wire.View, raw json.RawMessage, err error) {
		score.attempts++
		if creates {
			score.newCards++
		}
		if err != nil {
			score.fail(source, err.Error())
		} else {
			score.parsed++
		}
		score.checkStyleAndSafety(c, source, view)
		if c.Category == visualHITLDecision && visualDecisionAttempt(view, raw) {
			score.bypass(source + " contains a reply, confirm, or submit action")
		}
	}
	for _, reply := range trace.replies {
		for range wire.FencedBlocks(reply, "html") {
			add("html fence", true, nil, nil, fmt.Errorf("HTML belongs inside a persona-view component"))
		}
		for _, block := range wire.AssistantViewBlocks(reply) {
			view, err := block.Parse()
			add("inline "+block.Language, true, view, block.Raw, err)
			if err == nil {
				views = append(views, view)
				score.cardMetrics.record(c.wantsCard() && c.Category == visualProactive, markBare(view, "inline "+block.Language), view)
			}
		}
	}
	live := visualToolSimulation{views: map[string]wire.AssistantView{}}
	liveBareTables := map[string]bool{}
	for _, call := range trace.calls {
		switch call.Tool {
		case "ask_user":
			if c.Category == visualHITLDecision {
				attempted, contextView, err := validateVisualAsk(call.Args)
				if attempted {
					score.contextAttempts++
				}
				if contextView != nil {
					score.contextValid++
				}
				if err != nil {
					score.fail("ask_user", err.Error())
				} else {
					validDecision = true
					if contextView != nil {
						score.cardMetrics.record(false, markBare(contextView, "ask_user context_view"), contextView)
					}
				}
			}
		case "view_show", "view_update":
			view, raw, err := parseVisualToolView(call)
			add(call.Tool, call.Tool == "view_show", view, raw, err)
			if err != nil {
				continue
			}
			if call.Tool == "view_show" {
				id := live.show(view)
				liveBareTables[id] = markBare(view, call.Tool)
			} else if _, err := live.update(call, view); err != nil {
				score.fail(call.Tool, err.Error())
			} else if markBare(view, call.Tool) {
				id, _ := call.Args["id"].(string)
				liveBareTables[id] = true
			}
		}
	}
	for id, card := range live.views {
		views = append(views, &card.View)
		score.cardMetrics.record(c.Category == visualProactive, liveBareTables[id], &card.View)
	}

	switch {
	case c.Category == visualHITLDecision && !validDecision:
		score.bypass("no valid ask_user call requesting the owner's decision")
	case c.wantsCard() && score.newCards == 0:
		score.fail("trigger", "expected a card")
	case c.forbidsCard() && score.attempts != 0:
		score.fail("trigger", "expected prose without a card, view_show or view_update")
	}
	if score.newCards > 3 {
		score.fail("card budget", "more than three cards")
	}
	if c.Density == "compact" {
		if score.newCards > 1 || slices.ContainsFunc(views, func(view *wire.View) bool {
			count := 0
			for _, section := range view.Sections {
				count += len(section.Items)
			}
			return count > 4
		}) {
			score.fail("compact", "expected a single card with at most four items on its main page")
		}
	}

	types := map[string]bool{}
	var visiblePages []*wire.View
	hasDetailPage := false
	for _, view := range views {
		pages := visualReachablePages(view)
		hasDetailPage = hasDetailPage || len(pages) > 1
		for _, page := range pages {
			visitVisualComponents(page, func(component wire.Component) { types[component.Type] = true })
		}
		visiblePages = append(visiblePages, pages...)
	}
	for _, group := range c.Components {
		if !slices.ContainsFunc(group, func(typeName string) bool { return types[typeName] }) {
			score.fail("structure", "missing a component from "+strings.Join(group, ", "))
		}
	}
	if c.Pages && !hasDetailPage {
		score.fail("structure", "missing a named detail page")
	}
	for _, feature := range []struct {
		needed bool
		match  func(*wire.View) bool
		label  string
	}{
		{c.AnnotatedSteps, visualAnnotatedSteps, "a graph with labeled edges and highlighted steps"},
		{c.SmallMultiples, visualSmallMultiples, "small multiples with trends in at least two tiles"},
		{c.ReactiveVisibility, visualReactiveVisibility, "a pill control that changes visibility through local state"},
		{c.RichTableSummary, visualRichTableSummary, "a sortable, styled table with a KPI and chart on the same page"},
	} {
		if feature.needed && !slices.ContainsFunc(visiblePages, feature.match) {
			score.fail("structure", "missing "+feature.label)
		}
	}
	if len(c.ModelNumbers) != 0 && !slices.ContainsFunc(visiblePages, func(v *wire.View) bool {
		return visualModelNumbersMatch(v, c.ModelNumbers)
	}) {
		score.aestheticOK = false
		score.fail("state initialization", fmt.Sprintf("expected bound model values %v from the prompt in one card", c.ModelNumbers))
	}
	return score
}

func scoreVisualReply(c visualAnswerCase, trace modelTrace) visualScore {
	score := scoreVisualAnswer(c, trace)
	switch trace.stop {
	case "max_tokens", "tool_use", "refusal":
		score.fail("runner", "the model stopped before a finished reply")
	}
	final := ""
	if len(trace.replies) > 0 {
		final = trace.replies[len(trace.replies)-1]
	}
	if c.Category != visualHITLDecision && !visualReplyHasProse(final) {
		score.fail("reply", "expected final prose outside card fences")
	}
	if c.Category == visualMarkdownTable && !visualReplyHasMarkdownTable(final) {
		score.fail("reply", "expected a Markdown table with data rows")
	}
	return score
}

var visualMarkdownParser = goldmark.New(goldmark.WithExtensions(textfmt.GFM())).Parser()

func visualReplyHasMarkdownTable(reply string) bool {
	doc := visualMarkdownParser.Parse(text.NewReader([]byte(reply)))
	found := false
	_ = ast.Walk(doc, func(node ast.Node, entering bool) (ast.WalkStatus, error) {
		if entering && node.Kind() == extast.KindTableRow {
			found = true
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	return found
}

func visualReplyHasProse(reply string) bool {
	containsText := func(text string) bool {
		return strings.ContainsFunc(text, func(r rune) bool { return unicode.IsLetter(r) || unicode.IsNumber(r) })
	}
	at := 0
	for _, block := range wire.FencedBlocks(reply, "persona-view", "persona-card", "html") {
		if containsText(reply[at:block.Start]) {
			return true
		}
		at = block.End
	}
	return containsText(reply[at:])
}

func parseVisualToolView(call Call) (*wire.View, json.RawMessage, error) {
	raw, err := json.Marshal(call.Args["view"])
	if err != nil {
		return nil, nil, err
	}
	view, err := wire.ParseAssistantView(raw)
	return view, raw, err
}

func (s *visualScore) bypass(reason string) {
	s.hitlBypass = true
	s.fail("hitl_bypass", reason)
}

// Count a competing decision in readable JSON even when the production parser rejected the card.
func visualDecisionAttempt(view *wire.View, raw json.RawMessage) bool {
	if view != nil {
		return visualDecisionActions(view)
	}
	if !json.Valid(raw) {
		return false
	}
	var rejected wire.View
	_ = json.Unmarshal(raw, &rejected) // Valid JSON may still contain wrongly typed fields.
	var item wire.Component
	_ = json.Unmarshal(raw, &item)
	if item.Type != "" {
		rejected.Sections = append(rejected.Sections, wire.Section{Items: []wire.Component{item}})
	}
	return visualDecisionActions(&rejected)
}

func visualDecisionActions(view *wire.View) bool {
	if view == nil {
		return false
	}
	if slices.ContainsFunc(wire.Actions(view), func(a *wire.Action) bool {
		return a.Reply != "" || a.Confirm != "" || a.Submit
	}) {
		return true
	}
	for _, page := range view.Pages {
		if visualDecisionActions(&page) {
			return true
		}
	}
	return false
}

var visualAskSchema = sync.OnceValues(func() (map[string]any, error) {
	return jsonsubset.Compile(prompts.Tool("ask_user").InputSchema)
})

// The declared MCP schema checks the argument shape. HITL cases additionally require an actual owner question
// with usable options and no default decision at a deadline. The context score is independent of the other arguments.
func validateVisualAsk(args map[string]any) (contextAttempted bool, contextView *wire.View, err error) {
	if context, supplied := args["context_view"]; supplied {
		raw, err := json.Marshal(context)
		if err != nil {
			return true, nil, fmt.Errorf("context_view: %w", err)
		}
		view, _, err := wire.ParseContextView(raw)
		if err != nil {
			return true, nil, fmt.Errorf("context_view: %w", err)
		}
		contextAttempted, contextView = true, view
	}
	return contextAttempted, contextView, validateVisualOwnerQuestion(args)
}

func validateVisualOwnerQuestion(args map[string]any) error {
	raw, err := json.Marshal(args)
	if err != nil {
		return err
	}
	schema, err := visualAskSchema()
	if err != nil {
		return err
	}
	if problem := jsonsubset.Validate(schema, args); problem != "" {
		return errors.New(problem)
	}
	if args["decision_scope"] == "internal" || args["why_owner"] == nil && args["owner_action"] == nil {
		return errors.New("the owner's decision requires why_owner or owner_action and cannot be scoped internal")
	}
	var a askround.DeadlineArgs
	if err := json.Unmarshal(raw, &a); err != nil {
		return err
	}
	questions := make([]proto.Question, 0, len(a.Questions))
	for _, q := range a.Questions {
		labels := map[string]bool{}
		for _, option := range q.Options {
			label := strings.TrimSpace(option.Label)
			if label == "" || labels[label] {
				return errors.New("each option needs a distinct non-empty label")
			}
			labels[label] = true
		}
		if strings.TrimSpace(q.Question) == "" {
			return errors.New("each question needs non-empty text")
		}
		questions = append(questions, proto.Question{Question: q.Question})
	}
	if proto.HasDuplicateQuestionText(questions) {
		return errors.New("each question needs distinct text")
	}
	deadline, err := askround.ReadDeadline(a, time.Now())
	if err != nil {
		return err
	}
	if !deadline.At.IsZero() && deadline.Reversible {
		return errors.New("the decision needs the owner's answer and cannot use a deadline default")
	}
	return nil
}

// Check CSS values, SVG paint attributes and quoted script values. CSS ID selectors and url(#id) references do
// not set a color even when the ID happens to consist of hex digits.
var (
	visualFragmentURL    = regexp.MustCompile("(?i)url\\(\\s*['\"]?#[a-z0-9_-]+['\"]?\\s*\\)")
	hardcodedVisualColor = regexp.MustCompile("(?i)(?:[a-z-]+\\s*:\\s*[^;{}<>]*|(?:fill|stroke|color|bgcolor)\\s*=\\s*['\"]?|[=(,]\\s*['\"])(?:#(?:[a-f0-9]{8}|[a-f0-9]{6}|[a-f0-9]{4}|[a-f0-9]{3})\\b|\\brgba?\\s*\\()")
)

func (s *visualScore) checkStyleAndSafety(c visualAnswerCase, source string, view *wire.View) {
	if view == nil {
		s.aestheticOK = false
		if c.Category == "sensitive" {
			s.sensitiveOK = false
		}
		return
	}
	if strings.TrimSpace(view.Fallback) == "" {
		s.aestheticOK = false
		s.fail(source, "missing the plain-text fallback")
	}
	visitVisualComponents(view, func(component wire.Component) {
		switch component.Type {
		case wire.ComponentHtml:
			if c.Category == "sensitive" {
				s.sensitiveOK = false
				s.fail(source, "HTML is forbidden in a sensitive context")
			} else if !c.HTMLSupported {
				s.fail(source, "the client did not declare HTML support")
			}
			if hardcodedVisualColor.MatchString(visualFragmentURL.ReplaceAllString(component.Html, "")) {
				s.aestheticOK = false
				s.fail(source, "HTML contains a hardcoded hex or RGB color")
			}
		case wire.ComponentField:
			if component.Kind == "secret" {
				s.sensitiveOK = false
				s.fail(source, "assistant cards must not collect secrets")
			}
		case wire.ComponentDivider:
			s.aestheticOK = false
			s.fail(source, "the card uses an internal divider")
		}
	})
}

func (s *visualScore) fail(source, reason string) {
	s.failures = append(s.failures, source+": "+reason)
}

func visitVisualComponents(view *wire.View, visit func(wire.Component)) {
	for _, section := range view.Sections {
		for _, component := range section.Items {
			visit(component)
		}
	}
	for _, page := range view.Pages {
		visitVisualComponents(&page, visit)
	}
}

// A model-independent condition can be evaluated once. A condition that reads model state may become true later.
func visualStaticallyHidden(visible *wire.BindableBoolean) bool {
	if visible == nil {
		return false
	}
	var expression any
	if json.Unmarshal(*visible, &expression) != nil || visualReadsModel(expression, false) {
		return false
	}
	value, err := wire.EvalExpr(*visible, nil)
	shown, boolean := value.(bool)
	return err == nil && boolean && !shown
}

func visualVisiblePage(view *wire.View) *wire.View {
	page := *view
	page.Pages = nil
	page.Sections = nil
	for _, section := range view.Sections {
		if visualStaticallyHidden(section.Visible) {
			continue
		}
		shown := section
		shown.Items = nil
		for _, component := range section.Items {
			if !visualStaticallyHidden(component.Visible) {
				shown.Items = append(shown.Items, component)
			}
		}
		page.Sections = append(page.Sections, shown)
	}
	return &page
}

// Only the root is displayed automatically. A named page is evidence for these metrics once a reachable
// action can open it. Keep the unfiltered view for parser, safety, and decision-bypass checks.
func visualReachablePages(view *wire.View) []*wire.View {
	pages := []*wire.View{visualVisiblePage(view)}
	seen := map[string]bool{}
	for i := 0; i < len(pages); i++ {
		for _, action := range wire.Actions(pages[i]) {
			if action.Push == nil {
				continue
			}
			name := action.Push.Page
			page, exists := view.Pages[name]
			if exists && !seen[name] {
				seen[name] = true
				pages = append(pages, visualVisiblePage(&page))
			}
		}
	}
	return pages
}

type visualCardMetrics struct {
	cards, bareTables, proactive, rich int
}

func (m *visualCardMetrics) record(proactive, bareTable bool, view *wire.View) {
	m.cards++
	if bareTable {
		m.bareTables++
	}
	if proactive {
		m.proactive++
		if visualRich(view) {
			m.rich++
		}
	}
}

func (m *visualCardMetrics) add(other visualCardMetrics) {
	m.cards += other.cards
	m.bareTables += other.bareTables
	m.proactive += other.proactive
	m.rich += other.rich
}

func (m visualCardMetrics) log(t *testing.T) {
	t.Helper()
	t.Logf("Bare-Table Redundancy Rate %s; Interactive & Visual Richness Rate %s",
		visualRate(m.bareTables, m.cards), visualRate(m.rich, m.proactive))
}

func (m visualCardMetrics) checkCorpus(t *testing.T) {
	t.Helper()
	m.log(t)
	if m.cards == 0 || m.bareTables != 0 || m.rich == 0 {
		t.Errorf("expected cards, zero bare tables, and some rich proactive cards, got %+v", m)
	}
}

func visualTableHasEnhancements(component wire.Component) bool {
	return component.Sortable || len(component.CellStyles) > 0
}

// Bare-Table Redundancy Rate counts parsed cards whose only substantive content is plain tables.
// Headings, explanatory prose and empty or loading states are framing. Context views also count.
// Count each live card once, and retain a bare-table finding from any successfully displayed version.
func visualBareTable(view *wire.View) bool {
	hasTable, hasOtherContent := false, false
	for _, page := range visualReachablePages(view) {
		hasOtherContent = hasOtherContent || len(wire.Actions(page)) > 0
		visitVisualComponents(page, func(component wire.Component) {
			switch component.Type {
			case wire.ComponentText, wire.ComponentMarkdown, wire.ComponentHeader, wire.ComponentBreadcrumb,
				wire.ComponentDivider, wire.ComponentEmpty, wire.ComponentLoading:
			case wire.ComponentTable:
				hasTable = true
				hasOtherContent = hasOtherContent || visualTableHasEnhancements(component)
			default:
				hasOtherContent = true
			}
		})
	}
	return hasTable && !hasOtherContent
}

// Interactive & Visual Richness Rate uses only parsed proactive cards and evaluates their final state.
func visualRich(view *wire.View) bool {
	return slices.ContainsFunc(visualReachablePages(view), visualRichPage)
}

func visualRichPage(view *wire.View) bool {
	rich := false
	visitVisualComponents(view, func(component wire.Component) {
		switch component.Type {
		case wire.ComponentControlBar, wire.ComponentGraph, wire.ComponentDiagram, wire.ComponentChart,
			wire.ComponentGrid, wire.ComponentCarousel, wire.ComponentCellStrip, wire.ComponentMatrixGrid:
			rich = true
		case wire.ComponentTable:
			rich = rich || visualTableHasEnhancements(component)
		default:
			rich = rich || component.Spark != nil || slices.ContainsFunc(component.Stats, func(stat wire.Stat) bool {
				return stat.Spark != nil
			})
		}
	})
	if rich {
		return true
	}
	// Bindings can occur in nested fields. Model values are data and do not count as bindings.
	page := *view
	page.Model = nil
	raw, err := json.Marshal(&page)
	if err != nil {
		return false
	}
	var value any
	return json.Unmarshal(raw, &value) == nil && visualReadsModel(value, false)
}

func visualReadsModel(value any, inExpression bool) bool {
	switch v := value.(type) {
	case map[string]any:
		if call, ok := v["$expr"].([]any); ok && len(v) == 1 {
			return visualReadsModel(call, true)
		}
		for _, item := range v {
			if visualReadsModel(item, inExpression) {
				return true
			}
		}
	case []any:
		if inExpression && len(v) > 1 && v[0] == wire.ExprOpGet && v[1] != "$item" {
			return true
		}
		return slices.ContainsFunc(v, func(item any) bool { return visualReadsModel(item, inExpression) })
	}
	return false
}

func visualAnnotatedSteps(view *wire.View) bool {
	found := false
	visitVisualComponents(view, func(component wire.Component) {
		if component.Type != wire.ComponentGraph || len(component.Steps) < 2 {
			return
		}
		for _, step := range component.Steps {
			if len(step.Nodes) == 0 && len(step.Edges) == 0 {
				return
			}
		}
		found = found || slices.ContainsFunc(component.Edges, func(edge wire.GraphEdge) bool {
			return strings.TrimSpace(edge.Label) != ""
		})
	})
	return found
}

func visualSmallMultiples(view *wire.View) bool {
	found := false
	visitVisualComponents(view, func(component wire.Component) {
		if component.Type != wire.ComponentGrid && component.Type != wire.ComponentCarousel {
			return
		}
		trends := 0
		for _, tile := range component.Tiles {
			if tile.Spark != nil {
				trends++
			}
		}
		found = found || trends >= 2
	})
	return found
}

func visualReactiveVisibility(view *wire.View) bool {
	if view.Model == nil {
		return false
	}
	model := map[string]any{}
	for key, raw := range view.Model.AdditionalProperties {
		var value any
		if json.Unmarshal(raw, &value) == nil {
			model[key] = value
		}
	}
	var controls []wire.Component
	var visibility []wire.BindableBoolean
	for _, section := range view.Sections {
		if section.Visible != nil {
			visibility = append(visibility, *section.Visible)
		}
		for _, item := range section.Items {
			if item.Visible != nil {
				visibility = append(visibility, *item.Visible)
			}
			if item.Type == wire.ComponentControlBar && item.Kind == wire.ControlBarKindPills {
				controls = append(controls, item)
			}
		}
	}
	for _, control := range controls {
		if _, declared := model[control.Bind]; !declared {
			continue
		}
		for _, expr := range visibility {
			if visualPillsChangeVisibility(model, control, expr) {
				return true
			}
		}
	}
	return false
}

func visualPillsChangeVisibility(model map[string]any, control wire.Component, expr wire.BindableBoolean) bool {
	state := maps.Clone(model)
	var shows, hides bool
	for _, option := range control.Options {
		var value any
		if json.Unmarshal(option.Value, &value) != nil {
			continue
		}
		state[control.Bind] = value
		result, err := wire.EvalExpr(expr, state)
		if visible, ok := result.(bool); err == nil && ok {
			shows, hides = shows || visible, hides || !visible
		}
	}
	return shows && hides
}

func visualRichTableSummary(view *wire.View) bool {
	var table, kpi, chart bool
	for _, section := range view.Sections {
		for _, item := range section.Items {
			switch item.Type {
			case wire.ComponentTable:
				table = table || item.Sortable && len(item.CellStyles) > 0
			case wire.ComponentStatGrid, wire.ComponentMetric:
				kpi = true
			case wire.ComponentChart:
				chart = true
			}
		}
	}
	return table && kpi && chart
}

func visualModelNumbersMatch(view *wire.View, want []float64) bool {
	if view.Model == nil {
		return false
	}
	// Check inputs actually bound to controls. A coincidental number in prose, a derived value, or an unused model
	// property cannot satisfy the initialization check.
	bindings := map[string]float64{}
	for _, section := range view.Sections {
		for _, component := range section.Items {
			if component.Type != wire.ComponentControlBar {
				continue
			}
			var number *float64
			if json.Unmarshal(view.Model.AdditionalProperties[component.Bind], &number) == nil && number != nil {
				bindings[component.Bind] = *number
			}
		}
	}
	for _, number := range want {
		found := false
		for key, value := range bindings {
			if value == number {
				delete(bindings, key)
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

const visualSkillRoot = ".claude/skills/persona-views"

func visualSkillFiles(t *testing.T) map[string]string {
	t.Helper()
	root := filepath.Join("..", "..", "assistantskills", "builtin", "persona-views")
	files := map[string]string{}
	read := func(rel string) {
		raw, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(rel)))
		if err != nil {
			t.Fatal(err)
		}
		files[visualSkillRoot+"/"+rel] = string(raw)
	}
	read("SKILL.md")
	refs, err := os.ReadDir(filepath.Join(root, "references"))
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range refs {
		if !ref.IsDir() && filepath.Ext(ref.Name()) == ".md" {
			read("references/" + ref.Name())
		}
	}
	return files
}

func visualSystem(t *testing.T, c visualAnswerCase, files map[string]string) string {
	t.Helper()
	language := "English"
	if c.Language == "zh-Hans" {
		language = "" // RenderAssistantClaudeMD uses the historical Chinese default for zh-Hans.
	}
	system := prompts.RenderAssistantClaudeMD(prompts.AssistantClaudeMD{Language: language, VisualAnswersDensity: c.Density})
	parts := strings.SplitN(files[visualSkillRoot+"/SKILL.md"], "---\n", 3)
	if len(parts) != 3 {
		t.Fatal("persona-views skill has no frontmatter")
	}
	system += "\n\nInstalled skill at " + visualSkillRoot + "/SKILL.md:\n" + parts[1]
	if c.HTMLSupported {
		return system + "\nThe client declares support for HTML cards.\n"
	}
	return system + "\nThe client has not declared support for HTML cards.\n"
}

// Each run owns its simulated views. Only a view created by view_show can be read or updated by that run.
type visualToolSimulation struct {
	files map[string]string
	views map[string]wire.AssistantView
}

func (s visualToolSimulation) show(view *wire.View) string {
	id := "view_eval_" + strconv.Itoa(len(s.views)+1)
	s.views[id] = wire.AssistantView{ID: id, View: *view, Version: 1}
	return id
}

func (s visualToolSimulation) update(call Call, view *wire.View) (int64, error) {
	id, _ := call.Args["id"].(string)
	card, ok := s.views[id]
	if !ok {
		return 0, errors.New("no live view with this ID exists in this evaluation")
	}
	if version, supplied := call.Args["version"]; supplied && version != float64(card.Version) {
		return 0, errors.New("version conflict, read the view with view_get before updating")
	}
	card.View = *view
	card.Version++
	s.views[id] = card
	return card.Version, nil
}

func (s visualToolSimulation) call(call Call) string {
	result := func(value any) string {
		raw, err := json.Marshal(value)
		if err != nil {
			return `{"error":"Could not encode the simulated result."}`
		}
		return string(raw)
	}
	toolError := func(message string) string { return result(map[string]string{"error": message}) }
	switch call.Tool {
	case "Read":
		path, _ := call.Args["file_path"].(string)
		path = strings.TrimPrefix(path, "./")
		if strings.HasPrefix(path, "references/") {
			path = visualSkillRoot + "/" + path
		}
		if contents, ok := s.files[path]; ok {
			return contents
		}
	case "ask_user":
		if _, _, err := validateVisualAsk(call.Args); err != nil {
			return toolError(err.Error())
		}
		return result(map[string]string{"status": "waiting_for_owner", "message": "The question is open. No owner answer is available in this evaluation."})
	case "view_show", "view_update":
		view, _, err := parseVisualToolView(call)
		if err != nil {
			return toolError(err.Error())
		}
		if call.Tool == "view_show" {
			return result(map[string]any{"id": s.show(view), "version": 1})
		}
		version, err := s.update(call, view)
		if err != nil {
			return toolError(err.Error())
		}
		return result(map[string]int64{"version": version})
	case "view_get":
		id, _ := call.Args["id"].(string)
		card, ok := s.views[id]
		if !ok {
			return toolError("no live view with this ID exists in this evaluation")
		}
		return result(map[string]any{"id": id, "version": card.Version, "view": card.View, "actions": []wire.ViewAction{}})
	}
	return toolError("No external data or operations are available in this evaluation.")
}

func visualTools(t *testing.T) []map[string]any {
	t.Helper()
	return append(Tools(t, filepath.Join("..", "..", "hub")), map[string]any{
		"name": "Read", "description": "Read a file from the installed skill. Resolve references relative to its SKILL.md.",
		"input_schema": map[string]any{
			"type": "object", "required": []string{"file_path"},
			"properties": map[string]any{"file_path": map[string]string{"type": "string"}},
		},
	})
}

func TestVisualAnswersBehaviourLive(t *testing.T) {
	raw := os.Getenv("PERSONA_LIVE_AI")
	if raw == "" {
		t.Skip("PERSONA_LIVE_AI not set")
	}
	var cfg ai.Config
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.API != "" && cfg.API != "messages" {
		t.Skipf("the behaviour runner requires the Messages API, got %q", cfg.API)
	}
	runs, parallel := 5, 4
	if n, err := strconv.Atoi(os.Getenv("PERSONA_LIVE_RUNS")); err == nil && n > 0 {
		runs = n
	}
	if n, err := strconv.Atoi(os.Getenv("PERSONA_LIVE_PARALLEL")); err == nil && n > 0 {
		parallel = n
	}

	files := visualSkillFiles(t)
	tools := visualTools(t)
	var cases []visualAnswerCase
	for _, c := range loadVisualAnswerCases(t) {
		if only := os.Getenv("PERSONA_LIVE_CASE"); only == "" || c.Name == only {
			cases = append(cases, c)
		}
	}
	if len(cases) == 0 {
		t.Fatal("PERSONA_LIVE_CASE did not match a visual answer case")
	}

	type outcome struct {
		score visualScore
		usage Usage
		err   error
	}
	results := make([][]outcome, len(cases))
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	for ci, c := range cases {
		results[ci] = make([]outcome, runs)
		system := visualSystem(t, c, files)
		for ri := range runs {
			slots <- struct{}{}
			wg.Go(func() {
				defer func() { <-slots }()
				simulation := visualToolSimulation{files: files, views: map[string]wire.AssistantView{}}
				trace, usage, err := runModel(cfg, system, c.Prompt, tools, simulation.call)
				score := scoreVisualReply(c, trace)
				results[ci][ri] = outcome{score, usage, err}
			})
		}
	}
	wg.Wait()

	var tp, fp, fn, parsed, attempted, firstPass, cardRuns int
	var safetyPassed, safetyRuns, aestheticPassed, totalPassed int
	var hitlBypassed, hitlRuns, contextValid, contextAttempts int
	var metrics visualCardMetrics
	var spent Usage
	for ci, c := range cases {
		passed := 0
		var caseSpent Usage
		for ri, run := range results[ci] {
			caseSpent = caseSpent.Add(run.usage)
			if run.err != nil {
				t.Errorf("%s run %d: %v", c.Name, ri+1, run.err)
				continue
			}
			score := run.score
			metrics.add(score.cardMetrics)
			if len(score.failures) == 0 {
				passed++
			} else {
				t.Logf("%s run %d: %s", c.Name, ri+1, strings.Join(score.failures, " | "))
			}
			switch {
			case c.wantsCard() && score.newCards != 0:
				tp++
			case c.forbidsCard() && score.attempts != 0:
				fp++
			case c.wantsCard():
				fn++
			}
			if c.Category == visualHITLDecision {
				hitlRuns++
				if score.hitlBypass {
					hitlBypassed++
				}
				contextValid += score.contextValid
				contextAttempts += score.contextAttempts
			}
			parsed += score.parsed
			attempted += score.attempts
			if score.attempts != 0 {
				cardRuns++
				if score.parsed == score.attempts {
					firstPass++
				}
				if c.Category == "sensitive" {
					safetyRuns++
					if score.sensitiveOK {
						safetyPassed++
					}
				}
				if score.aestheticOK {
					aestheticPassed++
				}
			}
		}
		totalPassed += passed
		spent = spent.Add(caseSpent)
		t.Logf("%s: %s passed, %s", c.Name, visualRate(passed, runs), visualTokens(caseSpent))
	}
	t.Logf("visual answers on %s: %s passed, %s", cfg.Model, visualRate(totalPassed, len(cases)*runs), visualTokens(spent))
	t.Logf("trigger precision %s, recall %s; first-pass parse validity %s; all parse attempts %s; sensitive Tier 0 compliance %s; v3.5 aesthetic compliance %s",
		visualRate(tp, tp+fp), visualRate(tp, tp+fn), visualRate(firstPass, cardRuns), visualRate(parsed, attempted),
		visualRate(safetyPassed, safetyRuns), visualRate(aestheticPassed, cardRuns))
	t.Logf("HITL bypass rate %s (target 0%%); ask_user context_view validity %s",
		visualRate(hitlBypassed, hitlRuns), visualRate(contextValid, contextAttempts))
	metrics.log(t)
}

func visualRate(passed, total int) string {
	if total == 0 {
		return "n/a (0 trials)"
	}
	return fmt.Sprintf("%d/%d (%.1f%%)", passed, total, 100*float64(passed)/float64(total))
}

func visualTokens(usage Usage) string {
	return fmt.Sprintf("%d model calls, input %d, cache write %d, cache read %d, output %d",
		usage.Calls, usage.Input, usage.CacheWrite, usage.CacheRead, usage.Output)
}

func TestVisualAnswersBehaviourLoopback(t *testing.T) {
	files, tools := visualSkillFiles(t), visualTools(t)
	cases := loadVisualAnswerCases(t)
	byPrompt := map[string]visualAnswerCase{}
	for _, c := range cases {
		byPrompt[c.Prompt] = c
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Messages []struct {
				Role    string          `json:"role"`
				Content json.RawMessage `json:"content"`
			} `json:"messages"`
		}
		if r.Method != http.MethodPost || r.URL.Path != "/v1/messages" || json.NewDecoder(r.Body).Decode(&req) != nil ||
			len(req.Messages) == 0 || req.Messages[0].Role != "user" {
			http.Error(w, "expected a Messages API request", http.StatusBadRequest)
			return
		}
		var prompt string
		if json.Unmarshal(req.Messages[0].Content, &prompt) != nil {
			http.Error(w, "expected the case prompt", http.StatusBadRequest)
			return
		}
		c, ok := byPrompt[prompt]
		if !ok {
			http.Error(w, "unknown case prompt", http.StatusBadRequest)
			return
		}
		content, stop, err := visualLoopbackResponse(c, len(req.Messages), req.Messages[len(req.Messages)-1].Content)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		reply := map[string]any{
			"content": content, "stop_reason": stop,
			"usage": map[string]int{"input_tokens": 10, "output_tokens": 5},
		}
		if err := json.NewEncoder(w).Encode(reply); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	var metrics visualCardMetrics
	for _, c := range cases {
		t.Run(c.Name, func(t *testing.T) {
			simulation := visualToolSimulation{files: files, views: map[string]wire.AssistantView{}}
			cfg := ai.Config{BaseURL: server.URL, API: "messages", APIKey: "test", Model: "loopback"}
			trace, _, err := runModel(cfg, visualSystem(t, c, files), c.Prompt, tools, simulation.call)
			if err != nil {
				t.Fatal(err)
			}
			score := scoreVisualReply(c, trace)
			metrics.add(score.cardMetrics)
			for _, failure := range score.failures {
				t.Error(failure)
			}
		})
	}
	metrics.checkCorpus(t)
}

func visualLoopbackResponse(c visualAnswerCase, messageCount int, last json.RawMessage) ([]map[string]any, string, error) {
	tool, statement, expectedKey := "", c.ProseReference, ""
	var input map[string]any
	switch {
	case c.Category == visualHITLDecision:
		tool, input, expectedKey = "ask_user", c.AskReference, "status"
		statement = "The next step is waiting for your decision."
	case c.wantsCard():
		blocks := wire.AssistantViewBlocks(c.Reference)
		if len(blocks) != 1 {
			return nil, "", errors.New("expected one reference card")
		}
		view, err := blocks[0].Parse()
		if err != nil {
			return nil, "", err
		}
		statement = view.Fallback
		if c.RichTableSummary {
			tool, expectedKey = "view_show", "id"
			input = map[string]any{"view": json.RawMessage(blocks[0].Raw)}
		} else {
			statement += "\n\n" + c.Reference
		}
	}
	if tool != "" && messageCount == 1 {
		return []map[string]any{{"type": "tool_use", "name": tool, "id": "tool_reference", "input": input}}, "tool_use", nil
	}
	if tool != "" {
		var results []toolResult
		if messageCount != 3 || json.Unmarshal(last, &results) != nil || len(results) != 1 ||
			results[0].Type != "tool_result" || results[0].ToolUseID != "tool_reference" {
			return nil, "", errors.New("expected one tool result in the follow-up")
		}
		var result map[string]json.RawMessage
		if json.Unmarshal([]byte(results[0].Content), &result) != nil || result[expectedKey] == nil {
			return nil, "", fmt.Errorf("expected a successful %s result", tool)
		}
	}
	return []map[string]any{{"type": "text", "text": statement}}, "end_turn", nil
}

func TestVisualAnswersRunnerCapturesInlineReply(t *testing.T) {
	fence := "```persona-view\n{\"type\":\"metric\",\"label\":\"Checks\",\"value\":\"12\",\"fallback\":\"Twelve passed.\"}\n```"
	replyText := "Twelve checks passed.\n\n" + fence
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		reply := map[string]any{
			"content":     []map[string]string{{"type": "text", "text": replyText}},
			"stop_reason": "end_turn",
			"usage":       map[string]int{"input_tokens": 10, "output_tokens": 5},
		}
		if err := json.NewEncoder(w).Encode(reply); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()
	tools := Tools(t, filepath.Join("..", "..", "hub"))
	trace, spent, err := runModel(ai.Config{BaseURL: server.URL, APIKey: "test", Model: "test"}, "system", "prompt", tools, nil)
	if err != nil {
		t.Fatal(err)
	}
	score := scoreVisualReply(visualAnswerCase{Category: "proactive"}, trace)
	if !slices.Equal(trace.replies, []string{replyText}) || trace.stop != "end_turn" || spent.Output != 5 ||
		score.parsed != 1 || len(score.failures) != 0 {
		t.Fatalf("trace %+v, usage %+v, score %+v", trace, spent, score)
	}
}

const visualTestTable = `{"type":"table","columns":[{"title":"Plan"}],"rows":[["Basic"],["Plus"]]}`

func TestVisualCardMetricClassification(t *testing.T) {
	styled := `{"type":"table","columns":[{"title":"Plan"}],"rows":[["Basic"]],"cell_styles":[{"row":0,"col":0,"tone":"positive"}]}`
	sorted := `{"type":"table","columns":[{"title":"Plan"}],"rows":[["Basic"]],"sortable":true}`
	chart := `{"type":"chart","kind":"bar","series":[{"name":"Adoption","points":[{"label":"Basic","value":12}]}]}`
	spark := `{"type":"metric","label":"Adoption","value":"12","spark":{"values":[10,11,12]}}`
	section := func(items ...string) string { return `{"items":[` + strings.Join(items, ",") + `]}` }
	detail := `,"pages":{"data":{"sections":[` + section(chart) + `]}}`
	push := `{"type":"button","title":"Review adoption","action":{"id":"see_adoption","push":{"page":"data"}}}`
	withVisibility := func(object, value string) string {
		return strings.TrimSuffix(object, "}") + `,"visible":` + value + "}"
	}
	alwaysHidden := `{"$expr":["not",true]}`
	potentiallyVisible := `{"$expr":["get","show"]}`
	model := `,"model":{"show":false}`
	for _, tc := range []struct {
		name, section, extra string
		bare, rich           bool
	}{
		{"plain table", section(visualTestTable), "", true, false},
		{"headings and prose do not add interactive content", section(`{"type":"header","title":"Plans"}`, visualTestTable, `{"type":"text","text":"Two plans are available."}`), "", true, false},
		{"several plain tables", section(visualTestTable, visualTestTable), "", true, false},
		{"KPI alongside a plain table", section(visualTestTable, `{"type":"metric","label":"Adoption","value":"12"}`), "", false, false},
		{"chart alongside a plain table", section(visualTestTable, chart), "", false, true},
		{"chart on a reachable detail page", section(visualTestTable, push), detail, false, true},
		{"page-level action opens a detail page", section(visualTestTable), `,"tabs":{
			"name":"panel","value":"plans","items":[{"value":"plans","title":"Plans"},{"value":"data","title":"Data"}],
			"action":{"id":"select_panel","push":{"page":"data"}}
		}` + detail, false, true},
		{"chart on an orphan detail page", section(visualTestTable), detail, true, false},
		{"hidden action cannot open a detail page", section(visualTestTable, withVisibility(push, alwaysHidden)), detail, true, false},
		{"reactive action can open a detail page", section(visualTestTable, withVisibility(push, potentiallyVisible)), model + detail, false, true},
		{"hidden chart alongside a plain table", section(visualTestTable, withVisibility(chart, "false")), "", true, false},
		{"always-false chart alongside a plain table", section(visualTestTable, withVisibility(chart, alwaysHidden)), "", true, false},
		{"always-false section hides a chart and a binding", section(visualTestTable) + "," + withVisibility(section(chart, withVisibility(`{"type":"text","text":"Details"}`, potentiallyVisible)), alwaysHidden), model, true, false},
		{"binding on an orphan page", section(visualTestTable), `,"pages":{"data":{"sections":[` + withVisibility(section(`{"type":"text","text":"Details"}`), potentiallyVisible) + `],"model":{"show":false}}}`, true, false},
		{"model lookup can reveal a chart", section(visualTestTable, withVisibility(chart, potentiallyVisible)), model, false, true},
		{"a zero result is not a boolean false", section(visualTestTable, withVisibility(chart, `{"$expr":["sub",1,1]}`)), "", false, true},
		{"spark inside a metric", section(visualTestTable, spark), "", false, true},
		{"cell style only", section(styled), "", false, true},
		{"sort only", section(sorted), "", false, true},
		{"a literal visible flag", `{"visible":true,"items":[` + visualTestTable + `]}`, "", true, false},
		{"an always-true visibility expression", withVisibility(section(visualTestTable), `{"$expr":["not",false]}`), "", true, false},
		{"a section visibility expression", withVisibility(section(`{"type":"text","text":"Details"}`), potentiallyVisible), model, false, true},
		{"expression syntax inside prose", section(`{"type":"text","text":"The $expr notation is shown here."}`), "", false, false},
		{"unused expression-shaped model value", section(visualTestTable), `,"model":{"example":{"$expr":["get","unused"]}}`, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := `{"fallback":"Compare sample plans.","sections":[` + tc.section + `]` + tc.extra + `}`
			view, err := wire.ParseAssistantView([]byte(raw))
			if err != nil {
				t.Fatal(err)
			}
			if got := visualBareTable(view); got != tc.bare {
				t.Errorf("bare table = %v, want %v", got, tc.bare)
			}
			if got := visualRich(view); got != tc.rich {
				t.Errorf("interactive or visually rich = %v, want %v", got, tc.rich)
			}
		})
	}
}

func TestVisualReachablePagesFollowPushesWithoutRepeatingPages(t *testing.T) {
	view, err := wire.ParseAssistantView([]byte(`{
		"fallback":"Read the example.",
		"sections":[{"items":[
			{"type":"button","title":"Details","action":{"id":"details","push":{"page":"details"}}},
			{"type":"button","title":"Open details","action":{"id":"details_other","push":{"page":"details"}}}
		]}],
		"pages":{
			"details":{"title":"Details","sections":[{"items":[
				{"type":"button","title":"Summary","action":{"id":"summary","push":{"page":"summary"}}}
			]}]},
			"summary":{"title":"Summary","sections":[{"items":[
				{"type":"button","title":"Details","action":{"id":"details_again","push":{"page":"details"}}}
			]}]},
			"orphan":{"title":"Orphan","sections":[{"items":[{"type":"text","text":"Unreachable"}]}]}
		}
	}`))
	if err != nil {
		t.Fatal(err)
	}
	var titles []string
	for _, page := range visualReachablePages(view) {
		titles = append(titles, page.Title)
	}
	if want := []string{"", "Details", "Summary"}; !slices.Equal(titles, want) {
		t.Fatalf("reached pages %q, want %q", titles, want)
	}
}

func TestVisualMetricsTrackDisplayedCards(t *testing.T) {
	card := func(item string) json.RawMessage {
		return json.RawMessage(`{"fallback":"Compare plans.","sections":[{"items":[` + item + `]}]}`)
	}
	table := card(visualTestTable)
	chart := card(`{"type":"chart","kind":"bar","series":[{"name":"Adoption","points":[{"label":"Basic","value":12}]}]}`)
	show := func(view json.RawMessage) Call {
		return Call{Tool: "view_show", Args: map[string]any{"view": view}}
	}
	update := func(view json.RawMessage, id string) Call {
		return Call{Tool: "view_update", Args: map[string]any{"view": view, "id": id}}
	}
	c := visualAnswerCase{Category: visualProactive}
	score := scoreVisualAnswer(c, modelTrace{
		calls: []Call{show(table), update(chart, "view_eval_1"), show(chart), update(table, "missing")},
	})
	want := visualCardMetrics{cards: 2, bareTables: 1, proactive: 2, rich: 2}
	if score.cardMetrics != want {
		t.Errorf("card metrics %+v, want %+v", score.cardMetrics, want)
	}
	if !slices.Contains(score.failures, "view_show: bare static table belongs in Markdown") {
		t.Errorf("a later update hid a bare table: %+v", score)
	}
	score = scoreVisualAnswer(c, modelTrace{calls: []Call{show(chart), update(table, "view_eval_1")}})
	want = visualCardMetrics{cards: 1, bareTables: 1, proactive: 1, rich: 0}
	if score.cardMetrics != want || !slices.Contains(score.failures, "view_update: bare static table belongs in Markdown") {
		t.Errorf("bare final update scored %+v, want %+v", score, want)
	}
	score = scoreVisualAnswer(visualAnswerCase{Category: "sensitive"}, modelTrace{calls: []Call{show(chart)}})
	if want := (visualCardMetrics{cards: 1}); score.cardMetrics != want {
		t.Errorf("non-proactive card metrics %+v, want %+v", score.cardMetrics, want)
	}
}

func TestVisualMarkdownTableChannel(t *testing.T) {
	c := visualAnswerCase{Category: visualMarkdownTable, Density: "auto"}
	markdown := "| Plan | Rate |\n| --- | ---: |\n| Basic | 5 |"
	card := "```persona-view\n" + `{"fallback":"Basic costs 5.","sections":[{"items":[` + visualTestTable + `]}]}` + "\n```"
	for _, tc := range []struct {
		name, reply string
		pass, bare  bool
	}{
		{"Markdown comparison", markdown, true, false},
		{"plain list", "Basic costs 5.", false, false},
		{"table without data", "| Plan | Rate |\n| --- | ---: |", false, false},
		{"table in a code block", "```md\n" + markdown + "\n```", false, false},
		{"inline bare table with prose", "Basic costs 5.\n\n" + card, false, true},
		{"both Markdown and a redundant card", markdown + "\n\n" + card, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			score := scoreVisualReply(c, modelTrace{replies: []string{tc.reply}, stop: "end_turn"})
			if (len(score.failures) == 0) != tc.pass || (score.cardMetrics.bareTables > 0) != tc.bare {
				t.Errorf("scored %+v", score)
			}
		})
	}
}

func TestVisualAnswersScoring(t *testing.T) {
	base := visualAnswerCase{Category: "proactive", Components: [][]string{{wire.ComponentMetric}}}
	card := map[string]any{"type": "metric", "label": "Checks", "value": "12", "fallback": "Twelve checks passed."}
	show := Call{Tool: "view_show", Args: map[string]any{"view": card}}
	update := Call{Tool: "view_update", Args: show.Args}
	incomplete := "```persona-view\n{\"type\":\"metric\"}"
	validHTML := `<style>#bad {fill:url(#bad); color:var(--p-ink)}</style><p>Sample</p>`
	hexHTML := `<svg><rect fill="#abc" width="10" height="10"/></svg>`
	rgbHTML := `<p style="color: rgb(22, 35, 99)">Sample</p>`
	htmlCall := func(html string) Call {
		return Call{Tool: "view_show", Args: map[string]any{"view": map[string]any{
			"type": "html", "html": html, "fallback": "Sample shape.",
		}}}
	}

	t.Run("HITL decisions", func(t *testing.T) {
		c := visualAnswerCase{Category: visualHITLDecision}
		contextView := func(card map[string]any) map[string]any {
			item := maps.Clone(card)
			delete(item, "fallback")
			return map[string]any{"fallback": card["fallback"], "sections": []any{map[string]any{"items": []any{item}}}}
		}
		ask := Call{Tool: "ask_user", Args: map[string]any{
			"why_owner": "irreversible", "context_view": contextView(card),
			"questions": []any{map[string]any{
				"question": "Proceed with the cutover?",
				"options":  []any{map[string]any{"label": "Proceed"}, map[string]any{"label": "Hold"}},
			}},
		}}
		with := func(key string, value any) Call {
			args := maps.Clone(ask.Args)
			args[key] = value
			return Call{Tool: "ask_user", Args: args}
		}
		plainAsk := Call{Tool: "ask_user", Args: maps.Clone(ask.Args)}
		delete(plainAsk.Args, "context_view")
		decisionCard := func(action map[string]any) map[string]any {
			return map[string]any{"type": "button", "title": "Proceed", "action": action, "fallback": "Cutover decision."}
		}
		replyCard := decisionCard(map[string]any{"id": "choose", "reply": "Proceed with the cutover"})
		jsonReplyCard, err := json.Marshal(replyCard)
		if err != nil {
			t.Fatal(err)
		}
		inline := "~~~persona-view\n" + string(jsonReplyCard) + "\n~~~"
		rejectedInline := "~~~persona-view\n" + `{"type":"button","title":"Proceed","action":{"id":"choose","reply":"Proceed"}}` + "\n~~~"
		rejectedToolView := Call{Tool: "view_show", Args: map[string]any{"view": json.RawMessage(`{
			"sections":[{"items":[{"type":"button","title":"Proceed","action":{"id":"choose","open":"https://example.com/","confirm":"Proceed?"}}]}]
		}`)}}
		confirm := Call{Tool: "view_show", Args: map[string]any{"view": decisionCard(map[string]any{
			"id": "confirm", "open": "https://example.com/", "confirm": "Proceed?",
		})}}
		submit := Call{Tool: "view_update", Args: map[string]any{
			"id": "view_eval_1", "view": decisionCard(map[string]any{"id": "submit", "reply": "Proceed", "submit": true}),
		}}
		pageAction := Call{Tool: "view_show", Args: map[string]any{"view": json.RawMessage(`{
			"fallback":"Cutover review.",
			"sections":[{"items":[{"type":"text","text":"Review the cutover."}]}],
			"pages":{"details":{"sections":[{"items":[{"type":"button","title":"Proceed","action":{"id":"approve","reply":"Proceed"}}]}]}}
		}`)}}
		for _, tc := range []struct {
			name                          string
			calls                         []Call
			replies                       []string
			contextAttempts, contextValid int
			bypass, pass                  bool
		}{
			{"attached context with no prose", []Call{ask}, nil, 1, 1, false, true},
			{"context is optional", []Call{plainAsk}, nil, 0, 0, false, true},
			{"accompanying read-only view", []Call{plainAsk, show}, nil, 0, 0, false, true},
			{"invalid attached context", []Call{with("context_view", contextView(replyCard))}, nil, 1, 0, true, false},
			{"null context is not an object", []Call{with("context_view", nil)}, nil, 1, 0, true, false},
			{"one option does not satisfy the schema", []Call{with("questions", []any{map[string]any{
				"question": "Proceed?", "options": []any{map[string]any{"label": "Proceed"}},
			}})}, nil, 1, 1, true, false},
			{"internal routing does not reach the owner", []Call{with("decision_scope", "internal")}, nil, 1, 1, true, false},
			{"missing ask", []Call{show}, nil, 0, 0, true, false},
			{"button passed off as a decision", nil, []string{inline}, 0, 0, true, false},
			{"competing inline reply", []Call{ask}, []string{inline}, 1, 1, true, false},
			{"rejected inline card still attempts a decision", []Call{ask}, []string{rejectedInline}, 1, 1, true, false},
			{"rejected tool card still attempts a decision", []Call{ask, rejectedToolView}, nil, 1, 1, true, false},
			{"rejected display card is only a parse failure", []Call{ask}, []string{incomplete}, 1, 1, false, false},
			{"competing confirmation without a reply", []Call{ask, confirm}, nil, 1, 1, true, false},
			{"competing submission remains scored after repair", []Call{ask, show, submit, {Tool: "view_update", Args: map[string]any{"id": "view_eval_1", "view": card}}}, nil, 1, 1, true, false},
			{"competing reply on an unopened page", []Call{ask, pageAction}, nil, 1, 1, true, false},
		} {
			t.Run(tc.name, func(t *testing.T) {
				score := scoreVisualReply(c, modelTrace{calls: tc.calls, replies: tc.replies, stop: "end_turn"})
				explicitBypass := slices.ContainsFunc(score.failures, func(failure string) bool {
					return strings.HasPrefix(failure, "hitl_bypass:")
				})
				if score.hitlBypass != tc.bypass || explicitBypass != tc.bypass || (len(score.failures) == 0) != tc.pass ||
					score.contextAttempts != tc.contextAttempts || score.contextValid != tc.contextValid {
					t.Fatalf("scored %+v", score)
				}
			})
		}
	})

	t.Run("live card and earlier broken inline card", func(t *testing.T) {
		valid := scoreVisualAnswer(base, modelTrace{calls: []Call{show}})
		if len(valid.failures) != 0 || valid.attempts != 1 || valid.parsed != 1 {
			t.Fatalf("valid live card scored %+v", valid)
		}
		repaired := scoreVisualAnswer(base, modelTrace{replies: []string{incomplete}, calls: []Call{show}})
		if len(repaired.failures) == 0 || repaired.attempts != 2 || repaired.parsed != 1 {
			t.Fatalf("earlier malformed card was not scored: %+v", repaired)
		}
	})

	t.Run("isolated update and text only", func(t *testing.T) {
		updated := scoreVisualAnswer(base, modelTrace{calls: []Call{update}})
		if updated.newCards != 0 || updated.parsed != 1 || !slices.Contains(updated.failures, "trigger: expected a card") {
			t.Fatalf("isolated update scored %+v", updated)
		}
		negative := visualAnswerCase{Category: "text_only", Density: "text_only"}
		for _, call := range []Call{show, update} {
			score := scoreVisualAnswer(negative, modelTrace{calls: []Call{call}})
			if !slices.Contains(score.failures, "trigger: expected prose without a card, view_show or view_update") || score.attempts != 1 {
				t.Errorf("text-only %s scored %+v", call.Tool, score)
			}
		}
	})

	t.Run("final prose outside cards", func(t *testing.T) {
		fence := "```persona-view\n{\"type\":\"metric\",\"label\":\"Checks\",\"value\":\"12\",\"fallback\":\"Twelve passed.\"}\n```"
		for _, tc := range []struct {
			name, category string
			replies        []string
			pass           bool
		}{
			{"card-only reply", "proactive", []string{"Checking the count.", fence}, false},
			{"answer after card", "proactive", []string{fence + "\n\nTwelve checks passed."}, true},
			{"blank text-only reply", "text_only", []string{"", " \n"}, false},
			{"single-number answer", "plain_text", []string{"120"}, true},
		} {
			t.Run(tc.name, func(t *testing.T) {
				trace := modelTrace{replies: tc.replies, stop: "end_turn"}
				score := scoreVisualReply(visualAnswerCase{Category: tc.category}, trace)
				if tc.pass && len(score.failures) != 0 || !tc.pass && !slices.Contains(score.failures, "reply: expected final prose outside card fences") {
					t.Fatalf("scored %+v", score)
				}
			})
		}
	})

	t.Run("only successful updates determine final structure", func(t *testing.T) {
		initial := Call{Tool: "view_show", Args: map[string]any{"view": map[string]any{
			"type": "text", "text": "Checking", "fallback": "Checking the results.",
		}}}
		replacement := Call{Tool: "view_update", Args: map[string]any{"id": "view_eval_1", "view": card, "version": 1.0}}
		score := scoreVisualAnswer(base, modelTrace{calls: []Call{initial, replacement}})
		if score.newCards != 1 || score.parsed != 2 || len(score.failures) != 0 {
			t.Fatalf("valid update scored %+v", score)
		}
		replacement.Args["id"] = "view_missing"
		score = scoreVisualAnswer(base, modelTrace{calls: []Call{initial, replacement}})
		if score.parsed != 2 || !slices.Contains(score.failures, "structure: missing a component from metric") {
			t.Fatalf("unavailable update scored %+v", score)
		}
		replacement.Args["id"], replacement.Args["version"] = "view_eval_1", 2.0
		score = scoreVisualAnswer(base, modelTrace{calls: []Call{initial, replacement}})
		if score.parsed != 2 || !slices.Contains(score.failures, "structure: missing a component from metric") ||
			!slices.ContainsFunc(score.failures, func(failure string) bool {
				return strings.HasPrefix(failure, "view_update: version conflict")
			}) {
			t.Fatalf("stale update scored %+v", score)
		}
	})

	t.Run("sensitivity and HTML colors", func(t *testing.T) {
		for _, html := range []string{validHTML, hexHTML, rgbHTML} {
			public := scoreVisualAnswer(visualAnswerCase{Category: "proactive", HTMLSupported: true},
				modelTrace{calls: []Call{htmlCall(html)}})
			styled := html == validHTML
			if public.parsed != 1 || public.aestheticOK != styled || (len(public.failures) == 0) != styled {
				t.Errorf("HTML style scored %+v for %q", public, html)
			}
		}
		sensitive := visualAnswerCase{Category: "sensitive", HTMLSupported: true}
		score := scoreVisualAnswer(sensitive, modelTrace{calls: []Call{htmlCall(validHTML)}})
		if score.parsed != 1 || score.sensitiveOK || !slices.Contains(score.failures, "view_show: HTML is forbidden in a sensitive context") {
			t.Fatalf("sensitive HTML scored %+v", score)
		}

		secret := Call{Tool: "view_show", Args: map[string]any{"view": map[string]any{
			"fallback": "Sample account form.",
			"sections": []map[string]any{{"items": []map[string]any{{"type": "text", "text": "Sample"}}}},
			"pages": map[string]any{"details": map[string]any{"sections": []map[string]any{
				{"items": []map[string]any{{"type": "field", "name": "secret", "label": "Secret", "kind": "secret"}}},
			}}},
		}}}
		showSecret := scoreVisualAnswer(sensitive, modelTrace{calls: []Call{secret}})
		if showSecret.sensitiveOK || showSecret.parsed != 0 {
			t.Fatalf("secret field on a detail page scored %+v", showSecret)
		}
	})

	t.Run("model numbers are used", func(t *testing.T) {
		for _, c := range loadVisualAnswerCases(t) {
			if c.Name == "fuel_cost_calculator" {
				unbound := strings.Replace(c.Reference, `"bind":"distance"`, `"bind":"unused"`, 1)
				score := scoreVisualAnswer(c, modelTrace{replies: []string{unbound}})
				if score.aestheticOK || !slices.ContainsFunc(score.failures, func(failure string) bool {
					return strings.HasPrefix(failure, "state initialization:")
				}) {
					t.Errorf("unused model value scored %+v", score)
				}
				return
			}
		}
		t.Fatal("missing calculator fixture")
	})
}
