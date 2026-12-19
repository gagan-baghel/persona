package todocategory

import (
	"errors"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/assistant/repository"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

const (
	NameLimit  = 48
	HintLimit  = 240
	ValueLimit = 200
)

// CompiledRule is one validated category rule with its compiled title pattern. Fields stay unexported: the
// engine is the only reader; the root package reaches the catalog through Settings methods.
type CompiledRule struct {
	categoryID assistantwire.TodoCategoryID
	rule       assistantwire.TodoCategoryRule
	pattern    *regexp.Regexp
}

// Settings is the compiled category catalog: the wire settings plus the active compiled rules in rank order.
type Settings struct {
	wire  assistantwire.TodoCategorySettings
	rules []CompiledRule
}

// Catalog returns the persisted catalog settings (categories, revision, switches). Named Catalog rather than
// Wire because the domain out-wire-ref guard reserves the .Wire selector for adapter packages.
func (c Settings) Catalog() assistantwire.TodoCategorySettings { return c.wire }

// Signals are the deterministic signals a category rule matches against.
type Signals struct {
	title        string
	project      string
	source       string
	repositories []string
	fromInbox    bool
}

// NewSignals builds a Signals value, copying the repository slice.
func NewSignals(title, project, source string, repositories []string, fromInbox bool) Signals {
	return Signals{
		title:        title,
		project:      project,
		source:       source,
		repositories: slices.Clone(repositories),
		fromInbox:    fromInbox,
	}
}

// Equal reports whether two signal sets are the same (used to skip redundant AI re-classification).
func (s Signals) Equal(other Signals) bool {
	return s.title == other.title && s.project == other.project && s.source == other.source &&
		s.fromInbox == other.fromInbox && slices.Equal(s.repositories, other.repositories)
}

// Title is the to-do title the classifier and rule matching see.
func (s Signals) Title() string { return s.title }

func TextValid(value string, limit int) bool {
	return utf8.RuneCountInString(value) <= limit && !strings.ContainsFunc(value, unicode.IsControl)
}

func NormalizeRule(rule assistantwire.TodoCategoryRule) (CompiledRule, error) {
	rule.Value = strings.TrimSpace(rule.Value)
	out := CompiledRule{rule: rule}
	if rule.Value == "" || !TextValid(rule.Value, ValueLimit) {
		return out, errors.New("rule value is empty or too long")
	}
	switch rule.Kind {
	case assistantwire.TodoCategoryRepository:
		identity, err := repository.ParseReference(rule.Value)
		if err != nil {
			return out, errors.New("enter a repository URL")
		}
		out.rule.Value = identity.CanonicalURL
	case assistantwire.TodoCategoryProject, assistantwire.TodoCategoryKeyword:
		out.rule.Value = strings.ToLower(rule.Value)
	case assistantwire.TodoCategoryOrigin:
		switch rule.Value {
		case "manual", "chat", "inbox", "github":
		default:
			return out, errors.New("unknown to-do source")
		}
	case assistantwire.TodoCategoryPattern:
		pattern, err := regexp.Compile("(?i)" + rule.Value)
		if err != nil {
			return out, errors.New("invalid title pattern")
		}
		out.pattern = pattern
	default:
		return out, errors.New("unknown rule type")
	}
	return out, nil
}

// RuleRank orders rule kinds within a category: a linked repository or project is a stronger signal than a broad
// source or title match. A to-do can take only the first match.
func RuleRank(kind assistantwire.TodoCategoryRuleKind) int {
	switch kind {
	case assistantwire.TodoCategoryRepository:
		return 0
	case assistantwire.TodoCategoryProject:
		return 1
	case assistantwire.TodoCategoryOrigin:
		return 2
	default:
		return 3
	}
}

// Compile validates and compiles a category catalog, sorting active rules by rank.
func Compile(in assistantwire.TodoCategorySettings) (Settings, error) {
	if len(in.Categories) > assistantwire.MaxTodoCategories {
		return Settings{}, errors.New("at most eight categories are allowed")
	}
	out := Settings{wire: in}
	out.wire.Categories = make([]assistantwire.TodoCategory, 0, len(in.Categories))
	names := make(map[string]bool, len(in.Categories))
	ids := make(map[assistantwire.TodoCategoryID]bool, len(in.Categories))
	for _, category := range in.Categories {
		category.Name = strings.TrimSpace(category.Name)
		category.Hint = strings.TrimSpace(category.Hint)
		name := strings.ToLower(category.Name)
		if name == "" || names[name] || !TextValid(category.Name, NameLimit) {
			return Settings{}, errors.New("category names must be short, nonempty and unique")
		}
		if category.ID == "" || ids[category.ID] || !TextValid(category.Hint, HintLimit) {
			return Settings{}, errors.New("invalid category ID or hint")
		}
		ids[category.ID], names[name] = true, true
		if len(category.Rules) > assistantwire.MaxRulesPerTodoCategory {
			return Settings{}, errors.New("at most twelve rules per category are allowed")
		}
		rules := category.Rules
		category.Rules = nil
		for _, rule := range rules {
			compiled, err := NormalizeRule(rule)
			if err != nil {
				return Settings{}, err
			}
			if slices.Contains(category.Rules, compiled.rule) {
				continue
			}
			category.Rules = append(category.Rules, compiled.rule)
			if !category.Paused {
				compiled.categoryID = category.ID
				out.rules = append(out.rules, compiled)
			}
		}
		out.wire.Categories = append(out.wire.Categories, category)
	}
	slices.SortStableFunc(out.rules, func(a, b CompiledRule) int {
		return RuleRank(a.rule.Kind) - RuleRank(b.rule.Kind)
	})
	return out, nil
}

// Category returns the catalog category with the given id.
func (c Settings) Category(id assistantwire.TodoCategoryID) (assistantwire.TodoCategory, bool) {
	for _, category := range c.wire.Categories {
		if category.ID == id {
			return category, true
		}
	}
	return assistantwire.TodoCategory{}, false
}

// RuleMatch returns the first matching active category id (rules are rank-ordered).
func (c Settings) RuleMatch(s Signals) assistantwire.TodoCategoryID {
	for _, rule := range c.rules {
		if rule.Matches(s) {
			return rule.categoryID
		}
	}
	return ""
}

func (r CompiledRule) Matches(s Signals) bool {
	switch r.rule.Kind {
	case assistantwire.TodoCategoryRepository:
		return slices.Contains(s.repositories, r.rule.Value)
	case assistantwire.TodoCategoryProject:
		return strings.EqualFold(s.project, r.rule.Value)
	case assistantwire.TodoCategoryOrigin:
		return s.source == r.rule.Value || r.rule.Value == "inbox" && s.fromInbox
	case assistantwire.TodoCategoryKeyword:
		return strings.Contains(strings.ToLower(s.title), r.rule.Value)
	case assistantwire.TodoCategoryPattern:
		return r.pattern != nil && r.pattern.MatchString(s.title)
	}
	return false
}

// SuggestedRule builds the single best rule for a newly seen signal (used by the learn-rule flow).
func (s Signals) SuggestedRule() *assistantwire.TodoCategoryRule {
	if len(s.repositories) == 1 && TextValid(s.repositories[0], ValueLimit) {
		return &assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryRepository, Value: s.repositories[0]}
	}
	if s.project != "" && TextValid(s.project, ValueLimit) {
		return &assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryProject, Value: strings.ToLower(s.project)}
	}
	phrase := strings.TrimSpace(s.title)
	if phrase == "" || !TextValid(phrase, ValueLimit) {
		return nil
	}
	return &assistantwire.TodoCategoryRule{Kind: assistantwire.TodoCategoryKeyword, Value: strings.ToLower(phrase)}
}
