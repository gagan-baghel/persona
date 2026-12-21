package codexq

import (
	"context"
	"time"

	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

// ExistingCard describes a live Codex pending entry already tracked in the manager map. The zero ExistingCard is no
// card; build one with NewExistingCard.
type ExistingCard struct {
	id                  string
	ix                  proto.Interaction
	codex               bool
	intent              *db.CodexQuestionIntent
	delivery            proto.AnswerDelivery
	nativeSourceUnknown bool
	nativeTerminalOnly  bool
}

// NewExistingCard is the entry id of the manager map: its card ix, whether it is a Codex card, its saved answer
// intent, its answer delivery, and whether its native question's source is unknown or terminal-only.
func NewExistingCard(id string, ix proto.Interaction, codex bool, intent *db.CodexQuestionIntent,
	delivery proto.AnswerDelivery, nativeSourceUnknown, nativeTerminalOnly bool) ExistingCard {
	return ExistingCard{id: id, ix: ix, codex: codex, intent: intent, delivery: delivery,
		nativeSourceUnknown: nativeSourceUnknown, nativeTerminalOnly: nativeTerminalOnly}
}

// reconcileChange records a native question whose source-unavailable or terminal-only flag changed.
type reconcileChange struct {
	id            string
	sourceUnknown bool
	terminalOnly  bool
	setTerminal   bool
}

// completion is a native question whose rollout facts settled it.
type completion struct {
	id      string
	outcome Outcome
}

// ReconcileOutcome carries the pure per-machine reconciliation diff between live cards and listed cards. The zero
// ReconcileOutcome changes nothing; ReconcileExisting makes the others.
type ReconcileOutcome struct {
	completed []completion
	changed   []reconcileChange
	recheck   []string
	gone      []string
	replaced  map[string]bool
	skip      map[string]bool
}

// EachCompleted calls f, in order, for each native question its rollout facts settled.
func (o ReconcileOutcome) EachCompleted(f func(id string, out Outcome)) {
	for _, c := range o.completed {
		f(c.id, c.outcome)
	}
}

// EachChanged calls f, in order, for each native question whose source-unavailable or terminal-only flag changed;
// terminalOnly applies only when setTerminal is set.
func (o ReconcileOutcome) EachChanged(f func(id string, sourceUnknown, terminalOnly, setTerminal bool)) {
	for _, c := range o.changed {
		f(c.id, c.sourceUnknown, c.terminalOnly, c.setTerminal)
	}
}

// EachSkipChange reports cards whose skip action changed for the same occurrence.
func (o ReconcileOutcome) EachSkipChange(f func(id string, canSkip bool)) {
	for id, canSkip := range o.skip {
		f(id, canSkip)
	}
}

// EachRecheck calls f for each queued answer whose delivery should ask the node again.
func (o ReconcileOutcome) EachRecheck(f func(id string)) {
	for _, id := range o.recheck {
		f(id)
	}
}

// Gone lists the cards that ended: no longer listed, or replaced by another occurrence.
func (o ReconcileOutcome) Gone() []string { return o.gone }

// GoneReason returns the durable end attribution for the dropped or replaced Codex card id.
func (o ReconcileOutcome) GoneReason(id string) string {
	if o.replaced[id] {
		return db.EndedByCleared
	}
	return db.EndedByWithdrawn
}

// ReconcileExisting compares existing Codex cards for machine against the node's newly listed map,
// removing already-tracked occurrences from listed and reporting which entries need settlement, display updates,
// delivery rechecks, or removal.
func ReconcileExisting(
	machine string,
	nativeEvidence bool,
	facts []proto.CodexQuestionFact,
	existing []ExistingCard,
	listed map[string]proto.Interaction,
	sameOccurrence func(a, b proto.Interaction) bool,
) ReconcileOutcome {
	out := ReconcileOutcome{replaced: map[string]bool{}, skip: map[string]bool{}}
	for _, pd := range existing {
		if !pd.codex || pd.ix.MachineID != machine {
			continue
		}
		next, present := listed[pd.id]
		same := present && sameOccurrence(pd.ix, next)
		native := pd.ix.IsNativeCodexQuestion()
		if native && same && pd.ix.CanCancel != next.CanCancel {
			out.skip[pd.id] = next.CanCancel
		}
		if nativeEvidence && native {
			if res, complete := EvaluateResult(pd.ix, pd.intent, facts); complete {
				out.completed = append(out.completed, completion{id: pd.id, outcome: res})
				if same {
					delete(listed, pd.id)
				}
				continue
			}
			if !present || same {
				unknown := !present || next.QuestionSourceUnavailable
				if pd.nativeSourceUnknown != unknown || same && !unknown && pd.nativeTerminalOnly != next.TerminalOnly {
					out.changed = append(out.changed, reconcileChange{
						id:            pd.id,
						sourceUnknown: unknown,
						terminalOnly:  next.TerminalOnly,
						setTerminal:   same && !unknown,
					})
					if pd.delivery.IsQueued() {
						out.recheck = append(out.recheck, pd.id)
					}
				}
				if same {
					delete(listed, pd.id)
				}
				continue
			}
		}
		if same {
			delete(listed, pd.id)
			continue
		}
		if present {
			out.replaced[pd.id] = true
		} else if pd.delivery.IsQueued() {
			out.recheck = append(out.recheck, pd.id)
			continue
		}
		out.gone = append(out.gone, pd.id)
	}
	return out
}

// TrackAnnounced initializes and prunes history, records the diff's gone cards, and reports which added cards stay quiet.
func TrackAnnounced(
	now time.Time,
	ttl, askedAgain time.Duration,
	announced, ended, answered map[string]time.Time,
	diff ReconcileOutcome,
	added []proto.Interaction,
	recs map[string]*db.InteractionRecord,
	sameOccurrence func(a, b proto.Interaction) bool,
) (map[string]bool, map[string]time.Time, map[string]time.Time) {
	if announced == nil {
		announced = map[string]time.Time{}
	}
	if ended == nil {
		ended = map[string]time.Time{}
	}
	quiet := map[string]bool{}
	PruneHistory(now, ttl, announced, ended, answered)
	for _, id := range diff.gone {
		ended[id] = now
	}
	for _, ix := range added {
		_, wasAnnounced := announced[ix.ID]
		endedAt, wasEnded := ended[ix.ID]
		delete(ended, ix.ID)
		if rec := recs[ix.ID]; rec != nil && sameOccurrence(rec.Interaction, ix) {
			quiet[ix.ID] = true
		}
		if wasAnnounced && !diff.replaced[ix.ID] && !(wasEnded && now.Sub(endedAt) >= askedAgain) {
			quiet[ix.ID] = true
		}
		announced[ix.ID] = now
	}
	return quiet, announced, ended
}

// PublishHooks delivers side effects for added interactions after unlocking the manager map.
type PublishHooks interface {
	// Record persists the card.
	Record(proto.Interaction)
	// TellApps makes a card that cannot be answered from the apps the user's there, without announcing it.
	TellApps(proto.Interaction)
	// Show puts a quiet card on the apps without a push.
	Show(proto.Interaction)
	// AskBack has the channels ask a quiet card again, as after its node reconnected.
	AskBack(proto.Interaction)
	// Announce puts a new card on the apps, pushes it and gives it to the channels.
	Announce(proto.Interaction)
}

// PublishAdded persists and publishes newly added Codex interactions according to quiet/status flags.
func PublishAdded(added []proto.Interaction, quiet map[string]bool, h PublishHooks) {
	for _, ix := range added {
		h.Record(ix)
		if ix.TerminalOnly || ix.QuestionSourceUnavailable || ix.AnswerState.IsUnconfirmed() {
			h.TellApps(ix)
		} else if quiet[ix.ID] {
			h.Show(ix)
			h.AskBack(ix)
		} else {
			h.Announce(ix)
		}
	}
}

// IntentStore saves or clears a native question's intent (db.DB).
type IntentStore interface {
	SaveCodexQuestionIntent(context.Context, proto.Interaction, *db.CodexQuestionIntent) error
}

// PersistIntent saves intent via store using timeout.
func PersistIntent(ctx context.Context, timeout time.Duration, store IntentStore, ix proto.Interaction, intent *db.CodexQuestionIntent) error {
	c, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	return store.SaveCodexQuestionIntent(c, ix, intent)
}

// RecordStore is the store's one interaction with its outcome (db.DB).
type RecordStore interface {
	InteractionRecord(ctx context.Context, id string) (*db.InteractionRecord, error)
}

// RecordLoader loads durable interaction records from store, each within timeout of the context runCtx returns at
// the call; it is nil when store keeps no records.
func RecordLoader(store any, runCtx func() context.Context, timeout time.Duration) func(string) (*db.InteractionRecord, error) {
	recorder, durable := store.(RecordStore)
	if !durable {
		return nil
	}
	return func(id string) (*db.InteractionRecord, error) {
		ctx, cancel := context.WithTimeout(runCtx(), timeout)
		defer cancel()
		return recorder.InteractionRecord(ctx, id)
	}
}

// BuildListed normalizes node-reported cards into a keyed map before taking the fleet lock.
func BuildListed(
	machine string,
	payload proto.CodexInteractions,
	store any,
	isReserved func(proto.Interaction) bool,
	onReserved func(proto.Interaction),
	enrich func(proto.Interaction, bool) proto.Interaction,
) map[string]proto.Interaction {
	listed := map[string]proto.Interaction{}
	_, canStoreSkip := store.(SkipHistory)
	for _, ix := range payload.Interactions {
		ix = allowSkip(StripNodeOwnedFields(ix), payload, canStoreSkip)
		input := proto.IsCommandInputCard(ix)
		if isReserved(ix) && !input {
			onReserved(ix)
			continue
		}
		ix.MachineID, ix.NodeQuestionID = machine, ""
		listed[ix.ID] = enrich(ix, input)
	}
	return listed
}

// RecordMapEnd initializes nil maps and stores the ended occurrence timestamp.
func RecordMapEnd(answered, ended map[string]time.Time, ix proto.Interaction, at time.Time) (map[string]time.Time, map[string]time.Time) {
	if answered == nil {
		answered = make(map[string]time.Time)
	}
	if ended == nil {
		ended = make(map[string]time.Time)
	}
	answered[ix.ID], ended[ix.ID] = ix.CreatedAt, at
	return answered, ended
}

// RestoreIntent extracts a pending occurrence's saved intent or returns skip=true when a native occurrence already settled.
func RestoreIntent(rec *db.InteractionRecord, ix proto.Interaction, sameOccurrence func(a, b proto.Interaction) bool) (intent *db.CodexQuestionIntent, skip bool) {
	if rec == nil || !sameOccurrence(rec.Interaction, ix) {
		return nil, false
	}
	if rec.Status != "pending" && rec.Interaction.IsNativeCodexQuestion() {
		return nil, true
	}
	return rec.CodexIntent, false
}

// ShouldSkipListed reports whether ix is already tracked, already answered, or shadowed by an in-flight native intent.
func ShouldSkipListed(ix proto.Interaction, alreadyLive bool, answeredAt time.Time, hasOwned func() bool) bool {
	return alreadyLive || !ix.CreatedAt.IsZero() && answeredAt.Equal(ix.CreatedAt) || ix.IsNativeCodexQuestion() && hasOwned()
}

// FinishState returns a finished answer's end status and the redacted resolution it keeps: "failed" and none when
// failure is set.
func FinishState(failure string, statusFn func() string, redactFn func() proto.Resolution) (status string, kept *proto.Resolution) {
	if failure != "" {
		return "failed", nil
	}
	told := redactFn()
	return statusFn(), &told
}
