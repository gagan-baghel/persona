package knowledge

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"maps"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/platform"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	kbOutageKey       = "assistant.kb_outage"
	kbOutageAfter     = time.Hour
	kbOutageIdle      = 6 * time.Hour // expire uses with no real model call in this time
	kbOutageIOTimeout = 5 * time.Second
)

type kbOutage struct {
	mu     sync.Mutex
	now    func() time.Time // nil uses the wall clock
	loaded bool
	dirty  bool
	latest string
	state  kbOutageState
}

type kbOutageState struct {
	Start time.Time               `json:"start,omitzero"`
	Sent  bool                    `json:"sent,omitempty"`
	Uses  map[string]kbUseFailure `json:"uses,omitempty"`
}

type kbUseFailure struct {
	Since  time.Time `json:"since"`
	LastAt time.Time `json:"last_at"`
	Reason string    `json:"reason"`
}

func (o *kbOutage) time() time.Time {
	if o.now != nil {
		return o.now().UTC()
	}
	return time.Now().UTC()
}

// observeKBModel applies answers and failures in call completion order, even when lanes finish in a different order.
// Checkpoint a new streak or an answer immediately. A run checkpoints the latest error before considering delivery.
func (c *Component) observeKBModel(ctx context.Context, use, failure string) {
	o := &c.outage
	o.mu.Lock()
	defer o.mu.Unlock()
	st := c.host.Store()
	if st == nil || !o.loaded && !c.loadKBOutage(ctx, st) {
		return
	}
	now := o.time()
	c.expireKBOutage(now)
	if failure == "" {
		if _, ok := o.state.Uses[use]; ok {
			delete(o.state.Uses, use)
			o.dirty = true
			c.endKBOutageIfRecovered()
			c.saveKBOutage(ctx, st)
		}
		return
	}
	last := o.state.Uses[use]
	newStreak := last.Since.IsZero()
	if newStreak {
		last.Since = now
	}
	last.LastAt, last.Reason = now, failure
	if o.state.Uses == nil {
		o.state.Uses = make(map[string]kbUseFailure)
	}
	o.state.Uses[use] = last
	o.latest, o.dirty = use, true
	if newStreak {
		c.saveKBOutage(ctx, st)
	}
}

func (c *Component) expireKBOutage(now time.Time) {
	o := &c.outage
	for use, failure := range o.state.Uses {
		if now.Sub(failure.LastAt) >= kbOutageIdle {
			delete(o.state.Uses, use)
			o.dirty = true
		}
	}
	c.endKBOutageIfRecovered()
}

func (c *Component) endKBOutageIfRecovered() {
	o := &c.outage
	if len(o.state.Uses) == 0 && !o.state.Start.IsZero() {
		c.host.Logf("kb: model outage ended (%s)", kbOutageID(o.state.Start))
		o.state = kbOutageState{}
		o.dirty = true
	}
}

// loadKBOutage, saveKBOutage and the outage transitions run under outage.mu. A failed read is retried before
// applying new results, so an unread receipt cannot be overwritten. Writes remain dirty until acknowledged.
func (c *Component) loadKBOutage(ctx context.Context, st platform.Store) bool {
	if st == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, kbOutageIOTimeout)
	defer cancel()
	var state kbOutageState
	if _, err := st.Setting(ctx, kbOutageKey, &state); err != nil {
		c.host.Logf("kb: read model outage: %v", err)
		return false
	}
	c.outage.state, c.outage.loaded = state, true
	return true
}

func (c *Component) saveKBOutage(ctx context.Context, st platform.Store) bool {
	o := &c.outage
	if o.dirty {
		ctx, cancel := context.WithTimeout(ctx, kbOutageIOTimeout)
		defer cancel()
		if err := st.PutSetting(ctx, kbOutageKey, o.state); err != nil {
			c.host.Logf("kb: save model outage: %v", err)
			return false
		}
		o.dirty = false
	}
	return true
}

func (c *Component) finishKBOutageRun(ctx context.Context, failed bool) {
	o := &c.outage
	o.mu.Lock()
	defer o.mu.Unlock()
	st := c.host.Store()
	if st == nil || ctx.Err() != nil || !o.loaded && !c.loadKBOutage(ctx, st) {
		return
	}
	now := o.time()
	c.expireKBOutage(now)
	if failed && !o.state.Sent {
		uses := slices.Sorted(maps.Keys(o.state.Uses))
		var since time.Time
		latest := o.state.Uses[o.latest]
		for _, use := range uses {
			failure := o.state.Uses[use]
			if since.IsZero() || failure.Since.Before(since) {
				since = failure.Since
			}
			if failure.LastAt.After(latest.LastAt) {
				latest = failure
			}
		}
		if !since.IsZero() && now.Sub(since) >= kbOutageAfter {
			c.sendKBOutageNotice(ctx, st, since, now, uses, latest.Reason)
			return
		}
	}
	c.saveKBOutage(ctx, st)
}

func (c *Component) sendKBOutageNotice(ctx context.Context, st platform.Store, since, now time.Time, uses []string, reason string) {
	o := &c.outage
	if o.state.Start.IsZero() {
		o.state.Start, o.dirty = since, true
	}
	// Checkpoint the start before sending so a retry after a restart uses the same ID.
	if !c.saveKBOutage(ctx, st) {
		return
	}
	id := kbOutageID(o.state.Start)
	delivery, cancel := context.WithTimeout(ctx, kbOutageIOTimeout)
	defer cancel()
	lang := c.host.Lang(delivery)
	hours := int(now.Sub(since) / time.Hour)
	title := i18n.T(lang, "assistant-kb_outage.title", i18n.Args{"count": hours, "hours": hours})
	body := i18n.T(lang, "assistant-kb_outage.body", i18n.Args{"uses": strings.Join(uses, ", "), "error": i18n.Verbatim(reason)})
	if err := c.host.OutageNotice(delivery, id, title, body); err != nil {
		c.host.Logf("kb: send model outage notice %s: %v", id, err)
		return
	}
	o.state.Sent, o.dirty = true, true
	c.host.Logf("kb: model outage notice sent (%s)", id)
	c.saveKBOutage(context.WithoutCancel(ctx), st)
}

func kbOutageID(start time.Time) string {
	sum := sha256.Sum256([]byte(start.UTC().Format(time.RFC3339Nano)))
	return "kb-outage-" + hex.EncodeToString(sum[:16])
}
