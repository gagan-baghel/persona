package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/db"
)

// A request in pieces (docs/assistant/todos.md "Requests in pieces"): each piece of one request is a to-do with
// `part_of`, the to-do that stands for the request (its root). `after` is what a to-do waits for: any to-dos, with or
// without `part_of` (#26743: one task waits for another directly). A to-do that cannot start yet has no Agent; when its
// turn comes, task_plan's todo_id runs an Agent on that same to-do, so its id, and every `after` naming it, stay.
//
// The links are the manager's, checked whenever they are written (todo_create, todo_update, task_plan, the apps'
// PATCH): the to-dos named exist, a to-do names neither itself nor a to-do that is itself a piece (one level), a piece
// does not wait for its own request, and no `after` closes a cycle. Neither is a foreign key: a deleted to-do leaves an
// id behind, which the readers skip and the next write of that list drops.
//
// Each writer checks a change first, to answer with what is wrong before asking or writing anything, and the write
// itself checks it again while holding todoBook.writing (editTodo, insertTodo), against the to-dos as every earlier
// write left them: two writes that each pass against the graph the other is about to change (A after B and B after A at
// once) can't both be stored.
//
// Nothing here decides when work is split or started: that is the conversation's (its instructions, an extension).

// pieceEdit is a change to a to-do's place in a request or to what it waits for; nil leaves that part as it is.
type pieceEdit struct {
	PartOf *string
	After  *[]string
}

func (p pieceEdit) empty() bool { return p.PartOf == nil && p.After == nil }

// set reports whether the edit names a request or prerequisites (an edit that only clears them is not "set").
func (p pieceEdit) set() bool {
	return p.PartOf != nil && strings.TrimSpace(*p.PartOf) != "" || p.After != nil && len(*p.After) > 0
}

// pieceError is a change to part_of or after the manager refuses (checkPieces): the caller's to fix, not the store's.
type pieceError struct{ error }

var errPieceTargetUntold = errors.New("piece target verdict untold")

// checkPieces checks edit p of to-do id (id "" for a to-do not made yet, which nothing can name yet) against the to-dos
// as they are, and returns the change to write: trimmed, without repeats, nil fields left as they are. The error, a
// *pieceError, says what is wrong in words a model and a person can act on.
func (s *Service) checkPieces(id string, p pieceEdit) (db.TodoEdit, error) {
	if p.empty() {
		return db.TodoEdit{}, nil
	}
	out, err := s.checkPiecesNow(id, p, nil)
	if errors.Is(err, db.ErrTodoNotFound) {
		return out, err // deleted since the caller read it: not a refusal of the links
	}
	if err != nil {
		return out, &pieceError{err}
	}
	return out, nil
}

// checkPiecesForExtension is checkPieces for an extension's PATCH /api/v1/todos/{id} (#12216 item 6): a target to-do
// the extension is not shown is treated as unknown ("no to-do …"), indistinguishable from one that does not exist, and
// errors never name a hidden parent, child or waiter. When a named target's verdict cannot be told yet (todoUntold), it
// writes 503 (todo_not_told_yet with Retry-After, or store error) to w and returns handled=true.
func (s *Service) checkPiecesForExtension(ctx context.Context, w http.ResponseWriter, id string, p pieceEdit) (links db.TodoEdit, err error, handled bool) {
	if p.empty() {
		return db.TodoEdit{}, nil, false
	}
	var refs []string
	addRef := func(ref string) {
		if ref != "" && ref != id && !slices.Contains(refs, ref) {
			refs = append(refs, ref)
		}
	}
	s.todos.mu.RLock()
	book := s.todos.todos
	var cur Todo
	if id != "" {
		if t, ok := book[id]; ok {
			cur = *t
		}
	}
	partOf := cur.PartOf
	if p.PartOf != nil {
		partOf = strings.TrimSpace(*p.PartOf)
	}
	if p.PartOf != nil && partOf != "" {
		addRef(partOf)
		if root, ok := book[partOf]; ok && root.PartOf != "" {
			addRef(root.PartOf)
		}
		if id != "" {
			for _, t := range book {
				if t.PartOf == id {
					addRef(t.ID)
				}
			}
		}
	}
	if p.After != nil {
		for _, a := range cleanIDs(*p.After) {
			addRef(a)
		}
	}
	s.todos.mu.RUnlock()

	var verdicts map[string]todoVerdict
	var storeErr error
	if len(refs) > 0 {
		verdicts, storeErr = s.todoVerdictsReadFor(ctx, refs, nil, nil, func(tp TrackPolicy) bool { return tp.HideFromExtensions })
	}
	out, err := s.checkPiecesNow(id, p, verdicts)
	if errors.Is(err, errPieceTargetUntold) {
		writeTodoScopeRefusal(w, todoUntold, true, storeErr)
		return db.TodoEdit{}, nil, true
	}
	if errors.Is(err, db.ErrTodoNotFound) {
		return out, err, false
	}
	if err != nil {
		return out, &pieceError{err}, false
	}
	return out, nil, false
}

func (s *Service) checkPiecesNow(id string, p pieceEdit, extVerdicts map[string]todoVerdict) (db.TodoEdit, error) {
	var out db.TodoEdit
	s.todos.mu.RLock()
	defer s.todos.mu.RUnlock()
	book := s.todos.todos
	var cur Todo // its links now, as the book has them (a write may have changed them since the caller read it)
	if id != "" {
		t, ok := book[id]
		if !ok {
			return out, db.ErrTodoNotFound // deleted since the caller read it: nothing to check, nothing to write
		}
		cur = *t
	}
	partOf := cur.PartOf
	if p.PartOf != nil {
		partOf = strings.TrimSpace(*p.PartOf)
	}
	after, afterGiven := cur.After, p.After != nil
	if afterGiven {
		after = cleanIDs(*p.After)
	}

	extHidden := func(ref string) bool {
		if extVerdicts == nil {
			return false
		}
		v, ok := extVerdicts[ref]
		return !ok || v != todoShown
	}
	extUntold := func(ref string) bool {
		return extVerdicts != nil && extVerdicts[ref] == todoUntold
	}

	if p.PartOf != nil && partOf != "" {
		root, ok := book[partOf]
		if partOf != id && extUntold(partOf) {
			return out, errPieceTargetUntold
		}
		if partOf != id && extHidden(partOf) {
			ok = false
		}
		switch {
		case partOf == id:
			return out, errors.New("part_of can't name the to-do itself")
		case !ok:
			return out, fmt.Errorf("part_of: no to-do %q (todo_list has their ids)", partOf)
		case root.PartOf != "":
			if extHidden(root.PartOf) {
				return out, fmt.Errorf("part_of: %q is itself a piece", partOf)
			}
			return out, fmt.Errorf("part_of: %q is itself a piece of %q; name the request's own to-do, %q", partOf, root.PartOf, root.PartOf)
		}
		if id != "" {
			hasChild := false
			for _, t := range book {
				if t.PartOf == id {
					if !extHidden(t.ID) {
						return out, fmt.Errorf("part_of: this to-do is a request with pieces (%q among them), so it can't be a piece itself", t.ID)
					}
					hasChild = true
				}
			}
			if hasChild {
				return out, errors.New("part_of: this to-do is a request with pieces, so it can't be a piece itself")
			}
		}
	}
	if afterGiven && len(after) > 0 {
		for _, a := range after {
			_, ok := book[a]
			if a != id && extUntold(a) {
				return out, errPieceTargetUntold
			}
			if a != id && extHidden(a) {
				ok = false
			}
			switch {
			case a == id:
				return out, errors.New("after can't name the to-do itself")
			case !ok:
				return out, fmt.Errorf("after: no to-do %q (todo_list has their ids)", a)
			case a == partOf:
				return out, fmt.Errorf("after: %q is the request this to-do is part of, which is done only once its pieces are", a)
			}
		}
		if id != "" {
			if loop := afterCycle(book, id, after); loop != "" {
				return out, fmt.Errorf("after: %q already waits for this to-do, so waiting for it would never end", loop)
			}
		}
	}
	if p.PartOf != nil {
		out.PartOf = &partOf
	}
	if afterGiven {
		out.After = &after
	}
	return out, nil
}

// afterCycle is the prerequisite in after from which the after links lead back to id ("" when none does): id waiting
// for it would close a cycle. Called with the book read-locked.
func afterCycle(book map[string]*Todo, id string, after []string) string {
	for _, start := range after {
		seen := map[string]bool{}
		next := []string{start}
		for len(next) > 0 {
			at := next[len(next)-1]
			next = next[:len(next)-1]
			if at == id {
				return start
			}
			if seen[at] {
				continue
			}
			seen[at] = true
			if t, ok := book[at]; ok {
				next = append(next, t.After...)
			}
		}
	}
	return ""
}

// cleanIDs is ids trimmed, without empty ones or repeats, in their order; never nil.
func cleanIDs(ids []string) []string {
	out := make([]string, 0, len(ids))
	for _, id := range ids {
		if id = strings.TrimSpace(id); id != "" && !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out
}

// pieceArgs reads part_of and after from a tool's or a PATCH's JSON: absent leaves them, null or "" / [] clears them.
func pieceArgs(partOf, after json.RawMessage) (pieceEdit, error) {
	var p pieceEdit
	if len(partOf) > 0 {
		var v *string
		if err := json.Unmarshal(partOf, &v); err != nil {
			return p, errors.New("part_of: a to-do id, or \"\" to clear it")
		}
		s := ""
		if v != nil {
			s = *v
		}
		p.PartOf = &s
	}
	if len(after) > 0 {
		var v []string
		if err := json.Unmarshal(after, &v); err != nil {
			return p, errors.New("after: a list of to-do ids, or [] to clear it")
		}
		if v == nil {
			v = []string{}
		}
		p.After = &v
	}
	return p, nil
}

// pieceEdit is task t's links as an edit of its to-do: what it gives, nothing for what it leaves out.
func (t PlanTask) pieceEdit() pieceEdit {
	var p pieceEdit
	if strings.TrimSpace(t.PartOf) != "" {
		partOf := t.PartOf
		p.PartOf = &partOf
	}
	if len(cleanIDs(t.After)) > 0 {
		after := slices.Clone(t.After)
		p.After = &after
	}
	return p
}

// recheckPieces is checkPieces again for edit e of to-do id (id "" for a new to-do) as it is written, with
// todoBook.writing held: every earlier link write is in the book by now, and no other can land before this one. It
// returns the links to write.
func (s *Service) recheckPieces(id string, e db.TodoEdit) (db.TodoEdit, error) {
	links, err := s.checkPieces(id, pieceEdit{PartOf: e.PartOf, After: e.After})
	if err != nil {
		return links, err
	}
	cur, _ := s.todoNow(id)
	partOf, enforced := cur.PartOf, cur.RequireAcceptedAfter
	if links.PartOf != nil {
		partOf = *links.PartOf
	}
	if e.RequireAcceptedAfter != nil {
		enforced = *e.RequireAcceptedAfter
	}
	if enforced && (partOf != "" || cur.isConcern()) {
		return links, &pieceError{errRequestGateRoot}
	}
	return links, nil
}

// planPieces checks task t's links when its plan is made, against the to-do it will run on (todo_id) or, for a new
// one, as a to-do nothing names yet, and keeps them cleaned.
func (s *Service) planPieces(t *PlanTask) error {
	p := t.pieceEdit()
	if p.empty() {
		t.PartOf, t.After = "", nil
		return nil
	}
	links, err := s.checkPieces(t.ReuseTodo, p)
	if err != nil {
		return err
	}
	if links.PartOf != nil {
		t.PartOf = *links.PartOf
	}
	if links.After != nil {
		t.After = *links.After
	}
	return nil
}

// startPieces checks the current request graph and commits the task's links with its blockers.
// An invalid link blocks an explicit wait from being approved with a different contract.
func (s *Service) startPieces(ctx context.Context, t PlanTask, todo Todo) (Todo, error) {
	p := t.pieceEdit()
	blockers := s.approvedTaskBlockerBindings(ctx, t)
	explicitWait := blockers.needed(slices.Concat(t.After, todo.After))
	if p.empty() && !explicitWait {
		return todo, nil
	}
	links, err := s.checkPieces(todo.ID, p)
	if err != nil {
		if t.RequestGate != "" || explicitWait {
			return todo, err
		}
		s.logf("task %s: part_of/after left out: %v", todo.ID, err)
		return todo, nil
	}
	out, err := s.editTodoWithBlockers(ctx, todo.ID, links, false, blockers)
	if err != nil {
		if t.RequestGate != "" || explicitWait {
			return todo, err
		}
		s.logf("task %s: part_of/after: %v", todo.ID, err) // a *pieceError when a write since changed the request
		return todo, nil
	}
	return out, nil
}

// pieceLine is how todoLine shows a to-do's place in a request and what it waits for: " (piece of todo_x, starts after
// todo_a, todo_b)"; "" for neither.
func pieceLine(t Todo) string {
	line := ""
	if t.PartOf != "" {
		line = ", piece of " + t.PartOf
	}
	if len(t.After) > 0 {
		line += ", starts after " + strings.Join(t.After, ", ")
	}
	if line == "" {
		return ""
	}
	return " (" + line[2:] + ")"
}
