package hub

import (
	"bytes"
	"net/http"
	"net/url"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	todoAnswersPerManager = 4
	todoAnswersMaxSize    = 64 << 20 // full notes/review lists can exceed 8 MiB; oldest-entry eviction still bounds memory
	todoAnswerMaxSize     = 32 << 20
)

type todoAnswerShape struct {
	path, query, role, extension string
	lang                         i18n.Lang
}

func (h *Hub) todoAnswerShape(r *http.Request) todoAnswerShape {
	query, err := url.ParseQuery(relayQuery(r.URL.RawQuery))
	if err != nil {
		return todoAnswerShape{} // malformed queries still go to the manager as sent
	}
	p := principalOf(r.Context())
	return todoAnswerShape{path: r.URL.EscapedPath(), query: query.Encode(), role: p.Role,
		extension: p.Extension, lang: h.requestLang(r)}
}

// todoAnswers keeps each manager's tagged representations. Only that manager's 304 for the sent tag can reuse one.
type todoAnswers struct {
	mu        sync.Mutex
	byManager map[string]map[todoAnswerShape]todoAnswer
	size      int // bytes in kept keys, headers and bodies
	sequence  uint64
	gen       uint64 // a read already in flight when a manager is removed cannot retain its reply
}

type todoAnswer struct {
	tag     string
	header  http.Header
	body    []byte // immutable after insertion, including while it is being merged
	scanned *scannedAnswer
	size    int
	order   uint64
}

func (c *todoAnswers) generation() uint64 {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.gen
}

func (c *todoAnswers) get(id string, shape todoAnswerShape) todoAnswer {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.byManager[id][shape]
}

// keep retains a tagged answer and returns the body, header and scan the cache keeps. The current merge then reuses
// that one scan, and a later 304 for the same tag reuses it too. An answer that cannot be kept is returned unchanged.
func (c *todoAnswers) keep(shape todoAnswerShape, gen uint64, a listAnswer) listAnswer {
	tag := a.header.Get("ETag")
	size := len(a.body) + len(tag) + len(a.id) + len(shape.path) + len(shape.query) +
		len(shape.role) + len(shape.extension) + len(shape.lang)
	for name, values := range a.header {
		size += len(name)
		for _, value := range values {
			size += len(value)
		}
	}
	retain := isTodoManagerTag(tag) && len(a.body) != 0 && size <= todoAnswerMaxSize
	var body []byte
	var header http.Header
	var scanned *scannedAnswer
	if retain {
		body = bytes.Clone(a.body)
		header = a.header.Clone()
		s, use := scanAnswer(body, "todos")
		scanned = &scannedAnswer{s: s, use: use}
		size += 64 * (cap(s.items) + cap(s.members)) // the retained scan's slice headers
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if gen != c.gen {
		return a
	}
	c.drop(a.id, shape)
	if !retain || size > todoAnswerMaxSize {
		return a
	}
	if entries := c.byManager[a.id]; len(entries) >= todoAnswersPerManager {
		oldest, _ := oldestTodoAnswer(entries)
		c.drop(a.id, oldest)
	}
	for c.size+size > todoAnswersMaxSize {
		c.dropOldest()
	}
	if c.byManager == nil {
		c.byManager = make(map[string]map[todoAnswerShape]todoAnswer)
	}
	if c.byManager[a.id] == nil {
		c.byManager[a.id] = make(map[todoAnswerShape]todoAnswer)
	}
	c.sequence++
	c.byManager[a.id][shape] = todoAnswer{tag: tag, header: header, body: body, scanned: scanned, size: size, order: c.sequence}
	c.size += size
	a.body, a.header, a.scanned = body, header, scanned
	return a
}

func oldestTodoAnswer(entries map[todoAnswerShape]todoAnswer) (todoAnswerShape, uint64) {
	var oldest todoAnswerShape
	var order uint64
	for shape, answer := range entries {
		if order == 0 || answer.order < order {
			oldest, order = shape, answer.order
		}
	}
	return oldest, order
}

// dropOldest and drop are called with mu held.
func (c *todoAnswers) dropOldest() {
	var id string
	var oldest todoAnswerShape
	var order uint64
	for manager, entries := range c.byManager {
		shape, entryOrder := oldestTodoAnswer(entries)
		if order == 0 || entryOrder < order {
			id, oldest, order = manager, shape, entryOrder
		}
	}
	c.drop(id, oldest)
}

func (c *todoAnswers) drop(id string, shape todoAnswerShape) {
	entries := c.byManager[id]
	c.size -= entries[shape].size
	delete(entries, shape)
	if len(entries) == 0 {
		delete(c.byManager, id)
	}
}

func (c *todoAnswers) forgetManager(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.gen++
	for shape := range c.byManager[id] {
		c.drop(id, shape)
	}
}

func isTodoManagerTag(tag string) bool {
	digits, ok := strings.CutPrefix(tag, `W/"tm1-`)
	if !ok || len(digits) != 33 || digits[32] != '"' {
		return false
	}
	for _, digit := range digits[:32] {
		if (digit < '0' || digit > '9') && (digit < 'a' || digit > 'f') {
			return false
		}
	}
	return true
}

func (h *Hub) askTodoList(w http.ResponseWriter, r *http.Request, id string, shape todoAnswerShape, gen uint64,
	ask func(http.ResponseWriter, *http.Request, string)) (listAnswer, bool) {
	r.Header.Del("If-None-Match") // the client's validator belongs to the merged list
	c := &h.todoAnswers
	var tag string
	if shape.path != "" {
		if conn := h.busConnOf(id); conn != nil && conn.tokenRevoked.Load() {
			shape = todoAnswerShape{}
		} else {
			tag = c.get(id, shape).tag
			if tag != "" {
				r.Header.Set("If-None-Match", tag)
			}
		}
	}
	bw := newBufferedWriter()
	ask(bw, r, id)
	if !bw.busDecodeFailed && bw.status == http.StatusNotModified && tag != "" {
		if kept := c.get(id, shape); kept.tag == tag {
			// The tag confirms the bytes. Headers, including the revision, come from this reply.
			return listAnswer{id: id, status: http.StatusOK, header: bw.header, body: kept.body, scanned: kept.scanned}, true
		}
		// The entry was evicted or replaced while the request was on the wire.
		r = withBody(r, nil)
		r.Header.Del("If-None-Match")
		bw = newBufferedWriter()
		ask(bw, r, id)
	}
	if bw.writeBusDecodeFailure(w) {
		return listAnswer{}, false
	}
	a := bw.listAnswer(id)
	if shape.path != "" && a.status == http.StatusOK {
		a = c.keep(shape, gen, a)
	}
	return a, true
}
