package extmgr

// Implied event grants (#19435, docs/extensions/extensions.md "Events that gained a scope"): agent.needs_you,
// agent.finished and inbox.changed reached every subscriber without a scope until they gained one
// (extension.EventsScopedLater). An extension installed before that, subscribed to one of them and granted none of its
// scopes, keeps hearing it: the manager records, once, an implied grant of exactly those topics for that install at
// that version, audits it (event_scope_implied) and shows it with the extension's permissions, where the owner revokes
// it (DELETE /api/v1/extensions/{id}/-/implied-events, audited event_scope_implied_revoke). New installs and updates
// are never given one: they declare a scope, and Lint says so when they do not.
//
// The grants live in the manager's setting extension_event_scope_grants, like the owner's egress hosts, not in the
// extension's row: they open no route and mint no token (the row's granted permissions are what a token is made of),
// and a manager that predates them neither reads nor drops them.
//
// What "installed before" means is kept per install, never as one flag for the whole hub. Considered holds, by storage
// key, the revision (install time and version) the check already ran for, or that this manager wrote itself (an
// install, update or rollback of its own declares its scopes). A revision missing from it was written by a manager
// without this code (before the change, or after a rollback to one) and is checked at the next start that loaded every
// row, including a row that was set aside (dormant) at an earlier start. A grant holds only for the revision it was
// made for: an update ends it (audited event_scope_implied_ended), a rollback to that version brings it back, and an
// install of the same id after an uninstall starts with none. A revoked topic is remembered for the install, so no
// later check grants it again.

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sort"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/extension"
)

// extensionEventGrantsKey is the setting with the implied event grants, by extension (its storage key).
const extensionEventGrantsKey = "extension_event_scope_grants"

// impliedEventActor is who the audit names for the implied grant: the manager, on its own.
const impliedEventActor = "hub"

// eventGrantsRetry is how long a failed write of the setting waits before it is tried again.
var eventGrantsRetry = 30 * time.Second

// installRevision names one install of an extension at one version. InstalledAt (Unix seconds: the database keeps less
// than nanoseconds) moves only when it is uninstalled and installed again; Version with every update and rollback.
type installRevision struct {
	InstalledAt int64  `json:"installed_at"`
	Version     string `json:"version"`
}

// revisionOf is the revision of the record as it is now.
func revisionOf(r extension.Record) installRevision {
	return installRevision{InstalledAt: r.InstalledAt.Unix(), Version: r.Version}
}

// impliedEvent is one topic granted by implication and when.
type impliedEvent struct {
	Topic string    `json:"topic"`
	At    time.Time `json:"at"`
}

// impliedGrant is what one install was granted by implication: Topics, for revision Rev only; Revoked, the topics the
// owner took back from this install (InstalledAt), never granted to it again.
type impliedGrant struct {
	Rev     installRevision `json:"rev"`
	Topics  []impliedEvent  `json:"topics,omitempty"`
	Revoked []string        `json:"revoked,omitempty"`
}

// holds says whether g grants topic to the record as it is now.
func (g impliedGrant) holds(r extension.Record, topic string) bool {
	return g.Rev == revisionOf(r) && slices.ContainsFunc(g.Topics, func(e impliedEvent) bool { return e.Topic == topic })
}

// eventGrantSettings is the stored form.
type eventGrantSettings struct {
	// Considered: by storage key, the revision the implied-grant check ran for, or that this manager wrote itself.
	Considered map[string]installRevision `json:"considered,omitempty"`
	Grants     map[string]impliedGrant    `json:"grants,omitempty"`
}

// clone is a deep copy, for a write that must not share maps with the next change.
func (s eventGrantSettings) clone() eventGrantSettings {
	out := eventGrantSettings{Considered: map[string]installRevision{}, Grants: map[string]impliedGrant{}}
	for k, v := range s.Considered {
		out.Considered[k] = v
	}
	for k, v := range s.Grants {
		out.Grants[k] = impliedGrant{Rev: v.Rev, Topics: slices.Clone(v.Topics), Revoked: slices.Clone(v.Revoked)}
	}
	return out
}

// pendingAudit is an audit row written once the change it records is saved.
type pendingAudit struct {
	id, action string
	detail     map[string]any
}

// extensionEventGrants are the implied event grants in memory.
type extensionEventGrants struct {
	mu       sync.Mutex
	save     sync.Mutex // one write at a time, of the newest
	settings eventGrantSettings
	// audits wait for the write that keeps what they record: a grant that was not kept is granted again at the next
	// start, and audited then.
	audits []pendingAudit
	// retrying: a failed write is being tried again (retryEventGrants).
	retrying bool
}

// ensureLocked makes the maps. Called with mu held.
func (g *extensionEventGrants) ensureLocked() {
	if g.settings.Considered == nil {
		g.settings.Considered = map[string]installRevision{}
	}
	if g.settings.Grants == nil {
		g.settings.Grants = map[string]impliedGrant{}
	}
}

// loadEventGrants reads the implied grants, then checks every install no manager with this code has seen
// (considerEventGrants). Before any extension starts. listed says the registry loaded every row: after a failed Load
// nothing is checked, and the rows are at the next start.
func (ps *extensions) loadEventGrants(ctx context.Context, listed bool) {
	if ps.h == nil || ps.h.store == nil {
		return
	}
	g := &ps.eventGrants
	var in eventGrantSettings
	if _, err := ps.h.store.Setting(ctx, extensionEventGrantsKey, &in); err != nil {
		ps.logf("extensions: implied event grants: %v", err) // nothing is checked or granted on what could not be read
		return
	}
	g.mu.Lock()
	// What this manager already wrote this run (an install noted before the read) is newer than what was stored.
	noted := g.settings.Considered
	g.settings = in
	g.ensureLocked()
	for k, v := range noted {
		g.settings.Considered[k] = v
	}
	g.mu.Unlock()
	if listed {
		ps.considerEventGrants(ctx)
	}
}

// considerEventGrants checks every listed install whose revision is not in Considered: one subscribed to a topic of
// EventsScopedLater and granted none of its scopes is granted that topic by implication, for that revision. It also
// drops the grants of storage keys installed no more. Audited once the setting is saved.
func (ps *extensions) considerEventGrants(ctx context.Context) {
	now := time.Now().UTC()
	g := &ps.eventGrants
	installed := map[string]bool{}
	for _, key := range ps.reg.DormantKeys() {
		installed[key] = true // set aside, not gone: checked when a start lists it again
	}
	changed := false
	g.mu.Lock()
	g.ensureLocked()
	for _, p := range ps.reg.List() {
		key := p.Record.StorageKey()
		installed[key] = true
		if !impliedGrantable(p) {
			continue
		}
		rev := revisionOf(p.Record)
		if seen, ok := g.settings.Considered[key]; ok && seen == rev {
			continue
		}
		g.settings.Considered[key] = rev
		changed = true
		held := g.settings.Grants[key]
		if held.Rev.InstalledAt != rev.InstalledAt {
			held = impliedGrant{} // another install of the id: nothing of the earlier one carries over
		}
		var topics []string
		for _, t := range impliedTopicsFor(p) {
			if !slices.Contains(held.Revoked, t) {
				topics = append(topics, t)
			}
		}
		if len(topics) == 0 {
			if held.Rev != rev && len(held.Revoked) == 0 {
				delete(g.settings.Grants, key)
			}
			continue
		}
		next := impliedGrant{Rev: rev, Revoked: held.Revoked}
		for _, t := range topics {
			at := now
			if i := slices.IndexFunc(held.Topics, func(e impliedEvent) bool { return e.Topic == t }); i >= 0 && held.Rev == rev {
				at = held.Topics[i].At
			}
			next.Topics = append(next.Topics, impliedEvent{Topic: t, At: at})
		}
		g.settings.Grants[key] = next
		g.audits = append(g.audits, pendingAudit{id: p.Record.ID, action: "event_scope_implied",
			detail: map[string]any{"topics": topics, "version": rev.Version, "issue": 19435}})
		ps.logf("extension %s: installed before %v needed a scope, keeps hearing them (revoke under its permissions)", p.Record.ID, topics)
	}
	for key := range g.settings.Grants {
		if !installed[key] {
			delete(g.settings.Grants, key)
			changed = true
		}
	}
	for key := range g.settings.Considered {
		if !installed[key] {
			delete(g.settings.Considered, key)
			changed = true
		}
	}
	g.mu.Unlock()
	if changed {
		ps.persistEventGrants(ctx)
	}
}

// impliedGrantable: only a package installed by the owner can hold an implied grant. Built-in extensions are the hub's
// own and declare their scopes; a dev directory is its author's and is read anew.
func impliedGrantable(p *extension.Extension) bool {
	return p != nil && p.Full != nil && p.Record.Source != extension.SourceBuiltin && p.Record.Source != extension.SourceDev
}

// impliedTopicsFor are the topics of EventsScopedLater p subscribes to (as installed, switched-off contributions
// included) without a grant of any of their scopes.
func impliedTopicsFor(p *extension.Extension) []string {
	if !impliedGrantable(p) {
		return nil
	}
	var out []string
	for _, t := range extension.EventsScopedLater {
		if slices.Contains(p.Full.Topics(), t) && !p.Record.Granted.HasAnyScope(extension.EventScopes[t]) {
			out = append(out, t)
		}
	}
	return out
}

// noteOwnRevision records a revision this manager wrote itself (installed, updated, renamed, attached, detached,
// rolled back): it is never checked, so it is granted nothing by implication. An update that ends a grant the version
// before held, of a topic the new version still subscribes to without a scope, is audited.
func (ps *extensions) noteOwnRevision(ctx context.Context, c extension.Change) {
	p := ps.reg.Snapshot(c.ID)
	if !impliedGrantable(p) {
		return
	}
	key, rev := p.Record.StorageKey(), revisionOf(p.Record)
	g := &ps.eventGrants
	g.mu.Lock()
	g.ensureLocked()
	if seen, ok := g.settings.Considered[key]; ok && seen == rev {
		g.mu.Unlock()
		return
	}
	g.settings.Considered[key] = rev
	if held, ok := g.settings.Grants[key]; ok && held.Rev.InstalledAt != rev.InstalledAt {
		delete(g.settings.Grants, key) // a new install of the id
	} else if ok && held.Rev != rev && c.Old != nil && revisionOf(c.Old.Record) == held.Rev {
		var ended []string
		for _, t := range impliedTopicsFor(p) {
			if slices.ContainsFunc(held.Topics, func(e impliedEvent) bool { return e.Topic == t }) {
				ended = append(ended, t)
			}
		}
		if len(ended) > 0 {
			g.audits = append(g.audits, pendingAudit{id: p.Record.ID, action: "event_scope_implied_ended",
				detail: map[string]any{"topics": ended, "from": held.Rev.Version, "to": rev.Version}})
			ps.logf("extension %s: version %s declares no scope for %v: not told them any more", p.Record.ID, rev.Version, ended)
		}
	}
	g.mu.Unlock()
	ps.persistEventGrants(ctx)
}

// eventGrantsChanged is the registry's news, for the implied grants.
func (ps *extensions) eventGrantsChanged(ctx context.Context, c extension.Change) {
	switch c.Kind {
	case "installed", "upgraded", "renamed", "rolled_back", "attached", "detached":
		ps.noteOwnRevision(ctx, c)
	}
}

// persistEventGrants saves the grants and then writes the audit rows waiting for that; a failed write is tried again
// in the background, so what this run decided (an install it made, a revoke) is kept even when no later change saves.
func (ps *extensions) persistEventGrants(ctx context.Context) {
	if err := ps.saveEventGrants(ctx); err != nil {
		ps.logf("extensions: implied event grants: %v (tried again)", err)
		ps.retryEventGrants()
	}
}

// retryEventGrants tries the write again until it is kept or the manager stops.
func (ps *extensions) retryEventGrants() {
	g := &ps.eventGrants
	g.mu.Lock()
	if g.retrying {
		g.mu.Unlock()
		return
	}
	g.retrying = true
	g.mu.Unlock()
	ctx := ps.runtimeContext(context.Background())
	go func() {
		defer func() {
			g.mu.Lock()
			g.retrying = false
			g.mu.Unlock()
		}()
		for {
			select {
			case <-ctx.Done():
				return
			case <-time.After(eventGrantsRetry):
			}
			if err := ps.saveEventGrants(ctx); err == nil {
				return
			}
		}
	}()
}

// saveEventGrants writes the implied grants as they are now, then the audit rows that waited for them.
func (ps *extensions) saveEventGrants(ctx context.Context) error {
	if ps.h == nil || ps.h.store == nil {
		return nil // nothing is kept without a database: the grants hold until restart
	}
	g := &ps.eventGrants
	g.save.Lock()
	defer g.save.Unlock()
	g.mu.Lock()
	out := g.settings.clone()
	audits := g.audits
	g.audits = nil
	g.mu.Unlock()
	if err := ps.h.store.PutSetting(ctx, extensionEventGrantsKey, out); err != nil {
		g.mu.Lock()
		g.audits = append(audits, g.audits...)
		g.mu.Unlock()
		return err
	}
	for _, a := range audits {
		ps.reg.Audit(ctx, a.id, a.action, impliedEventActor, a.detail)
	}
	return nil
}

// impliedHears says whether the extension id, as installed now, holds an implied grant of topic.
func (ps *extensions) impliedHears(id, topic string) bool {
	p := ps.reg.Snapshot(id)
	if !impliedGrantable(p) {
		return false
	}
	g := &ps.eventGrants
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.settings.Grants[p.Record.StorageKey()].holds(p.Record, topic)
}

// impliedEvents are the topics p hears through an implied grant alone: subscribed (with the contribution switched on),
// and not granted otherwise. What its permissions show.
func (ps *extensions) impliedEvents(p *extension.Extension) []string {
	if !impliedGrantable(p) || p.Manifest == nil {
		return nil
	}
	g := &ps.eventGrants
	g.mu.Lock()
	held := g.settings.Grants[p.Record.StorageKey()]
	g.mu.Unlock()
	var out []string
	for _, t := range extension.EventsScopedLater {
		if held.holds(p.Record, t) && slices.Contains(p.Manifest.Topics(), t) && !p.Record.Granted.HasAnyScope(extension.EventScopes[t]) {
			out = append(out, t)
		}
	}
	return out
}

// eventSubscribers are the extensions told topic: subscribed and granted one of its scopes (EventScopes), or, for a
// topic of EventsScopedLater, holding its implied grant. Every emitter asks this, never the registry alone.
func (ps *extensions) eventSubscribers(topic string) []string {
	ids := ps.reg.EventSubscribers(topic, extension.EventScopes[topic])
	if !slices.Contains(extension.EventsScopedLater, topic) {
		return ids
	}
	for _, id := range ps.reg.EventSubscribers(topic, nil) {
		if !slices.Contains(ids, id) && ps.impliedHears(id, topic) {
			ids = append(ids, id)
		}
	}
	sort.Strings(ids)
	return ids
}

// errNoImpliedEvent: the topic named is not one an implied grant can hold.
var errNoImpliedEvent = errors.New("not an event an implied grant holds")

// revokeImpliedEvents takes back p's implied grant of topic ("" for all of them): it is not told them from the next
// event on, and no later check grants them to this install again. Revoking what it does not hold changes nothing and
// writes no audit row.
func (ps *extensions) revokeImpliedEvents(ctx context.Context, p *extension.Extension, topic, who string) error {
	if topic != "" && !slices.Contains(extension.EventsScopedLater, topic) {
		return errNoImpliedEvent
	}
	key := p.Record.StorageKey()
	g := &ps.eventGrants
	g.mu.Lock()
	held, ok := g.settings.Grants[key]
	if !ok || held.Rev != revisionOf(p.Record) {
		g.mu.Unlock()
		return nil
	}
	var gone []string
	kept := held.Topics[:0:0]
	for _, e := range held.Topics {
		if topic == "" || e.Topic == topic {
			gone = append(gone, e.Topic)
		} else {
			kept = append(kept, e)
		}
	}
	if len(gone) == 0 {
		g.mu.Unlock()
		return nil
	}
	held.Topics = kept
	for _, t := range gone {
		if !slices.Contains(held.Revoked, t) {
			held.Revoked = append(held.Revoked, t)
		}
	}
	g.settings.Grants[key] = held
	g.mu.Unlock()
	if err := ps.saveEventGrants(ctx); err != nil {
		return err // the revoke holds in memory for this run; the owner is told it was not kept
	}
	ps.reg.Audit(ctx, p.Record.ID, "event_scope_implied_revoke", who, map[string]any{"topics": gone})
	ps.logf("extension %s: implied grant of %v revoked (by %s)", p.Record.ID, gone, who)
	return nil
}

// forgetEventGrants drops what is kept of an extension no longer installed: installed again, it is a new install.
func (ps *extensions) forgetEventGrants(ctx context.Context, key string) {
	g := &ps.eventGrants
	g.mu.Lock()
	_, granted := g.settings.Grants[key]
	_, seen := g.settings.Considered[key]
	delete(g.settings.Grants, key)
	delete(g.settings.Considered, key)
	g.mu.Unlock()
	if (granted || seen) && ps.h != nil && ps.h.store != nil {
		ps.persistEventGrants(ctx)
	}
}

// eventGrantRoutes: DELETE /api/v1/extensions/{id}/-/implied-events[?topic=…] revokes an implied event grant (all of
// the extension's without a topic) and answers the extension's detail.
func (h *Manager) eventGrantRoutes(api *http.ServeMux, full func(f func(w http.ResponseWriter, r *http.Request, p *extension.Extension)) http.HandlerFunc) {
	api.HandleFunc("DELETE /api/v1/extensions/{id}/-/implied-events", full(func(w http.ResponseWriter, r *http.Request, p *extension.Extension) {
		ps := h.extensions
		if err := ps.revokeImpliedEvents(r.Context(), p, r.URL.Query().Get("topic"), actor(r)); err != nil {
			code, status := "internal", http.StatusInternalServerError
			if errors.Is(err, errNoImpliedEvent) {
				code, status = "bad_request", http.StatusBadRequest
			}
			writeExtensionResponseError(w, r, status, code, err)
			return
		}
		d, ok := ps.detailSnapshot(r.Context(), p.Record.ID)
		if !ok {
			writeExtensionResponseError(w, r, http.StatusNotFound, "not_found", errNoExtension)
			return
		}
		writeExtensionJSON(w, r, detailOut(r, d))
	}))
}
