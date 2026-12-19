package larksync

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/lark/syncalgo"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/kbwire"
	"github.com/nwverse/persona/server/internal/larksyncwire"
)

const (
	recentLinkWindow       = syncalgo.RecentLinkWindow
	linkStatusPending      = syncalgo.LinkPending
	linkStatusForbidden    = syncalgo.LinkForbidden
	linkStatusScopeMissing = syncalgo.LinkScopeMissing
	linkStatusFailed       = syncalgo.LinkFailed
	transientLinkRetryWait = syncalgo.TransientLinkRetryWait
)

type pendingLink = syncalgo.PendingLink

var linkRules = syncalgo.NewLinkRules(entrySignalRank, kbwire.CanonicalSignals,
	larksyncwire.EntryMessage, larksyncwire.EntryDocSearch, kbwire.SignalMentions)

func pendingLinkEntries(it *pendingLink) []string { return linkRules.Entries(it) }

// ExtractDocLinks extracts Feishu / Lark cloud document and wiki links (excluding minutes, handled by readMinutes)
// from a synced message text (larksyncwire.PendingLinkBackfiller).
func (*Syncer) ExtractDocLinks(text string) []larksyncwire.PendingLinkCandidate {
	if !strings.Contains(text, "http") {
		return nil
	}
	var out []larksyncwire.PendingLinkCandidate
	for _, raw := range linkPattern.FindAllString(text, -1) {
		u := trimLinkURL(raw)
		objType, tok, ok := docLinkFromURL(u)
		if !ok || objType == "minutes" || tok == "" {
			continue
		}
		out = append(out, larksyncwire.PendingLinkCandidate{
			Token:   tok,
			ObjType: larksyncwire.LinkObjType(objType),
			URL:     u,
		})
	}
	return out
}

// MergePendingLinks merges historical remediation candidates into an existing PendingLinksCursor payload as Backfill
// entries without duplicating tokens (or resolved wiki aliases) or downgrading existing live entries.
func (*Syncer) MergePendingLinks(existingCursor string, add []larksyncwire.PendingLinkCandidate) (string, int) {
	candidates := make([]syncalgo.LinkCandidate, 0, len(add))
	for _, c := range add {
		if c.ObjType != "minutes" {
			candidates = append(candidates, syncalgo.LinkCandidate{
				Token: c.Token, ObjType: syncalgo.ObjectType(c.ObjType), URL: c.URL, MessageAt: c.MessageAt,
			})
		}
	}
	return syncalgo.MergePendingLinks(existingCursor, candidates, time.Time{})
}

// mergeExternalKBLinks merges link-only Feishu / Lark document, wiki, and minutes stubs recorded in the knowledge base
// by other connectors into an existing PendingLinksCursor payload. Existing queued tokens (and resolved wiki aliases)
// keep their status and retry schedule; links seen within recentLinkWindow receive live priority.
func mergeExternalKBLinks(existingCursor string, kbItems []kbwire.Item, haveBody map[string]bool, aliasHasBody map[string]bool, now time.Time) (string, int) {
	refs := make([]syncalgo.LinkReference, len(kbItems))
	for i, it := range kbItems {
		refs[i] = syncalgo.LinkReference{URL: it.URL, At: it.At}
	}
	candidates := slices.DeleteFunc(syncalgo.ExternalLinks(refs), func(c syncalgo.LinkCandidate) bool {
		key := larksyncwire.KeyDoc + c.Token
		if c.ObjType == syncalgo.ObjMinutes {
			key = larksyncwire.KeyMinute + c.Token
		}
		return haveBody[key] || aliasHasBody[c.Token]
	})
	return syncalgo.MergePendingLinks(existingCursor, candidates, now)
}

func parsePendingLinksState(raw string) syncalgo.PendingLinksState {
	return syncalgo.ParsePendingLinksState(raw)
}

func marshalPendingLinksState(epoch string, items []pendingLink) (string, error) {
	return syncalgo.MarshalPendingLinksState(epoch, items)
}

func authEpoch(b larksyncwire.Binding) string {
	return syncalgo.AuthEpoch(b.AuthorizedAt, b.GrantedScopes)
}

// loadPendingLinks loads the binding's persisted pending linked-doc queue from cursors once per run, waking
// scope_missing and forbidden entries immediately whenever the binding's authorization epoch changed.
func (r *run) loadPendingLinks() {
	if r.pendingLinksLoaded {
		return
	}
	r.pendingLinksLoaded = true
	r.pendingLinks = map[string]*pendingLink{}
	curEpoch := authEpoch(r.b)
	r.pendingLinksAuth = curEpoch

	st := parsePendingLinksState(r.cursors[larksyncwire.PendingLinksCursor])
	recovered := curEpoch != "" && st.AuthEpoch != curEpoch
	if curEpoch != "" && st.AuthEpoch != curEpoch && len(st.Items) > 0 {
		r.pendingLinksDirty = true
	}
	for _, it := range st.Items {
		if it.Token == "" || it.ObjType == "" {
			continue
		}
		if recovered {
			switch it.Status {
			case linkStatusScopeMissing:
				it.Status = linkStatusPending
				it.RetryAfter = 0
				it.Attempts = 0
				r.pendingLinksDirty = true
			case linkStatusForbidden:
				it.RetryAfter = 0
				r.pendingLinksDirty = true
			}
		}
		r.upsertPendingLink(it, false)
	}
}

// enqueueDocLeads merges all valid docLeads discovered in this run's messages into r.pendingLinks once per run.
func (r *run) enqueueDocLeads() {
	r.loadPendingLinks()
	if r.docLeadsEnqueued {
		return
	}
	r.docLeadsEnqueued = true
	for _, l := range r.docLeads {
		if l.token == "" || l.objType == "" || !r.valid(l.resource) {
			continue
		}
		r.upsertPendingLink(pendingLink{
			Token:     l.token,
			ObjType:   syncalgo.ObjectType(l.objType),
			URL:       l.url,
			MessageAt: l.messageAt,
			Backfill:  l.backfill,
		}, true)
	}
}

// upsertPendingLink inserts or merges item into r.pendingLinks, deduplicating by Token (obj_token) and resolved wiki
// Alias. Live references promote backfill items and clear retry delays when referenced again in a newer message.
// It reports whether r.pendingLinks was inserted into or updated.
func (r *run) upsertPendingLink(item pendingLink, fromLiveRun bool) bool {
	changed := linkRules.Upsert(r.pendingLinks, item, fromLiveRun)
	if changed && fromLiveRun {
		r.pendingLinksDirty = true
	}
	return changed
}

func (r *run) resolvePendingWiki(nodeToken string, node wikiNodeInfo) *pendingLink {
	resolved := linkRules.ResolveWiki(r.pendingLinks, nodeToken, pendingLink{
		Token: node.objToken, ObjType: syncalgo.ObjectType(node.objType), Title: node.title, Edited: node.edited,
	})
	if resolved != nil {
		r.pendingLinksDirty = true
	}
	return resolved
}

func (r *run) markPendingFailure(token string, status syncalgo.LinkStatus, reason string, wait time.Duration) {
	it := r.pendingLinks[token]
	if it == nil {
		return
	}
	now := r.s.now()
	it.Status = status
	it.Reason = reason
	it.LastAttemptAt = now.Unix()
	it.Attempts++
	if wait <= 0 {
		wait = syncalgo.LinkRetryDelay(it.Attempts)
	}
	it.RetryAfter = now.Add(wait).Unix()
	r.pendingLinksDirty = true
}

func (r *run) removePendingLink(token string) {
	if _, ok := r.pendingLinks[token]; ok {
		delete(r.pendingLinks, token)
		r.pendingLinksDirty = true
	}
}

// deferForScope queues a listed document whose kind a missing scope refused as a scope_missing link: it is read
// again once the authorization changes (loadPendingLinks) and reported as a scope gap until then (reportScopeGaps).
// A document already waiting for a scope keeps its retry schedule, while preserving its originating entry and signals.
func (r *run) deferForScope(entry string, c docCandidate, err error) {
	r.loadPendingLinks()
	if r.upsertPendingLink(pendingLink{Token: c.objToken, ObjType: syncalgo.ObjectType(c.objType), URL: c.url, Alias: c.alias, Title: c.title,
		Entries: linkRules.CompactEntries([]string{entry}), Signals: linkRules.CompactSignals(c.signals), Edited: c.edited, Backfill: true}, false) {
		r.pendingLinksDirty = true
	}
	if it := r.pendingLinks[c.objToken]; it != nil && it.Status != linkStatusScopeMissing {
		r.markPendingFailure(c.objToken, linkStatusScopeMissing, unreadableReason(err), 0)
	}
}

// reportScopeGaps reports the documents still waiting in the queue for a missing scope (noteScopeGap), so the
// binding keeps naming the scope until a read of them succeeds.
func (r *run) reportScopeGaps() {
	for _, tok := range sortedKeys(r.pendingLinks) {
		if it := r.pendingLinks[tok]; it.Status == linkStatusScopeMissing {
			r.noteScopeGap(string(it.ObjType), it.Reason)
		}
	}
}

// wakeScopeType clears RetryAfter on any remaining queued scope_missing links of objType once a read of that type
// succeeds (proving the missing scope was restored).
func (r *run) wakeScopeType(objType string) {
	for _, it := range r.pendingLinks {
		if it.Status == linkStatusScopeMissing && string(it.ObjType) == objType && it.RetryAfter != 0 {
			it.Status = linkStatusPending
			it.RetryAfter = 0
			it.Attempts = 0
			r.pendingLinksDirty = true
		}
	}
}

// savePendingLinks merges any unfetched valid leads (even if readLinkedDocs was skipped due to budget exhaustion),
// prunes links already fetched with content in this run, and stages the updated queue cursor when changed.
func (r *run) savePendingLinks() {
	r.enqueueDocLeads()
	for tok, it := range r.pendingLinks {
		if it.ObjType == syncalgo.ObjMinutes {
			if st := r.docs[larksyncwire.KeyMinute+tok]; st != nil && st.fetched && st.lastErr == nil && (st.doc.Body != "" || st.doc.Revision > 0) {
				st.sightings = append(st.sightings, sighting{
					resource: larksyncwire.PendingLinksCursor,
					ref:      r.ref(larksyncwire.EntryMessage),
					revision: st.doc.Revision,
				})
				delete(r.pendingLinks, tok)
				r.pendingLinksDirty = true
			}
			continue
		}
		docTok := tok
		if it.ObjType == syncalgo.ObjWiki {
			if node, ok := r.wikiNodes[tok]; ok && node.objToken != "" {
				docTok = node.objToken
			}
		}
		if st := r.docs[larksyncwire.KeyDoc+docTok]; st != nil && st.fetched && st.lastErr == nil && (st.doc.Body != "" || st.doc.Revision > 0) {
			sigs := linkRules.Signals(it)
			for _, entry := range pendingLinkEntries(it) {
				st.sightings = append(st.sightings, sighting{
					resource: larksyncwire.PendingLinksCursor,
					ref:      r.ref(entry),
					revision: st.doc.Revision,
					signals:  sigs,
				})
			}
			delete(r.pendingLinks, tok)
			r.pendingLinksDirty = true
		}
	}
	prev := strings.TrimSpace(r.cursors[larksyncwire.PendingLinksCursor])
	if len(r.pendingLinks) == 0 && (prev == "" || prev == "{}") {
		return
	}
	if !r.pendingLinksDirty && prev != "" {
		return
	}
	items := syncalgo.CollectAndTrimPendingLinks(r.pendingLinks)
	raw, err := marshalPendingLinksState(r.pendingLinksAuth, items)
	if err != nil {
		return
	}
	if raw != prev {
		r.moveCursor(larksyncwire.PendingLinksCursor, raw)
	}
}

func isPermissionCode(code int) bool {
	switch code {
	case 1770032, // docx forbidden / no permission
		131006,  // wiki permission denied
		1061004, // drive / file forbidden / export disabled / no permission
		1061005, // drive no permission
		1062007, // drive permission denied
		1254302, // bitable permission denied
		90202,   // sheets permission denied
		2091005: // minutes permission denied / export not allowed
		return true
	}
	return false
}

func isPermissionError(err error) bool {
	if err == nil || errors.Is(err, botcard.ErrTooLarge) {
		return false
	}
	e := asSyncError(err)
	if e == nil || e.Kind == larksyncwire.ErrKindScope {
		return false
	}
	if e.HTTPStatus == http.StatusForbidden || isPermissionCode(e.Code) {
		return true
	}
	msg := strings.ToLower(e.Msg)
	return strings.Contains(msg, "forbidden") ||
		strings.Contains(msg, "permission") ||
		strings.Contains(msg, "no access") ||
		strings.Contains(msg, "export disabled")
}

// readLinkedDocs drains the persistent per-binding pending linked-doc queue merged with links discovered in this run's
// messages, prioritizing newer live links ahead of historical backfill links. Unfinished links on budget exhaustion or
// rate limits remain in the queue for the next run (including ModeIM), and forbidden (403) / scope_missing links record
// their reason and stay queued for automatic retry after permission recovery.
func (r *run) readLinkedDocs(ctx context.Context) error {
	r.enqueueDocLeads()
	if len(r.pendingLinks) == 0 {
		return nil
	}

	ready, capped := syncalgo.ReadyLinks(r.pendingLinks, r.s.now(), linkedDocsMost)
	if len(ready) == 0 {
		return nil
	}

	const linkRes = larksyncwire.PendingLinksCursor
	scopeBlocked := map[string]error{} // "wiki" | "meta" | objType -> scope error

	for start := 0; start < len(ready); start += metaBatchMost {
		if r.overBudget() {
			r.partial = true
			return nil
		}
		chunkTokens := ready[start:min(start+metaBatchMost, len(ready))]

		var direct []linkedCandidate
		directIdx := map[string]int{} // objToken -> index in direct
		addDirect := func(c linkedCandidate) {
			if c.objToken == "" {
				return
			}
			if i, ok := directIdx[c.objToken]; ok {
				if direct[i].alias == "" && c.alias != "" {
					direct[i].alias = c.alias
				}
				if direct[i].title == "" && c.title != "" {
					direct[i].title = c.title
				}
				if direct[i].edited == 0 && c.edited > 0 {
					direct[i].edited = c.edited
				}
				if direct[i].url == "" || (strings.Contains(direct[i].url, "/wiki/") && c.alias == "" && c.url != "") {
					direct[i].url = cmpString(c.url, direct[i].url)
				}
				direct[i].entries = linkRules.CanonicalEntries(append(direct[i].entries, c.entries...))
				direct[i].signals = kbwire.CanonicalSignals(append(direct[i].signals, c.signals...))
				return
			}
			c.entries = linkRules.CanonicalEntries(c.entries)
			c.signals = kbwire.CanonicalSignals(c.signals)
			directIdx[c.objToken] = len(direct)
			direct = append(direct, c)
		}

		// Step 1: resolve wiki links in this chunk to their underlying obj_token + obj_type.
		for _, tok := range chunkTokens {
			if r.overBudget() {
				r.partial = true
				return nil
			}
			it := r.pendingLinks[tok]
			if it == nil {
				continue // already resolved/deduplicated earlier in this run
			}
			if it.ObjType == syncalgo.ObjMinutes {
				if serr := scopeBlocked["minutes"]; serr != nil {
					r.markPendingFailure(it.Token, linkStatusScopeMissing, unreadableReason(serr), 0)
					continue
				}
				key := larksyncwire.KeyMinute + it.Token
				if err := r.lookup(ctx, key); err != nil {
					if fatal(err) {
						return err
					}
					r.fail("links:minutes:"+it.Token, err)
					r.markPendingFailure(it.Token, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
					continue
				}
				if err := r.readMinute(ctx, linkRes, key, minuteLead{token: it.Token, url: it.URL, resource: linkRes, entry: larksyncwire.EntryMessage}); err != nil {
					if fatal(err) {
						return err
					}
					if e := asSyncError(err); e != nil {
						switch e.Kind {
						case larksyncwire.ErrKindRateLimited:
							r.fail("links", err)
							return nil
						case larksyncwire.ErrKindScope:
							r.noteScopeGap("minutes", err.Error())
							scopeBlocked["minutes"] = err
							r.markPendingFailure(it.Token, linkStatusScopeMissing, unreadableReason(err), 0)
							continue
						}
					}
					r.fail("links:minutes:"+it.Token, err)
					r.markPendingFailure(it.Token, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
					continue
				}
				st := r.docs[key]
				if st != nil && isPermissionError(st.lastErr) {
					r.markPendingFailure(it.Token, linkStatusForbidden, cmpString(st.doc.Note, unreadableReason(st.lastErr)), 0)
					continue
				}
				if st != nil && st.fetched && st.doc.Body != "" {
					r.wakeScopeType("minutes")
				}
				r.removePendingLink(it.Token)
				continue
			}
			if it.ObjType != syncalgo.ObjWiki {
				addDirect(linkedCandidate{
					docCandidate: docCandidate{
						objToken: it.Token,
						objType:  string(it.ObjType),
						title:    it.Title,
						url:      it.URL,
						alias:    it.Alias,
						edited:   it.Edited,
						signals:  linkRules.Signals(it),
					},
					resource: linkRes,
					entries:  pendingLinkEntries(it),
				})
				continue
			}
			if serr := scopeBlocked["wiki"]; serr != nil {
				reason := unreadableReason(serr)
				r.recordUnreadableEntries(linkRes, pendingLinkEntries(it), it.Token, "wiki", it.Token, it.URL, reason, linkRules.Signals(it)...)
				r.markPendingFailure(it.Token, linkStatusScopeMissing, reason, 0)
				continue
			}
			node, ok := r.wikiNodes[it.Token]
			if !ok {
				var data struct {
					Node struct {
						NodeToken   string `json:"node_token"`
						ObjToken    string `json:"obj_token"`
						ObjType     string `json:"obj_type"`
						Title       string `json:"title"`
						Owner       string `json:"owner"`
						Creator     string `json:"creator"`
						ObjEditTime string `json:"obj_edit_time"`
					} `json:"node"`
				}
				err := r.sess.getJSON(ctx, request{
					family: famWiki,
					op:     "get wiki node",
					path:   "/open-apis/wiki/v2/spaces/get_node",
					query:  map[string]string{"token": it.Token},
				}, &data)
				if err != nil {
					if fatal(err) {
						return err
					}
					if e := asSyncError(err); e != nil {
						switch e.Kind {
						case larksyncwire.ErrKindRateLimited:
							r.fail("links", err)
							return nil
						case larksyncwire.ErrKindScope:
							// A gap, not a failure: the link waits as scope_missing (reportScopeGaps).
							scopeBlocked["wiki"] = err
							reason := unreadableReason(err)
							r.recordUnreadableEntries(linkRes, pendingLinkEntries(it), it.Token, "wiki", it.Token, it.URL, reason, linkRules.Signals(it)...)
							r.markPendingFailure(it.Token, linkStatusScopeMissing, reason, 0)
							continue
						case larksyncwire.ErrKindTransient:
							r.fail("links:wiki:"+it.Token, err)
							r.markPendingFailure(it.Token, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
							continue
						}
					}
					reason := unreadableReason(err)
					r.recordUnreadableEntries(linkRes, pendingLinkEntries(it), it.Token, "wiki", it.Token, it.URL, reason, linkRules.Signals(it)...)
					if isPermissionError(err) {
						r.markPendingFailure(it.Token, linkStatusForbidden, reason, 0)
					} else {
						r.removePendingLink(it.Token)
					}
					continue
				}
				node = wikiNodeInfo{
					objToken: data.Node.ObjToken,
					objType:  strings.ToLower(data.Node.ObjType),
					title:    data.Node.Title,
					owner:    strings.TrimSpace(data.Node.Owner),
					creator:  strings.TrimSpace(data.Node.Creator),
					edited:   parseUnix(data.Node.ObjEditTime),
				}
				r.wikiNodes[it.Token] = node
				r.wakeScopeType("wiki")
			}
			if node.objType == "minutes" && node.objToken != "" {
				r.leads = append(r.leads, minuteLead{token: node.objToken, url: it.URL, resource: linkRes, entry: larksyncwire.EntryMessage})
				r.removePendingLink(it.Token)
				continue
			}
			if !docType(node.objType) || node.objToken == "" {
				r.removePendingLink(it.Token)
				continue
			}
			resolved := r.resolvePendingWiki(it.Token, node)
			if resolved == nil {
				continue
			}
			sigs := linkRules.Signals(resolved)
			if node.personal || r.isOwner(node.owner) || r.isOwner(node.creator) {
				sigs = kbwire.CanonicalSignals(append(sigs, kbwire.SignalAuthored))
				if compacted := linkRules.CompactSignals(sigs); !slices.Equal(resolved.Signals, compacted) {
					resolved.Signals = compacted
					r.pendingLinksDirty = true
				}
			}
			addDirect(linkedCandidate{
				docCandidate: docCandidate{
					objToken: resolved.Token,
					objType:  string(resolved.ObjType),
					title:    resolved.Title,
					url:      resolved.URL,
					alias:    resolved.Alias,
					edited:   resolved.Edited,
					signals:  sigs,
				},
				resource: linkRes,
				entries:  pendingLinkEntries(resolved),
			})
		}

		if len(direct) == 0 {
			continue
		}

		// Step 2: batch-query Drive metadata for direct candidates in this chunk that still need title / edit time.
		var needMeta []int
		for i, c := range direct {
			if st := r.docs[larksyncwire.KeyDoc+c.objToken]; st != nil && st.fetched {
				continue // already read in readDrive / readWiki this run
			}
			if c.title == "" || c.edited == 0 {
				needMeta = append(needMeta, i)
			}
		}
		if len(needMeta) > 0 && scopeBlocked["meta"] == nil {
			metas, failed, err := r.batchDocMeta(ctx, direct, needMeta)
			if err != nil {
				if fatal(err) {
					return err
				}
				if e := asSyncError(err); e != nil {
					switch e.Kind {
					case larksyncwire.ErrKindRateLimited:
						r.fail("links", err)
						return nil
					case larksyncwire.ErrKindScope:
						r.noteScopeGap("meta", err.Error())
						scopeBlocked["meta"] = err
					}
				}
			}
			for _, i := range needMeta {
				tok := direct[i].objToken
				if m, ok := metas[tok]; ok {
					if direct[i].title == "" {
						direct[i].title = m.title
					}
					if m.edited > direct[i].edited {
						direct[i].edited = m.edited
					}
					if m.url != "" && (direct[i].url == "" || strings.Contains(direct[i].url, "/wiki/")) {
						direct[i].url = m.url
					}
					if m.docType != "" && docType(m.docType) {
						direct[i].objType = m.docType
					}
					if r.isOwner(m.ownerID) {
						direct[i].signals = kbwire.CanonicalSignals(append(direct[i].signals, kbwire.SignalAuthored))
					}
					if pl := r.pendingLinks[tok]; pl != nil {
						if pl.Title == "" && direct[i].title != "" {
							pl.Title = direct[i].title
							r.pendingLinksDirty = true
						}
						if direct[i].edited > pl.Edited {
							pl.Edited = direct[i].edited
							r.pendingLinksDirty = true
						}
						if direct[i].url != "" && pl.URL != direct[i].url {
							pl.URL = direct[i].url
							r.pendingLinksDirty = true
						}
						if direct[i].objType != "" && string(pl.ObjType) != direct[i].objType {
							pl.ObjType = syncalgo.ObjectType(direct[i].objType)
							r.pendingLinksDirty = true
						}
						if compacted := linkRules.CompactSignals(direct[i].signals); !slices.Equal(pl.Signals, compacted) {
							pl.Signals = compacted
							r.pendingLinksDirty = true
						}
					}
				} else if code, ok := failed[tok]; ok {
					direct[i].metaFailCode = code
				}
			}
		}

		// Step 3: read each resolved document via consider, isolating per-document failures and keeping retryable
		// permission / scope / transient errors in the persistent queue.
		for _, c := range direct {
			if r.overBudget() {
				r.partial = true
				return nil
			}
			if serr := scopeBlocked[c.objType]; serr != nil {
				reason := unreadableReason(serr)
				r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
				r.markPendingFailure(c.objToken, linkStatusScopeMissing, reason, 0)
				continue
			}
			if c.objType == "file" && c.title == "" {
				if serr := scopeBlocked["meta"]; serr != nil {
					reason := unreadableReason(serr)
					r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
					r.markPendingFailure(c.objToken, linkStatusScopeMissing, reason, 0)
					continue
				}
				if c.metaFailCode != 0 {
					reason := fmt.Sprintf("unreadable: drive metadata failed (code %d)", c.metaFailCode)
					r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
					if isPermissionCode(c.metaFailCode) {
						r.markPendingFailure(c.objToken, linkStatusForbidden, reason, 0)
					} else {
						r.removePendingLink(c.objToken)
					}
					continue
				}
			}
			primaryEntry := larksyncwire.EntryMessage
			if len(c.entries) > 0 {
				primaryEntry = c.entries[0]
			}
			if err := r.consider(ctx, c.resource, primaryEntry, c.docCandidate); err != nil {
				if fatal(err) {
					return err
				}
				if e := asSyncError(err); e != nil {
					switch e.Kind {
					case larksyncwire.ErrKindRateLimited:
						r.fail("links", err)
						return nil
					case larksyncwire.ErrKindScope:
						// A gap, not a failure: the link waits as scope_missing (reportScopeGaps).
						scopeBlocked[c.objType] = err
						reason := unreadableReason(err)
						r.recordUnreadableEntries(c.resource, c.entries, c.objToken, c.objType, c.alias, c.url, reason, c.signals...)
						r.markPendingFailure(c.objToken, linkStatusScopeMissing, reason, 0)
						continue
					}
				}
				r.fail("links:"+c.objToken, err)
				r.markPendingFailure(c.objToken, linkStatusFailed, unreadableReason(err), transientLinkRetryWait)
				continue
			}
			st := r.docs[larksyncwire.KeyDoc+c.objToken]
			if st != nil && len(c.entries) > 1 {
				rev := max(st.doc.Revision, 0)
				if n := len(st.sightings); n > 0 {
					rev = st.sightings[n-1].revision
				}
				sigs := kbwire.CanonicalSignals(c.signals)
				for _, entry := range c.entries[1:] {
					st.sightings = append(st.sightings, sighting{
						resource: c.resource,
						ref:      r.ref(entry),
						revision: rev,
						signals:  sigs,
					})
				}
			}
			if st != nil && isPermissionError(st.lastErr) {
				r.markPendingFailure(c.objToken, linkStatusForbidden, cmpString(st.doc.Note, unreadableReason(st.lastErr)), 0)
				continue
			}
			if st != nil && st.fetched && st.doc.Body != "" {
				r.wakeScopeType(c.objType)
			}
			r.removePendingLink(c.objToken)
		}
	}
	if capped {
		r.partial = true
	}
	return nil
}
