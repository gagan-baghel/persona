package assistant

import (
	"time"

	"github.com/nwverse/persona/server/internal/assistant/inboxfollow/inboxfollowadapt"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/i18n"
)

const inboxFollowDefault = 24 * time.Hour

type suggestFollow = assistantwire.TwinFollowInput

func parseSuggestFollow(f *suggestFollow, now time.Time) (*InboxFollow, error) {
	rec, err := inboxfollowadapt.ParseFollowInput(*f, instant.At(now))
	if err != nil {
		return nil, errSuggestion{err.Error()}
	}
	at := rec.CheckAt
	return &InboxFollow{Who: rec.Who, Next: rec.Next, CheckAt: &at, TargetKind: rec.TargetKind, TaskID: rec.TaskID, ExternalRef: rec.ExternalRef}, nil
}

// defaultInboxFollow is the follow-up after a reply the user sent in Persona.
func defaultInboxFollow(now time.Time) *InboxFollow {
	at := inboxfollowadapt.DefaultFollow("", instant.At(now)).CheckAt
	return &InboxFollow{CheckAt: &at}
}

// ensureInboxFollowCheckAt keeps a waiting matter scheduled (72h safety window for task waits, 24h otherwise).
func ensureInboxFollowCheckAt(it *InboxItem, now time.Time) {
	if it.Follow == nil {
		it.Follow = defaultInboxFollow(now)
	} else if it.Follow.CheckAt == nil {
		at := inboxfollowadapt.DefaultFollow(it.Follow.TargetKind, instant.At(now)).CheckAt
		it.Follow.CheckAt = &at
	}
}

func resetInboxFollowChecks(it *InboxItem) {
	if it.Follow != nil {
		it.Follow.Checks, it.Follow.Due = 0, false
	}
}

// waitForOtherSide records what the item waits on and a server-written chain entry. Under b.mu.
func (b *inboxBook) waitForOtherSide(it *InboxItem, follow *InboxFollow, via string, now time.Time, loc *time.Location, clearTurn bool) {
	if it.Follow != nil {
		follow.Checks = it.Follow.Checks
	}
	follow.Due, it.Follow = false, follow
	if clearTurn && it.Agent != nil {
		it.Agent.Wake, it.Agent.Back = false, ""
	}
	b.setHandling(it, HandlingWaiting, "", now)
	key, args := "waiting_reply", i18n.Args{"at": follow.CheckAt.In(loc).Format("01-02 15:04")}
	if follow.Who != "" {
		key, args["who"] = "waiting_who", follow.Who
	}
	b.chainAdd(it, InboxChainEntry{Kind: ChainWaiting, At: now.UTC(), Text: i18n.T(b.userLang(), "assistant-inbox_chain."+key, args), Detail: follow.Next, Via: via})
}
