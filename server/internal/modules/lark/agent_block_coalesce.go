package lark

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
)

// Informational agent_done Blocked/AwaitsReply cards are the noisiest Feishu stream: a supervisor
// stuck on one condition ends turn after turn in the same waiting state, and every event used to
// post a fresh orange card (one session produced 95 cards in three days, 91 of them the same
// blocked state). blockCoalescer keeps one editable card per agent session for a repeated,
// identical waiting state.
//
// The first waiting event always posts the full, actionable agent_done card immediately. A later
// event with the same state kind and the same normalized visible reason inside the sliding idle
// bound edits that one card in place (Feishu card edits are silent) and bumps its repeat count, so
// a burst of identical blocks yields one message. A changed reason/kind, an expired episode, a
// failed ending or a normal completion moves on through the ordinary card path and retires the
// episode; genuine failures are never coalesced here.
const (
	// blockCoalesceIdle is the sliding bound between identical events that may keep editing one
	// card. Every identical event renews it, so a continuously repeating stuck state stays one card
	// across its whole episode while a gap longer than this starts a fresh card. It is deliberately
	// longer than the digest window because a stuck supervisor can re-notify roughly hourly.
	blockCoalesceIdle = 2 * time.Hour
	// blockCoalesceMaxKeys bounds the session map; once reached, idle episodes are reaped.
	blockCoalesceMaxKeys = 256
)

// blockWaitKind distinguishes the two orange waiting states. A blocked->asks change is a state
// transition and posts its own card rather than being silently folded into the blocked one. They
// are untyped string constants on purpose: internal/modules/lark's app-named-primitive ratchet
// already holds its single allowance (nudgeKind), so this path adds no named primitive type.
const (
	blockWaitBlocked = "blocked"
	blockWaitAsks    = "asks"
)

func blockWaitKindOf(v assistantwire.LarkAgentDone) string {
	switch {
	case v.Blocked:
		return blockWaitBlocked
	case v.AwaitsReply:
		return blockWaitAsks
	default:
		return ""
	}
}

// blockCoalescer is the per-session waiting-state card map. Each key has its own postMu so a slow
// edit in one session never serializes another; c.mu only guards the map.
type blockCoalescer struct {
	l *Layer

	mu    sync.Mutex
	cards map[string]*blockCardState
}

type blockCardState struct {
	// postMu serializes the network post/edit for this session and is held across the call.
	postMu sync.Mutex
	mu     sync.Mutex

	messageID string
	sig       string
	count     int
	lastAt    time.Time
}

func newBlockCoalescer(l *Layer) *blockCoalescer {
	return &blockCoalescer{l: l, cards: map[string]*blockCardState{}}
}

// blockCardKey is the per-agent-session identity of a waiting card. IDs never contain NUL.
func blockCardKey(to assistantwire.SessionRef) string {
	return to.MachineID + "\x00" + to.SessionID
}

// blockSignature is the stable identity of one waiting condition: the state kind plus the visible
// headline and body with whitespace collapsed. Timing/place metadata is intentionally excluded so
// a re-rendered identical condition still matches; volatile digits are kept because merging two
// different progress values would hide a real change.
func blockSignature(kind string, v assistantwire.LarkAgentDone) string {
	normalized := strings.Join([]string{
		kind,
		blockNormalize(v.Head),
		blockNormalize(v.Text),
	}, "\x00")
	sum := sha256.Sum256([]byte(normalized))
	return hex.EncodeToString(sum[:])
}

func blockNormalize(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// forKey returns the session state, creating it once and reaping idle episodes at the map bound.
func (c *blockCoalescer) forKey(key string) *blockCardState {
	c.mu.Lock()
	defer c.mu.Unlock()
	st := c.cards[key]
	if st == nil {
		if len(c.cards) >= blockCoalesceMaxKeys {
			now := c.l.chat().h.PostNow()
			for k, old := range c.cards {
				old.mu.Lock()
				idle := old.messageID != "" && now.Sub(old.lastAt) > blockCoalesceIdle
				old.mu.Unlock()
				if idle {
					delete(c.cards, k)
				}
			}
		}
		st = &blockCardState{}
		c.cards[key] = st
	}
	return st
}

// retire ends a session's waiting-card episode after a terminal transition (failure or completion)
// so the next waiting event posts a fresh, immediate card. It does not edit or delete the card the
// owner already received.
func (c *blockCoalescer) retire(to assistantwire.SessionRef) {
	key := blockCardKey(to)
	c.mu.Lock()
	st := c.cards[key]
	c.mu.Unlock()
	if st == nil {
		return
	}
	st.postMu.Lock()
	defer st.postMu.Unlock()
	c.mu.Lock()
	// Only delete if the map still points at this exact state (a later event may have replaced it).
	if c.cards[key] == st {
		delete(c.cards, key)
	}
	c.mu.Unlock()
}

// wait delivers a Blocked/AwaitsReply agent_done event: the first or a changed/expired state posts
// a full card; an identical repeat edits the existing card and bumps its count.
func (c *blockCoalescer) wait(ctx context.Context, to assistantwire.SessionRef, v assistantwire.LarkAgentDone) {
	key := blockCardKey(to)
	st := c.forKey(key)
	st.postMu.Lock()
	defer st.postMu.Unlock()

	s := c.l.chat()
	now := s.h.PostNow()
	kind := blockWaitKindOf(v)
	sig := blockSignature(kind, v)

	st.mu.Lock()
	coalesce := st.messageID != "" && !now.Before(st.lastAt) && now.Sub(st.lastAt) <= blockCoalesceIdle && st.sig == sig
	var (
		mid   string
		count int
	)
	if coalesce {
		st.count++
		mid = st.messageID
		count = st.count
	}
	st.mu.Unlock()

	if coalesce {
		card := c.repeatCard(ctx, to, v, count)
		if err := s.botUpdateCard(ctx, mid, card); err == nil {
			st.mu.Lock()
			st.lastAt = now // the sliding window is renewed only by a delivered edit, not by an attempted one.
			st.mu.Unlock()
			return
		} else {
			s.logf("bots: blocked card edit: %v", err)
			// Under throttling or a transient upstream error, do not post a replacement (which would
			// recreate the noise we are removing). Keep the card id and accumulated count so the next
			// identical event retries the edit. A gone card is forgotten and replaced below.
			if botcard.RateLimited(err) || (botcard.Transient(err) && !botcard.MessageGone(err)) {
				return
			}
			if botcard.MessageGone(err) {
				st.mu.Lock()
				if st.messageID == mid {
					st.messageID = ""
				}
				st.mu.Unlock()
			}
			// Any other permanent edit failure falls through to a fresh card so the block is not lost.
		}
	}

	// First event, a changed/expired state, or an edit that could not be recovered in place: post
	// the ordinary full agent_done card immediately.
	card, fallback := agentDoneCard(s.botLang(ctx), v, s.openButton(ctx, to.MachineID, to.SessionID))
	posted, err := s.botPost(ctx, "", card, fallback)
	if err != nil && posted == "" {
		s.logf("bots: blocked card: %v", err)
		// Keep the prior episode intact where possible: the next event re-evaluates and retries.
		return
	}
	st.mu.Lock()
	st.messageID = posted
	st.sig = sig
	st.count = 1
	st.lastAt = now
	st.mu.Unlock()
	// A reply to the card talks to that agent, as with one picked with /agents.
	s.rememberBotThread(posted, botTarget{Kind: targetAgent, MachineID: to.MachineID, SessionID: to.SessionID}, v.ThreadTitle)
}

// repeatCard renders the current waiting card, adding the in-place repeat note once the state has
// been seen more than once. The body always reflects the latest event.
func (c *blockCoalescer) repeatCard(ctx context.Context, to assistantwire.SessionRef, v assistantwire.LarkAgentDone, count int) *botcard.Card {
	s := c.l.chat()
	lang := s.botLang(ctx)
	card, _ := agentDoneCard(lang, v, s.openButton(ctx, to.MachineID, to.SessionID))
	if count > 1 {
		card.Note(i18n.T(lang, "assistant-feishu_cards.agent_done_repeated", i18n.Args{"count": count}))
	}
	return card
}

// count reports one session's coalesced count (tests).
func (c *blockCoalescer) count(to assistantwire.SessionRef) int {
	c.mu.Lock()
	st := c.cards[blockCardKey(to)]
	c.mu.Unlock()
	if st == nil {
		return 0
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.count
}

// messageID reports the tracked card id for one session (tests).
func (c *blockCoalescer) messageID(to assistantwire.SessionRef) string {
	c.mu.Lock()
	st := c.cards[blockCardKey(to)]
	c.mu.Unlock()
	if st == nil {
		return ""
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	return st.messageID
}
