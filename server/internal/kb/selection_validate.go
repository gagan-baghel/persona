package kb

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"

	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/lazyre"
)

// ErrSelection is what Validate and ParseSelection refuse a document with (wrapped).
var ErrSelection = kbwire.ErrSelection

// messageSourceKeyPattern is the legal namespace of a per-source override key: the same rule connector ids and
// manifest archive_sources use (server/internal/connector/registry.go validID).
const messageSourceKeyPattern = `^[a-z][a-z0-9]*$`

var messageSourceKey = lazyre.New(messageSourceKeyPattern)

func selErr(f string, a ...any) error {
	return fmt.Errorf("%w: %s", ErrSelection, fmt.Sprintf(f, a...))
}

// ParseSelection reads a whole document strictly (no unknown field, nothing after it) and validates it.
func ParseSelection(raw []byte) (Selection, error) {
	var s Selection
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		return Selection{}, selErr("%v", err)
	}
	if dec.More() {
		return Selection{}, selErr("more than one document")
	}
	if err := s.Validate(); err != nil {
		return Selection{}, err
	}
	return s, nil
}

// Validate checks a whole document: the version; every message rule there, by known names only; the order's levels
// holding every rule exactly once; days and attachment days 1…SelectionMostDays or null; include_all only on
// mentions and context (0…SelectionMostContext) on mine or mentions; per-source rule overrides (Messages.Sources)
// keyed by legal source ids with the same field bounds (the global order stays the only order); items with a
// source, a kind and an id, each once, never stored without being read; history by source with back_days
// 1…SelectionMostDays or null and, when a source carries its own complete messages rules, the same message-rule
// validation as the top level (including any per-source overrides nested in that document).
func (s Selection) Validate() error {
	if s.Version != SelectionVersion {
		return selErr("version %d (want %d)", s.Version, SelectionVersion)
	}
	if err := validateMessageRules("messages", s.Messages); err != nil {
		return err
	}
	if err := checkOrder("docs", s.Docs.Order, DocRuleNames); err != nil {
		return err
	}
	if err := checkRuleNames("docs", mapKeys(s.Docs.Rules), DocRuleNames); err != nil {
		return err
	}
	for name, r := range s.Docs.Rules {
		if err := checkDays("docs."+name+".days", r.Days); err != nil {
			return err
		}
	}
	seen := map[[3]string]bool{}
	for i, it := range s.Items {
		if it.Source == "" || it.ID == "" {
			return selErr("items[%d]: a source and an id are required", i)
		}
		if it.Kind != ItemChat && it.Kind != ItemDoc {
			return selErr("items[%d]: kind %q (chat or doc)", i, it.Kind)
		}
		key := [3]string{it.Source, it.Kind, it.ID}
		if seen[key] {
			return selErr("items[%d]: %s %s of %s is there twice", i, it.Kind, it.ID, it.Source)
		}
		seen[key] = true
		if !it.Read && it.Store {
			return selErr("items[%d]: store needs read", i)
		}
		if err := checkDays(fmt.Sprintf("items[%d].days", i), it.Days); err != nil {
			return err
		}
	}
	for src, h := range s.History {
		if src == "" {
			return selErr("history: a source without a name")
		}
		if err := checkDays("history."+src+".back_days", h.BackDays); err != nil {
			return err
		}
		if h.Messages != nil {
			if err := validateMessageRules("history."+src+".messages", *h.Messages); err != nil {
				return err
			}
		}
	}
	return nil
}

// validateMessageRules checks one complete MessageRules document at prefix (the top-level "messages" or a
// "history.<source>.messages" override): its order levels hold every known rule exactly once, its rules map names
// every known rule and no unknown one, each rule's fields obey the shared bounds, and its per-source overrides
// (Sources) use legal source keys naming known rules with the same field bounds. The top-level document and every
// per-source history override go through this one function so the shapes can never validate differently.
func validateMessageRules(prefix string, mr MessageRules) error {
	if err := checkOrder(prefix+".order", mr.Order, MessageRuleNames); err != nil {
		return err
	}
	if err := checkRuleNames(prefix+".rules", mapKeys(mr.Rules), MessageRuleNames); err != nil {
		return err
	}
	for name, r := range mr.Rules {
		if err := checkMessageRule(prefix+"."+name, name, r); err != nil {
			return err
		}
	}
	for src, rules := range mr.Sources {
		if !messageSourceKey.MatchString(src) {
			return selErr(prefix+".sources: source key %q must match %s", src, messageSourceKeyPattern)
		}
		if len(rules) == 0 {
			return selErr(prefix+".sources.%s: at least one rule is required (remove the source override instead)", src)
		}
		for name, r := range rules {
			if !slices.Contains(MessageRuleNames, name) {
				return selErr(prefix+".sources.%s: unknown rule %q", src, name)
			}
			if err := checkMessageRule(prefix+".sources."+src+"."+name, name, r); err != nil {
				return err
			}
		}
	}
	return nil
}

// checkMessageRule validates one message rule's field bounds at where (the document path it appears at: a global
// `messages.<name>` rule, a `messages.sources.<src>.<name>` override, or the same paths under a history override).
func checkMessageRule(where, name string, r MessageRule) error {
	if err := checkDays(where+".days", r.Days); err != nil {
		return err
	}
	if err := checkDays(where+".attachment_days", r.AttachmentDays); err != nil {
		return err
	}
	if r.IncludeAll != nil && name != RuleMentions {
		return selErr("%s: include_all is only for mentions", where)
	}
	if r.IgnoreBotSenders != nil && name != RuleMentions {
		return selErr("%s: ignore_bot_senders is only for mentions", where)
	}
	if r.Context != nil {
		if name != RuleMine && name != RuleMentions {
			return selErr("%s: context is only for mine and mentions", where)
		}
		if *r.Context < 0 || *r.Context > SelectionMostContext {
			return selErr("%s.context %d (0 to %d)", where, *r.Context, SelectionMostContext)
		}
	}
	return nil
}

func mapKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	return out
}

func checkOrder(what string, order [][]string, names []string) error {
	seen := map[string]bool{}
	for i, level := range order {
		if len(level) == 0 {
			return selErr("%s.order[%d] is empty", what, i)
		}
		for _, r := range level {
			if !slices.Contains(names, r) {
				return selErr("%s.order: unknown rule %q", what, r)
			}
			if seen[r] {
				return selErr("%s.order: %q is there twice", what, r)
			}
			seen[r] = true
		}
	}
	for _, r := range names {
		if !seen[r] {
			return selErr("%s.order: %q is missing", what, r)
		}
	}
	return nil
}

func checkRuleNames(what string, have, names []string) error {
	for _, r := range have {
		if !slices.Contains(names, r) {
			return selErr("%s.rules: unknown rule %q", what, r)
		}
	}
	for _, r := range names {
		if !slices.Contains(have, r) {
			return selErr("%s.rules: %q is missing", what, r)
		}
	}
	return nil
}

func checkDays(what string, d *int) error {
	if d != nil && (*d < 1 || *d > SelectionMostDays) {
		return selErr("%s %d (1 to %d, or null)", what, *d, SelectionMostDays)
	}
	return nil
}
