// Package convproject keeps which knowledge-base project each assistant conversation is in (#31854): any
// conversation, not only a direction, can be put in one project, and one project can hold many conversations. The
// book is the assistant's (settings assistant.conversation_projects, by session id) and keeps each project's slug;
// the routes let the apps read a binding (with suggestions while there is none), list them all and change one.
//
// What a bound conversation hands out with task_plan or todo_create without naming a project goes in its project
// (assistant.inheritedProject), so the Tasks board's "By project" groups it at once. The binding is not on the
// session rows: proto.Session is at its allocation size class (session_size_test.go).
//
//persona:layer application
package convproject

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/reqbody"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
	"github.com/nwverse/persona/server/internal/lazyre"
	"github.com/nwverse/persona/server/internal/wireids"
)

// Key is the settings key of the book.
const Key = "assistant.conversation_projects"

// ErrNoStore: the book can't be saved without a settings store.
var ErrNoStore = errors.New("conversation projects can't be saved: no store")

type binding struct {
	MachineID string    `json:"machine_id,omitempty"`
	Project   string    `json:"project"`
	By        string    `json:"by"` // user | assistant
	At        time.Time `json:"at"`
}

// Store reads and writes one settings value as JSON.
type Store interface {
	Setting(ctx context.Context, key string, out any) (bool, error)
	PutSetting(ctx context.Context, key string, v any) error
}

// Book is the bindings, read once from the store and replaced whole on each write. Its zero value is an empty,
// unloaded book.
type Book struct {
	mu     sync.Mutex
	loaded bool
	m      map[string]binding // by session id
}

func (b *Book) loadLocked(ctx context.Context, st Store) (map[string]binding, error) {
	if b.loaded {
		return b.m, nil
	}
	m := map[string]binding{}
	if st != nil {
		if _, err := st.Setting(ctx, Key, &m); err != nil {
			return nil, fmt.Errorf("read conversation projects: %w", err)
		}
	}
	if m == nil {
		m = map[string]binding{}
	}
	b.m, b.loaded = m, true
	return m, nil
}

func (b *Book) snapshot(ctx context.Context, st Store) (map[string]binding, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.loadLocked(ctx, st)
}

// Project is the slug conversation id is in; "" for none or while the book can't be read.
func (b *Book) Project(ctx context.Context, st Store, id string) string {
	rows, err := b.snapshot(ctx, st)
	if err != nil {
		return ""
	}
	return rows[id].Project
}

// Each calls fn for every bound conversation, by session id in order; it fails while the book can't be read.
func (b *Book) Each(ctx context.Context, st Store, fn func(id, machine, project string)) error {
	rows, err := b.snapshot(ctx, st)
	if err != nil {
		return err
	}
	for _, id := range slices.Sorted(maps.Keys(rows)) {
		fn(id, rows[id].MachineID, rows[id].Project)
	}
	return nil
}

// Set puts conversation id (on machine) in the project slug, "" taking it out; by is who did it (user | assistant).
// It reports whether anything changed.
func (b *Book) Set(ctx context.Context, st Store, machine, id, slug, by string, now time.Time) (bool, error) {
	if st == nil {
		return false, ErrNoStore
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	rows, err := b.loadLocked(ctx, st)
	if err != nil {
		return false, err
	}
	if rows[id].Project == slug {
		return false, nil
	}
	next := maps.Clone(rows)
	if slug == "" {
		delete(next, id)
	} else {
		next[id] = binding{MachineID: machine, Project: slug, By: by, At: now.UTC()}
	}
	if err := st.PutSetting(ctx, Key, next); err != nil {
		b.loaded = false // what the store holds now is not known: read it again next time
		return false, err
	}
	b.m = next
	return true, nil
}

// Install replaces the book's contents without a store (tests and recovery).
func (b *Book) Install(rows map[string]string) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.m, b.loaded = make(map[string]binding, len(rows)), true
	for id, project := range rows {
		b.m[id] = binding{Project: project}
	}
}

// Host is what the book needs from the assistant.
type Host interface {
	// Store is the settings store; nil without one.
	Store() Store
	// Engine is the knowledge base; an error while it is off or unreadable.
	Engine(ctx context.Context) (*kb.Engine, error)
	// Conversation is the computer conversation id is on ("" for an unknown one) and the words that describe it (its
	// title and tags); an error when it can't be bound now. The words come even with an error.
	Conversation(ctx context.Context, id string) (string, []string, error)
}

// ErrNoConversation: the conversation to bind is not known.
var ErrNoConversation = i18n.Err("http-status.not_found")

// Suggestions is how many projects an unbound conversation is offered.
const Suggestions = 3

var idRe = lazyre.New(`^[A-Za-z0-9._-]{1,128}$`)

// live is the live project name names (by slug, name or alias), nil for none.
func live(e *kb.Engine, name string) *kb.Project {
	p := e.FindProject(name)
	if p == nil || !p.Live() || p.Status == "ignored" {
		return nil
	}
	return p
}

// Resolve is the slug of the live project name names; "" for "", an error for no such project.
func Resolve(ctx context.Context, h Host, name string) (string, error) {
	name = strings.TrimSpace(name)
	if name == "" {
		return "", nil
	}
	e, err := h.Engine(ctx)
	if err != nil {
		return "", fmt.Errorf("project %q can't be checked: %w", name, err)
	}
	p := live(e, name)
	if p == nil {
		return "", fmt.Errorf("no knowledge-base project %q: give the slug or name of an existing one (kb_list projects)", name)
	}
	return p.Slug, nil
}

// Inherited is the project a task or to-do handed out by conversation self goes in when the call names none (given
// is what the call named; it wins when not blank): the conversation's project while it is still live, else "". A
// project removed since never fails the call that would have inherited it.
func (b *Book) Inherited(ctx context.Context, h Host, self, given string) string {
	if strings.TrimSpace(given) != "" {
		return given
	}
	slug := b.Project(ctx, h.Store(), self)
	if slug == "" {
		return ""
	}
	if e, err := h.Engine(ctx); err == nil && live(e, slug) != nil {
		return live(e, slug).Slug
	}
	return ""
}

// Bind puts conversation id (on machine) in the project project names (slug, name or alias), "" taking it out; by
// is who did it. It returns the slug kept and whether anything changed.
func (b *Book) Bind(ctx context.Context, h Host, machine, id, project, by string) (string, bool, error) {
	slug, err := Resolve(ctx, h, project)
	if err != nil {
		return "", false, err
	}
	changed, err := b.Set(ctx, h.Store(), machine, id, slug, by, time.Now())
	return slug, changed, err
}

// View is what the apps show of conversation id's project: the binding and its name, or, while it has none, the
// projects its title and tags suggest. It fails only while the book can't be read.
func (b *Book) View(ctx context.Context, h Host, id string) (assistantwire.ConversationProjectView, error) {
	view := assistantwire.ConversationProjectView{ConversationID: wireids.ConversationID(id)}
	rows, err := b.snapshot(ctx, h.Store())
	if err != nil {
		return view, err
	}
	view.MachineID, view.Project = wireids.MachineID(rows[id].MachineID), rows[id].Project
	e, err := h.Engine(ctx)
	if err != nil {
		return view, nil // the knowledge base is off or unreadable: the binding still shows, by slug
	}
	if view.Project != "" {
		if p, ok := e.ProjectLookup().Project(view.Project); ok && p.Live() && p.Status != "ignored" {
			view.Name = p.Name
		}
		return view, nil
	}
	_, words, _ := h.Conversation(ctx, id)
	for _, p := range e.ProjectLookup().Suggest(words, Suggestions) {
		view.Suggestions = append(view.Suggestions, assistantwire.ConversationProjectSuggestion{Project: p.Slug, Name: p.Name})
	}
	return view, nil
}

// List is every binding with its project's name.
func (b *Book) List(ctx context.Context, h Host) (assistantwire.ConversationProjectsList, error) {
	var lookup *kb.ProjectLookup
	if e, err := h.Engine(ctx); err == nil {
		lookup = e.ProjectLookup()
	}
	out := assistantwire.ConversationProjectsList{Conversations: []assistantwire.ConversationProjectView{}}
	err := b.Each(ctx, h.Store(), func(id, machine, project string) {
		row := assistantwire.ConversationProjectView{ConversationID: wireids.ConversationID(id), MachineID: wireids.MachineID(machine), Project: project}
		if lookup != nil {
			if p, ok := lookup.Project(project); ok && p.Live() && p.Status != "ignored" {
				row.Name = p.Name
			}
		}
		out.Conversations = append(out.Conversations, row)
	})
	return out, err
}

// Tool is conversation_tags_set's optional project for conversation id on machine: raw is a JSON string (slug, name
// or alias) that puts it in that project, "" taking it out. confirm runs first (the cross-space approval).
func (b *Book) Tool(ctx context.Context, h Host, machine, id string, raw json.RawMessage, confirm func(project string) error) (string, error) {
	var project string
	if err := json.Unmarshal(raw, &project); err != nil {
		return "", errors.New("project must be a string: a project's slug or name, or \"\" to unbind")
	}
	if err := confirm(project); err != nil {
		return "", err
	}
	slug, changed, err := b.Bind(ctx, h, machine, id, project, "assistant")
	switch {
	case err != nil:
		return "", err
	case slug == "" && changed:
		return "It is in no project now.", nil
	case slug == "":
		return "It was in no project already.", nil
	case !changed:
		return fmt.Sprintf("It was in project %s already.", slug), nil
	default:
		return fmt.Sprintf("It is in project %s now: what it hands out without a project goes there.", slug), nil
	}
}

// Routes registers the apps' routes for conversations' projects. All are owner routes.
func Routes(handle func(string, http.HandlerFunc), b *Book, h Host) {
	handle(assistantwire.RouteConversationProjects, func(w http.ResponseWriter, r *http.Request) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
			return
		}
		list, err := b.List(r.Context(), h)
		if err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
			return
		}
		apierr.WriteJSON(w, list)
	})
	handle(assistantwire.RouteConversationProject, func(w http.ResponseWriter, r *http.Request) {
		if id, ok := conversationID(w, r); ok {
			writeView(w, r, b, h, id)
		}
	})
	handle(assistantwire.RouteConversationProjectSet, func(w http.ResponseWriter, r *http.Request) {
		id, ok := conversationID(w, r)
		if !ok {
			return
		}
		var in assistantwire.ConversationProjectSet
		if err := reqbody.Decode(w, r, &in, 1<<12); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		machine, _, err := h.Conversation(r.Context(), id)
		if machine == "" {
			err = ErrNoConversation
		} else if err == nil {
			_, _, err = b.Bind(r.Context(), h, machine, id, in.Project, "user")
		}
		if err != nil {
			code := http.StatusBadRequest
			if errors.Is(err, ErrNoConversation) {
				code = http.StatusNotFound
			}
			apierr.Write(w, code, err)
			return
		}
		writeView(w, r, b, h, id)
	})
}

func writeView(w http.ResponseWriter, r *http.Request, b *Book, h Host, id string) {
	view, err := b.View(r.Context(), h, id)
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("http-status.unavailable"))
		return
	}
	apierr.WriteJSON(w, view)
}

func conversationID(w http.ResponseWriter, r *http.Request) (string, bool) {
	if !requestrole.Full(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("http-status.forbidden"))
		return "", false
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if !idRe.MatchString(id) {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("http-status.bad_request"))
		return "", false
	}
	return id, true
}
