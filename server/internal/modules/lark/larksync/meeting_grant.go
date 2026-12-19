package larksync

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// The owner's identity for a meeting (docs/extensions/bots.md "When Feishu refuses the bot's audio"): Feishu refuses
// some meetings' live audio to the bot's app identity (121005) and opens it to a person who may see the meeting. The
// meeting bot then asks as the owner, with the owner's user access token for the primary bot's app.
//
// That token is the primary bot's binding for the owner's account: the same grant the daily sync reads with, kept
// sealed in bots.feishu.sync.bindings and refreshed by accessToken under the binding's one refresh lock, so the meeting
// and the sync never refresh one grant twice (the platform rotates the refresh token; two holders of one grant knock
// each other out). The hub never reads or copies lark-cli's grant: lark-cli's authorization is a grant of its own.
//
// When there is no such grant, or it lacks the meeting's scope, or its refresh token was refused, the owner authorizes
// with one tap: AskOwner starts a device authorization (no redirect URL, no Persona sign-in in Feishu's browser) for
// the meeting's scope only, plus offline_access and the scopes the owner's own binding already has, and polls it in
// the background while a meeting waits for it. A binding it makes is not synced daily until the owner turns that on.
//
// The same grant reads the owner's Feishu calendar for the meetings they may send the bot to (the meeting bot's
// calendar scope, meeting_join.go there): OwnerToken and AskOwner take the scope a caller needs, and an authorization
// under way is shared only by callers whose scope it asks for.
//
// The authorization is kept as a pending binding (ownerAskKey: the device code and its page sealed, whose it is, the
// scopes it asks for, when it runs out), so a hub restarted while it runs polls the same one again for the meetings it
// recovers (AwaitOwner), and the page on a card already sent still completes it. Each waiting meeting holds its place for as long as its
// context lives; when the last one ends the polling stops (the pending binding stays until it runs out, and the
// remind sweep drops it then).

// MeetingScope is the user scope the realtime meeting endpoint needs when it is asked as the owner.
const MeetingScope = "vc:meeting.bot.realtime:write"

// scopeOffline is the scope that brings a refresh token.
const scopeOffline = "offline_access"

// ownerAskKey is the pending binding of the meetings' device authorization of the owner.
const ownerAskKey = larksyncwire.PrimaryBot + "~meeting"

const (
	// ownerPollMin is the least wait between two polls of the owner's device authorization.
	ownerPollMin = 5 * time.Second
	// ownerShareMin is how long an authorization under way must still run for a new meeting to share its page; one
	// closer to its end is replaced by a new one.
	ownerShareMin = 2 * time.Minute
)

// ownerAsk is the owner's device authorization this hub polls: its page, whose it is, the scopes it asks for, when it
// runs out, the meetings waiting for it (by a number of their own), and how to stop polling it.
type ownerAsk struct {
	link, owner      string
	scopes           []string
	started, expires time.Time
	waiters          map[int]ownerWaiter
	stop             context.CancelFunc
}

// ownerWaiter is one caller waiting for an authorization: what to call once it is in, and its life (moved with it onto
// a newer authorization that covers it).
type ownerWaiter struct {
	done func()
	ctx  context.Context
}

// OwnerToken is the owner's user access token for the primary bot's app when the owner's grant there holds scope:
// refreshed first when it ends soon or is refused (the token a call saw refused), silently. ok is false, err nil, when
// there is no such grant to use (never given, given without scope, or its refresh token refused or run out): the
// caller may ask the owner (AskOwner). err is a failure worth trying again later (the network, the database).
func (s *Service) OwnerToken(ctx context.Context, ownerOpenID, scope, refused string) (token string, ok bool, err error) {
	if !s.available() || strings.TrimSpace(ownerOpenID) == "" {
		return "", false, nil
	}
	st, err := s.load(ctx)
	if err != nil {
		return "", false, err
	}
	b := st.ownerBinding(ownerOpenID)
	if b == nil || !b.authorized() || b.Health == larksyncwire.HealthNeedsReauth || !slices.Contains(b.GrantedScopes, scope) {
		return "", false, nil
	}
	tok, err := s.accessToken(ctx, b.Key, refused)
	if err != nil {
		if errorKindOf(err) == larksyncwire.ErrKindInvalidGrant {
			return "", false, nil
		}
		return "", false, err
	}
	return tok, true, nil
}

// ownerBinding is the primary bot's binding for the account whose open id is ownerOpenID, nil when there is none.
func (st *syncState) ownerBinding(ownerOpenID string) *syncBinding {
	for i := range st.bindings {
		b := &st.bindings[i]
		if b.BotID != larksyncwire.PrimaryBot || b.pending() {
			continue
		}
		if a := st.account(b.AccountID); a != nil && a.OpenID == ownerOpenID {
			return b
		}
	}
	return nil
}

// AskOwner starts the owner's authorization of the primary bot's app for scope, or joins the one under way when it asks
// for scope too, and gives the page that completes it with one tap. done is called once the grant is in (on its own
// goroutine) while ctx, the waiting meeting's life, has not ended; when ctx ends the meeting stops waiting. It fails
// when the device flow is not offered.
func (s *Service) AskOwner(ctx context.Context, ownerOpenID, scope string, done func()) (string, error) {
	if !s.available() {
		return "", errUnavailable
	}
	if s.getUserAuth() == nil || strings.TrimSpace(ownerOpenID) == "" {
		return "", errUnavailable
	}
	s.ownerBegin.Lock()
	defer s.ownerBegin.Unlock()
	if link, ok := s.joinOwnerAsk(ctx, ownerOpenID, scope, done, ownerShareMin); ok {
		return link, nil
	}
	st, err := s.load(ctx)
	if err != nil {
		return "", err
	}
	app, err := s.app(ctx, &st, larksyncwire.PrimaryBot)
	if err != nil {
		return "", err
	}
	// Only what is needed: the meeting's scope and a refresh token, plus what the owner's own grant on this app already
	// holds, so authorizing again never narrows what the daily sync reads with (another account's scopes are not the
	// owner's to ask for), and what an authorization of the owner still under way asks for (the calendar's while a
	// meeting's runs, say), so whichever of the two completes last leaves both granted.
	scopes := []string{scope, scopeOffline}
	add := func(more []string) {
		for _, sc := range more {
			if !slices.Contains(scopes, sc) {
				scopes = append(scopes, sc)
			}
		}
	}
	if b := st.ownerBinding(ownerOpenID); b != nil && b.authorized() {
		add(b.GrantedScopes)
	}
	s.ownerMu.Lock()
	if a := s.ownerAsk; a != nil && a.owner == ownerOpenID {
		add(a.scopes)
	}
	s.ownerMu.Unlock()
	if app.Tokens != nil {
		return "", errTokensFromExtension
	}
	callCtx, cancel := context.WithTimeout(ctx, settingsReadTimeout*3)
	ch, err := s.getUserAuth().DeviceBegin(callCtx, app, scopes)
	cancel()
	if err != nil {
		return "", err
	}
	now := s.clock()
	expires := time.Duration(ch.ExpiresIn) * time.Second
	if expires <= 0 {
		expires = authFor
	}
	interval := max(ch.Interval, registerInterval)
	sealedCode, err := s.seal(ch.DeviceCode)
	if err != nil {
		return "", err
	}
	sealedLink, err := s.seal(ch.URL)
	if err != nil {
		return "", err
	}
	if err := s.putPending(ctx, syncBinding{Key: ownerAskKey, BotID: larksyncwire.PrimaryBot, AuthMode: modeDevice,
		AuthStartedAt: now, AuthDeviceEnc: sealedCode, AuthLinkEnc: sealedLink, AuthOwner: ownerOpenID,
		AuthInterval: interval, AuthExpiresAt: now.Add(expires), AuthScopes: scopes}); err != nil {
		return "", err
	}
	s.host.Audit(ctx, auditAuthorize, map[string]any{"bot_id": larksyncwire.PrimaryBot, "mode": modeDevice, "purpose": "meeting"})
	// This one is the one new meetings share from now on. An older one it does not cover (it asks for a scope this one
	// does not) is left to run out on its own (a card may still show its page).
	s.ownerMu.Lock()
	a := &ownerAsk{link: ch.URL, owner: ownerOpenID, scopes: scopes, started: now, expires: now.Add(expires), waiters: map[int]ownerWaiter{}}
	id := s.addOwnerWaiterLocked(ctx, a, done) // before the poller starts: it never finds the ask without its first meeting
	// An older authorization of the owner that this one covers (it asks for all the older one's scopes, as it does
	// when it was started beside it) is replaced by it: its callers wait for this one, its polling stops, and only this
	// one is kept (the pending binding was just overwritten). So no grant the older page gives later overwrites this
	// one's wider scopes, and a caller of the older one is told once this one is in.
	moved := map[int]ownerWaiter{}
	if old := s.ownerAsk; old != nil && old != a && old.owner == ownerOpenID && coversScopes(a.scopes, old.scopes) {
		for wid, w := range old.waiters {
			a.waiters[wid] = w
			moved[wid] = w
		}
		old.waiters = map[int]ownerWaiter{}
		if old.stop != nil {
			old.stop()
		}
	}
	s.startOwnerPollLocked(a, app, ch.DeviceCode, time.Duration(interval)*time.Second)
	s.ownerMu.Unlock()
	s.watchOwnerWaiter(ctx, a, id)
	for wid, w := range moved {
		s.watchOwnerWaiter(w.ctx, a, wid)
	}
	return a.link, nil
}

// coversScopes reports whether have holds every scope of want.
func coversScopes(have, want []string) bool {
	for _, sc := range want {
		if !slices.Contains(have, sc) {
			return false
		}
	}
	return true
}

// OwnerAskLink is the page of an authorization of the owner that asks for scope and is still open (one this hub polls,
// or one a restart left kept), up to the moment it runs out; ok is false when there is none. It only reads: the
// meeting picker shows "waiting for you to allow it" with this page, so reloading it never starts another
// authorization (AskOwner replaces one with under ownerShareMin left, and stops polling the page the owner may be on).
func (s *Service) OwnerAskLink(ctx context.Context, ownerOpenID, scope string) (link string, ok bool) {
	if !s.available() || strings.TrimSpace(ownerOpenID) == "" {
		return "", false
	}
	now := s.clock()
	s.ownerMu.Lock()
	if a := s.ownerAsk; a != nil && a.owner == ownerOpenID && slices.Contains(a.scopes, scope) && now.Before(a.expires) {
		link := a.link
		s.ownerMu.Unlock()
		return link, true
	}
	s.ownerMu.Unlock()
	st, err := s.load(ctx)
	if err != nil {
		return "", false
	}
	p := st.binding(ownerAskKey)
	if p == nil || p.AuthOwner != ownerOpenID || !slices.Contains(askedScopes(p), scope) || !now.Before(p.AuthExpiresAt) {
		return "", false
	}
	link, err = s.open(p.AuthLinkEnc)
	if err != nil || link == "" {
		return "", false
	}
	return link, true
}

// CanAskOwner reports whether AskOwner can start an authorization of the owner here: the user authorization is offered
// and the primary bot's app runs it with its own secret (an app whose tokens an extension gives cannot).
func (s *Service) CanAskOwner(ctx context.Context) bool {
	if !s.available() {
		return false
	}
	st, err := s.load(ctx)
	if err != nil {
		return false
	}
	app, err := s.app(ctx, &st, larksyncwire.PrimaryBot)
	return err == nil && app.Tokens == nil
}

// AwaitOwner joins the owner's authorization for the meeting's scope under way without starting one: the meeting
// recovered after a restart, or a second session of a meeting that already asked, waits for the page it was sent.
// false when none is under way.
func (s *Service) AwaitOwner(ctx context.Context, ownerOpenID string, done func()) bool {
	if !s.available() || s.getUserAuth() == nil || strings.TrimSpace(ownerOpenID) == "" {
		return false
	}
	_, ok := s.joinOwnerAsk(ctx, ownerOpenID, MeetingScope, done, 0)
	return ok
}

// askedScopes are the scopes a kept authorization asks for: one an older hub kept names none, and asked for the
// meeting's scope only.
func askedScopes(p *syncBinding) []string {
	if len(p.AuthScopes) == 0 {
		return []string{MeetingScope}
	}
	return p.AuthScopes
}

// joinOwnerAsk adds done to the owner's authorization under way that asks for scope with at least left to run: the
// one this hub polls, or the one a restart left kept (polled again from here). It gives its page.
func (s *Service) joinOwnerAsk(ctx context.Context, ownerOpenID, scope string, done func(), left time.Duration) (string, bool) {
	now := s.clock()
	s.ownerMu.Lock()
	if a := s.ownerAsk; a != nil && a.owner == ownerOpenID && slices.Contains(a.scopes, scope) && now.Add(left).Before(a.expires) {
		// Joined under the lock that stopping the ask takes too: a meeting never waits on one that was stopped.
		id := s.addOwnerWaiterLocked(ctx, a, done)
		s.ownerMu.Unlock()
		if s.ownerJoined != nil {
			s.ownerJoined() // tests: whatever happens once the lock is let go
		}
		s.watchOwnerWaiter(ctx, a, id)
		return a.link, true
	}
	s.ownerMu.Unlock()

	st, err := s.load(ctx)
	if err != nil {
		return "", false
	}
	p := st.binding(ownerAskKey)
	if p == nil || p.AuthOwner != ownerOpenID || !slices.Contains(askedScopes(p), scope) || !now.Add(left).Before(p.AuthExpiresAt) {
		return "", false
	}
	code, err := s.open(p.AuthDeviceEnc)
	if err != nil || code == "" {
		return "", false
	}
	link, err := s.open(p.AuthLinkEnc)
	if err != nil || link == "" {
		return "", false
	}
	app, err := s.app(ctx, &st, larksyncwire.PrimaryBot)
	if err != nil {
		return "", false
	}
	s.ownerMu.Lock()
	a := s.ownerAsk
	if a == nil || a.owner != ownerOpenID || a.link != link {
		a = &ownerAsk{link: link, owner: ownerOpenID, scopes: slices.Clone(askedScopes(p)), started: p.AuthStartedAt, expires: p.AuthExpiresAt, waiters: map[int]ownerWaiter{}}
		id := s.addOwnerWaiterLocked(ctx, a, done)
		s.startOwnerPollLocked(a, app, code, time.Duration(max(p.AuthInterval, registerInterval))*time.Second)
		s.ownerMu.Unlock()
		s.host.Logf("lark sync: polling the owner's meeting authorization again")
		s.watchOwnerWaiter(ctx, a, id)
		return a.link, true
	}
	id := s.addOwnerWaiterLocked(ctx, a, done)
	s.ownerMu.Unlock()
	s.watchOwnerWaiter(ctx, a, id)
	return a.link, true
}

// startOwnerPollLocked makes a the authorization this hub polls and starts polling it (s.ownerMu held).
func (s *Service) startOwnerPollLocked(a *ownerAsk, app larksyncwire.App, deviceCode string, interval time.Duration) {
	base := s.host.RunContext()
	if base == nil {
		base = context.Background()
	}
	pctx, stop := context.WithCancel(base)
	a.stop = stop
	s.ownerAsk = a
	if s.ownerPoll > 0 {
		interval = s.ownerPoll // tests
	} else {
		interval = max(interval, ownerPollMin)
	}
	go s.pollOwner(pctx, a, app, deviceCode, interval)
}

// addOwnerWaiterLocked has done wait for a for as long as ctx lives and gives its place (s.ownerMu held, so a is not
// stopped meanwhile: stopping it takes the lock too). watchOwnerWaiter ends the wait with its meeting.
func (s *Service) addOwnerWaiterLocked(ctx context.Context, a *ownerAsk, done func()) int {
	if done == nil {
		done = func() {}
	}
	s.ownerSeq++
	a.waiters[s.ownerSeq] = ownerWaiter{done: done, ctx: ctx}
	return s.ownerSeq
}

// watchOwnerWaiter ends waiter id's wait for a once ctx ends; the last meeting to stop waiting stops the polling (the
// authorization stays kept until it runs out, for a restart's meetings or a later one).
func (s *Service) watchOwnerWaiter(ctx context.Context, a *ownerAsk, id int) {
	context.AfterFunc(ctx, func() {
		s.ownerMu.Lock()
		defer s.ownerMu.Unlock()
		if _, ok := a.waiters[id]; !ok {
			return // told already, the ask done
		}
		delete(a.waiters, id)
		if len(a.waiters) == 0 {
			a.stop()
			if s.ownerAsk == a {
				s.ownerAsk = nil
			}
		}
	})
}

// pollOwner polls the owner's device authorization a until it is done, refused or runs out, or ctx ends (no meeting
// waits for it any more, or the hub stops). Done binds the grant to the primary bot when it is the owner's (a new
// binding is not synced daily) and tells the meetings waiting.
func (s *Service) pollOwner(ctx context.Context, a *ownerAsk, app larksyncwire.App, deviceCode string, interval time.Duration) {
	// finish ends a for good: the kept authorization is dropped and the waiters are given back.
	finish := func() []func() {
		_, _ = s.change(context.WithoutCancel(ctx), func(st *syncState) error {
			st.bindings = slices.DeleteFunc(st.bindings, func(b syncBinding) bool {
				return b.Key == ownerAskKey && b.AuthStartedAt.Equal(a.started)
			})
			return nil
		})
		s.ownerMu.Lock()
		defer s.ownerMu.Unlock()
		if s.ownerAsk == a {
			s.ownerAsk = nil
		}
		a.stop()
		waiters := make([]func(), 0, len(a.waiters))
		for _, w := range a.waiters {
			waiters = append(waiters, w.done)
		}
		a.waiters = map[int]ownerWaiter{}
		return waiters
	}
	wait := interval
	timer := time.NewTimer(wait)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		if !s.clock().Before(a.expires) {
			finish()
			s.host.Logf("lark sync: the owner's meeting authorization ran out untapped")
			return
		}
		wait = interval
		res, err := s.getUserAuth().DevicePoll(ctx, app, deviceCode)
		switch {
		case ctx.Err() != nil:
			return
		case err != nil:
			// the network, or a rate limit: asked again on the next poll, after the wait a rate limit names
			var le *larksyncwire.Error
			if errors.As(err, &le) && le.RetryAfter > wait {
				wait = le.RetryAfter
			}
		case res.Status == larksyncwire.DevicePending:
		case res.Status == larksyncwire.DeviceSlowDown:
			interval += 5 * time.Second
			wait = interval
		case res.Status == larksyncwire.DeviceDone:
			if res.Token.OpenID != a.owner {
				// Someone else opened the page (it was forwarded): their grant is not the owner's, and is not kept.
				finish()
				s.host.Logf("lark sync: the meeting authorization was given by someone other than the owner; not kept")
				return
			}
			if ctx.Err() != nil {
				return // replaced while it was asked (a newer authorization that covers it keeps the grant)
			}
			if _, err := s.adoptAs(context.WithoutCancel(ctx), larksyncwire.PrimaryBot, "", "", app, res.Token, false); err != nil {
				finish()
				s.host.Logf("lark sync: keeping the owner's meeting authorization failed: %v", err)
				return
			}
			s.host.Logf("lark sync: the owner authorized meetings (scopes %d)", len(res.Token.Scopes))
			for _, w := range finish() {
				go w()
			}
			return
		default: // expired, denied or failed: the meeting goes on as the app
			finish()
			s.host.Logf("lark sync: the owner's meeting authorization ended: %s", res.Status)
			return
		}
		timer.Reset(wait)
	}
}
