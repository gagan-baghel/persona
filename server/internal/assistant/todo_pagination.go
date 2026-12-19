package assistant

import (
	"encoding/json"
	"net/http"
	"net/url"
	"sort"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/todolist"
	"github.com/nwverse/persona/server/internal/assistantwire"
)

// Reads of the to-dos (#14506, #15683): a list can grow past what one HTTP response can carry (some clients refuse a
// body over 4 MiB whole), and closed history grows without bound. GET /api/v1/todos without parameters keeps the
// complete answer; ?closed_limit=N opts into every open to-do plus N closed ones, with the counts and revision header
// of the whole list. With ?limit or ?cursor it answers one page of the whole list and says how to read the next one.
//
// The order is the list's own (created_at descending, ties by id ascending, todo_view_routes.go). The cursor is the
// last row's key, not an offset: a row inserted or removed between two reads cannot make a page skip or repeat one.
// It never expires; a cursor whose row was deleted still names the place after it. A page holds at most
// todoPageLimitMax rows and stops before todoPageBudgetBytes, so a normal page stays well under 4 MiB. One row larger
// than the budget is answered alone and flagged oversized rather than cut or skipped. The budget counts the
// selected representation (#22313).
const todoPageBudgetBytes = 3 << 20 // leaves room for the counts and the JSON envelope under 4 MiB

const (
	todoPageLimitDefault = todolist.PageLimitDefault
	todoPageLimitMax     = todolist.PageLimitMax
	todoCursorMaxLen     = todolist.CursorMaxLen
)

// todoPageCursor is where the next page starts: the last row's created_at and id, in the list's order.
type todoPageCursor struct {
	CreatedAt string `json:"created_at"`
	ID        string `json:"id"`
}

// todoPage is GET /api/v1/todos's answer with ?limit or ?cursor: the page, the list's counts, and how to continue.
// HasMore is always present in this mode; NextCursor only while HasMore. Oversized marks a page holding one row that
// alone is larger than todoPageBudgetBytes: it is complete, never truncated. Todos keeps each row's already-encoded
// bytes from the byte-budget pass, so writing the answer does not marshal every row a second time; the bytes are
// exactly what marshalling the rows inside this envelope would have produced.
type todoPage struct {
	Todos          []json.RawMessage                 `json:"todos"`
	Counts         assistantwire.TodoCounts          `json:"counts"`
	SharedBlockers []assistantwire.TodoSharedBlocker `json:"shared_blockers,omitempty"`
	assistantwire.TodoPageMetadata
}

var (
	errTodoPageLimit   = todolist.ErrPageLimit
	errTodoPageCursor  = todolist.ErrPageCursor
	errTodoClosedLimit = todolist.ErrClosedLimit
)

func todoListPageQuery(v url.Values) (int, *todoPageCursor, bool, error) {
	limit, createdAt, id, paged, err := todolist.ListPageQuery(v)
	if err != nil || !paged || v == nil || !v.Has("cursor") {
		return limit, nil, paged, err
	}
	return limit, &todoPageCursor{CreatedAt: createdAt, ID: id}, paged, nil
}

func todoClosedLimitQuery(v url.Values) (int, bool, error) {
	return todolist.ClosedLimitQuery(v)
}

func decodeTodoPageCursor(raw string) (todoPageCursor, error) {
	createdAt, id, err := todolist.DecodePageCursor(raw)
	return todoPageCursor{CreatedAt: createdAt, ID: id}, err
}

func encodeTodoPageCursor(row listedTodo) string {
	return todolist.EncodePageCursor(row.CreatedAt.UTC().Format(time.RFC3339Nano), row.ID)
}

// todoAfterCursor: row comes after the cursor in the list's order (created_at descending, ties by id ascending).
func todoAfterCursor(row listedTodo, c todoPageCursor) bool {
	at, err := time.Parse(time.RFC3339Nano, c.CreatedAt)
	if err != nil { // decodeTodoPageCursor checked it; a bad cursor never reaches here
		return false
	}
	switch row.CreatedAt.Compare(at) {
	case -1:
		return true
	case 1:
		return false
	}
	return row.ID > c.ID
}

// todoPageOf cuts one page of list, which is already in the list's order. It answers the cursor of the last row while
// more rows remain. A first row larger than the budget is the page's only row and is flagged oversized: the row is
// never cut to fit and the next page still follows. The page holds the rows' encoded bytes from the budget pass; those
// bytes are the answer's "todos" as-is, with no second marshal.
func todoPageOf(list []listedTodo, limit int, after *todoPageCursor, fields string) (page []json.RawMessage, next string, hasMore, oversized bool) {
	start := 0
	if after != nil {
		start = sort.Search(len(list), func(i int) bool { return todoAfterCursor(list[i], *after) })
	}
	page = make([]json.RawMessage, 0, min(limit, len(list)-start))
	used := 0
	for i := start; i < len(list); i++ {
		if len(page) == limit {
			break
		}
		var row any
		switch fields {
		case todoFieldsList:
			row = list[i].listRow()
		case todoFieldsNotes:
			row = list[i].notesRow()
		default:
			row = list[i]
		}
		raw, err := json.Marshal(row)
		if err != nil { // rows hold only JSON types; keep the page readable if that ever changes
			break
		}
		size := len(raw) + 1 // the comma between rows
		if len(page) > 0 && used+size > todoPageBudgetBytes {
			break
		}
		page = append(page, raw)
		used += size
		if len(page) == 1 && size > todoPageBudgetBytes {
			oversized = true
		}
	}
	if len(page) == 0 { // only a row that would not marshal; nothing to continue from
		return page, "", false, false
	}
	hasMore = start+len(page) < len(list)
	if hasMore {
		next = encodeTodoPageCursor(list[start+len(page)-1])
	}
	return page, next, hasMore, oversized
}

// boundedTodoList answers an opt-in bounded list: every open to-do plus the first closedLimit closed ones
// in the list's created_at order. Rows keep that order; a failed start is open. The returned cursor starts immediately
// after the oldest row kept, so the existing pagination reaches every closed row left out. Pagination does not call
// this: its cursors walk the whole list.
func boundedTodoList(list []listedTodo, closedLimit int) (rows []listedTodo, next string, hasMore bool) {
	if len(list) == 0 {
		return list, "", false
	}
	keep := make(map[string]bool, len(list))
	var boundary listedTodo
	closed := 0
	for _, row := range list {
		if !row.closedForGood() {
			keep[row.ID] = true
			continue
		}
		if closed < closedLimit {
			keep[row.ID] = true
			boundary = row
			closed++
		} else {
			hasMore = true
		}
	}
	if !hasMore {
		return list, "", false
	}
	out := make([]listedTodo, 0, len(keep))
	for _, row := range list {
		if keep[row.ID] {
			out = append(out, row)
		}
	}
	return out, encodeTodoPageCursor(boundary), true
}

// writeTodoPage answers GET /api/v1/todos's paginated read; p is the projection of the whole visible list, which the
// counts describe.
func writeTodoPage(w http.ResponseWriter, list []listedTodo, p todoProjection, sharedBlockers []assistantwire.TodoSharedBlocker, limit int, after *todoPageCursor, fields string) {
	counts := p.counts()
	page, next, hasMore, oversized := todoPageOf(list, limit, after, fields)
	apierr.WriteJSON(w, todoPage{
		Todos:            page,
		Counts:           counts,
		SharedBlockers:   sharedBlockers,
		TodoPageMetadata: assistantwire.TodoPageMetadata{NextCursor: next, HasMore: hasMore, Oversized: oversized},
	})
}
