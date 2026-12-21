package undelivered

import (
	"context"
	"errors"
	"maps"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/agentdelivery"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/requestrole"
	"github.com/nwverse/persona/server/internal/assistant/supervisequeue"
	todoruntime "github.com/nwverse/persona/server/internal/assistant/todo/runtime"
	"github.com/nwverse/persona/server/internal/assistant/undeliveredbg"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// The owner's messages that could not go in (#10194, docs/assistant/assistant.md "Messages that could not go in").
//
// The owner writes to one of the assistant's conversations while its process cannot start (a cold start killed on a
// loaded computer, the computer away). Nothing was typed, so the hub used to answer the app with the failure and
// forget the message; a replay of the app's operation then read as accepted and the bubble went. Now the hub hands
// such a message here (assistant.keep_undelivered) and answers the app that it is kept. The manager:
//   - keeps it in its Postgres (the setting undeliveredKey) with the app's own words and pictures, oldest first;
//   - shows it on the conversation's row (proto.Session.Undelivered), so every client draws it as the owner's
//     message marked not delivered, not only the one that sent it;
//   - sends it again by itself (undeliveredPass): with backoff, at once when the conversation is seen running again,
//     in order, under the message's own client_msg_id. Each try's start (TriedAt) is saved before the try, and a try
//     whose mark could not be saved is not made, so a manager stopped during a try finds the mark when it starts again;
//   - never sends by itself again a try whose outcome is in doubt (no answer in time, the link dropped, the manager
//     stopped during it, the hub's own first try unknown): the node's memory of ids (sendsafe.go sentLog) is gone after
//     it restarts, and the transcript can be late or unreadable, so neither can say for sure it did not go in. Such a
//     message is only looked for in the conversation's latest turns (undeliveredLook) for undeliveredLookFor: found,
//     it went in; not found by then (the transcript unreadable, only pictures and no id to know them by, or not there),
//     the row says failed, that it may have gone in, and the owner looks and picks Retry or Delete (#10669);
//   - gives up after GiveUp: the row then says failed and the owner picks Retry or Delete. The owner's Retry
//     sends it even after a try in doubt, looking for that try first on every attempt (one that cannot reach the
//     computer keeps the Retry and the look for later); a try of its own in doubt is again only looked for, still from
//     the first try's time.
// A newer owner message to a conversation with kept ones is kept behind them (CodeUndeliveredAhead), never sent first.

// undeliveredKey is the setting the kept messages live in.
const undeliveredKey = "assistant.undelivered"

// GiveUp is how long a kept message is tried before it waits for the owner (Retry / Delete).
const GiveUp = 24 * time.Hour

// undeliveredBackoff is the wait before each try after a failed one; the last repeats.
var undeliveredBackoff = []time.Duration{15 * time.Second, 30 * time.Second, time.Minute, 2 * time.Minute, 5 * time.Minute}

// undeliveredLookFor is how long a try whose outcome is in doubt is looked for before the owner is asked. The looks
// follow the first backoff steps (15 s, 30 s, 1 min, then the end: at 15 s, 45 s, 1 min 45 s and 3 min), which covers
// a transcript line a busy computer writes late or a read that fails once; the owner hears within minutes instead of
// the message waiting for a day.
var undeliveredLookFor = 3 * time.Minute

// undeliveredWait is the wait after the n-th failed try (or look), n ≥ 1; the last step repeats.
func undeliveredWait(n int) time.Duration {
	return undeliveredBackoff[min(max(n-1, 0), len(undeliveredBackoff)-1)]
}

// undeliveredTick is how often the kept messages are looked at without anything else waking the loop.
var undeliveredTick = 15 * time.Second

// undeliveredCompactionFallback is the low-frequency fallback retry wait while a conversation is compacting,
// avoiding noisy 15s polling when sessions.changed will wake delivery immediately once compaction settles.
var undeliveredCompactionFallback = time.Minute

// undeliveredMaxBytes bounds one kept message (its words and pictures as the app sent them): a bigger one is not kept
// and the app gets the failure as before.
const undeliveredMaxBytes = 16 << 20

// KeptMessage is one owner message kept for its conversation.
type KeptMessage struct {
	ID             string           `json:"id"` // its client_msg_id
	Machine        string           `json:"machine"`
	Session        string           `json:"session"`
	Params         map[string]any   `json:"params"` // the app's message as it came (text, images, launcher, model)
	Human          bool             `json:"human,omitempty"`
	CredentialID   string           `json:"credential_id,omitempty"`
	OriginDeviceID wireids.DeviceID `json:"origin_device_id,omitempty"`
	Lang           string           `json:"lang,omitempty"`
	At             time.Time        `json:"at"`
	// State is proto.UndeliveredWaiting or proto.UndeliveredFailed.
	State    string    `json:"state"`
	Attempts int       `json:"attempts,omitempty"`
	NextAt   time.Time `json:"next_at"`
	// TriedAt: when the first try that may have gone in began (its outcome in doubt, or the manager stopped during it);
	// zero when every try so far surely typed nothing. Saved before each try, and kept, never moved later, until the
	// message goes in or the owner deletes it: every later look, the owner's Retry's included, looks from then. While
	// it is set the message is only looked for, never sent again by itself (inDoubt), unless the owner's Retry says so
	// (OwnerRetry).
	TriedAt time.Time `json:"tried_at,omitempty"`
	// LookUntil: when the look for a try in doubt ends (zero: it begins at the next look, as for a try the manager
	// stopped during); Looks: the looks made so far, for the wait before the next.
	LookUntil time.Time `json:"look_until,omitempty"`
	Looks     int       `json:"looks,omitempty"`
	// OwnerRetry: the owner pressed Retry; tries are made even after one in doubt, each looking for it first, until one
	// goes in or ends in doubt itself (tries that typed nothing keep it).
	OwnerRetry bool `json:"owner_retry,omitempty"`
	// WaitIdle: the latest try was refused because the conversation was at work while its task-follow-up role changed
	// (assistantwire.CodeConversationBusy). A session list that shows it still working does not wake it; one that shows
	// it settled does, so it goes in right after the work ends, on the new role.
	WaitIdle bool `json:"wait_idle,omitempty"`
	// WaitBackground: the latest try was refused only because the conversation's process still has running background
	// tasks or monitors after its turn ended. A session list that still shows background tasks running does not wake
	// it; one whose background tasks end wakes it immediately.
	WaitBackground bool `json:"wait_background,omitempty"`
	// WaitCompaction: the latest try was refused because the conversation was compacting its context
	// (assistantwire.CodeConversationCompacting). A session list that shows it still compacting does not wake it;
	// one that shows compaction ended (done, failed, or cleared) wakes it at once.
	WaitCompaction bool `json:"wait_compaction,omitempty"`
	// WaitAvailable: the latest try was refused before anything ran because the model cannot run on the account now
	// (unavailableRefusal: an unknown model, a sign-in or account verification needed, a usage limit). Every such try
	// flips the conversation's row to working and back, which is not news that the model or the account changed, so a
	// session list never wakes it: the backoff does, or the owner's Retry, or a move to another computer (#33276).
	WaitAvailable bool `json:"wait_available,omitempty"`
	// WaitBehind: never tried yet because earlier messages were already queued ahead of it (CodeUndeliveredAhead).
	WaitBehind           bool                           `json:"wait_behind,omitempty"`
	Blocker              proto.UndeliveredBlocker       `json:"blocker,omitempty"`
	BackgroundTasks      []proto.BlockingBackgroundTask `json:"background_tasks,omitempty"`
	BackgroundTasksCount int                            `json:"background_tasks_count,omitempty"`
	// StoppedTasks holds the descriptions of background tasks explicitly stopped by the owner for this message,
	// forwarded to the node on delivery so the agent is informed what was stopped.
	StoppedTasks []string `json:"stopped_tasks,omitempty"`
	Error        string   `json:"error,omitempty"`
	SignedOut    bool     `json:"signed_out,omitempty"`
}

// inDoubt: the latest try may have gone in and nobody said to send it again, so it is only looked for (undeliveredLook).
func (k KeptMessage) inDoubt() bool {
	return !k.TriedAt.IsZero() && !k.OwnerRetry
}

func (k KeptMessage) text() string {
	t, _ := k.Params["text"].(string)
	return t
}

func (k KeptMessage) images() int {
	n, _ := k.Params["images"].([]any)
	return len(n)
}

func (k *KeptMessage) failSignedOut() {
	k.State, k.SignedOut = proto.UndeliveredFailed, true
	k.Error = i18n.T(i18n.Lang(k.Lang), "undelivered.signed_out")
}

type undeliveredBook struct {
	mu              *sync.Mutex // the Service's, which New is handed (host.go)
	loaded          bool
	st              map[string][]KeptMessage // by conversation, oldest first
	sending         map[string]bool          // conversations a pass is sending into
	revoked         map[string]bool          // credentials this manager was told were signed out
	revocationDirty bool                     // the failed rows still need to be saved
	// seen: the status each conversation with kept messages last had in its computer's session list, and whether it
	// was compacting (by machine and conversation). A list wakes the kept messages only when it shows a change, not
	// every time it comes (#17094); a compaction that settles while the status stays idle is a change (#18881).
	seen map[string]string
	wake chan struct{}
}

// LoadLocked reads the kept messages from the store the first time; false while they cannot be read. The book's lock
// is held.
func (c *Component) LoadLocked(ctx context.Context) bool {
	b := &c.undelivered
	if b.loaded {
		return true
	}
	st := map[string][]KeptMessage{}
	if store := c.host.Store(); store != nil {
		if _, err := store.Setting(ctx, undeliveredKey, &st); err != nil {
			c.host.Logf("load undelivered messages: %v", err)
			return false
		}
	}
	if st == nil {
		st = map[string][]KeptMessage{}
	}
	b.st, b.loaded, b.sending = st, true, map[string]bool{}
	return true
}

func (c *Component) saveUndeliveredLocked() error {
	store := c.host.Store()
	if store == nil {
		return nil
	}
	for id, q := range c.undelivered.st {
		if len(q) == 0 {
			delete(c.undelivered.st, id)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	return store.PutSetting(ctx, undeliveredKey, c.undelivered.st)
}

// KeepUndelivered is assistant.keep_undelivered: the hub could not deliver the owner's message p (nothing was typed),
// or SendParams kept it behind older ones. It is kept and sent again later; the same message kept twice (the app
// retried the same id) is kept once.
func (c *Component) KeepUndelivered(ctx context.Context, p assistantwire.KeepUndeliveredParams) (proto.UndeliveredMessage, error) {
	id, _ := p.Params["client_msg_id"].(string)
	if id == "" || p.SessionID == "" || p.MachineID == "" {
		return proto.UndeliveredMessage{}, &rpc.Error{Code: assistantwire.CodeBadRequest, Message: "client_msg_id, machine_id and session_id are required"}
	}
	if err := c.host.ConversationAvailable(ctx, p.MachineID, p.SessionID); err != nil {
		return proto.UndeliveredMessage{}, err
	}
	params, err := undeliveredbg.FilterParams(p.Params, undeliveredMaxBytes, assistantwire.CodeBadRequest)
	if err != nil {
		return proto.UndeliveredMessage{}, err
	}
	lang := c.host.AppLang(ctx, p.Lang)
	now := time.Now().UTC()
	b := &c.undelivered
	// read before the lock: a busy refusal during a switch says so on its bubble
	switching := p.Code == assistantwire.CodeConversationBusy && c.host.LogicalSwitchUnderWay(ctx, p.MachineID, p.SessionID)
	b.mu.Lock()
	if !c.LoadLocked(ctx) {
		b.mu.Unlock()
		return proto.UndeliveredMessage{}, errors.New("the undelivered messages could not be read")
	}
	for _, k := range b.st[p.SessionID] {
		if k.ID == id {
			b.mu.Unlock()
			return k.Shown(), nil
		}
	}
	waitCompaction := p.Code == assistantwire.CodeConversationCompacting
	waitBackground := p.Code == assistantwire.CodeConversationBusy && p.Blocker == proto.UndeliveredBlockerBackgroundTasks
	nextAt := now.Add(undeliveredBackoff[0])
	if waitCompaction {
		nextAt = now.Add(undeliveredCompactionFallback)
	}
	k := KeptMessage{ID: id, Machine: p.MachineID, Session: p.SessionID, Params: params, Human: p.Human, Lang: string(lang), CredentialID: p.CredentialID, OriginDeviceID: p.OriginDeviceID,
		At: now, State: proto.UndeliveredWaiting, Attempts: 1, NextAt: nextAt,
		Error: undeliveredbg.Reason(lang, p.Code), WaitIdle: p.Code == assistantwire.CodeConversationBusy, WaitBackground: waitBackground, WaitCompaction: waitCompaction}
	if waitBackground {
		k.Blocker, k.BackgroundTasks, k.BackgroundTasksCount = proto.UndeliveredBlockerBackgroundTasks, slices.Clone(p.BackgroundTasks), max(p.BackgroundTasksCount, len(p.BackgroundTasks))
		k.Error = undeliveredbg.BackgroundTasksReason(lang, k.BackgroundTasks, k.BackgroundTasksCount, now)
	}
	if switching {
		// refused because its conversation is moving to another launcher (logicalSwitchingRefusal): the bubble says so
		k.WaitBackground, k.Blocker, k.BackgroundTasks, k.BackgroundTasksCount = false, "", nil, 0
		k.Error = i18n.T(lang, "assistant-undelivered.switch_pending")
	}
	if p.Code == assistantwire.CodeUndeliveredAhead {
		// never tried: it goes right after the ones ahead of it, and says so
		k.Attempts, k.NextAt, k.WaitBehind, k.Error = 0, now, true, i18n.T(lang, "assistant-undelivered.behind")
	}
	if p.Code == assistantwire.CodeDeliveryUnknown {
		// The first attempt may have typed it: only looked for, never sent again by itself (undeliveredLook), even if
		// an older hub omitted the time.
		k.TriedAt, k.LookUntil = p.TriedAt, now.Add(undeliveredLookFor)
		if k.TriedAt.IsZero() {
			k.TriedAt = now
		}
	}
	if proto.IsAgySignInRefusal(p.Code) || ((p.Code == "" || p.Code == "internal") && undeliveredbg.IsAuthRequiredText(p.Error)) {
		// Actionable launcher sign-in failure before anything ran (#33481): retain the owner's message once as
		// failed (DeleteOnly=false) with zero automatic retries and a launcher-naming prompt to sign in and Retry.
		k.State, k.NextAt, k.TriedAt = proto.UndeliveredFailed, time.Time{}, time.Time{}
		k.WaitIdle, k.WaitBackground, k.WaitCompaction, k.WaitAvailable, k.WaitBehind = false, false, false, false, false
		k.Blocker, k.BackgroundTasks, k.BackgroundTasksCount = "", nil, 0
		k.Error = undeliveredbg.AuthRequiredReason(lang, proto.SignInLauncher(p.Launcher, paramString(params, "launcher")))
	}
	if b.revoked[k.CredentialID] {
		k.failSignedOut()
	}
	b.st[p.SessionID] = append(b.st[p.SessionID], k)
	err = c.saveUndeliveredLocked()
	b.mu.Unlock()
	if err != nil {
		c.undeliveredDrop(p.SessionID, id) // not kept for sure: the app is told it failed, as before
		return proto.UndeliveredMessage{}, err
	}
	c.host.Logf("undelivered: kept a message for %s (%d waiting)", textfmt.Short(p.SessionID), c.undeliveredCount(p.SessionID))
	// An exact decision choice waiting on this message waits on the kept one now (decision_supervisor_reply.go).
	c.host.MarkSupervisorSettleKept(assistantwire.SessionRef{MachineID: p.MachineID, SessionID: p.SessionID}, id, time.Time{})
	c.host.Publish(context.WithoutCancel(ctx))
	c.wakeUndelivered()
	return k.Shown(), nil
}

func (k KeptMessage) queued() bool {
	return k.State == proto.UndeliveredWaiting && !k.inDoubt() && (k.WaitIdle || k.WaitBackground || k.WaitCompaction || k.WaitBehind)
}

// Shown is k as a conversation's row shows it.
func (k KeptMessage) Shown() proto.UndeliveredMessage {
	errText := k.Error
	if k.State == proto.UndeliveredWaiting && k.Blocker == proto.UndeliveredBlockerBackgroundTasks {
		errText = undeliveredbg.BackgroundTasksReason(i18n.Lang(k.Lang), k.BackgroundTasks, k.BackgroundTasksCount, time.Now().UTC())
	}
	m := proto.UndeliveredMessage{ID: k.ID, Text: k.text(), Images: k.images(), At: k.At, State: k.State, Attempts: k.Attempts, Error: errText, DeleteOnly: k.SignedOut, Queued: k.queued(),
		Blocker: k.Blocker, BackgroundTasks: slices.Clone(k.BackgroundTasks), BackgroundTasksCount: k.BackgroundTasksCount}
	if k.State == proto.UndeliveredWaiting && !k.NextAt.IsZero() {
		next := k.NextAt
		m.NextAt = &next
	}
	return m
}

// CredentialRevoked is the hub's word that device credential id was signed out: the messages kept from it fail,
// Delete only. It records the sender even if a concurrent request has yet to keep its message.
func (c *Component) CredentialRevoked(ctx context.Context, id string) {
	b := &c.undelivered
	b.mu.Lock()
	b.recordRevocationLocked(id)
	changed := c.LoadLocked(ctx) && c.failRevokedKeptLocked()
	b.mu.Unlock()
	if changed {
		c.host.Publish(context.WithoutCancel(ctx))
	}
	c.wakeUndelivered()
}

func (b *undeliveredBook) recordRevocationLocked(id string) {
	if b.revoked == nil {
		b.revoked = make(map[string]bool)
	}
	b.revoked[id] = true
}

// failRevokedKeptLocked fails the known revoked rows and retries any failed save. The book's lock is held.
func (c *Component) failRevokedKeptLocked() bool {
	b := &c.undelivered
	if len(b.revoked) == 0 && !b.revocationDirty {
		return false
	}
	changed := false
	for _, q := range b.st {
		for i := range q {
			if b.revoked[q[i].CredentialID] && !q[i].SignedOut {
				q[i].failSignedOut()
				changed = true
			}
		}
	}
	if changed || b.revocationDirty {
		err := c.saveUndeliveredLocked()
		b.revocationDirty = err != nil
		if err != nil {
			c.host.Logf("save kept messages from signed-out devices: %v", err)
		}
	}
	return changed
}

// Views are the kept messages by conversation, for the rows (snapshot); false while they could not be read.
func (c *Component) Views(ctx context.Context) (map[string][]KeptMessage, bool) {
	b := &c.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.LoadLocked(ctx) {
		return nil, false
	}
	out := make(map[string][]KeptMessage, len(b.st))
	for id, q := range b.st {
		out[id] = slices.Clone(q)
	}
	return out, true
}

func (c *Component) undeliveredCount(id string) int {
	b := &c.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	return len(b.st[id])
}

// HasWaiting reports whether conversation id has any kept owner message waiting to be sent
// (or currently being sent), so background relays yield to owner messages first.
func (c *Component) HasWaiting(id string) bool {
	b := &c.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sending[id] {
		return true
	}
	for _, k := range b.st[id] {
		if k.State == proto.UndeliveredWaiting {
			return true
		}
	}
	return false
}

// HasKept reports whether message id is currently kept in undelivered for conversation sid (conservatively
// true if the undelivered book cannot be read, so a kept message's quiet-relay reservation is not discarded).
func (c *Component) HasKept(ctx context.Context, sid, id string) bool {
	if sid == "" || id == "" {
		return false
	}
	b := &c.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.LoadLocked(ctx) {
		return true
	}
	return c.KeptLocked(sid, id) != nil
}

// undeliveredAhead: the owner's message id to conversation sid would overtake kept ones (any not given up on).
func (c *Component) undeliveredAhead(ctx context.Context, sid, id string) bool {
	b := &c.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.LoadLocked(ctx) {
		return false
	}
	for _, k := range b.st[sid] {
		if k.ID != id && k.State == proto.UndeliveredWaiting {
			return true
		}
	}
	return false
}

// KeepsBehind: SendParams' message for p's conversation must wait behind kept ones (an owner's message with words or
// pictures and its own id; the node asking what its own message runs on carries neither).
func (c *Component) KeepsBehind(ctx context.Context, p assistantwire.SendParams) bool {
	id, _ := p.Params["client_msg_id"].(string)
	_, text := p.Params["text"]
	_, images := p.Params["images"]
	return id != "" && (text || images) && c.undeliveredAhead(ctx, p.SessionID, id)
}

func (c *Component) undeliveredDrop(sid, id string) bool {
	_, ok := c.undeliveredDropMachine(sid, id)
	return ok
}

func (c *Component) undeliveredDropMachine(sid, id string) (string, bool) {
	b := &c.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	if !c.LoadLocked(context.Background()) {
		return "", false
	}
	q := b.st[sid]
	i := slices.IndexFunc(q, func(k KeptMessage) bool { return k.ID == id })
	if i < 0 {
		return "", false
	}
	machine := q[i].Machine
	b.st[sid] = slices.Delete(slices.Clone(q), i, i+1)
	if err := c.saveUndeliveredLocked(); err != nil {
		c.host.Logf("save undelivered messages: %v", err)
	}
	return machine, true
}

func (c *Component) wakeUndelivered() {
	b := &c.undelivered
	b.mu.Lock()
	if b.wake == nil {
		b.wake = make(chan struct{}, 1)
	}
	ch := b.wake
	b.mu.Unlock()
	select {
	case ch <- struct{}{}:
	default:
	}
}

// Loop sends the kept messages again until ctx ends.
func (c *Component) Loop(ctx context.Context) {
	b := &c.undelivered
	b.mu.Lock()
	if b.wake == nil {
		b.wake = make(chan struct{}, 1)
	}
	wake := b.wake
	b.mu.Unlock()
	t := time.NewTicker(undeliveredTick)
	defer t.Stop()
	for {
		c.undeliveredPass(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-wake:
		}
	}
}

// Seen: a session list came in. A conversation with kept messages that runs again (its process is up, or
// it works) gets them now rather than at the next backoff step. Only a change wakes them: a computer sends its list
// every few seconds, and a conversation that is idle all along yet refuses every try (its runtime cannot read it any
// more) would otherwise be tried on each list instead of on the backoff steps (#17094).
func (c *Component) Seen(d assistantwire.DeviceSessions) {
	b := &c.undelivered
	b.mu.Lock()
	if !b.loaded || len(b.st) == 0 {
		clear(b.seen)
		b.mu.Unlock()
		return
	}
	if b.seen == nil {
		b.seen = map[string]string{}
	}
	for key := range b.seen {
		if _, sid, _ := strings.Cut(key, "\x00"); len(b.st[sid]) == 0 {
			delete(b.seen, key)
		}
	}
	now := time.Now().UTC()
	woke := false
	for _, row := range d.Sessions {
		q := b.st[row.SessionID]
		if len(q) == 0 {
			continue
		}
		key := d.MachineID + "\x00" + row.SessionID
		compacting := row.Compaction != nil && row.Compaction.State == proto.CompactionRunning
		bgRunning := todoruntime.BackgroundRunning(row)
		state := undeliveredbg.SeenState(row.Status, compacting, bgRunning)
		was, known := b.seen[key]
		b.seen[key] = state
		if known && was == state {
			continue // as on the list before: the backoff decides
		}
		if row.Status == proto.StatusOffline || row.Status == "" {
			continue
		}
		for i := range q {
			if q[i].WaitAvailable {
				continue // the list says nothing about the model or the account (#33276)
			}
			var didWake bool
			q[i].WaitCompaction, q[i].WaitBackground, q[i].NextAt, didWake = undeliveredbg.WakeWait(
				q[i].WaitIdle, q[i].WaitBackground, q[i].WaitCompaction, q[i].inDoubt(),
				q[i].State, q[i].Machine, row.Status, d.MachineID, compacting, bgRunning, q[i].NextAt, now)
			woke = woke || didWake
		}
	}
	b.mu.Unlock()
	if woke {
		c.wakeUndelivered()
	}
}

// WakeFor moves waiting kept messages for (machine, sid) forward to now
// so they drain immediately after a cross-machine failover rebind.
func (c *Component) WakeFor(machine, sid string) {
	b := &c.undelivered
	b.mu.Lock()
	if !c.LoadLocked(context.Background()) {
		b.mu.Unlock()
		return
	}
	q := b.st[sid]
	if len(q) == 0 {
		b.mu.Unlock()
		return
	}
	now := time.Now().UTC()
	woke := false
	for i := range q {
		if q[i].State == proto.UndeliveredWaiting && !q[i].inDoubt() && (machine == "" || q[i].Machine == machine) {
			q[i].NextAt = now
			q[i].WaitIdle = false
			q[i].WaitBackground = false
			q[i].WaitCompaction = false
			q[i].WaitAvailable = false // another computer, maybe another account
			woke = true
		}
	}
	b.mu.Unlock()
	if woke {
		c.wakeUndelivered()
	}
}

// undeliveredPass tries, for each conversation, its oldest kept message that is due, and the next ones after it while
// they go in. One pass per conversation at a time.
func (c *Component) undeliveredPass(ctx context.Context, now time.Time) {
	b := &c.undelivered
	b.mu.Lock()
	if !c.LoadLocked(ctx) {
		b.mu.Unlock()
		return
	}
	changed := c.failRevokedKeptLocked()
	var due []string
	for id, q := range b.st {
		if b.sending[id] {
			continue
		}
		for _, k := range q {
			if k.State != proto.UndeliveredWaiting {
				continue
			}
			if !k.NextAt.After(now) {
				due = append(due, id)
			}
			break // in order: the oldest waiting one decides
		}
	}
	for _, id := range due {
		b.sending[id] = true
	}
	b.mu.Unlock()
	if changed {
		c.host.Publish(context.WithoutCancel(ctx))
	}
	defer c.host.ReapSupervisorSettles(time.Now()) // choices waiting on kept messages that failed meanwhile
	var wg sync.WaitGroup
	for _, id := range due {
		wg.Add(1)
		go func() {
			defer wg.Done()
			machine := c.undeliveredSend(ctx, id)
			b.mu.Lock()
			delete(b.sending, id)
			b.mu.Unlock()
			if machine != "" && !c.HasWaiting(id) {
				c.host.DrainQueued(machine, id)
			}
		}()
	}
	wg.Wait()
}

// undeliveredSend sends conversation id's waiting messages in order until one does not go in. One whose latest try
// is in doubt is only looked for (undeliveredLook).
func (c *Component) undeliveredSend(ctx context.Context, id string) string {
	changed := false
	machine := ""
	defer func() {
		if changed {
			c.host.Publish(context.WithoutCancel(ctx))
		}
	}()
	b := &c.undelivered
	for ctx.Err() == nil {
		b.mu.Lock()
		var k KeptMessage
		found := false
		for _, m := range b.st[id] {
			if m.State == proto.UndeliveredWaiting {
				k, found = m, true
				break
			}
		}
		if !found { // the pass found it due; after one goes in, the next follows at once
			b.mu.Unlock()
			return machine
		}
		machine = k.Machine
		if k.inDoubt() {
			b.mu.Unlock()
			changed = true
			if !c.undeliveredLook(ctx, id, k) {
				return machine
			}
			continue // it went in, or the owner decides now: the next one may go
		}
		if time.Since(k.At) > GiveUp {
			err := c.updateKeptLocked(id, k.ID, func(m *KeptMessage) { m.State = proto.UndeliveredFailed })
			b.mu.Unlock()
			if err != nil {
				c.host.Logf("undelivered: a kept message to %s is not marked given up: %v", textfmt.Short(id), err)
				return machine // the next pass marks it
			}
			changed = true
			continue // the next one has its own day
		}
		tried := time.Now().UTC()
		// The mark that this try may go in is saved before it: a manager stopped during the try finds it and only looks.
		// After a try in doubt (the owner's Retry) the mark keeps that try's time, so it is still the one looked for.
		if err := c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
			if m.TriedAt.IsZero() {
				m.TriedAt = tried
			}
			m.LookUntil, m.Looks, m.OwnerRetry = time.Time{}, 0, false
		}); err != nil {
			// Not saved: a try now could go in twice after a restart. None now; the next after a wait.
			if m := c.KeptLocked(id, k.ID); m != nil {
				m.NextAt = tried.Add(undeliveredWait(m.Attempts))
			}
			b.mu.Unlock()
			changed = true
			c.host.Logf("undelivered: not sending a kept message to %s, its try could not be marked: %v", textfmt.Short(id), err)
			return machine
		}
		b.mu.Unlock()
		doubt, resolvedLauncher, err := c.deliverKept(ctx, k)
		b.mu.Lock()
		m := c.KeptLocked(id, k.ID)
		var saveErr error
		settle := func(context.Context) {}
		switch {
		case err == nil:
			c.dropKeptLocked(id, k.ID)
			settle = c.host.ClaimSupervisorSettleLocked(k)
			c.host.Logf("undelivered: sent a kept message to %s after %d tries", textfmt.Short(id), k.Attempts)
		case errors.Is(err, errKeptSignedOut):
			b.recordRevocationLocked(k.CredentialID)
			c.failRevokedKeptLocked()
		case m != nil && m.SignedOut:
			// The revocation event already settled this row while the try ran.
		case errors.Is(err, errKeptCredentialCheck):
			saveErr = c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
				m.TriedAt, m.OwnerRetry = k.TriedAt, k.OwnerRetry
				m.LookUntil, m.Looks = k.LookUntil, k.Looks
				m.NextAt = time.Now().UTC().Add(undeliveredWait(1))
			})
			c.host.Logf("check kept message's device credential: %v", err)
		case doubt:
			// It may have gone in: from now on only looked for, never sent again by itself (undeliveredLook).
			now := time.Now().UTC()
			saveErr = c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
				m.Attempts++
				m.LookUntil, m.Looks, m.NextAt = now.Add(undeliveredLookFor), 0, now.Add(undeliveredWait(1))
				m.Error = undeliveredbg.Reason(i18n.Lang(m.Lang), undeliveredbg.ErrCode(err))
			})
			c.host.Logf("undelivered: a kept message to %s may have gone in (try %d): %v; looking for it", textfmt.Short(id), k.Attempts+1, err)
		case undeliveredbg.Gone(err, codeSessionNotFound, assistantwire.CodeBadRequest):
			saveErr = c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
				m.State, m.TriedAt, m.Error = proto.UndeliveredFailed, time.Time{}, undeliveredbg.GoneMessage(i18n.Lang(m.Lang), err)
			})
		case undeliveredbg.IsAuthRequiredErr(err):
			launcher := undeliveredbg.ErrLauncher(err, resolvedLauncher, paramString(k.Params, "launcher"))
			saveErr = c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
				m.State, m.TriedAt, m.NextAt = proto.UndeliveredFailed, time.Time{}, time.Time{}
				m.LookUntil, m.Looks, m.OwnerRetry = time.Time{}, 0, false
				m.WaitIdle, m.WaitBackground, m.WaitCompaction, m.WaitAvailable, m.WaitBehind = false, false, false, false, false
				m.Blocker, m.BackgroundTasks, m.BackgroundTasksCount = "", nil, 0
				m.Error = undeliveredbg.AuthRequiredReason(i18n.Lang(m.Lang), launcher)
			})
			c.host.Logf("undelivered: %s requires launcher sign-in; kept as failed for owner retry", textfmt.Short(id))
		default: // refused before anything was typed: tried again with backoff
			code := undeliveredbg.ErrCode(err)
			compacting := code == assistantwire.CodeConversationCompacting
			blocker, bgTasks, bgCount := undeliveredbg.ErrBackgroundTasks(err)
			waitBackground := code == assistantwire.CodeConversationBusy && blocker == proto.UndeliveredBlockerBackgroundTasks
			unavailable := unavailableRefusal(err)
			now := time.Now().UTC()
			saveErr = c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
				if compacting {
					m.NextAt = now.Add(undeliveredCompactionFallback)
				} else {
					m.Attempts++
					m.NextAt = now.Add(undeliveredWait(m.Attempts))
				}
				if waitBackground {
					m.Blocker, m.BackgroundTasks, m.BackgroundTasksCount = proto.UndeliveredBlockerBackgroundTasks, bgTasks, bgCount
					m.Error = undeliveredbg.BackgroundTasksReason(i18n.Lang(m.Lang), bgTasks, bgCount, now)
				} else {
					m.Blocker, m.BackgroundTasks, m.BackgroundTasksCount = "", nil, 0
					m.Error = undeliveredbg.Reason(i18n.Lang(m.Lang), code)
				}
				m.WaitIdle, m.WaitBackground, m.WaitCompaction, m.WaitBehind = code == assistantwire.CodeConversationBusy, waitBackground, compacting, false
				m.WaitAvailable = unavailable
				// Nothing typed: the mark is as before the try. A first try's is cleared (the next need not look
				// first); an owner's Retry after a try in doubt still has that try to look for, and stays a Retry.
				m.TriedAt, m.OwnerRetry = k.TriedAt, k.OwnerRetry
			})
			c.host.Logf("undelivered: %s still does not take a kept message (try %d): %v", textfmt.Short(id), k.Attempts+1, err)
		}
		b.mu.Unlock()
		settle(ctx)
		if saveErr != nil {
			// The saved mark of the try stays, in memory too: the next pass only looks for it.
			c.host.Logf("undelivered: the outcome of a try to %s is not saved: %v", textfmt.Short(id), saveErr)
		}
		changed = true
		if err != nil && !errors.Is(err, errKeptSignedOut) {
			return machine
		}
	}
	return machine
}

// unavailableRefusal: err is a refusal the conversation's runtime made before anything ran because the model it was
// given cannot run on its account now: Antigravity's session/set_model refused (-32602, not executed) and its send
// then said "Unknown model ID", or the account must sign in again, be verified, or wait for its limit. Trying again
// does not change that, and neither does a change of the conversation's status (#33276). A computer that is away, a
// busy or compacting conversation, or a session its runtime cannot read are not such refusals.
func unavailableRefusal(err error) bool {
	switch undeliveredbg.ErrCode(err) {
	case "machine_offline", "node_closed", assistantwire.CodeConversationBusy, assistantwire.CodeConversationCompacting:
		return false
	}
	text := err.Error()
	if strings.Contains(strings.ToLower(text), "model_not_found") { // the Antigravity runtime's own marker (acp.js)
		return true
	}
	switch models.ClassifyLauncherError(text) {
	case models.ErrKindModelRoute, models.ErrKindAuth, models.ErrKindNotLoggedIn, models.ErrKindUsageLimit, models.ErrKindUpstream:
		return true
	}
	return false
}

var (
	errKeptSignedOut       = errors.New("kept message's sending device was signed out")
	errKeptCredentialCheck = errors.New("kept message's sending credential could not be checked")
)

// undeliveredLook looks for kept message k of conversation id, whose latest try may have gone in, in the
// conversation's latest turns; it is never sent again by itself (#10669). Found, it went in and leaves the list. Not
// found, it is looked for again on the next backoff step until undeliveredLookFor has passed, then the row says
// failed, that it may already have gone in: the transcript could not be read, the node forgot the id and there are no
// words to know it by (pictures only), or it is not there, and the owner looks at the conversation and picks Retry or
// Delete. True when the conversation's next message may go.
func (c *Component) undeliveredLook(ctx context.Context, id string, k KeptMessage) bool {
	landed := c.undeliveredLanded(k)
	if landed {
		c.host.RelayLaterOwnerOutcome(ctx, id, k.ID, true)
	}
	// A transcript read can still settle a prior try when the hub is unreachable.
	var revoked bool
	if !landed {
		revoked, _ = c.keptCredentialRevoked(ctx, k.CredentialID)
	}
	b := &c.undelivered
	b.mu.Lock()
	if landed {
		c.dropKeptLocked(id, k.ID)
		settle := c.host.ClaimSupervisorSettleLocked(k)
		b.mu.Unlock()
		c.host.Logf("undelivered: a kept message to %s whose try was in doubt is in the conversation, taken as delivered", textfmt.Short(id))
		settle(ctx)
		return true
	}
	defer b.mu.Unlock()
	if revoked {
		b.recordRevocationLocked(k.CredentialID)
		c.failRevokedKeptLocked()
		return true
	}
	if m := c.KeptLocked(id, k.ID); m == nil || m.SignedOut {
		return true
	}
	now := time.Now().UTC()
	failed, retried := false, false
	err := c.updateKeptLocked(id, k.ID, func(m *KeptMessage) {
		if !m.inDoubt() {
			retried = true // the owner's Retry came meanwhile: it goes now
			return
		}
		if m.LookUntil.IsZero() {
			m.LookUntil = now.Add(undeliveredLookFor) // the manager stopped during the try: the look begins now
		}
		if !now.Before(m.LookUntil) {
			m.State, m.Error, failed = proto.UndeliveredFailed, i18n.T(i18n.Lang(m.Lang), "assistant-undelivered.may_have_gone_in"), true
			return
		}
		m.Looks++
		m.NextAt = now.Add(undeliveredWait(m.Looks + 1))
		if m.NextAt.After(m.LookUntil) {
			m.NextAt = m.LookUntil
		}
	})
	switch {
	case err != nil:
		c.host.Logf("undelivered: the look for a kept message to %s is not saved: %v", textfmt.Short(id), err)
		return false
	case failed:
		c.host.Logf("undelivered: a kept message to %s whose try was in doubt is not in the conversation; the owner decides", textfmt.Short(id))
	}
	return failed || retried
}

// KeptLocked is kept message mid of conversation sid, to change in memory only (nil: there is none); b.mu is held.
func (c *Component) KeptLocked(sid, mid string) *KeptMessage {
	q := c.undelivered.st[sid]
	for i := range q {
		if q[i].ID == mid {
			return &q[i]
		}
	}
	return nil
}

// updateKeptLocked changes kept message mid of conversation sid and saves; b.mu is held. A change that could not be
// saved is undone, in memory too, and the error returned: the manager goes on from what a restart would find.
func (c *Component) updateKeptLocked(sid, mid string, f func(*KeptMessage)) error {
	m := c.KeptLocked(sid, mid)
	if m == nil {
		return nil
	}
	was := *m
	f(m)
	if err := c.saveUndeliveredLocked(); err != nil {
		*m = was
		return err
	}
	return nil
}

// dropKeptLocked takes kept message mid of conversation sid off the list once it went in. A failed save is only
// logged: the saved copy still carries the try's mark, so a manager that starts again only looks for it.
func (c *Component) dropKeptLocked(sid, mid string) {
	q := c.undelivered.st[sid]
	if i := slices.IndexFunc(q, func(k KeptMessage) bool { return k.ID == mid }); i >= 0 {
		c.undelivered.st[sid] = slices.Delete(slices.Clone(q), i, i+1)
		if err := c.saveUndeliveredLocked(); err != nil {
			c.host.Logf("save undelivered messages: %v", err)
		}
	}
}

// deliverKept sends kept message k as the owner sent it: SendParams again (what it runs on now, the live snapshot of
// now), then the node's session.send under its own client_msg_id. A try that may have gone in before (the owner's
// Retry after one in doubt) is looked for first. doubt: the send failed but may have gone in (no answer in time, the
// link dropped, the manager stopping during it) and its line is not in the conversation yet; a failure before the
// send, or a refusal, is no doubt.
func paramString(p map[string]any, key string) string {
	s, _ := p[key].(string)
	return s
}

func (c *Component) deliverKept(ctx context.Context, k KeptMessage) (doubt bool, resolvedLauncher string, err error) {
	if !k.TriedAt.IsZero() && c.undeliveredLanded(k) {
		c.host.RelayLaterOwnerOutcome(ctx, k.Session, k.ID, true)
		return false, "", nil
	}
	sctx, cancel := context.WithTimeout(ctx, 5*time.Minute) // a cold start on a busy computer can take minutes
	defer cancel()
	revoked, err := c.keptCredentialRevoked(sctx, k.CredentialID)
	if revoked {
		return false, "", errKeptSignedOut
	}
	if err != nil {
		return false, "", errors.Join(errKeptCredentialCheck, err)
	}
	params, err := c.host.MessageParams(withLauncherNoteDiscarded(sctx), assistantwire.SendParams{MachineID: k.Machine, SessionID: k.Session,
		Params: maps.Clone(k.Params), Lang: k.Lang, Human: k.Human, OriginDeviceID: k.OriginDeviceID}, true)
	if err != nil {
		return false, "", err // nothing was sent
	}
	resolvedLauncher = paramString(params, "launcher")
	params["session_id"] = k.Session
	params["client_msg_id"] = k.ID
	if len(k.StoppedTasks) > 0 {
		params["stopped_background_tasks"] = slices.Clone(k.StoppedTasks)
	}
	laterDone, err := c.host.WithOwnerRelayLater(sctx, k.Machine, k.Session, k.ID, params, k.TriedAt.IsZero())
	if err != nil {
		return false, resolvedLauncher, err // nothing was sent
	}
	laterSettled := false
	defer func() {
		if !laterSettled {
			laterDone(false)
		}
	}()
	c.undelivered.mu.Lock()
	revoked = c.undelivered.revoked[k.CredentialID]
	c.undelivered.mu.Unlock()
	if revoked {
		c.host.VoidHumanSend(k.Session, k.ID)
		return false, resolvedLauncher, errKeptSignedOut
	}
	tried := time.Now()
	err = c.host.Call(sctx, k.Machine, assistantwire.DeviceSessionSend, params, nil)
	if err == nil {
		laterSettled = true
		laterDone(true)
		return false, resolvedLauncher, nil
	}
	if !supervisequeue.RelayInDoubt(err) && sctx.Err() == nil {
		return false, resolvedLauncher, err
	}
	if c.undeliveredLandedSince(k, tried) {
		laterSettled = true
		laterDone(true)
		return false, resolvedLauncher, nil
	}
	return true, resolvedLauncher, err
}

// keptCredentialRevoked combines the hub's answer with any revocation event received during the check.
func (c *Component) keptCredentialRevoked(ctx context.Context, id string) (bool, error) {
	if id == "" {
		return false, nil
	}
	revoked, err := c.host.Hub().CredentialRevoked(ctx, id)
	c.undelivered.mu.Lock()
	defer c.undelivered.mu.Unlock()
	return c.undelivered.revoked[id] || (err == nil && revoked), err
}

// withLauncherNoteDiscarded: a resend has no app to tell that it ran on another launcher.
func withLauncherNoteDiscarded(ctx context.Context) context.Context {
	ctx, _ = models.WithLauncherNote(ctx)
	return ctx
}

// undeliveredLanded says whether kept message k is in its conversation's latest turns already: an earlier try went in.
func (c *Component) undeliveredLanded(k KeptMessage) bool {
	return c.undeliveredLandedSince(k, k.TriedAt)
}

// undeliveredLandedSince looks for k's line written no earlier than tried: tied to its client_msg_id, or, the node
// having forgotten the tie (it restarted), the owner's line with its words.
func (c *Component) undeliveredLandedSince(k KeptMessage, tried time.Time) bool {
	ctx, cancel := context.WithTimeout(context.Background(), relayCheckWait)
	defer cancel()
	var res struct {
		Items []proto.Item `json:"items"`
	}
	if err := c.host.Call(ctx, k.Machine, assistantwire.DeviceSessionItems, map[string]any{"session_id": k.Session, "turns": 3, "lazy_images": true}, &res); err != nil {
		return false
	}
	return undeliveredbg.MessageLanded(res.Items, k.ID, k.text(), tried, relayClockSlack, agentdelivery.RelayWords)
}

// Routes serve the owner's Retry and Delete on a kept message.
func (c *Component) Routes() {
	find := func(w http.ResponseWriter, r *http.Request) (string, string, bool) {
		if !requestrole.Full(r) {
			apierr.Write(w, http.StatusForbidden, errors.New("read-only role"))
			return "", "", false
		}
		return r.PathValue("id"), r.PathValue("msg"), true
	}
	c.host.Handle("POST /api/v1/assistant/conversations/{id}/undelivered/{msg}/retry", func(w http.ResponseWriter, r *http.Request) {
		sid, mid, ok := find(w, r)
		if !ok {
			return
		}
		undeliveredbg.HandleRetry(w, r, c.host.Lang(r.Context()), sid, mid, func(ctx context.Context, sid, mid string) (found, signedOut bool, err error) {
			b := &c.undelivered
			b.mu.Lock()
			defer b.mu.Unlock()
			if c.LoadLocked(ctx) {
				if m := c.KeptLocked(sid, mid); m != nil {
					found, signedOut = true, m.SignedOut
				}
				if found && !signedOut {
					now := time.Now().UTC()
					err = c.updateKeptLocked(sid, mid, func(m *KeptMessage) {
						m.State, m.At, m.NextAt, m.Attempts, m.OwnerRetry = proto.UndeliveredWaiting, now, now, 0, true
						m.LookUntil, m.Looks, m.WaitIdle, m.WaitBackground, m.WaitCompaction, m.WaitBehind = time.Time{}, 0, false, false, false, false
						m.WaitAvailable = false
					})
				}
			}
			return found, signedOut, err
		}, func() bool {
			return c.host.LogicalOwnerAction(w, r, sid, mid, true) || c.heldAction(w, r, sid, mid, true)
		}, func(ctx context.Context) {
			c.host.Publish(ctx)
			c.wakeUndelivered()
		}, c.host.Logf)
	})
	c.host.Handle("DELETE /api/v1/assistant/conversations/{id}/undelivered/{msg}", func(w http.ResponseWriter, r *http.Request) {
		sid, mid, ok := find(w, r)
		if !ok {
			return
		}
		undeliveredbg.HandleDelete(w, r, c.host.Lang(r.Context()), sid, mid, func(sid string) bool {
			c.undelivered.mu.Lock()
			defer c.undelivered.mu.Unlock()
			return c.undelivered.sending[sid]
		}, c.undeliveredDropMachine, func() bool {
			return c.host.LogicalOwnerAction(w, r, sid, mid, false) || c.heldAction(w, r, sid, mid, false)
		}, func(ctx context.Context, machine string) {
			c.host.ForgetOwnerRelayLater(ctx, sid, mid)
			c.host.Publish(ctx)
			if machine != "" && !c.HasWaiting(sid) {
				c.host.DrainQueued(machine, sid)
			}
		})
	})
	c.host.Handle(assistantwire.RouteUndeliveredStopAndSend, func(w http.ResponseWriter, r *http.Request) {
		sid, mid, ok := find(w, r)
		if !ok {
			return
		}
		undeliveredbg.HandleStopAndSend(w, r, c.host.Lang(r.Context()), sid, mid, undeliveredStopOps{c})
	})
}

type undeliveredStopOps struct{ s *Component }

func (o undeliveredStopOps) BeginStop(ctx context.Context, sid, mid string) (string, int, error) {
	b := &o.s.undelivered
	b.mu.Lock()
	defer b.mu.Unlock()
	var m *KeptMessage
	if !b.sending[sid] && o.s.LoadLocked(ctx) {
		m = o.s.KeptLocked(sid, mid)
	}
	blocked := m != nil && m.State == proto.UndeliveredWaiting && (m.Blocker == proto.UndeliveredBlockerBackgroundTasks || m.WaitBackground)
	if status, err := undeliveredbg.CheckStopEligible(o.s.host.Lang(ctx), b.sending[sid], m != nil, m != nil && m.SignedOut, blocked); err != nil {
		return "", status, err
	}
	b.sending[sid] = true
	return m.Machine, 0, nil
}

func (o undeliveredStopOps) EndStop(sid string) {
	o.s.undelivered.mu.Lock()
	delete(o.s.undelivered.sending, sid)
	o.s.undelivered.mu.Unlock()
}

func (o undeliveredStopOps) CallStop(ctx context.Context, machine string, p assistantwire.StopBackgroundTasksParams) (assistantwire.StopBackgroundTasksResult, error) {
	var res assistantwire.StopBackgroundTasksResult
	return res, o.s.host.Call(ctx, machine, assistantwire.DeviceAssistantStopBackgroundTasks, p, &res)
}

func (o undeliveredStopOps) FinishStop(ctx context.Context, sid, mid string, stopped []string, now time.Time) error {
	b := &o.s.undelivered
	b.mu.Lock()
	defer func() { delete(b.sending, sid); b.mu.Unlock() }()
	if !o.s.LoadLocked(ctx) {
		return nil
	}
	err := o.s.updateKeptLocked(sid, mid, func(m *KeptMessage) {
		if len(stopped) > 0 {
			m.StoppedTasks = append(slices.Clone(m.StoppedTasks), stopped...)
		}
		m.State, m.NextAt, m.Attempts, m.Error = proto.UndeliveredWaiting, now, 0, i18n.T(i18n.Lang(m.Lang), "assistant-undelivered.queued")
		m.WaitIdle, m.WaitBackground, m.WaitCompaction, m.WaitBehind = false, false, false, false
		m.Blocker, m.BackgroundTasks, m.BackgroundTasksCount = "", nil, 0
	})
	if err == nil {
		for i := range b.st[sid] {
			if b.st[sid][i].ID != mid && b.st[sid][i].State == proto.UndeliveredWaiting && b.st[sid][i].WaitBackground {
				b.st[sid][i].WaitBackground, b.st[sid][i].WaitIdle, b.st[sid][i].Blocker, b.st[sid][i].BackgroundTasks, b.st[sid][i].BackgroundTasksCount = false, false, "", nil, 0
			}
		}
		_ = o.s.saveUndeliveredLocked()
	}
	return err
}

func (o undeliveredStopOps) AfterStop(ctx context.Context) {
	o.s.host.Publish(ctx)
	o.s.wakeUndelivered()
}
func (o undeliveredStopOps) Logf(format string, args ...any) { o.s.host.Logf(format, args...) }

// heldAction is Retry (retry) or Delete on a held Agent message (internal/devices held.go, #10661).
func (c *Component) heldAction(w http.ResponseWriter, r *http.Request, sid, mid string, retry bool) bool {
	if c.host.Computers() == nil {
		return false
	}
	act := c.host.Computers().HeldDelete
	if retry {
		act = c.host.Computers().HeldRetry
	}
	return undeliveredbg.HandleHeldAction(w, r, act, sid, mid)
}
