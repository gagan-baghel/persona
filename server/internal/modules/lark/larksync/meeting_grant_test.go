package larksync

import (
	"context"
	"slices"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

// adoptWithMeeting binds openID to the primary bot with the meeting's scope granted.
func adoptWithMeeting(t *testing.T, w *serviceWorld, openID, access, refresh string, expires time.Duration) string {
	t.Helper()
	key, _ := w.adopt(t, larksyncwire.PrimaryBot, openID, access, refresh, expires)
	if _, err := w.svc.change(context.Background(), func(st *syncState) error {
		st.binding(key).GrantedScopes = append(st.binding(key).GrantedScopes, MeetingScope)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return key
}

// The owner's grant is used silently: a token that holds is handed as it is, one that ends soon is refreshed (the
// rotated pair kept, sealed) without asking anyone, and a grant whose refresh is refused, or without the meeting's
// scope, or of someone else, says the owner must authorize.
func TestOwnerTokenSilentUseAndRefresh(t *testing.T) {
	ctx := context.Background()
	w := newServiceWorld(t)

	if tok, ok, err := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, ""); tok != "" || ok || err != nil {
		t.Fatalf("never granted: %q %v %v, want not ok", tok, ok, err)
	}

	// A binding of the daily sync without the meeting's scope does not do.
	key, _ := w.adopt(t, larksyncwire.PrimaryBot, "ou_owner", "acc-docs", "ref-docs", 2*time.Hour)
	if _, ok, err := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, ""); ok || err != nil {
		t.Fatalf("grant without the meeting's scope: ok %v err %v, want not ok", ok, err)
	}

	key = adoptWithMeeting(t, w, "ou_owner", "acc-1", "ref-1", 2*time.Hour)
	if tok, ok, err := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, ""); tok != "acc-1" || !ok || err != nil {
		t.Fatalf("valid grant: %q %v %v, want acc-1", tok, ok, err)
	}
	if n := w.ua.refreshes.Load(); n != 0 {
		t.Fatalf("a valid token was refreshed %d times", n)
	}
	if _, ok, _ := w.svc.OwnerToken(ctx, "ou_other", MeetingScope, ""); ok {
		t.Fatal("someone else's open id got the owner's token")
	}

	// Ending within refreshAt: refreshed silently, and the rotated pair is what is kept.
	w.advance(2*time.Hour - refreshAt + time.Minute)
	tok, ok, err := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, "")
	if tok != "acc-ref-1+" || !ok || err != nil {
		t.Fatalf("expiring grant: %q %v %v, want the refreshed acc-ref-1+", tok, ok, err)
	}
	b := w.binding(t, key)
	if refresh, _ := w.svc.open(b.RefreshTokenEnc); refresh != "ref-1+" {
		t.Fatalf("kept refresh token %q, want the rotated ref-1+", refresh)
	}
	noSecretIn(t, "binding", marshalJSON(t, b), "acc-ref-1+", "ref-1+")

	// A token a call saw refused is refreshed even when it does not end soon.
	if tok, ok, _ := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, "acc-ref-1+"); tok != "acc-ref-1++" || !ok {
		t.Fatalf("refused token: %q %v, want the refreshed acc-ref-1++", tok, ok)
	}

	// The refresh token refused (used elsewhere, revoked, run out): the owner must authorize again.
	w.ua.mu.Lock()
	w.ua.refresh = func(larksyncwire.App, string) (larksyncwire.Token, error) {
		return larksyncwire.Token{}, &larksyncwire.Error{Kind: larksyncwire.ErrKindInvalidGrant, Op: "refresh", Code: 20064}
	}
	w.ua.mu.Unlock()
	w.advance(3 * time.Hour)
	if tok, ok, err := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, ""); tok != "" || ok || err != nil {
		t.Fatalf("refused refresh: %q %v %v, want not ok without an error", tok, ok, err)
	}
	if h := w.binding(t, key).Health; h != larksyncwire.HealthNeedsReauth {
		t.Fatalf("binding health %q, want needs_reauth", h)
	}
	for _, line := range w.host.logged() {
		noSecretIn(t, "log", line, "acc-1", "ref-1", "acc-ref-1+", "ref-1+")
	}
}

// AskOwner starts one device authorization for the meeting's scope only (plus offline_access and what the owner's
// grant on the app already holds); a second ask while it runs shares its page; once the owner confirms, the grant is
// bound to the primary bot without turning on the daily sync, and every waiter is told.
func TestAskOwnerOneAuthorizationBindsWithoutSync(t *testing.T) {
	ctx := context.Background()
	w := newServiceWorld(t)
	w.svc.ownerPoll = 10 * time.Millisecond
	var begun atomic.Int32
	var scopes []string
	w.ua.mu.Lock()
	w.ua.devicePoll = []larksyncwire.DevicePoll{
		{Status: larksyncwire.DevicePending},
		{Status: larksyncwire.DeviceDone, Token: larksyncwire.Token{AccessToken: "acc-meet", RefreshToken: "ref-meet",
			ExpiresAt: w.now().Add(2 * time.Hour), OpenID: "ou_owner", TenantKey: "t1", Name: "Owner",
			Scopes: []string{MeetingScope, scopeOffline}}},
	}
	w.ua.mu.Unlock()
	ua := &countingUserAuth{fakeUserAuth: w.ua, begun: &begun, scopes: &scopes}
	w.svc.userAuth = ua

	told := make(chan struct{}, 2)
	tell := func() { told <- struct{}{} }
	link, err := w.svc.AskOwner(ctx, "ou_owner", MeetingScope, tell)
	if err != nil || link != "https://accounts.example.com/device?code=UC" {
		t.Fatalf("AskOwner = %q, %v", link, err)
	}
	link2, err := w.svc.AskOwner(ctx, "ou_owner", MeetingScope, tell)
	if err != nil || link2 != link {
		t.Fatalf("second AskOwner = %q, %v; want the same page", link2, err)
	}
	if n := begun.Load(); n != 1 {
		t.Fatalf("device authorizations begun = %d, want 1", n)
	}
	if !slices.Equal(scopes, []string{MeetingScope, scopeOffline}) {
		t.Fatalf("scopes asked = %v, want only the meeting's and offline_access", scopes)
	}

	timeout := time.After(5 * time.Second)
	for i := range 2 {
		select {
		case <-told:
		case <-timeout:
			t.Fatalf("waiters told %d times, want 2", i)
		}
	}
	tok, ok, err := w.svc.OwnerToken(ctx, "ou_owner", MeetingScope, "")
	if tok != "acc-meet" || !ok || err != nil {
		t.Fatalf("token after the owner confirmed: %q %v %v", tok, ok, err)
	}
	st, _ := w.svc.load(ctx)
	for _, b := range st.bindings {
		if b.BotID == larksyncwire.PrimaryBot && !b.pending() && b.Enabled {
			t.Fatalf("the meeting's authorization turned on the daily sync: %+v", b.Key)
		}
	}
	w.svc.ownerMu.Lock()
	left := w.svc.ownerAsk
	w.svc.ownerMu.Unlock()
	if left != nil {
		t.Fatal("the finished authorization is still under way")
	}
	if p := st.binding(ownerAskKey); p != nil {
		t.Fatal("the finished authorization is still kept")
	}
	for _, line := range w.host.logged() {
		noSecretIn(t, "log", line, "acc-meet", "ref-meet", "device_secret", "device?code=UC")
	}
}

// An owner who already lets the daily sync read keeps those scopes when authorizing for meetings, and the daily sync
// stays on.
func TestAskOwnerKeepsTheSyncsScopes(t *testing.T) {
	ctx := context.Background()
	w := newServiceWorld(t)
	w.svc.ownerPoll = time.Hour // never polled in this test
	key, _ := w.adopt(t, larksyncwire.PrimaryBot, "ou_owner", "acc-docs", "ref-docs", 2*time.Hour)
	var begun atomic.Int32
	var scopes []string
	w.svc.userAuth = &countingUserAuth{fakeUserAuth: w.ua, begun: &begun, scopes: &scopes}
	if _, err := w.svc.AskOwner(ctx, "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Contains(scopes, MeetingScope) || !slices.Contains(scopes, scopeOffline) {
		t.Fatalf("scopes asked %v lack the meeting's", scopes)
	}
	for _, sc := range larksyncwire.ScopesFor(larksyncwire.TierDocs) {
		if !slices.Contains(scopes, sc) {
			t.Fatalf("scopes asked %v drop the sync's %s", scopes, sc)
		}
	}
	if !w.binding(t, key).Enabled {
		t.Fatal("asking for meetings turned the daily sync off")
	}
}

// A device flow the platform does not offer fails the ask: the meeting goes on as the app.
func TestAskOwnerWithoutDeviceFlow(t *testing.T) {
	w := newServiceWorld(t)
	w.ua.mu.Lock()
	w.ua.deviceErr = &larksyncwire.Error{Kind: larksyncwire.ErrKindOther, Op: "device", Msg: "not offered"}
	w.ua.mu.Unlock()
	if link, err := w.svc.AskOwner(context.Background(), "ou_owner", MeetingScope, nil); err == nil || link != "" {
		t.Fatalf("AskOwner = %q, %v; want an error", link, err)
	}
	w.svc.ownerMu.Lock()
	left := w.svc.ownerAsk
	w.svc.ownerMu.Unlock()
	if left != nil {
		t.Fatal("a failed ask left an authorization under way")
	}
}

// countingUserAuth counts device authorizations begun and keeps the scopes the last one asked for.
type countingUserAuth struct {
	*fakeUserAuth
	begun  *atomic.Int32
	scopes *[]string
	polls  *atomic.Int32
}

func (c *countingUserAuth) DevicePoll(ctx context.Context, app larksyncwire.App, deviceCode string) (larksyncwire.DevicePoll, error) {
	if c.polls != nil {
		c.polls.Add(1)
	}
	return c.fakeUserAuth.DevicePoll(ctx, app, deviceCode)
}

func (c *countingUserAuth) DeviceBegin(ctx context.Context, app larksyncwire.App, scopes []string) (larksyncwire.DeviceChallenge, error) {
	c.begun.Add(1)
	*c.scopes = slices.Clone(scopes)
	return c.fakeUserAuth.DeviceBegin(ctx, app, scopes)
}

// The extension manager finds the owner's grant by these methods (extmgr ownerGrants).
var _ interface {
	OwnerToken(ctx context.Context, ownerOpenID, scope, refused string) (string, bool, error)
	AskOwner(ctx context.Context, ownerOpenID, scope string, done func()) (string, error)
	AwaitOwner(ctx context.Context, ownerOpenID string, done func()) bool
	CanAskOwner(ctx context.Context) bool
	OwnerAskLink(ctx context.Context, ownerOpenID, scope string) (string, bool)
} = (*Service)(nil)

// newOwnerWorld is a service world whose device authorizations are polled every few milliseconds and counted.
func newOwnerWorld(t *testing.T) (*serviceWorld, *atomic.Int32, *[]string, *atomic.Int32) {
	t.Helper()
	w := newServiceWorld(t)
	w.svc.ownerPoll = 5 * time.Millisecond
	var begun atomic.Int32
	scopes := &[]string{}
	polls := &atomic.Int32{}
	w.svc.userAuth = &countingUserAuth{fakeUserAuth: w.ua, begun: &begun, scopes: scopes, polls: polls}
	return w, &begun, scopes, polls
}

// B4: the owner's ask holds only the meeting's scope and offline_access, plus what the owner's own binding has; another
// account bound to the primary bot with the full sync's scopes adds nothing to it.
func TestAskOwnerAsksOnlyTheOwnersScopes(t *testing.T) {
	w, _, scopes, _ := newOwnerWorld(t)
	w.svc.ownerPoll = time.Hour
	key, _ := w.adopt(t, larksyncwire.PrimaryBot, "ou_colleague", "acc-c", "ref-c", 2*time.Hour)
	if _, err := w.svc.change(context.Background(), func(st *syncState) error {
		st.binding(key).GrantedScopes = larksyncwire.ScopesFor(larksyncwire.TierFull)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(*scopes, []string{MeetingScope, scopeOffline}) {
		t.Fatalf("scopes asked = %v, want only the meeting's and offline_access", *scopes)
	}
}

// B4: a page confirmed by someone other than the owner (forwarded) is not kept as the owner's grant, and nobody is
// told it came in.
func TestAskOwnerRefusesAnotherAccountsGrant(t *testing.T) {
	w, _, _, _ := newOwnerWorld(t)
	w.ua.mu.Lock()
	w.ua.devicePoll = []larksyncwire.DevicePoll{{Status: larksyncwire.DeviceDone, Token: larksyncwire.Token{AccessToken: "acc-other",
		RefreshToken: "ref-other", ExpiresAt: w.now().Add(2 * time.Hour), OpenID: "ou_colleague", TenantKey: "t1"}}}
	w.ua.mu.Unlock()
	var told atomic.Int32
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, func() { told.Add(1) }); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the authorization to end", func() bool {
		w.svc.ownerMu.Lock()
		defer w.svc.ownerMu.Unlock()
		return w.svc.ownerAsk == nil
	})
	st, _ := w.svc.load(context.Background())
	for _, b := range st.bindings {
		if !b.pending() {
			t.Fatalf("another account's grant was kept: %s", b.Key)
		}
	}
	if told.Load() != 0 {
		t.Fatal("the meetings were told of a grant that is not the owner's")
	}
}

// B3: meetings wait for one authorization while they run. Two meetings share one; one ending leaves it polled for the
// other; the last one ending stops the polling (the authorization stays kept until it runs out, for a restart).
func TestAskOwnerStopsWithTheLastMeeting(t *testing.T) {
	w, begun, _, polls := newOwnerWorld(t)
	first, endFirst := context.WithCancel(t.Context())
	second, endSecond := context.WithCancel(t.Context())
	if _, err := w.svc.AskOwner(first, "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.AskOwner(second, "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	if begun.Load() != 1 {
		t.Fatalf("device authorizations begun = %d, want 1 shared", begun.Load())
	}
	endFirst()
	before := polls.Load()
	waitFor(t, "polling for the meeting still running", func() bool { return polls.Load() > before+2 })
	endSecond()
	waitFor(t, "the polling to stop", func() bool {
		w.svc.ownerMu.Lock()
		defer w.svc.ownerMu.Unlock()
		return w.svc.ownerAsk == nil
	})
	stopped := polls.Load()
	<-time.After(50 * time.Millisecond) // ten poll intervals: a poller that was not stopped would poll on
	st, _ := w.svc.load(context.Background())
	if st.binding(ownerAskKey) == nil {
		t.Fatal("the authorization was dropped while it may still be completed after a restart")
	}
	if n := polls.Load(); n > stopped+1 {
		t.Fatalf("polled %d more times after the last meeting ended", n-stopped)
	}
}

// B2: a restarted hub (a new service over the same settings) joins the authorization a card already showed: no new
// device flow, the same device code polled, and the meeting recovered after the restart is told when it is done.
func TestAwaitOwnerAfterARestart(t *testing.T) {
	w, begun, _, _ := newOwnerWorld(t)
	w.svc.ownerPoll = time.Hour // the first hub never gets to poll
	before, stop := context.WithCancel(t.Context())
	link, err := w.svc.AskOwner(before, "ou_owner", MeetingScope, nil)
	if err != nil {
		t.Fatal(err)
	}
	stop() // the hub stops

	again := NewService(w.host)
	again.userAuth, again.now, again.ownerPoll = w.svc.userAuth, w.now, 5*time.Millisecond
	if again.AwaitOwner(t.Context(), "ou_colleague", nil) {
		t.Fatal("someone else's meeting joined the owner's authorization")
	}
	w.ua.mu.Lock()
	w.ua.devicePoll = []larksyncwire.DevicePoll{{Status: larksyncwire.DeviceDone, Token: larksyncwire.Token{AccessToken: "acc-meet",
		RefreshToken: "ref-meet", ExpiresAt: w.now().Add(2 * time.Hour), OpenID: "ou_owner", TenantKey: "t1",
		Scopes: []string{MeetingScope, scopeOffline}}}}
	w.ua.mu.Unlock()
	told := make(chan struct{}, 1)
	if !again.AwaitOwner(t.Context(), "ou_owner", func() { told <- struct{}{} }) {
		t.Fatal("the restarted hub did not find the authorization under way")
	}
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the recovered meeting was not told the grant came in")
	}
	if begun.Load() != 1 {
		t.Fatalf("device authorizations begun = %d, want the first one only", begun.Load())
	}
	if tok, ok, _ := again.OwnerToken(t.Context(), "ou_owner", MeetingScope, ""); tok != "acc-meet" || !ok {
		t.Fatalf("token after the restart = %q %v", tok, ok)
	}
	again.ownerMu.Lock()
	gone := again.ownerAsk == nil
	again.ownerMu.Unlock()
	if !gone || link == "" {
		t.Fatalf("the authorization is still under way after it was done (link %q)", link)
	}
}

// N3: an authorization about to run out is not shared with a new meeting: it gets one of its own.
func TestAskOwnerReplacesOneAboutToRunOut(t *testing.T) {
	w, begun, _, _ := newOwnerWorld(t)
	w.svc.ownerPoll = time.Hour
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	w.advance(3*time.Minute + time.Second) // the fake's authorizations last 300 s: 119 s left, under two minutes
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	if begun.Load() != 2 {
		t.Fatalf("device authorizations begun = %d, want a new one for an ask about to run out", begun.Load())
	}
}

// N5: the daily sync's own authorization keeps the meetings' scope, turns on a binding a meeting made, and a binding
// whose daily sync is off is not reminded of.
func TestSyncAuthorizeKeepsTheMeetingScope(t *testing.T) {
	ctx := context.Background()
	w := newServiceWorld(t)
	key := adoptWithMeeting(t, w, "ou_owner", "acc-1", "ref-1", 2*time.Hour)
	if _, err := w.svc.change(ctx, func(st *syncState) error {
		st.binding(key).Enabled = false // as a meeting's authorization makes it
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.authorize(ctx, larksyncwire.PrimaryBot, "https://hub.example.com/lark-oauth", ""); err != nil {
		t.Fatal(err)
	}
	w.ua.mu.Lock()
	asked := w.ua.authorized[len(w.ua.authorized)-1].Scopes
	w.ua.mu.Unlock()
	if !slices.Contains(asked, MeetingScope) {
		t.Fatalf("the sync's authorization asks %v, dropping the meetings' scope", asked)
	}
	st, _ := w.svc.load(ctx)
	app, _ := w.svc.app(ctx, &st, larksyncwire.PrimaryBot)
	if _, err := w.svc.adopt(ctx, larksyncwire.PrimaryBot, pendingKey(larksyncwire.PrimaryBot), "", app, larksyncwire.Token{
		AccessToken: "acc-2", RefreshToken: "ref-2", ExpiresAt: w.now().Add(2 * time.Hour), OpenID: "ou_owner", TenantKey: "t1",
	}); err != nil {
		t.Fatal(err)
	}
	if !w.binding(t, key).Enabled {
		t.Fatal("authorizing the sync left the meeting's binding off")
	}

	// A binding whose sync is off, near the end of its authorization, sends no reminder.
	if _, err := w.svc.change(ctx, func(st *syncState) error {
		b := st.binding(key)
		b.Enabled, b.AuthorizedAt = false, w.now().Add(-authLasts+24*time.Hour)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	w.svc.remind(ctx)
	if p := w.pushes(); len(p) != 0 {
		t.Fatalf("a binding whose sync is off was reminded: %v", p)
	}
}

// waitFor waits until ok, at most five seconds.
func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	tick := time.NewTicker(2 * time.Millisecond)
	defer tick.Stop()
	deadline := time.After(5 * time.Second)
	for !ok() {
		select {
		case <-tick.C:
		case <-deadline:
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// NB-R2-1: a meeting that joins the authorization under way just as the only other meeting waiting for it ends keeps
// it polled. It joins under the lock that stopping the ask takes, so the ask is never stopped with a meeting still
// waiting on it. The hook ends the other meeting at the moment the lock is let go, deterministically: before the fix,
// the join registered after that moment, on an ask already stopped.
func TestAskOwnerJoinWhileTheLastOtherMeetingEnds(t *testing.T) {
	w, _, _, _ := newOwnerWorld(t)
	first, endFirst := context.WithCancel(t.Context())
	if _, err := w.svc.AskOwner(first, "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	waiters := func() int {
		w.svc.ownerMu.Lock()
		defer w.svc.ownerMu.Unlock()
		if w.svc.ownerAsk == nil {
			return -1
		}
		return len(w.svc.ownerAsk.waiters)
	}
	firstGone := func() bool { // the first meeting's place (the first one this service gave) is gone
		w.svc.ownerMu.Lock()
		defer w.svc.ownerMu.Unlock()
		if w.svc.ownerAsk == nil {
			return true
		}
		_, ok := w.svc.ownerAsk.waiters[1]
		return !ok
	}
	w.svc.ownerJoined = func() {
		endFirst()
		waitFor(t, "the first meeting to stop waiting", firstGone)
	}
	told := make(chan struct{}, 1)
	if !w.svc.AwaitOwner(t.Context(), "ou_owner", func() { told <- struct{}{} }) {
		t.Fatal("the second meeting found no authorization under way")
	}
	w.svc.ownerJoined = nil
	if n := waiters(); n != 1 {
		t.Fatalf("waiters = %d once the first meeting ended, want the one that joined (-1: the ask was stopped under it)", n)
	}
	w.ua.mu.Lock()
	w.ua.devicePoll = []larksyncwire.DevicePoll{{Status: larksyncwire.DeviceDone, Token: larksyncwire.Token{AccessToken: "acc-meet",
		RefreshToken: "ref-meet", ExpiresAt: w.now().Add(2 * time.Hour), OpenID: "ou_owner", TenantKey: "t1",
		Scopes: []string{MeetingScope, scopeOffline}}}}
	w.ua.mu.Unlock()
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the meeting that joined was never told the grant came in")
	}
}
