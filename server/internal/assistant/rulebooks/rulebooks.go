package rulebooks

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/factbooks"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// Managed rulebooks (docs/assistant/rulebooks.md): small sets of rules the owner names in the setting
// assistant.rulebooks, kept as type rule entries of the ledger (each carries rule.rulebook and the tag
// rulebook:<slug>). An extension granted assistant.entries.write curates them (rulebooks_rpc.go); every conversation
// of the owner reads them with rulebook_read; Render turns them into the same Markdown everywhere.

const (
	// maxRulebooks is how many rulebooks the setting holds.
	maxRulebooks = 16
	// maxRulebookEntries bounds how many ledger entries one rulebook read takes in.
	maxRulebookEntries = 2000
	// rulebookExpiringSoon is how close an active rule's expiry is to be listed as expiring soon.
	rulebookExpiringSoon = 7 * 24 * time.Hour
	// rulebookOtherGroup heads the active rules whose group the rulebook does not list.
	rulebookOtherGroup = "Other"
)

// rulebookSlugPattern is a rulebook's slug, and a materialized copy's target name: never a path.
var rulebookSlugPattern = lazyre.New(`^[a-z0-9][a-z0-9_-]{0,63}$`)

// LoadRulebooks are the rulebooks the owner set up (assistant.rulebooks), each valid one in the order saved.
func (s *Component) LoadRulebooks(ctx context.Context) []assistantwire.RulebookConfig {
	if !s.host.StoreInstalled() {
		return []assistantwire.RulebookConfig{}
	}
	out := []assistantwire.RulebookConfig{}
	for _, c := range s.host.SavedRulebooks(ctx) {
		if validRulebook(c) == nil {
			out = append(out, c)
		}
	}
	return out
}

// rulebook is the rulebook slug names, if the owner set it up.
func (s *Component) rulebook(ctx context.Context, slug string) (assistantwire.RulebookConfig, bool) {
	for _, c := range s.LoadRulebooks(ctx) {
		if c.Slug == slug {
			return c, true
		}
	}
	return assistantwire.RulebookConfig{}, false
}

// cleanRulebooks checks the setting's value and fills its defaults: each slug once, valid fields, at most
// maxRulebooks.
func cleanRulebooks(in []assistantwire.RulebookConfig) ([]assistantwire.RulebookConfig, error) {
	if len(in) > maxRulebooks {
		return nil, fmt.Errorf("at most %d rulebooks", maxRulebooks)
	}
	out := make([]assistantwire.RulebookConfig, 0, len(in))
	seen := map[string]bool{}
	for _, c := range in {
		c.Slug = strings.TrimSpace(c.Slug)
		c.Title = strings.TrimSpace(c.Title)
		if c.Title == "" {
			c.Title = c.Slug
		}
		if err := validRulebook(c); err != nil {
			return nil, err
		}
		if seen[c.Slug] {
			return nil, fmt.Errorf("rulebook %q is listed twice", c.Slug)
		}
		seen[c.Slug] = true
		out = append(out, c)
	}
	return out, nil
}

func validRulebook(c assistantwire.RulebookConfig) error {
	if !rulebookSlugPattern.MatchString(c.Slug) {
		return fmt.Errorf("rulebook slug %q must be lowercase letters, digits, - or _ (at most 64)", c.Slug)
	}
	if c.Title == "" || len(c.Title) > 120 || len(c.Description) > 2000 || len(c.HeaderNotice) > 2000 {
		return fmt.Errorf("rulebook %q: a title of at most 120 bytes, a description and header notice of at most 2000", c.Slug)
	}
	if c.MaxLines < 0 || c.MaxBytes < 0 || c.SnapshotMaxBytes < 0 {
		return fmt.Errorf("rulebook %q: limits cannot be negative", c.Slug)
	}
	if len(c.Groups) > 32 {
		return fmt.Errorf("rulebook %q: at most 32 groups", c.Slug)
	}
	for i, g := range c.Groups {
		if strings.TrimSpace(g) == "" || len(g) > 80 || slices.Contains(c.Groups[:i], g) {
			return fmt.Errorf("rulebook %q: groups must be distinct, non-empty and at most 80 bytes", c.Slug)
		}
	}
	if !slices.Contains([]string{"", "system", "assistant", "any"}, c.Scope.Executor) || c.Scope.Executor == "any" && !c.Scope.Personal {
		return fmt.Errorf("rulebook %q: scope executor is system, assistant or any (any needs personal)", c.Slug)
	}
	for _, r := range slices.Concat(c.Audience.Roles, c.Writers.Roles) {
		if !validRulebookRole(r) {
			return fmt.Errorf("rulebook %q: role %q is main, leader or leader:<slug>", c.Slug, r)
		}
	}
	if c.Materialize.TargetSlug != "" && !rulebookSlugPattern.MatchString(c.Materialize.TargetSlug) {
		return fmt.Errorf("rulebook %q: materialize target_slug is a slug, never a path", c.Slug)
	}
	if m := string(c.Materialize.MachineID); strings.ContainsAny(m, `/\`) || len(m) > 128 {
		return fmt.Errorf("rulebook %q: materialize machine_id is a computer id", c.Slug)
	}
	return nil
}

func validRulebookRole(r string) bool {
	if r == "main" || r == "leader" {
		return true
	}
	slug, ok := strings.CutPrefix(r, "leader:")
	return ok && slug != "" && len(slug) <= 128 && !strings.ContainsAny(slug, " \t\n/")
}

// Entries are every ledger entry of rulebook slug (any status), oldest first, at most maxRulebookEntries.
// personal: whether the reader may see personal entries.
func (c *Component) Entries(ctx context.Context, slug string, personal bool) ([]proto.AssistantEntry, error) {
	st := c.entriesDB()
	if st == nil {
		return nil, errors.New("rulebooks require the manager database")
	}
	out := []proto.AssistantEntry{}
	p := proto.AssistantEntriesParams{Limit: 200, Status: "all", Type: "rule", Tag: proto.RulebookTagPrefix + slug}
	for len(out) < maxRulebookEntries {
		page, err := st.ListAssistantEntries(ctx, p, personal)
		if err != nil {
			return nil, err
		}
		for _, e := range page.Entries {
			if e.Rule != nil && e.Rule.Rulebook == slug {
				out = append(out, e)
			}
		}
		if !page.HasMore || page.After == "" {
			break
		}
		p.After = page.After
	}
	return out, nil
}

// Active says whether e is one of the rulebook's active rules at now: active in the ledger and not expired.
func Active(e proto.AssistantEntry, now time.Time) bool {
	return e.Status == "active" && (e.ExpiresAt.IsZero() || now.Before(e.ExpiresAt))
}

// Render renders cfg's entries at now, deterministically: the active rules by group in cfg.Groups' order (the
// groups it does not list after them, by name, then Other), within a group by priority (highest first), key and id;
// each rule its compact text, else its text. Every other entry of the rulebook (superseded, expired, marked wrong) is
// the history, oldest first. Entries of another rulebook are left out.
func Render(cfg assistantwire.RulebookConfig, entries []proto.AssistantEntry, now time.Time) assistantwire.RulebookRender {
	out := assistantwire.RulebookRender{ExpiringSoon: []string{}, ReviewDue: []string{}}
	var active, history []proto.AssistantEntry
	for _, e := range entries {
		if e.Rule == nil || e.Rule.Rulebook != cfg.Slug {
			continue
		}
		if Active(e, now) {
			active = append(active, e)
		} else {
			history = append(history, e)
		}
	}
	groupRank := func(g string) (int, string) {
		if i := slices.Index(cfg.Groups, g); i >= 0 {
			return i, ""
		}
		if g == "" {
			return len(cfg.Groups) + 1, ""
		}
		return len(cfg.Groups), g
	}
	slices.SortStableFunc(active, func(a, b proto.AssistantEntry) int {
		ra, na := groupRank(a.Rule.Group)
		rb, nb := groupRank(b.Rule.Group)
		return cmp.Or(cmp.Compare(ra, rb), cmp.Compare(na, nb), cmp.Compare(b.Rule.Priority, a.Rule.Priority),
			cmp.Compare(a.Rule.Key, b.Rule.Key), cmp.Compare(a.ID, b.ID))
	})
	slices.SortStableFunc(history, func(a, b proto.AssistantEntry) int {
		return cmp.Or(a.At.Compare(b.At), cmp.Compare(a.ID, b.ID))
	})
	today := now.UTC().Format(time.DateOnly)
	var b strings.Builder
	fmt.Fprintf(&b, "# %s\n", textfmt.OneLine(cfg.Title))
	if n := strings.TrimSpace(cfg.HeaderNotice); n != "" {
		fmt.Fprintf(&b, "\n%s\n", n)
	}
	heading := "\x00"
	for _, e := range active {
		g := e.Rule.Group
		if !slices.Contains(cfg.Groups, g) && g == "" {
			g = rulebookOtherGroup
		}
		if g != heading {
			fmt.Fprintf(&b, "\n## %s\n\n", textfmt.OneLine(g))
			heading = g
		}
		fmt.Fprintf(&b, "- %s\n", textfmt.OneLine(cmp.Or(strings.TrimSpace(e.Rule.CompactText), e.Text)))
		if !e.ExpiresAt.IsZero() && e.ExpiresAt.Sub(now) <= rulebookExpiringSoon {
			out.ExpiringSoon = append(out.ExpiringSoon, string(e.ID))
		}
		if e.Rule.ReviewBy != "" && e.Rule.ReviewBy <= today {
			out.ReviewDue = append(out.ReviewDue, string(e.ID))
		}
	}
	out.ActiveMarkdown = b.String()
	out.ActiveLines = strings.Count(out.ActiveMarkdown, "\n")
	out.ActiveBytes = len(out.ActiveMarkdown)
	sum := sha256.Sum256([]byte(out.ActiveMarkdown))
	out.ActiveSHA256 = hex.EncodeToString(sum[:])
	out.ActiveCount = len(active)
	if len(history) > 0 {
		var h strings.Builder
		fmt.Fprintf(&h, "# %s: history\n\n", textfmt.OneLine(cfg.Title))
		for _, e := range history {
			status := e.Status
			if status == "active" {
				status = "expired"
			}
			fmt.Fprintf(&h, "- [%s] %s", status, textfmt.OneLine(e.Text))
			if e.Rule.Key != "" {
				fmt.Fprintf(&h, " (key %s)", e.Rule.Key)
			}
			if note := strings.TrimSpace(e.Rule.SupersedeNote); note != "" {
				fmt.Fprintf(&h, ": %s", textfmt.OneLine(note))
			}
			h.WriteString("\n")
		}
		out.HistoryMarkdown = h.String()
	}
	return out
}

// GetRulebooks is assistant.rulebooks as saved, a JSON list.
func (c *Component) GetRulebooks(ctx context.Context) (string, error) {
	raw, err := json.Marshal(c.LoadRulebooks(ctx))
	return "now: " + string(raw) + "\n", err
}

// SetRulebooks saves assistant.rulebooks: the whole list, checked (cleanRulebooks); [] removes them.
func (s *Component) SetRulebooks(ctx context.Context, raw json.RawMessage) (*Change, error) {
	var in []assistantwire.RulebookConfig
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		return nil, i18n.Err("assistant-settings_tool.bad_rulebooks", i18n.Args{"err": err.Error()})
	}
	value, err := cleanRulebooks(in)
	if err != nil {
		return nil, i18n.Err("assistant-settings_tool.bad_rulebooks", i18n.Args{"err": err.Error()})
	}
	before := s.LoadRulebooks(ctx)
	if reflect.DeepEqual(before, value) || len(before) == 0 && len(value) == 0 {
		return &Change{summary: i18n.T(s.host.Lang(ctx), "assistant-settings_tool.rulebooks_unchanged")}, nil
	}
	if s.host.Store() == nil {
		return nil, errors.New("no database on this hub")
	}
	slugs := func(l i18n.Lang, books []assistantwire.RulebookConfig) string {
		if len(books) == 0 {
			return i18n.T(l, "assistant-settings_tool.none")
		}
		names := make([]string, 0, len(books))
		for _, c := range books {
			names = append(names, c.Slug)
		}
		return strings.Join(names, ", ")
	}
	return &Change{cardText: func(l i18n.Lang) string {
		return i18n.T(l, "assistant-settings_tool.change_rulebooks", i18n.Args{"before": slugs(l, before), "after": slugs(l, value)})
	}, apply: func(ctx context.Context) (string, error) {
		if err := s.host.SaveRulebooks(ctx, value); err != nil {
			return "", err
		}
		s.host.SettingsChanged(ctx)
		s.rulebookViewsChanged(ctx) // a target, a computer or the order may be new: the copies follow (rulebook_materialize.go)
		return i18n.T(s.host.Lang(ctx), "assistant-settings_tool.rulebooks_saved", i18n.Args{"value": slugs(s.host.Lang(ctx), value)}), nil
	}}, nil
}

// loadFactbooks are the managed factbooks the owner set up (assistant.factbooks), each valid one in the order saved.
// The pure configuration policy lives in internal/assistant/factbooks.
func (s *Component) loadFactbooks(ctx context.Context) []assistantwire.FactbookConfig {
	if !s.host.StoreInstalled() {
		return []assistantwire.FactbookConfig{}
	}
	out := []assistantwire.FactbookConfig{}
	for _, c := range s.host.SavedFactbooks(ctx) {
		if factbooks.ValidateConfig(c) == nil {
			out = append(out, c)
		}
	}
	return out
}

// GetFactbooks is assistant.factbooks as saved, a JSON list.
func (c *Component) GetFactbooks(ctx context.Context) (string, error) {
	raw, err := json.Marshal(c.loadFactbooks(ctx))
	return "now: " + string(raw) + "\n", err
}

// SetFactbooks saves assistant.factbooks: the whole list, strict-decoded and checked by the factbooks component; []
// removes them. The approval card and the settings write stay with the root's settings tool (Change).
func (c *Component) SetFactbooks(ctx context.Context, raw json.RawMessage) (*Change, error) {
	value, err := factbooks.ParseConfigs(raw)
	if err != nil {
		return nil, factbooks.BadSettingsError(err)
	}
	before := c.loadFactbooks(ctx)
	if factbooks.SameConfigs(before, value) || len(before) == 0 && len(value) == 0 {
		return &Change{summary: factbooks.UnchangedSummary(c.host.Lang(ctx))}, nil
	}
	if c.host.Store() == nil {
		return nil, errors.New("no database on this hub")
	}
	return &Change{cardText: func(l i18n.Lang) string {
		return factbooks.ChangeCardText(l, before, value)
	}, apply: func(ctx context.Context) (string, error) {
		if err := c.host.SaveFactbooks(ctx, value); err != nil {
			return "", err
		}
		c.host.SettingsChanged(ctx)
		return factbooks.SavedMessage(c.host.Lang(ctx), value), nil
	}}, nil
}
