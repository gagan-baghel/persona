package rulebooks

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// rulebook_read (docs/assistant/rulebooks.md): any of the owner's own conversations (the main one, leaders, side
// chats) reads the managed rulebooks, read-only. It is a built-in tool: an extension declaring memory_sources does not
// withhold it, as it withholds connectors' read tools (extmgr memory_sources.go).

type rulebookReadArgs struct {
	Rulebook       string `json:"rulebook"`
	Format         string `json:"format"`
	Group          string `json:"group"`
	Query          string `json:"query"`
	IncludeHistory bool   `json:"include_history"`
	EntryID        string `json:"entry_id"`
	ReviewDue      bool   `json:"review_due"`
}

func (s *Component) ToolRead(ctx context.Context, machine, session string, args json.RawMessage, now time.Time) (string, error) {
	if !s.host.OwnerReader(ctx, machine, session) {
		return "", errors.New("rulebooks are only available in the owner's assistant conversations")
	}
	var a rulebookReadArgs
	if err := strictParams("rulebook_read", args, &a); err != nil {
		return "", err
	}
	if !slices.Contains([]string{"", "markdown", "entries"}, a.Format) {
		return "", errors.New("format is markdown or entries")
	}
	personal := machine != "" && machine == s.host.OwnMachine(ctx)
	books := s.LoadRulebooks(ctx)
	if a.EntryID != "" {
		return s.rulebookEntryRead(ctx, books, strings.TrimSpace(a.EntryID), personal)
	}
	var cfg assistantwire.RulebookConfig
	switch {
	case a.Rulebook != "":
		i := slices.IndexFunc(books, func(c assistantwire.RulebookConfig) bool { return c.Slug == a.Rulebook })
		if i < 0 {
			return "", fmt.Errorf("no rulebook %q (the owner sets them up in assistant.rulebooks)", a.Rulebook)
		}
		cfg = books[i]
	case len(books) == 1:
		cfg = books[0]
	default:
		return rulebookList(books), nil
	}
	entries, err := s.Entries(ctx, cfg.Slug, personal)
	if err != nil {
		return "", err
	}
	today := now.UTC().Format(time.DateOnly)
	query := strings.ToLower(strings.TrimSpace(a.Query))
	entries = slices.DeleteFunc(entries, func(e proto.AssistantEntry) bool {
		if a.Group != "" && e.Rule.Group != a.Group {
			return true
		}
		if query != "" && !strings.Contains(strings.ToLower(e.Text+"\n"+e.Rule.CompactText+"\n"+e.Rule.Key), query) {
			return true
		}
		if a.ReviewDue && (!Active(e, now) || e.Rule.ReviewBy == "" || e.Rule.ReviewBy > today) {
			return true
		}
		return !a.IncludeHistory && !Active(e, now)
	})
	if a.Format == "entries" {
		b, err := json.Marshal(map[string]any{"rulebook": cfg.Slug, "entries": entries})
		return string(b), err
	}
	r := Render(cfg, entries, now)
	out := r.ActiveMarkdown
	if r.ActiveCount == 0 {
		out += "\n(no active rules match)\n"
	}
	if a.IncludeHistory && r.HistoryMarkdown != "" {
		out += "\n" + r.HistoryMarkdown
	}
	if len(r.ReviewDue) > 0 || len(r.ExpiringSoon) > 0 {
		out += fmt.Sprintf("\n(%d due for review, %d expiring within a week)\n", len(r.ReviewDue), len(r.ExpiringSoon))
	}
	return out, nil
}

// rulebookEntryRead is one entry of a rulebook the owner set up, as JSON.
func (s *Component) rulebookEntryRead(ctx context.Context, books []assistantwire.RulebookConfig, id string, personal bool) (string, error) {
	st := s.entriesDB()
	if st == nil {
		return "", errors.New("rulebooks require the manager database")
	}
	e, err := st.AssistantEntry(ctx, id)
	if errors.Is(err, db.ErrEntryNotFound) || err == nil && (e.Type != "rule" || e.Rule == nil || e.Scope.Personal && !personal ||
		!slices.ContainsFunc(books, func(c assistantwire.RulebookConfig) bool { return c.Slug == e.Rule.Rulebook })) {
		return "", fmt.Errorf("no rulebook entry %q", id)
	}
	if err != nil {
		return "", err
	}
	b, err := json.Marshal(e)
	return string(b), err
}

// rulebookList names the rulebooks for a reader who did not say which.
func rulebookList(books []assistantwire.RulebookConfig) string {
	if len(books) == 0 {
		return "No managed rulebooks are set up (the owner sets them up in assistant.rulebooks)."
	}
	var b strings.Builder
	b.WriteString("Rulebooks (pass rulebook):\n")
	for _, c := range books {
		fmt.Fprintf(&b, "- %s: %s", c.Slug, textfmt.OneLine(c.Title))
		if d := strings.TrimSpace(c.Description); d != "" {
			fmt.Fprintf(&b, ". %s", textfmt.OneLine(d))
		}
		b.WriteString("\n")
	}
	return b.String()
}
