package todocli

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/clitext"
	"github.com/nwverse/persona/server/internal/hubclient"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	todosPath     = "/api/v1/todos"
	assistantPath = "/api/v1/assistant"
	maxBytes      = 32 << 20
)

type todo struct {
	ID          string `json:"id"`
	Manager     string `json:"manager"`
	Title       string `json:"title"`
	Notes       string `json:"notes"`
	Project     string `json:"project,omitempty"`
	Direction   string `json:"effective_direction_name,omitempty"`
	DirectionID string `json:"effective_direction_id,omitempty"`
	DoneAt      string `json:"done_at,omitempty"`
	CancelledAt string `json:"cancelled_at,omitempty"`
	View        struct {
		Section assistantwire.TodoListSection `json:"section"`
	} `json:"view"`
}

type decision struct {
	ID       string `json:"id,omitempty"`
	Question string `json:"question"`
	Choice   string `json:"choice"`
	Reason   string `json:"reason,omitempty"`
}

type detail struct {
	Todo todo `json:"todo"`
	assistantwire.TodoItemDetail
	Decisions []decision `json:"decisions,omitempty"`
	BoundDir  string     `json:"bound_dir,omitempty"`
}

func (t todo) line() string {
	return strings.TrimSpace(strings.Join([]string{t.ID, string(t.View.Section), t.Title, t.Direction}, "  "))
}

func (o options) matches(t todo) bool {
	if !o.all && (t.DoneAt != "" || t.CancelledAt != "" || t.View.Section == assistantwire.TodoListSectionDone || t.View.Section == "cancelled") {
		return false
	}
	if !strings.Contains(strings.ToLower(t.Direction), strings.ToLower(o.direction)) && !strings.EqualFold(t.DirectionID, o.direction) {
		return false
	}
	return len(o.args) == 0 || strings.Contains(strings.ToLower(strings.Join([]string{t.ID, t.Title, t.Notes, t.Direction, t.Project}, "\n")), strings.ToLower(o.args[0]))
}

func resolve(rows []todo, id string) (todo, error) {
	var exact, matches []todo
	for _, t := range rows {
		if t.ID == id {
			exact = append(exact, t)
		}
		if strings.HasPrefix(t.ID, id) || strings.HasPrefix(strings.TrimPrefix(t.ID, "todo_"), id) {
			matches = append(matches, t)
		}
	}
	if len(exact) > 0 {
		matches = exact
	}
	switch len(matches) {
	case 0:
		return todo{}, errors.New(i18n.T(i18n.Terminal(), "todo-cli.missing"))
	case 1:
		return matches[0], nil
	default:
		return todo{}, errors.New(i18n.T(i18n.Terminal(), "todo-cli.ambiguous"))
	}
}

func (o options) execute(ctx context.Context, c *hubclient.Client, out io.Writer) error {
	var target todo
	if o.command == "ls" || o.id != "" {
		var list struct{ Todos []todo }
		q := url.Values{}
		if o.command == "ls" && !o.all {
			q.Set("closed_limit", "1")
		}
		if _, err := c.JSON(ctx, http.MethodGet, todosPath, q, maxBytes, &list); err != nil {
			return err
		}
		if list.Todos == nil {
			return hubclient.ErrResponse
		}
		if o.command == "ls" {
			rows := []todo{}
			var lines []string
			for _, t := range list.Todos {
				if o.matches(t) {
					rows = append(rows, t)
					lines = append(lines, t.line())
				}
			}
			return o.print(out, rows, lines...)
		}
		var err error
		target, err = resolve(list.Todos, o.id)
		if err != nil {
			return err
		}
	} else if o.command != "new" {
		entries, dir, err := readBindings()
		if err != nil {
			return err
		}
		_, b, err := entries.nearest(dir)
		if err != nil {
			return err
		}
		target = todo{ID: b.ID, Manager: b.Manager}
	}
	manager := cmp.Or(target.Manager, "assistant")
	q := url.Values{"manager": {manager}}
	path := todosPath
	if o.command != "new" {
		if !hubclient.ValidID(target.ID) {
			return hubclient.ErrResponse
		}
		path += "/" + url.PathEscape(target.ID)
	}
	var d detail
	if o.command == "show" || o.command == "note" && !o.replace {
		if _, err := c.JSON(ctx, http.MethodGet, path, q, maxBytes, &d); err != nil {
			return err
		}
		if d.Todo.ID != target.ID {
			return hubclient.ErrResponse
		}
	}
	var payload any
	method := http.MethodPatch
	switch o.command {
	case "show":
		d.Todo.Manager = manager
		return o.show(ctx, c, out, path, q, d)
	case "bind":
		d.Todo = target
	case "new":
		method = http.MethodPost
		payload = map[string]string{"title": o.args[0], "notes": o.note}
	case "note":
		text := o.args[0]
		if !o.replace {
			text = noteStamp(ctx, c, q, time.Now()) + text
			if old := strings.TrimRight(d.Todo.Notes, "\r\n"); old != "" {
				text = old + "\n\n" + text
			}
		}
		payload = map[string]string{"notes": text}
	case "done":
		payload = map[string]bool{"done": !o.reopen}
	case "decide":
		body, err := json.Marshal(decision{Question: o.args[0], Choice: o.args[1], Reason: o.reason})
		if err != nil {
			return err
		}
		var reply struct {
			Decision decision `json:"decision"`
		}
		if err = c.WriteJSON(ctx, http.MethodPost, path+"/decisions", q, body, maxBytes, &reply); err != nil {
			return err
		}
		if reply.Decision.ID == "" {
			return hubclient.ErrResponse
		}
		return o.print(out, reply, target.ID+"  "+reply.Decision.Question+" → "+reply.Decision.Choice)
	}
	if payload != nil {
		body, err := json.Marshal(payload)
		if err != nil {
			return err
		}
		d = detail{}
		if err = c.WriteJSON(ctx, method, path, q, body, maxBytes, &d); err != nil {
			return err
		}
		if !hubclient.ValidID(d.Todo.ID) || target.ID != "" && d.Todo.ID != target.ID {
			return hubclient.ErrResponse
		}
	}
	d.Todo.Manager = manager
	lines := []string{d.Todo.line()}
	if o.bind || o.command == "bind" {
		if strings.Contains(d.Todo.ID, o.token) || strings.Contains(manager, o.token) || strings.Contains(d.Todo.Title, o.token) {
			return hubclient.ErrResponse
		}
		dir, err := bind(d.Todo)
		if err != nil && o.command == "new" {
			return errors.New(i18n.T(i18n.Terminal(), "todo-cli.created", i18n.Args{"id": clitext.Inert(d.Todo.ID)}))
		}
		if err != nil {
			return err
		}
		d.BoundDir = dir
		lines = append(lines, dir)
	}
	return o.print(out, d, lines...)
}

// noteStamp starts a note appended from the terminal: now in the user's time zone, which the Persona server keeps in the
// assistant's settings (the phone and the web report it, and the server reads times in it), so every device shows the
// same time whichever computer ran the command. While the server does not know the user's zone or cannot be asked, the
// stamp is in UTC and says so, never in this computer's own zone, which nobody else can tell.
func noteStamp(ctx context.Context, c *hubclient.Client, q url.Values, now time.Time) string {
	var settings struct {
		Timezone string `json:"timezone"`
	}
	if _, err := c.JSON(ctx, http.MethodGet, assistantPath, q, maxBytes, &settings); err == nil && settings.Timezone != "" {
		if loc, err := time.LoadLocation(settings.Timezone); err == nil {
			return now.In(loc).Format("[2006-01-02 15:04] ")
		}
	}
	return now.UTC().Format("[2006-01-02 15:04 UTC] ")
}

func (o options) show(ctx context.Context, c *hubclient.Client, out io.Writer, path string, q url.Values, d detail) error {
	var log struct{ Decisions []decision }
	if _, err := c.JSON(ctx, http.MethodGet, path+"/decisions", q, maxBytes, &log); err != nil {
		return err
	}
	d.Decisions = log.Decisions
	// The detail preview can omit newer background rounds. Read the timeline when incomplete.
	if o.rounds > 0 && d.RoundsTotal != nil && *d.RoundsTotal > len(d.Rounds) {
		d.Rounds = nil
		for len(d.Rounds) < o.rounds {
			q.Set("limit", strconv.Itoa(min(100, o.rounds-len(d.Rounds))))
			var page assistantwire.TodoTimeline
			if _, err := c.JSON(ctx, http.MethodGet, path+"/timeline", q, maxBytes, &page); err != nil {
				return err
			}
			d.Rounds = append(page.Rounds, d.Rounds...)
			if !page.More {
				break
			}
			if len(page.Rounds) == 0 || page.Rounds[0].ID == q.Get("before") {
				return hubclient.ErrResponse
			}
			q.Set("before", page.Rounds[0].ID)
		}
	}
	d.Rounds = d.Rounds[max(0, len(d.Rounds)-o.rounds):]
	lines := append([]string{d.Todo.line()}, strings.Split(d.Todo.Notes, "\n")...)
	for _, v := range d.Decisions {
		lines = append(lines, v.Question+" → "+v.Choice)
		if v.Reason != "" {
			lines = append(lines, v.Reason)
		}
	}
	for _, r := range d.Rounds {
		lines = append(lines, r.At.Format(time.RFC3339)+"  "+r.Kind)
		if r.Header != nil {
			lines = append(lines, r.Header.Text)
		}
		for _, entry := range r.Entries {
			lines = append(lines, entry.Text)
		}
	}
	return o.print(out, d, lines...)
}
