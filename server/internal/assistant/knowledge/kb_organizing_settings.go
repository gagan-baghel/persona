package knowledge

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/i18n"
)

// The knowledge base's periodic organizing (docs/assistant/knowledge.md "Daily tidying of topics (Labs)"): a Labs trial,
// off until the user turns it on. Its switch and its limits are one document in the settings table, kept here, in the
// knowledge component, as the selection is (kb_selection.go), so the assistant's root package takes no field for it.
// A missing document, or one that cannot be read, is off: organizing would rather not run than run when it was not
// asked for. The lane reads it through kbOrganizingNow (cached, refreshed after a PUT and every few minutes).
//
//	GET /api/v1/kb/organizing/settings   the document, limits filled in
//	PUT /api/v1/kb/organizing/settings   {"enabled": bool, "limits": {...}, "expected_enabled": bool}
//
// Both are the user's: an extension or a read-only device is refused. enabled is the one switch (the Labs card's
// "organize the knowledge map regularly"): on, the daily pass runs. The weekly pass is a later change, which adds
// `weekly` (a *bool: absent follows enabled), `machine`, `launcher` and `model` to this document, so a document saved
// now reads on as it is.

const (
	OrganizingKey = "kb.organizing"
	// organizingFresh is how long the cached document is used before it is read again (another process may write it).
	organizingFresh = 5 * time.Minute
	// organizingRetry is how long after a failed read the database is asked again (meanwhile organizing is off).
	organizingRetry = time.Minute
	organizingMost  = 1 << 12 // a PUT's body

	// The daily pass's limits when the document sets none (docs/assistant/knowledge.md), and the most it may be asked.
	organizingDailyTopics    = 20
	organizingDailyCalls     = 16
	organizingDailyTopicsMax = 60
	organizingDailyCallsMax  = 48
)

// kbOrganizingDoc is the settings document as it is stored and served. A limit that is 0 or absent is the default.
type kbOrganizingDoc struct {
	Enabled bool                `json:"enabled"`
	Limits  *kbOrganizingLimits `json:"limits,omitempty"`
}

// kbOrganizingLimits are the most one day's pass does: topics it works on, and model calls it makes.
type kbOrganizingLimits struct {
	DailyTopics int `json:"daily_topics,omitempty"`
	DailyCalls  int `json:"daily_calls,omitempty"`
}

// topics and calls are the limits in force: the document's, else the defaults.
func (d kbOrganizingDoc) topics() int {
	if d.Limits != nil && d.Limits.DailyTopics > 0 {
		return d.Limits.DailyTopics
	}
	return organizingDailyTopics
}

func (d kbOrganizingDoc) calls() int {
	if d.Limits != nil && d.Limits.DailyCalls > 0 {
		return d.Limits.DailyCalls
	}
	return organizingDailyCalls
}

// filled is the document with its limits written out, as GET serves it.
func (d kbOrganizingDoc) filled() kbOrganizingDoc {
	d.Limits = &kbOrganizingLimits{DailyTopics: d.topics(), DailyCalls: d.calls()}
	return d
}

// validate refuses a limit out of range: 0 is the default, anything else is 1 up to the most.
func (d kbOrganizingDoc) validate() error {
	if l := d.Limits; l != nil {
		if l.DailyTopics < 0 || l.DailyTopics > organizingDailyTopicsMax {
			return fmt.Errorf("limits.daily_topics is 1 to %d (0 for the default %d)", organizingDailyTopicsMax, organizingDailyTopics)
		}
		if l.DailyCalls < 0 || l.DailyCalls > organizingDailyCallsMax {
			return fmt.Errorf("limits.daily_calls is 1 to %d (0 for the default %d)", organizingDailyCallsMax, organizingDailyCalls)
		}
	}
	return nil
}

// kbOrganizingState is the document's part of the component.
type kbOrganizingState struct {
	mu       sync.Mutex // reading the database, and every change
	cur      atomic.Pointer[organizingCached]
	failedAt atomic.Int64 // unix nanoseconds of the last failed read
}

type organizingCached struct {
	doc kbOrganizingDoc // never changed once here: a change puts a new one in
	at  time.Time
}

var (
	errKBOrganizingNoDB     = i18n.Err("assistant-kb_organizing.no_db")
	errKBOrganizingConflict = errors.New("organizing settings changed since they were read")
)

// organizingDoc is the document in force: the cached one while fresh, else read from the settings table (off when it
// was never saved). An error when it cannot be read.
func (c *Component) organizingDoc(ctx context.Context) (kbOrganizingDoc, error) {
	k := &c.kb.organizing
	if cur := k.cur.Load(); cur != nil && time.Since(cur.at) < organizingFresh {
		return cur.doc, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if cur := k.cur.Load(); cur != nil && time.Since(cur.at) < organizingFresh {
		return cur.doc, nil
	}
	doc, err := c.organizingRead(ctx)
	if err != nil {
		return kbOrganizingDoc{}, err
	}
	k.cur.Store(&organizingCached{doc: doc, at: time.Now()})
	return doc, nil
}

// organizingRead reads the stored document (k.mu held).
func (c *Component) organizingRead(ctx context.Context) (kbOrganizingDoc, error) {
	st := c.host.Store()
	if st == nil {
		return kbOrganizingDoc{}, errKBOrganizingNoDB
	}
	var raw json.RawMessage
	found, err := st.Setting(ctx, OrganizingKey, &raw)
	if err != nil {
		return kbOrganizingDoc{}, err
	}
	var doc kbOrganizingDoc
	if !found || len(raw) == 0 || string(raw) == "null" {
		return doc, nil
	}
	if err := json.Unmarshal(raw, &doc); err != nil { // a document this version cannot read counts as none: off
		return kbOrganizingDoc{}, err
	}
	return doc, doc.validate()
}

// kbOrganizingNow is what the lane goes by: the document in force, or the off one when it cannot be read (asked again a
// minute later): organizing would rather not run than run on a document it could not read.
func (c *Component) kbOrganizingNow() kbOrganizingDoc {
	k := &c.kb.organizing
	if cur := k.cur.Load(); cur != nil && time.Since(cur.at) < organizingFresh {
		return cur.doc
	}
	if at := k.failedAt.Load(); at != 0 && time.Since(time.Unix(0, at)) < organizingRetry {
		return kbOrganizingDoc{}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	doc, err := c.organizingDoc(ctx)
	if err != nil {
		k.failedAt.Store(time.Now().UnixNano())
		c.host.Logf("kb: the organizing settings do not read, organizing stays off meanwhile: %v", err)
		return kbOrganizingDoc{}
	}
	k.failedAt.Store(0)
	return doc
}

// putOrganizing stores the document and puts it in force. expected, when it is not nil, is what enabled was when the
// caller read it: another value is errKBOrganizingConflict, and nothing is written.
func (c *Component) putOrganizing(ctx context.Context, doc kbOrganizingDoc, expected *bool) (kbOrganizingDoc, error) {
	k := &c.kb.organizing
	k.mu.Lock()
	defer k.mu.Unlock()
	if err := doc.validate(); err != nil {
		return kbOrganizingDoc{}, err
	}
	if expected != nil {
		cur, err := c.organizingRead(ctx)
		if err != nil {
			return kbOrganizingDoc{}, err
		}
		if cur.Enabled != *expected {
			return kbOrganizingDoc{}, errKBOrganizingConflict
		}
	}
	st := c.host.Store()
	if st == nil {
		return kbOrganizingDoc{}, errKBOrganizingNoDB
	}
	if err := st.PutSetting(ctx, OrganizingKey, doc); err != nil {
		return kbOrganizingDoc{}, err
	}
	k.cur.Store(&organizingCached{doc: doc, at: time.Now()})
	k.failedAt.Store(0)
	return doc, nil
}

// ---- the routes ----

func (c *Component) kbOrganizingRoutes() {
	c.route("GET /api/v1/kb/organizing/settings", c.getKBOrganizing)
	c.route("PUT /api/v1/kb/organizing/settings", c.putKBOrganizingRoute)
}

func (c *Component) getKBOrganizing(w http.ResponseWriter, r *http.Request) {
	if !c.full(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-kb_organizing.forbidden"))
		return
	}
	doc, err := c.organizingDoc(r.Context())
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, err)
		return
	}
	apierr.WriteJSON(w, doc.filled())
}

func (c *Component) putKBOrganizingRoute(w http.ResponseWriter, r *http.Request) {
	if !c.full(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-kb_organizing.forbidden"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, organizingMost))
	if err != nil {
		c.bodyError(w, err, i18n.Err("assistant-kb_organizing.invalid", i18n.Args{"detail": err.Error()}))
		return
	}
	var body struct {
		Enabled         *bool               `json:"enabled"`
		Limits          *kbOrganizingLimits `json:"limits"`
		ExpectedEnabled *bool               `json:"expected_enabled"`
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&body); err != nil || body.Enabled == nil {
		detail := "enabled is required"
		if err != nil {
			detail = err.Error()
		}
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-kb_organizing.invalid", i18n.Args{"detail": detail}))
		return
	}
	doc := kbOrganizingDoc{Enabled: *body.Enabled, Limits: body.Limits}
	if body.Limits == nil { // not sent: the limits as they are
		if cur, err := c.organizingDoc(r.Context()); err == nil {
			doc.Limits = cur.Limits
		}
	}
	saved, err := c.putOrganizing(r.Context(), doc, body.ExpectedEnabled)
	switch {
	case errors.Is(err, errKBOrganizingConflict):
		apierr.Write(w, http.StatusConflict, i18n.Err("assistant-kb_organizing.conflict"))
	case doc.validate() != nil:
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-kb_organizing.invalid", i18n.Args{"detail": doc.validate().Error()}))
	case err != nil:
		apierr.Write(w, http.StatusServiceUnavailable, err)
	default:
		apierr.WriteJSON(w, saved.filled())
	}
}
