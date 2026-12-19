package entrysources

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/behaviorevents"
	"github.com/nwverse/persona/server/internal/assistant/entries"
	"github.com/nwverse/persona/server/internal/assistant/memoryapp"
	"github.com/nwverse/persona/server/internal/assistant/memrecall"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type RecallQuery = memrecall.Query

// ResolveRecallProject avoids reading ambient project bindings for explicit
// personal and all-channel searches without a project.
func ResolveRecallProject(ctx context.Context, machine, session, project string, q RecallQuery, resolve func(context.Context, string, string, string, string) (string, string)) (string, string) {
	if !q.NeedsProject(project) {
		return "", ""
	}
	return resolve(ctx, machine, session, project, q.Tag())
}

const (
	// cardDecisionDefaultTTL bounds interactive question-card decisions unless superseded earlier.
	cardDecisionDefaultTTL = 14 * 24 * time.Hour
	// TodoTagPrefix starts the tag a card decision carries for the to-do its card is about ("todo:<id>"). The root's
	// leader memory reads it back.
	TodoTagPrefix = "todo:"
	// DirectionTagPrefix starts the tag a card decision carries for the direction it belongs to ("direction:<leader
	// conversation>"). The root's leader memory reads it back.
	DirectionTagPrefix = "direction:"
)

// recalledMemory is one of the memory extension's entries as the entries tool's answer gives it: the root's
// recalledMemory (memory_extension_source.go) as JSON.
type recalledMemory struct {
	ID   string `json:"id"`
	Text string `json:"text"`
}

// ledger is the store's ledger, as entries' DB has it: nil without the manager database.
func (c *Component) ledger() entries.Ledger {
	st, _ := c.host.Store().(entries.Ledger)
	return st
}

func interactionTodoID(ix proto.Interaction) string {
	if id := strings.TrimSpace(string(ix.TodoID)); id != "" {
		return id
	}
	if len(ix.ToolInput) > 0 {
		var raw struct {
			TodoID string `json:"todo_id"`
		}
		if json.Unmarshal(ix.ToolInput, &raw) == nil {
			if id := strings.TrimSpace(raw.TodoID); id != "" {
				return id
			}
		}
	}
	return ""
}

func (c *Component) cardDecisionScopeAndMeta(ctx context.Context, ix proto.Interaction) (projects []string, tags []string, expiresAt time.Time) {
	addProject := func(slug string) {
		slug = strings.TrimSpace(slug)
		if slug != "" && !slices.Contains(projects, slug) {
			projects = append(projects, slug)
		}
	}
	addTag := func(tag string) {
		tag = strings.TrimSpace(tag)
		if tag != "" && !slices.Contains(tags, tag) {
			tags = append(tags, tag)
		}
	}

	todoID, project, supervisor, direction := c.host.CardTodoScope(ctx, interactionTodoID(ix), ix.MachineID, ix.SessionID)
	if todoID != "" {
		addTag(TodoTagPrefix + todoID)
		addProject(project)
		if sup := strings.TrimSpace(supervisor); sup != "" && c.host.IsLeader(ctx, sup) {
			addTag(DirectionTagPrefix + sup)
			if len(projects) == 0 {
				slug, _ := c.host.LeaderBoundProject(ctx, sup)
				addProject(slug)
			}
		} else if d := strings.TrimSpace(direction); d != "" {
			addTag(DirectionTagPrefix + d)
		}
	}
	if c.host.IsLeader(ctx, ix.SessionID) {
		addTag(DirectionTagPrefix + ix.SessionID)
		if len(projects) == 0 {
			slug, _ := c.host.LeaderBoundProject(ctx, ix.SessionID)
			addProject(slug)
		}
	}
	// Derive TTL deterministically from card timestamps so idempotent replays produce identical immutable content.
	baseAt := ix.CreatedAt
	if baseAt.IsZero() {
		baseAt = ix.ExpiresAt
	}
	if !baseAt.IsZero() {
		expiresAt = baseAt.UTC().Truncate(time.Microsecond).Add(cardDecisionDefaultTTL)
	}
	return projects, tags, expiresAt
}

// CardDecisions writes the owner's answers to question card ix, resolved as r with status, into the ledger as
// decisions, and records the answer's behavior event. These are trusted card resolutions. Model-supplied quotes enter
// as inferred until the source messages verify them.
func (c *Component) CardDecisions(ctx context.Context, ix proto.Interaction, r proto.Resolution, status string) error {
	st := c.ledger()
	if st == nil || ix.Kind != proto.IxQuestion || ix.Secret || len(ix.Fields) > 0 || r.Dismiss || r.Cancel || (status != "resolved" && !(status == "expired" && r.AnsweredBy == proto.AnsweredByDefault)) {
		return nil
	}
	// A conversation that cannot be told about counts as an ordinary one (the root's isGuest).
	guest, err := c.host.Guest(ctx, ix.MachineID, ix.SessionID)
	if err != nil {
		c.host.Logf("assistant: %v", err)
	}
	if guest {
		return nil
	}
	if ix.ID != "" && len(r.Answers) > 0 {
		behaviorevents.New(func() any { return c.host.Store() }, c.host.Logf).RecordAskBehavior(ctx, ix, r.AnsweredBy)
	}
	if r.AnsweredBy != "" || status != "resolved" {
		return nil
	}
	for _, q := range ix.Questions {
		answer, ok := r.Answers[q.Question]
		if !ok || strings.TrimSpace(answer) == "" {
			continue
		}
		options := []string{}
		selected := []string{}
		rejected := []string{}
		for _, o := range q.Options {
			options = append(options, o.Label)
		}
		// Resolution answers are display text, possibly a free-form answer or a
		// multi-selection. Preserve the exact answer rather than guessing splits.
		if !slices.Contains(options, answer) {
			options = append(options, answer)
		}
		selected = append(selected, answer)
		if !q.MultiSelect {
			for _, o := range q.Options {
				if o.Label != answer {
					rejected = append(rejected, o.Label)
				}
			}
		}
		projects, tags, expiresAt := c.cardDecisionScopeAndMeta(ctx, ix)
		e := proto.AssistantEntry{ID: proto.AssistantEntryID(entrySourceID("card", ix.MachineID, ix.ID, q.Question)), Type: "decision", Text: q.Question + ": " + answer, Quote: answer,
			OriginSpace: c.entriesSourceSpace(ctx, ix.MachineID, ix.SessionID), Source: proto.AssistantEntrySource{Machine: ix.MachineID, Session: ix.SessionID, Card: proto.AssistantEntryCardID(ix.ID)}, Scope: proto.AssistantEntryScope{Executor: "system", Machine: []string{ix.MachineID}, Project: projects, Personal: true},
			ExpiresAt: expiresAt, Tag: tags,
			Trust: "user_verbatim", By: "user", Status: "active", Decision: &proto.AssistantEntryDecision{Options: options, Selected: selected, Rejected: rejected, Reason: r.Reason, Reversible: ix.Reversible}}
		if _, err := st.AppendAssistantEntry(ctx, e); err != nil {
			return err
		}
	}
	return nil
}

func entrySourceID(parts ...string) string {
	b, _ := json.Marshal(parts)
	sum := sha256.Sum256(b)
	return "entry_" + hex.EncodeToString(sum[:16])
}

// Tool is the entries tool for machine's conversation session: name is decisions_query (the ledger's decisions, as a
// recall takes them, with the memory extension's entries) or decision_record (a model's decision and the user quotes
// it cites). The answer is JSON.
func (c *Component) Tool(ctx context.Context, machine, session, name string, args json.RawMessage) (string, error) {
	// Only private assistant sessions have these tools; still enforce the boundary
	// here so a direct call cannot bypass the catalog.
	guest, err := c.host.Guest(ctx, machine, session)
	if err != nil || guest || c.host.OutwardReader(ctx) {
		return "", errors.New("entries are only available in the owner's assistant conversations")
	}
	if name == "decisions_query" {
		var p struct {
			proto.AssistantEntriesParams
			Channel string   `json:"channel"`
			Domain  string   `json:"domain"`
			Layers  []string `json:"layers"`
		}
		if err := strictParams(name, args, &p); err != nil {
			return "", err
		}
		personalScope := p.Scope != nil && p.Scope.Personal != nil && *p.Scope.Personal
		project := p.Project
		if p.Scope != nil && memrecall.NormalizeProject(project) == "" {
			for _, raw := range p.Scope.Project {
				if slug := memrecall.NormalizeProject(raw); slug != "" {
					project = slug
					break
				}
			}
		}
		q, valid := memrecall.ParseQuery(p.Tag, p.Channel, personalScope, memrecall.NormalizeProject(project) != "")
		if !valid {
			return "", conversationsInvalid(name, "invalid channel or incompatible project")
		}
		if !memoryapp.ValidDomain(p.Domain) || slices.ContainsFunc(p.Layers, func(l string) bool { return !memoryapp.ValidLayer(l) }) {
			return "", conversationsInvalid(name, "invalid memory domain or layer")
		}
		q = q.WithFilters(p.Domain, p.Layers)
		p.Type = "decision"
		personal := machine != "" && machine == c.host.OwnerMachine(ctx)
		out, err := c.host.ListEntries(ctx, p.AssistantEntriesParams, personal)
		if err != nil {
			return "", err
		}
		// A recall (scene 2, the root's memory_assemble.go): what the conversation's track said, general entries
		// from elsewhere, and sensitive ones from elsewhere only when the conversation carries their categories.
		// Filtered after the page is read, so the cursor and has_more stay the ledger's.
		out.Entries = c.host.RecallMemory(ctx, session, out.Entries)
		if out.Entries == nil {
			out.Entries = []proto.AssistantEntry{}
		}
		// The memory extension's entries a recall returns, on the first page and beside the ledger's, so the cursor
		// stays the ledger's (the root's memory_extension_source.go). Filters the extension's entries have no field for
		// (who wrote one, how far it is trusted, a status other than active) leave them out.
		var memory []recalledMemory
		var memoryOmitted string
		if personal && p.After == "" {
			var recalled []proto.AssistantEntry
			if p.By != "" || p.Trust != "" || (p.Status != "" && p.Status != "active") {
				memoryOmitted = "ledger_filters"
			} else {
				recalled = c.host.RecallExtensionMemory(ctx, machine, session, project, q)
			}
			if len(recalled) > 0 {
				delivered := make([]proto.AssistantEntry, 0, len(recalled))
				for _, m := range recalled {
					memory = append(memory, recalledMemory{ID: string(m.ID), Text: m.Text})
					delivered = append(delivered, proto.AssistantEntry{ID: m.ID, MemoryExtension: m.MemoryExtension})
				}
				c.host.JournalMemory(ctx, session, "", "recall", delivered)
			}
		}
		b, err := json.Marshal(struct {
			proto.AssistantEntriesResult
			Memory        []recalledMemory `json:"memory,omitempty"`
			MemoryOmitted string           `json:"memory_omitted,omitempty"`
		}{out, memory, memoryOmitted})
		return string(b), err
	}
	var in struct {
		Entry      json.RawMessage   `json:"entry"`
		UserQuotes []json.RawMessage `json:"user_quotes"`
	}
	if err := strictParams(name, args, &in); err != nil {
		return "", err
	}
	// The outer decoder's DisallowUnknownFields stops at AssistantEntry's
	// custom UnmarshalJSON, so the envelope keeps the raw entry bytes and each
	// one is decoded strictly here: a misspelt field inside entry or a nested
	// user quote must fail the call, never be silently dropped. The ledger's
	// storage read path still uses the lenient decoder.
	var entry proto.AssistantEntry
	if len(in.Entry) > 0 {
		if err := entry.UnmarshalJSONStrict(in.Entry); err != nil {
			return "", conversationsInvalid(name, err.Error())
		}
	}
	quotes := make([]proto.AssistantEntry, 0, len(in.UserQuotes))
	for _, raw := range in.UserQuotes {
		var q proto.AssistantEntry
		if err := q.UnmarshalJSONStrict(raw); err != nil {
			return "", conversationsInvalid(name, err.Error())
		}
		quotes = append(quotes, q)
	}
	st := c.ledger()
	if st == nil {
		return "", errors.New("entries require the manager database")
	}
	e := entry
	e.ID = "entry_pending"
	e.Type = "decision"
	e.By = "agent"
	e.Trust = "agent"
	e.Status = "active"
	e.ExtID = ""
	if e.Quote != "" {
		e.By = "user"
		e.Trust = "inferred"
	}
	if e.Source.Machine == "" {
		e.Source.Machine = machine
	}
	if e.Source.Session == "" {
		e.Source.Session = session
	}
	if e.Scope.Executor == "" {
		e.Scope.Executor = "assistant"
	}
	if e.Scope.Personal && machine != c.host.OwnerMachine(ctx) {
		return "", errors.New("personal entries require the owner's machine")
	}
	// Validate every quote before making any writes. user_quotes is a bounded
	// source inlet; it cannot publish verified user trust or invoke I6.
	if len(quotes) > 20 {
		return "", errors.New("at most 20 user_quotes")
	}
	for i := range quotes {
		q := &quotes[i]
		q.ID = proto.AssistantEntryID(entrySourceID("quote", q.Source.Machine, q.Source.Session, q.Source.Message, q.Quote))
		q.By = "user"
		q.Trust = "inferred"
		q.Status = "active"
		q.Supersedes = ""
		q.ExtID = ""
		if q.Type == "" {
			q.Type = "fact"
		}
		if q.Text == "" {
			q.Text = q.Quote
		}
		if q.Scope.Executor == "" {
			q.Scope.Executor = "assistant"
		}
		if q.Scope.Personal && machine != c.host.OwnerMachine(ctx) {
			return "", errors.New("personal quotes require the owner's machine")
		}
		q.OriginSpace = c.recordedSpace(ctx, machine, session, q.Source)
		if err := db.ValidateAssistantEntry(*q); err != nil {
			return "", err
		}
	}
	e.OriginSpace = c.recordedSpace(ctx, machine, session, e.Source)
	if err := db.ValidateAssistantEntry(e); err != nil {
		return "", err
	}
	if e.Supersedes != "" {
		previous, err := st.AssistantEntry(ctx, e.Supersedes)
		if err != nil {
			return "", err
		}
		if previous.By != "agent" || previous.Trust != "agent" {
			return "", errors.New("a model cannot supersede user or verified entries")
		}
	}
	// Bind replays to the complete normalized request, before the server assigns at.
	db.NormalizeAssistantEntry(&e)
	rawEntry, _ := json.Marshal(e)
	e.ID = proto.AssistantEntryID(entrySourceID("decision", machine, session, string(rawEntry)))
	e, err = st.AppendAssistantEntry(ctx, e)
	if err != nil {
		return "", err
	}
	for _, q := range quotes {
		if _, err := st.AppendAssistantEntry(ctx, q); err != nil {
			return "", err
		}
	}
	b, err := json.Marshal(map[string]any{"entry": e})
	return string(b), err
}

// recordedSpace is the track an entry conversation machine/session records from source was said in (#13532): the hub's,
// never what the model states (a model could otherwise move a finance space's entry into a general one). The
// recording conversation's space when it is in one, so that what a space's conversation records stays its own,
// else the space of the conversation the entry names as its source ("" the main track, or one not found).
func (c *Component) recordedSpace(ctx context.Context, machine, session string, source proto.AssistantEntrySource) string {
	if own := c.entriesSourceSpace(ctx, machine, session); own != "" {
		return own
	}
	if source.Machine == machine && source.Session == session {
		return ""
	}
	return c.entriesSourceSpace(ctx, source.Machine, source.Session)
}

func (c *Component) entriesSourceSpace(ctx context.Context, machine, session string) string {
	if row, ok := c.host.Session(ctx, machine, session); ok {
		return spaceOf(row)
	}
	return ""
}
