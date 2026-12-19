package knowledge

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"sort"
	"sync"
	"sync/atomic"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/kb"
)

// The knowledge base's selection (docs/assistant/knowledge.md "Selection", #1523): one document, kept in the settings
// table so every client and process agrees (edited through PUT and kb_history_plan), that decides what daily ingestion and the history
// import bring in from chats and documents, and for how many days. A missing document is kb.Defaults. The engine reads
// it through kbSelectionNow (cached, refreshed after a PUT and every few minutes); a document that cannot be read keeps
// everything as before the selection (kb.KeepEverything), so a database outage never drops what a chat sends, and
// prunes nothing, so it never deletes what the document keeps longer.
//
//	GET /api/v1/kb/selection                       the document (the defaults when none was saved)
//	PUT /api/v1/kb/selection                       the whole document, validated (kb.ParseSelection)
//	GET /api/v1/kb/selection/candidates?source=id  the source's chats (connectors.history_chats), to pick per-item settings
//	GET /api/v1/kb/selection/sources               the manager-advertised importable sources (K2b, #16266)

const (
	SelectionKey = "kb.selection"
	// SelectionFresh is how long the cached document is used before it is read again (another process may write it).
	SelectionFresh = 5 * time.Minute
	// kbSelectionRetry is how long after a failed read the database is asked again (meanwhile everything is kept).
	kbSelectionRetry = time.Minute
	kbSelectionMost  = 1 << 20 // a PUT's body
)

// kbSelectionState is the selection's part of the Service.
type kbSelectionState struct {
	mu       sync.Mutex // reading the database, and every change
	cur      atomic.Pointer[SelectionCached]
	failedAt atomic.Int64 // unix nanoseconds of the last failed read
}

type SelectionCached struct {
	sel *kb.Selection // never changed once here: a change puts a new one in
	at  time.Time
}

var errKBSelectionNoDB = i18n.Err("assistant-kb_selection.no_db")

// Selection is the document in force: the cached one while fresh, else read from the settings table (the defaults
// when it was never saved). An error when it cannot be read and nothing was read before; when something was, that
// still holds, and the database is not asked again for kbSelectionRetry.
func (s *Component) Selection(ctx context.Context) (*kb.Selection, error) {
	k := &s.kb.selection
	if c := k.cur.Load(); c != nil && time.Since(c.at) < SelectionFresh {
		return c.sel, nil
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	if c := k.cur.Load(); c != nil && time.Since(c.at) < SelectionFresh {
		return c.sel, nil
	}
	sel, err := s.kbSelectionRead(ctx)
	if err != nil {
		if c := k.cur.Load(); c != nil { // what was read before still holds, until the next try
			k.cur.Store(&SelectionCached{sel: c.sel, at: time.Now().Add(kbSelectionRetry - SelectionFresh)})
			s.host.Logf("kb: the selection does not read, the one read before holds meanwhile: %v", err)
			return c.sel, nil
		}
		return nil, err
	}
	k.cur.Store(&SelectionCached{sel: sel, at: time.Now()})
	return sel, nil
}

// kbSelectionRead reads the stored document (k.mu held).
func (c *Component) kbSelectionRead(ctx context.Context) (*kb.Selection, error) {
	st := c.host.Store()
	if st == nil {
		return nil, errKBSelectionNoDB
	}
	var raw json.RawMessage
	found, err := st.Setting(ctx, SelectionKey, &raw)
	if err != nil {
		return nil, err
	}
	if !found || len(raw) == 0 || string(raw) == "null" {
		d := kb.Defaults()
		return &d, nil
	}
	sel, err := kb.ParseSelection(raw)
	if err != nil {
		return nil, err
	}
	kbSelectionTidy(&sel)
	return &sel, nil
}

// kbSelectionNow is the engine's Selection: the document in force, or kb.KeepEverything (a stopgap: everything is
// written, nothing pruned, no approval made or taken back) when it cannot be read and never was (asked again a
// minute later).
func (s *Component) kbSelectionNow() *kb.Selection {
	k := &s.kb.selection
	if c := k.cur.Load(); c != nil && time.Since(c.at) < SelectionFresh {
		return c.sel
	}
	if at := k.failedAt.Load(); at != 0 && time.Since(time.Unix(0, at)) < kbSelectionRetry {
		if c := k.cur.Load(); c != nil {
			return c.sel
		}
		keep := kb.KeepEverything()
		return &keep
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	sel, err := s.Selection(ctx)
	if err != nil {
		k.failedAt.Store(time.Now().UnixNano())
		s.host.Logf("kb: the selection does not read, everything is kept meanwhile: %v", err)
		keep := kb.KeepEverything()
		return &keep
	}
	k.failedAt.Store(0)
	return sel
}

// kbSelectionTidy gives a document the empty lists and maps a client expects instead of null, and drops empty
// per-source override entries so a draft that removed every rule of a source serializes without an empty sources map.
func kbSelectionTidy(sel *kb.Selection) {
	if sel.Items == nil {
		sel.Items = []kb.SelectionItem{}
	}
	if sel.History == nil {
		sel.History = map[string]kb.HistorySelection{}
	}
	for src, rules := range sel.Messages.Sources {
		if len(rules) == 0 {
			delete(sel.Messages.Sources, src)
		}
	}
	if len(sel.Messages.Sources) == 0 {
		sel.Messages.Sources = nil
	}
}

// PutKBSelection validates and stores a whole document, and puts it in force.
func (c *Component) PutKBSelection(ctx context.Context, sel kb.Selection) (*kb.Selection, error) {
	k := &c.kb.selection
	k.mu.Lock()
	defer k.mu.Unlock()
	return c.putKBSelectionLocked(ctx, sel)
}

func (c *Component) putKBSelectionLocked(ctx context.Context, sel kb.Selection) (*kb.Selection, error) {
	if err := sel.Validate(); err != nil {
		return nil, err
	}
	st := c.host.Store()
	if st == nil {
		return nil, errKBSelectionNoDB
	}
	sel = sel.Clone()
	kbSelectionTidy(&sel)
	if err := st.PutSetting(ctx, SelectionKey, sel); err != nil {
		return nil, err
	}
	k := &c.kb.selection
	k.cur.Store(&SelectionCached{sel: &sel, at: time.Now()})
	k.failedAt.Store(0)
	c.host.Event(ctx, map[string]any{"type": "kb_selection"})
	return &sel, nil
}

// UpdateKBSelection changes the stored document with f (on a copy of what the database has now) and stores it; f's
// error changes nothing. changed false from f: nothing is written.
func (c *Component) UpdateKBSelection(ctx context.Context, f func(*kb.Selection) (bool, error)) (*kb.Selection, error) {
	k := &c.kb.selection
	k.mu.Lock()
	defer k.mu.Unlock()
	cur, err := c.kbSelectionRead(ctx)
	if err != nil {
		return nil, err
	}
	next := cur.Clone()
	changed, err := f(&next)
	if err != nil {
		return nil, err
	}
	if !changed {
		k.cur.Store(&SelectionCached{sel: cur, at: time.Now()})
		return cur, nil
	}
	return c.putKBSelectionLocked(ctx, next)
}

// historyFiling is the source chat c of the connector is filed under: the source its per-item setting names too.
func historyFiling(c connectorwire.HistoryChat, connector string) string {
	if c.Source != "" {
		return c.Source
	}
	return connector
}

// RefreshSelectionNames takes the names the source lists now into the per-item settings of its chats (by their
// stable ids), so a renamed chat keeps its setting and shows its new name.
func (s *Component) RefreshSelectionNames(ctx context.Context, connector string, chats []connectorwire.HistoryChat) {
	names := map[[2]string]string{}
	for _, c := range chats {
		if c.ID != "" && c.Name != "" {
			names[[2]string{historyFiling(c, connector), c.ID}] = c.Name
		}
	}
	cur, err := s.Selection(ctx)
	if err != nil || !kbSelectionRenamed(cur, names) {
		return
	}
	_, err = s.UpdateKBSelection(ctx, func(sel *kb.Selection) (bool, error) {
		changed := false
		for i := range sel.Items {
			it := &sel.Items[i]
			if n, ok := names[[2]string{it.Source, it.ID}]; ok && it.Kind == kb.ItemChat && it.Name != n {
				it.Name, changed = n, true
			}
		}
		return changed, nil
	})
	if err != nil {
		s.host.Logf("kb: the selection's names were not refreshed: %v", err)
	}
}

func kbSelectionRenamed(sel *kb.Selection, names map[[2]string]string) bool {
	for _, it := range sel.Items {
		if n, ok := names[[2]string{it.Source, it.ID}]; ok && it.Kind == kb.ItemChat && it.Name != n {
			return true
		}
	}
	return false
}

// ---- the routes ----

func (c *Component) kbSelectionRoutes() {
	c.route("GET /api/v1/kb/selection", c.getKBSelection)
	c.route("PUT /api/v1/kb/selection", c.putKBSelectionRoute)
	c.route("GET /api/v1/kb/selection/candidates", c.getKBSelectionCandidates)
	c.route(assistantwire.RouteKBSelectionSources, c.getKBSelectionSources)
}

func (c *Component) getKBSelection(w http.ResponseWriter, r *http.Request) {
	sel, err := c.Selection(r.Context())
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, kbSelectionErr(err))
		return
	}
	apierr.WriteJSON(w, sel)
}

func (c *Component) putKBSelectionRoute(w http.ResponseWriter, r *http.Request) {
	if !c.full(r) {
		apierr.Write(w, http.StatusForbidden, i18n.Err("assistant-kb_selection.read_only_device"))
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, kbSelectionMost))
	if err != nil {
		c.bodyError(w, err, i18n.Err("assistant-kb_selection.invalid", i18n.Args{"detail": err.Error()}))
		return
	}
	sel, err := kb.ParseSelection(raw)
	if err != nil {
		apierr.Write(w, http.StatusBadRequest, kbSelectionErr(err))
		return
	}
	saved, err := c.PutKBSelection(r.Context(), sel)
	if err != nil {
		apierr.Write(w, kbSelectionStatus(err), kbSelectionErr(err))
		return
	}
	apierr.WriteJSON(w, saved)
}

// kbSelectionErr is the error a client is shown: a document refused says what is wrong with it.
func kbSelectionErr(err error) error {
	if errors.Is(err, kb.ErrSelection) {
		return i18n.Err("assistant-kb_selection.invalid", i18n.Args{"detail": err.Error()})
	}
	return err
}

func kbSelectionStatus(err error) int {
	if errors.Is(err, kb.ErrSelection) {
		return http.StatusBadRequest
	}
	return http.StatusServiceUnavailable
}

// selectionCandidate is one chat of GET /api/v1/kb/selection/candidates.
type selectionCandidate struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	Kind string `json:"kind"`
	// Source is what a per-item setting of the chat names (the source it is filed under).
	Source    string `json:"source"`
	Bot       bool   `json:"bot,omitempty"`
	Muted     bool   `json:"muted,omitempty"`
	Collapsed bool   `json:"collapsed,omitempty"`
	Done      bool   `json:"done,omitempty"`
	Estimate  int    `json:"estimate,omitempty"`
	// Item is its per-item setting (null: none).
	Item *kb.SelectionItem `json:"item"`
	// Read is what the selection reads of it now: whole, personal (only the owner's messages and mentions) or none;
	// Days how far back that goes.
	Read string `json:"read"`
	Days int    `json:"days,omitempty"`
}

type selectionCandidates struct {
	Source string `json:"source"`
	// Cached: the import is running or stopped, so the source was not asked; these are the chats its plan listed.
	Cached   bool                 `json:"cached,omitempty"`
	ListedAt time.Time            `json:"listed_at,omitzero"`
	Chats    []selectionCandidate `json:"chats"`
}

func (s *Component) getKBSelectionCandidates(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	source := r.URL.Query().Get("source")
	if source == "" {
		apierr.Write(w, http.StatusBadRequest, i18n.Err("assistant-kb_selection.no_source"))
		return
	}
	e, err := s.Get(ctx)
	switch {
	case errors.Is(err, ErrKBOff):
		apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeKBDisabled, errKBRouteOff)
		return
	case err != nil:
		apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeKBUnavailable, errKBRouteNotOpen)
		return
	}
	sel, err := s.Selection(ctx)
	if err != nil {
		apierr.Write(w, http.StatusServiceUnavailable, kbSelectionErr(err))
		return
	}
	out := selectionCandidates{Source: source, Chats: []selectionCandidate{}}
	ctx, done, _, ok := s.historyRun(ctx)
	if !ok {
		apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-kb_selection.no_history", i18n.Args{"source": source}))
		return
	}
	defer done()
	chats, listedAt, cached, err := s.ui.Chats(ctx, e.Store.Dir, source)
	if err != nil {
		switch problem, text := s.ui.ChatsProblem(err, i18n.From(ctx).Or(s.host.Lang(ctx))); problem {
		case "no_history":
			apierr.Write(w, http.StatusNotFound, i18n.Err("assistant-kb_selection.no_history", i18n.Args{"source": source}))
		case "stopped":
			apierr.Write(w, http.StatusServiceUnavailable, i18n.Err("assistant-kb_selection.list_stopped", i18n.Args{"reason": text}))
		default:
			apierr.Write(w, http.StatusBadGateway, i18n.Err("assistant-kb_selection.list_failed", i18n.Args{"code": text}))
		}
		return
	}
	out.Cached, out.ListedAt = cached, listedAt
	if !cached { // the source was asked: its names went into the selection (refreshSelectionNames)
		if sel, err = s.Selection(ctx); err != nil {
			apierr.Write(w, http.StatusServiceUnavailable, kbSelectionErr(err))
			return
		}
	}
	ret := e.Retention()
	for _, c := range chats {
		filing := historyFiling(c, source)
		cand := selectionCandidate{ID: c.ID, Name: c.Name, Kind: c.Kind, Source: filing, Bot: c.Bot, Muted: c.Muted, Collapsed: c.Collapsed,
			Done: c.Done, Estimate: c.Estimate, Read: "none"}
		if it := sel.Item(filing, kb.ItemChat, c.ID); it != nil {
			cp := *it
			cand.Item = &cp
		}
		switch need := sel.HistoryNeed(ret, source, kb.HistoryChatFacts(source, c)); {
		case need.Whole:
			cand.Read, cand.Days = "whole", need.Days
		case need.Read:
			cand.Read, cand.Days = "personal", need.Days
		}
		out.Chats = append(out.Chats, cand)
	}
	sort.SliceStable(out.Chats, func(i, j int) bool { return out.Chats[i].Estimate > out.Chats[j].Estimate })
	apierr.WriteJSON(w, out)
}

// kbSelectionSource is one source the history import can read now, as the manager advertises it for the
// per-item chat picker (GET /api/v1/kb/selection/sources, K2b of #16266). The id is the connector id a
// candidates call takes as source; HistoryAnchors says the source can search its messages around anchors.
type kbSelectionSource struct {
	ID             string `json:"id"`
	HistoryAnchors bool   `json:"history_anchors,omitempty"`
}

// selectionSources is the manager's authoritative answer to "which sources can the chat picker add?".
// Clients that know the advertisement use Sources instead of guessing from the connectors' history
// capability; a hub from before the route answers 404 and clients keep that capability check (rolling
// upgrade, docs/protocol/protocol.md "Knowledge base API").
type selectionSources struct {
	// Available is false when the knowledge-history importer is not in this build or switched off: the
	// list is empty and Reason says why, so clients show the unavailable state instead of listing
	// connectors whose candidates call would 404.
	Available bool `json:"available"`
	// Reason is the closed reason Available is false; only "history_unavailable" is sent today.
	Reason  string              `json:"reason,omitempty"`
	Sources []kbSelectionSource `json:"sources"`
}

// selectionSourcesReasonHistoryUnavailable is kbSelectionSources.Reason without the importer layer.
const selectionSourcesReasonHistoryUnavailable = "history_unavailable"

// getKBSelectionSources advertises the importable chat sources. The set is the same connectors.archives
// projection the importer's own chat listing checks (ArchiveSource.History): signed-in connectors that
// archive into the knowledge base with the history capability, so the advertised list and the
// candidates route can never disagree. Without the knowledge-history module (compiled out or switched
// off) the manager says the import is unavailable rather than letting clients guess from capabilities.
func (c *Component) getKBSelectionSources(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	if _, err := c.Get(ctx); err != nil {
		switch {
		case errors.Is(err, ErrKBOff):
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeKBDisabled, errKBRouteOff)
			return
		default:
			apierr.WriteCode(w, http.StatusServiceUnavailable, assistantwire.CodeKBUnavailable, errKBRouteNotOpen)
			return
		}
	}
	out := selectionSources{Available: false, Reason: selectionSourcesReasonHistoryUnavailable, Sources: []kbSelectionSource{}}
	if !c.HistoryAvailable(ctx) {
		apierr.WriteJSON(w, out)
		return
	}
	var list assistantwire.Archives
	if err := c.host.AppCall(ctx, assistantwire.AppConnectors, assistantwire.ConnectorsArchives, map[string]any{}, &list); err != nil {
		apierr.Write(w, http.StatusBadGateway, i18n.Err("assistant-kb_selection.list_failed", i18n.Args{"code": "archives"}))
		return
	}
	out.Available, out.Reason = true, ""
	for _, a := range list.Archives {
		if !a.History {
			continue
		}
		out.Sources = append(out.Sources, kbSelectionSource{ID: a.ID, HistoryAnchors: a.HistoryAnchors})
	}
	sort.SliceStable(out.Sources, func(i, j int) bool { return out.Sources[i].ID < out.Sources[j].ID })
	apierr.WriteJSON(w, out)
}
