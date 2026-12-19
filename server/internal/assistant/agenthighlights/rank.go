package agenthighlights

import (
	"cmp"
	"math"
	"slices"

	"github.com/nwverse/persona/server/internal/agentref"
	"github.com/nwverse/persona/server/internal/domainkit/instant"
	"github.com/nwverse/persona/server/internal/domainkit/slot"
)

const (
	maxFocusedItems     = 25
	maxRecentQuietItems = 15

	focusedQuietFloor = 15.0
	needsYouBaseScore = 1000.0
	freshStopDrop     = 50.0 // a fresh stop scores below every row that waits on the owner

	pinSessionBonus = 40.0
	pinSpaceBonus   = 12.0

	openRecencyMax    = 35.0
	coldSeenFactor    = 0.6
	openHalfLifeHours = 12.0

	userMsgRecencyMax    = 15.0
	userMsgHalfLifeHours = 24.0

	openEMAMax           = 8.0
	openEMAHalfLifeHours = 7.0 * 24.0

	stateUnreadScore     = 24.0
	stateJustFinished    = 18.0
	stateWorkingScore    = 16.0
	stateBgWaitingScore  = 6.0
	progressMax          = 15.0
	progressHalfLifeHrs  = 6.0
	todoBaseBonus        = 8.0
	todoUrgentExtraBonus = 4.0
	directionBonus       = 7.0

	noiseQuietPenalty      = 25.0
	noiseWokePenalty       = 15.0
	noiseStopped24hPenalty = 20.0
	noiseMaxPenalty        = 45.0

	recentWindowDays = 7
	ownRecentDays    = 3
	offlineGraceHrs  = 24
	freshStopHrs     = 24
	maxElapsedSecs   = 365 * 86400
)

type rankedItem struct {
	at         slot.Slot
	tie        TieKey
	score      Score
	rank       ViewRank
	recency    instant.Instant
	reason     Reason
	pin        Pin
	delegation Delegation
	needsYou   NeedsYou
}

type rankedGroup struct {
	tier   Tier
	folded Fold
	items  []rankedItem
}

// Projection is the deterministic tiered Highlights output. The zero Projection is empty.
type Projection struct{ projection []rankedGroup }

// ProjectionVisitor receives each non-empty group in tier order, followed by its ranked items.
type ProjectionVisitor interface {
	VisitGroup(tier Tier, defaultFolded Fold)
	VisitItem(at slot.Slot, score Score, reason Reason, pin Pin)
}

// Accept walks every group and item of p in deterministic order.
func (p Projection) Accept(v ProjectionVisitor) {
	for i := range p.projection {
		g := &p.projection[i]
		v.VisitGroup(g.tier, g.folded)
		for j := range g.items {
			it := &g.items[j]
			v.VisitItem(it.at, it.score, it.reason, it.pin)
		}
	}
}

// Rank filters eligible Agent sessions, partitions them into mutually exclusive Needs you / Focused / Recently viewed
// tiers, scores Focused candidates with half-life decay, and selects an explainable reason for each item.
//
// Needs you lists what waits on the owner first (a card to answer, a question to reply to): a stopped session blocks
// nothing. After those come the owner's own sessions that stopped on an error or a restart and were last active within
// the last day, unopened since (freshStop); an older stop is a stopped session like any other.
// Focused lists the owner's own sessions and pinned ones before supervised and external sessions, and keeps every
// own session the owner messaged in the last ownRecentDays, however low it scores.
func Rank(candidates Candidates, now instant.Now) Projection {
	at := now.Stamp()
	sevenDays := instant.ParseMinutes(recentWindowDays * 24 * 60)
	ownRecentWindow := instant.ParseMinutes(ownRecentDays * 24 * 60)
	oneDay := instant.ParseMinutes(offlineGraceHrs * 60)
	freshStopWindow := instant.ParseMinutes(freshStopHrs * 60)

	seenRef := make(map[agentref.Ref]bool, len(candidates.candidates))
	var needsYou []rankedItem
	var focused []rankedItem
	var recentQuiet []rankedItem

	for i := range candidates.candidates {
		c := candidates.candidates[i]
		if !eligible(c) || seenRef[c.ref] {
			continue
		}
		seenRef[c.ref] = true

		// Tier 1: Needs you (authoritative counted or unmuted awaits_reply, or a fresh stop of the owner's own).
		if c.needsYou == NeedsYouYes() || freshStop(c, freshStopWindow, at) {
			recency := maxInstant(c.lastUserMsgAt, maxInstant(c.lastOpenedAt, c.updatedAt))
			raw := max(0.0, needsYouBaseScore-float64(c.viewRank.viewRank))
			if c.needsYou != NeedsYouYes() {
				raw = max(0.0, raw-freshStopDrop)
			}
			needsYou = append(needsYou, rankedItem{
				at:       c.at,
				tie:      c.tie,
				score:    newScore(raw),
				rank:     c.viewRank,
				recency:  recency,
				reason:   ReasonNeedsYou(),
				pin:      c.pin,
				needsYou: c.needsYou,
			})
			continue
		}

		// Effective open time: prefer real last_opened_at; cold-start read-only fallback to seen_at.
		effOpened, coldFallback := effectiveOpenedAt(c)
		openedRecent := withinWindow(effOpened, sevenDays, at)
		userMsgRecent := withinWindow(c.lastUserMsgAt, sevenDays, at)
		// The owner's own session they messaged (a start's first message included) in the last few days.
		ownRecent := c.delegation == DelegationOwn() && withinWindow(c.lastUserMsgAt, ownRecentWindow, at)

		// Tier 2: Focused candidate eligibility and hybrid scoring.
		if focusedEligible(c, openedRecent, userMsgRecent) {
			raw, reason := scoreFocused(c, effOpened, coldFallback, oneDay, at)
			quietNow := isCurrentlyQuiet(c)
			// Quiet items scoring below the focus floor (unless session-pinned or the owner's recent own) fall through to Tier 3.
			if ownRecent || !(raw < focusedQuietFloor && quietNow && c.pin != PinSession()) {
				recency := maxInstant(effOpened, c.updatedAt)
				focused = append(focused, rankedItem{
					at:         c.at,
					tie:        c.tie,
					score:      newScore(raw),
					recency:    recency,
					reason:     reason,
					pin:        c.pin,
					delegation: c.delegation,
				})
				continue
			}
		}

		// Tier 3: Recently viewed quiet fallback (pure LRU within 7 days).
		// Real last_opened_at proves manual opening even if muted; cold-start seen_at applies only to unmuted sessions.
		if withinWindow(c.lastOpenedAt, sevenDays, at) || (!c.lastOpenedAt.Known() && c.muting == MutingHeard() && withinWindow(c.seenAt, sevenDays, at)) {
			openHours := elapsedHours(effOpened, at)
			raw := openRecencyMax * decayHalfLife(openHours, openHalfLifeHours)
			if coldFallback {
				raw *= coldSeenFactor
			}
			recentQuiet = append(recentQuiet, rankedItem{
				at:      c.at,
				tie:     c.tie,
				score:   newScore(raw),
				recency: effOpened,
				reason:  ReasonRecentOpen(),
				pin:     c.pin,
			})
		}
	}

	// Sort Tier 1: waits on the owner first, fresh stops after -> view rank asc ->
	// max(last_user_msg_at, last_opened_at, updated_at) desc -> lexical tie key asc.
	slices.SortFunc(needsYou, func(a, b rankedItem) int {
		return cmp.Or(
			cmp.Compare(stopRank(a), stopRank(b)),
			cmp.Compare(a.rank.viewRank, b.rank.viewRank),
			compareInstantsDesc(a.recency, b.recency),
			compareTieKeys(a.tie, b.tie),
		)
	})

	// Sort Tier 2: the owner's own (and pinned) first -> quantized 0.5-point score bucket desc ->
	// max(last_opened_at, updated_at) desc -> lexical tie key asc. The cap cuts supervised and external work first.
	slices.SortFunc(focused, func(a, b rankedItem) int {
		return cmp.Or(
			cmp.Compare(focusedPriority(a), focusedPriority(b)),
			cmp.Compare(b.score.halfPointBucket(), a.score.halfPointBucket()),
			compareInstantsDesc(a.recency, b.recency),
			compareTieKeys(a.tie, b.tie),
		)
	})
	if len(focused) > maxFocusedItems {
		focused = focused[:maxFocusedItems]
	}

	// Sort Tier 3: pure effective last_opened_at desc -> lexical tie key asc.
	slices.SortFunc(recentQuiet, func(a, b rankedItem) int {
		return cmp.Or(
			compareInstantsDesc(a.recency, b.recency),
			compareTieKeys(a.tie, b.tie),
		)
	})
	if len(recentQuiet) > maxRecentQuietItems {
		recentQuiet = recentQuiet[:maxRecentQuietItems]
	}

	var groups []rankedGroup
	if len(needsYou) > 0 {
		groups = append(groups, rankedGroup{tier: TierNeedsYou(), folded: FoldOpen(), items: needsYou})
	}
	if len(focused) > 0 {
		groups = append(groups, rankedGroup{tier: TierFocused(), folded: FoldOpen(), items: focused})
	}
	if len(recentQuiet) > 0 {
		recentFold := FoldClosed()
		if len(needsYou) == 0 && len(focused) == 0 {
			recentFold = FoldOpen()
		}
		groups = append(groups, rankedGroup{tier: TierRecentQuiet(), folded: recentFold, items: recentQuiet})
	}
	return Projection{projection: groups}
}

// freshStop: the owner's own unmuted session stopped on an error or a restart (Activity error), last active within
// window of at (a restart does not move updatedAt, so an idle session it cut off counts from its last activity), and
// not opened since.
func freshStop(c Candidate, window instant.Span, at instant.Instant) bool {
	openedSince := c.lastOpenedAt.Known() && c.updatedAt.Before(c.lastOpenedAt)
	return c.activity == ActivityError() && c.muting == MutingHeard() && c.delegation == DelegationOwn() &&
		withinWindow(c.updatedAt, window, at) && !openedSince
}

// stopRank orders Needs you: 0 for a row that waits on the owner, 1 for a fresh stop that only stopped.
func stopRank(it rankedItem) int {
	if it.needsYou == NeedsYouYes() {
		return 0
	}
	return 1
}

// focusedPriority puts the owner's own and pinned sessions ahead of supervised or externally started sessions.
func focusedPriority(it rankedItem) int {
	if it.delegation == DelegationOwn() || isPinned(it.pin) {
		return 0
	}
	return 1
}

func eligible(c Candidate) bool {
	return c.role == RoleAgent() &&
		c.archive == ArchiveActive() &&
		c.lineage == LineageRoot() &&
		c.visibility == VisibilityShown()
}

func effectiveOpenedAt(c Candidate) (instant.Instant, bool) {
	if c.lastOpenedAt.Known() {
		return c.lastOpenedAt, false
	}
	if c.seenAt.Known() {
		return c.seenAt, true
	}
	var unknown instant.Instant
	return unknown, false
}

func isPinned(p Pin) bool {
	return p == PinSession() || p == PinSpace()
}

func isCurrentlyQuiet(c Candidate) bool {
	if isPinned(c.pin) {
		return false
	}
	switch c.activity {
	case ActivityWorking(), ActivityBackgroundWaiting(), ActivityUnread(), ActivityJustFinished():
		return false
	}
	return true
}

func focusedEligible(c Candidate, openedRecent, userMsgRecent bool) bool {
	if c.muting == MutingMuted() && !isPinned(c.pin) {
		return false
	}
	if isPinned(c.pin) {
		return true
	}
	switch c.activity {
	case ActivityWorking(), ActivityBackgroundWaiting(), ActivityUnread(), ActivityJustFinished():
		return true
	}
	return openedRecent || userMsgRecent || c.todo != TodoNone() || c.direction == DirectionMember()
}

func scoreFocused(c Candidate, effOpened instant.Instant, coldFallback bool, oneDay instant.Span, at instant.Instant) (float64, Reason) {
	// 1. Pin bonus (0..40).
	var pinScore float64
	switch c.pin {
	case PinSession():
		pinScore = pinSessionBonus
	case PinSpace():
		pinScore = pinSpaceBonus
	}

	// 2. User LRU engagement (0..58).
	var openScore float64
	if effOpened.Known() {
		openScore = openRecencyMax * decayHalfLife(elapsedHours(effOpened, at), openHalfLifeHours)
		if coldFallback {
			openScore *= coldSeenFactor
		}
	}
	var msgScore float64
	if c.lastUserMsgAt.Known() {
		msgScore = userMsgRecencyMax * decayHalfLife(elapsedHours(c.lastUserMsgAt, at), userMsgHalfLifeHours)
	}
	var emaScore float64
	if c.openEMA.openEMA > 0 {
		decayedEMA := c.openEMA.openEMA
		if c.lastOpenedAt.Known() {
			decayedEMA *= decayHalfLife(elapsedHours(c.lastOpenedAt, at), openEMAHalfLifeHours)
		}
		emaScore = min(openEMAMax, 2.0*math.Log2(1.0+decayedEMA))
	}

	// 3. Current operational state & unread (0..24).
	var unreadScore, justFinishedScore, workingScore float64
	switch c.activity {
	case ActivityUnread():
		if c.woke != WokeYes() {
			unreadScore = stateUnreadScore
		}
	case ActivityJustFinished():
		justFinishedScore = stateJustFinished
	case ActivityWorking():
		workingScore = stateWorkingScore
	case ActivityBackgroundWaiting():
		workingScore = stateBgWaitingScore
	}

	// 4. New progress strictly after the user last opened/viewed the session (0..15).
	var progressScore float64
	if effOpened.Known() && c.updatedAt.Known() && effOpened.Before(c.updatedAt) {
		progressScore = progressMax * decayHalfLife(elapsedHours(c.updatedAt, at), progressHalfLifeHrs)
	}

	// 5. To-do & direction context (0..19).
	var todoScore float64
	switch c.todo {
	case TodoOpen():
		todoScore = todoBaseBonus
	case TodoUrgent():
		todoScore = todoBaseBonus + todoUrgentExtraBonus
	}
	var dirScore float64
	if c.direction == DirectionMember() {
		dirScore = directionBonus
	}

	// 6. Noise penalties (0..45).
	var noise float64
	if c.quiet == QuietYes() && !c.lastOpenedAt.Known() {
		noise += noiseQuietPenalty
	}
	if c.woke == WokeYes() && !c.lastOpenedAt.Known() {
		noise += noiseWokePenalty
	}
	// A stopped session (not running, or stopped on an error or a restart) the owner has not opened for a day.
	if (c.activity == ActivityOffline() || c.activity == ActivityError()) && !withinWindow(c.lastOpenedAt, oneDay, at) {
		noise += noiseStopped24hPenalty
	}
	if noise > noiseMaxPenalty {
		noise = noiseMaxPenalty
	}

	total := pinScore + openScore + msgScore + emaScore + unreadScore + justFinishedScore + workingScore + progressScore + todoScore + dirScore - noise
	reason := pickReason(pinScore, unreadScore, justFinishedScore, progressScore, msgScore, openScore, workingScore, dirScore, todoScore)
	return total, reason
}

// pickReason chooses the positive signal with the highest score contribution, breaking ties by priority:
// pinned > unread > just_finished > new_progress > recent_msg > recent_open > working > direction > todo.
func pickReason(pin, unread, justFinished, progress, msg, open, working, dir, todo float64) Reason {
	type choice struct {
		reason Reason
		value  float64
	}
	ordered := []choice{
		{ReasonPinned(), pin},
		{ReasonUnread(), unread},
		{ReasonJustFinished(), justFinished},
		{ReasonNewProgress(), progress},
		{ReasonRecentMsg(), msg},
		{ReasonRecentOpen(), open},
		{ReasonWorking(), working},
		{ReasonDirection(), dir},
		{ReasonTodo(), todo},
	}
	best := ReasonRecentOpen()
	bestVal := 0.0
	for _, ch := range ordered {
		if ch.value > bestVal {
			bestVal = ch.value
			best = ch.reason
		}
	}
	return best
}

func decayHalfLife(hours, halfLife float64) float64 {
	if hours <= 0 {
		return 1.0
	}
	return math.Pow(2.0, -hours/halfLife)
}

func withinWindow(t instant.Instant, window instant.Span, at instant.Instant) bool {
	if !t.Known() {
		return false
	}
	if !t.Before(at) {
		return true
	}
	return !t.After(window).Before(at)
}

// elapsedHours computes (at - since) in hours to 1-second resolution using only instant.Instant and instant.Span,
// capped at maxElapsedSecs (365 days).
func elapsedHours(since, at instant.Instant) float64 {
	if !since.Known() || !since.Before(at) {
		return 0
	}
	if since.After(instant.ParseSeconds(maxElapsedSecs)).Before(at) {
		return float64(maxElapsedSecs) / 3600.0
	}
	lo, hi := 0, maxElapsedSecs
	for lo < hi {
		mid := lo + (hi-lo+1)/2
		if !at.Before(since.After(instant.ParseSeconds(mid))) {
			lo = mid
		} else {
			hi = mid - 1
		}
	}
	return float64(lo) / 3600.0
}

func maxInstant(a, b instant.Instant) instant.Instant {
	if !a.Known() {
		return b
	}
	if !b.Known() {
		return a
	}
	if a.Before(b) {
		return b
	}
	return a
}

func compareInstantsDesc(a, b instant.Instant) int {
	switch {
	case a.Equal(b):
		return 0
	case !a.Known():
		return 1
	case !b.Known():
		return -1
	case a.Before(b):
		return 1
	default:
		return -1
	}
}

func compareTieKeys(a, b TieKey) int {
	switch {
	case a == b:
		return 0
	case a.Before(b):
		return -1
	default:
		return 1
	}
}
