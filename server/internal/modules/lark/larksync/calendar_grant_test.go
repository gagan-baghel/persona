package larksync

import (
	"context"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/larksyncwire"
)

const calendarScope = "calendar:calendar:readonly"

// The calendar's ask and the meeting's share the owner's one grant: an ask under way for one scope is not shared by a
// caller that needs another (its page would not grant it), a new ask carries the scopes of the one under way, so
// whichever completes last leaves both granted, and a restart finds each by its scopes.
func TestOwnerAskIsSharedOnlyForItsScopes(t *testing.T) {
	w, begun, scopes, _ := newOwnerWorld(t)
	w.svc.ownerPoll = time.Hour
	meetingLink, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil)
	if err != nil {
		t.Fatal(err)
	}
	calendarLink, err := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, nil)
	if err != nil {
		t.Fatal(err)
	}
	if begun.Load() != 2 || calendarLink == "" || meetingLink == "" { // the fake gives every authorization the same page
		t.Fatalf("device authorizations begun = %d, want a second one for the calendar", begun.Load())
	}
	if !slices.Contains(*scopes, calendarScope) || !slices.Contains(*scopes, MeetingScope) || !slices.Contains(*scopes, scopeOffline) {
		t.Fatalf("the calendar's ask = %v, want the calendar's scope with the meeting's under way and offline_access", *scopes)
	}
	// A meeting now shares the calendar's ask, which asks for its scope too; another calendar ask shares it as well.
	if link, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil); err != nil || link != calendarLink {
		t.Fatalf("meeting ask after the calendar's = %q, %v; want the calendar's page", link, err)
	}
	if link, _ := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, nil); link != calendarLink || begun.Load() != 2 {
		t.Fatalf("second calendar ask = %q (%d begun), want the same page", link, begun.Load())
	}

	// After a restart the kept ask still says its scopes: the meeting's AwaitOwner joins it, a scope it lacks does not.
	again := NewService(w.host)
	again.userAuth, again.now, again.ownerPoll = w.svc.userAuth, w.now, time.Hour
	if _, ok := again.joinOwnerAsk(t.Context(), "ou_owner", "im:message:readonly", nil, 0); ok {
		t.Fatal("an ask was shared with a caller whose scope it does not ask for")
	}
	if !again.AwaitOwner(t.Context(), "ou_owner", nil) {
		t.Fatal("the meeting did not find the kept ask that asks for its scope")
	}
}

// An authorization an older hub kept names no scopes: it asked for the meeting's alone.
func TestOwnerAskKeptByAnOlderHubIsTheMeetings(t *testing.T) {
	w, _, _, _ := newOwnerWorld(t)
	w.svc.ownerPoll = time.Hour
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.change(context.Background(), func(st *syncState) error {
		st.binding(ownerAskKey).AuthScopes = nil
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	again := NewService(w.host)
	again.userAuth, again.now, again.ownerPoll = w.svc.userAuth, w.now, time.Hour
	if _, ok := again.joinOwnerAsk(t.Context(), "ou_owner", calendarScope, nil, 0); ok {
		t.Fatal("the calendar shared an older hub's ask that never asked for it")
	}
	if !again.AwaitOwner(t.Context(), "ou_owner", nil) {
		t.Fatal("the meeting did not find the older hub's ask")
	}
}

func TestCanAskOwner(t *testing.T) {
	w, _, _, _ := newOwnerWorld(t)
	if !w.svc.CanAskOwner(t.Context()) {
		t.Fatal("the device flow is offered here")
	}
	if (&Service{}).CanAskOwner(t.Context()) {
		t.Fatal("a service without its host asks nobody")
	}
	key, _ := w.adopt(t, larksyncwire.PrimaryBot, "ou_owner", "acc", "ref", time.Hour)
	if tok, ok, err := w.svc.OwnerToken(t.Context(), "ou_owner", calendarScope, ""); ok || tok != "" || err != nil {
		t.Fatalf("a grant without the calendar's scope gave %q %v %v", tok, ok, err)
	}
	if _, err := w.svc.change(context.Background(), func(st *syncState) error {
		st.binding(key).GrantedScopes = append(st.binding(key).GrantedScopes, calendarScope)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if tok, ok, err := w.svc.OwnerToken(t.Context(), "ou_owner", calendarScope, ""); !ok || tok != "acc" || err != nil {
		t.Fatalf("the calendar's grant = %q %v %v, want acc", tok, ok, err)
	}
}

// twoCodeAuth gives each device authorization a code of its own and completes each only when the test says so, with
// the scopes that authorization asked for (as Feishu grants them).
type twoCodeAuth struct {
	*fakeUserAuth
	mu     sync.Mutex
	begun  int
	scopes map[string][]string
	done   map[string]bool
	polls  map[string]int
	// holdFirst, when set, holds the first DeviceBegin's answer until it is closed.
	holdFirst chan struct{}
}

func (a *twoCodeAuth) DeviceBegin(_ context.Context, _ larksyncwire.App, scopes []string) (larksyncwire.DeviceChallenge, error) {
	a.mu.Lock()
	a.begun++
	n := a.begun
	code := fmt.Sprintf("device_%d", n)
	a.scopes[code] = slices.Clone(scopes)
	hold := a.holdFirst
	a.mu.Unlock()
	if n == 1 && hold != nil {
		<-hold // the first authorization's answer is late
	}
	return larksyncwire.DeviceChallenge{DeviceCode: code, URL: "https://accounts.example.com/device?code=" + code,
		UserCode: code, ExpiresIn: 300, Interval: 5}, nil
}

func (a *twoCodeAuth) begunCount() int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.begun
}

func (a *twoCodeAuth) DevicePoll(_ context.Context, _ larksyncwire.App, code string) (larksyncwire.DevicePoll, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.polls[code]++
	if !a.done[code] {
		return larksyncwire.DevicePoll{Status: larksyncwire.DevicePending}, nil
	}
	return larksyncwire.DevicePoll{Status: larksyncwire.DeviceDone, Token: larksyncwire.Token{AccessToken: "acc-" + code,
		RefreshToken: "ref-" + code, ExpiresAt: time.Now().Add(2 * time.Hour), OpenID: "ou_owner", TenantKey: "t1",
		Scopes: slices.Clone(a.scopes[code])}}, nil
}

func (a *twoCodeAuth) complete(code string) {
	a.mu.Lock()
	a.done[code] = true
	a.mu.Unlock()
}

func (a *twoCodeAuth) asked(code string) []string {
	a.mu.Lock()
	defer a.mu.Unlock()
	return slices.Clone(a.scopes[code])
}

func (a *twoCodeAuth) pollsOf(code string) int {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.polls[code]
}

func newTwoCodeWorld(t *testing.T) (*serviceWorld, *twoCodeAuth) {
	t.Helper()
	w := newServiceWorld(t)
	a := &twoCodeAuth{fakeUserAuth: w.ua, scopes: map[string][]string{}, done: map[string]bool{}, polls: map[string]int{}}
	w.svc.userAuth, w.svc.ownerPoll = a, 5*time.Millisecond
	return w, a
}

// grantHolds reports whether the owner's grant now holds every scope.
func grantHolds(t *testing.T, w *serviceWorld, scopes ...string) bool {
	t.Helper()
	for _, sc := range scopes {
		if _, ok, err := w.svc.OwnerToken(t.Context(), "ou_owner", sc, ""); err != nil || !ok {
			return false
		}
	}
	return true
}

// S6: a newer authorization that covers an older one replaces it. Asked meeting then calendar, the newer page is
// completed first and the older one afterwards: the meeting's caller is told by the newer grant, nothing polls the
// older code any more, and the grant keeps both scopes.
func TestNewerOwnerAskReplacesTheOlderOneItCovers(t *testing.T) {
	w, a := newTwoCodeWorld(t)
	meetingTold, calendarTold := make(chan struct{}, 1), make(chan struct{}, 1)
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, func() { meetingTold <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the meeting's ask to be polled", func() bool { return a.pollsOf("device_1") > 0 })
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, func() { calendarTold <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	if got := a.asked("device_2"); !slices.Contains(got, MeetingScope) || !slices.Contains(got, calendarScope) {
		t.Fatalf("the calendar's ask = %v, want it to cover the meeting's", got)
	}
	stoppedAt := a.pollsOf("device_1")
	a.complete("device_2")
	for name, told := range map[string]chan struct{}{"meeting": meetingTold, "calendar": calendarTold} {
		select {
		case <-told:
		case <-time.After(5 * time.Second):
			t.Fatalf("the %s's caller was not told the newer grant came in", name)
		}
	}
	if !grantHolds(t, w, MeetingScope, calendarScope) {
		t.Fatal("the grant does not hold both scopes after the newer authorization")
	}
	a.complete("device_1")              // the owner also completes the older page now
	<-time.After(50 * time.Millisecond) // ten poll intervals: a poller of the older code would have taken it by now
	if n := a.pollsOf("device_1"); n > stoppedAt+1 {
		t.Fatalf("the older code was polled %d more times after it was replaced", n-stoppedAt)
	}
	if !grantHolds(t, w, MeetingScope, calendarScope) {
		t.Fatal("completing the older page narrowed the grant")
	}
}

// S6, the other order: asked calendar then meeting, the older page completed first (nobody polls it any more) and the
// newer one afterwards: both callers are told and both scopes held.
func TestOlderOwnerAskCompletedFirstChangesNothing(t *testing.T) {
	w, a := newTwoCodeWorld(t)
	meetingTold, calendarTold := make(chan struct{}, 1), make(chan struct{}, 1)
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, func() { calendarTold <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, func() { meetingTold <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	if got := a.asked("device_2"); !slices.Contains(got, MeetingScope) || !slices.Contains(got, calendarScope) {
		t.Fatalf("the meeting's ask = %v, want it to cover the calendar's", got)
	}
	a.complete("device_1")
	<-time.After(50 * time.Millisecond) // ten poll intervals: the replaced code is not taken
	if grantHolds(t, w, calendarScope) {
		t.Fatal("the replaced older authorization was still taken")
	}
	a.complete("device_2")
	for name, told := range map[string]chan struct{}{"meeting": meetingTold, "calendar": calendarTold} {
		select {
		case <-told:
		case <-time.After(5 * time.Second):
			t.Fatalf("the %s's caller was not told", name)
		}
	}
	if !grantHolds(t, w, MeetingScope, calendarScope) {
		t.Fatal("the grant does not hold both scopes")
	}
}

// OwnerAskLink gives the page of an authorization that asks for the scope and is open, here or kept for a restart,
// until it runs out.
func TestOwnerAskLink(t *testing.T) {
	w, _ := newTwoCodeWorld(t)
	w.svc.ownerPoll = time.Hour
	if _, ok := w.svc.OwnerAskLink(t.Context(), "ou_owner", calendarScope); ok {
		t.Fatal("open before any ask")
	}
	asked, err := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, nil)
	if err != nil {
		t.Fatal(err)
	}
	if link, ok := w.svc.OwnerAskLink(t.Context(), "ou_owner", calendarScope); !ok || link != asked {
		t.Fatalf("the owner's open ask = %q %v, want its page %q", link, ok, asked)
	}
	if _, ok := w.svc.OwnerAskLink(t.Context(), "ou_other", calendarScope); ok {
		t.Fatal("reported for someone else")
	}
	if _, ok := w.svc.OwnerAskLink(t.Context(), "ou_owner", "im:message:readonly"); ok {
		t.Fatal("open for a scope it does not ask for")
	}
	again := NewService(w.host)
	again.userAuth, again.now = w.svc.userAuth, w.now
	if link, ok := again.OwnerAskLink(t.Context(), "ou_owner", calendarScope); !ok || link != asked {
		t.Fatalf("a restarted hub reads the kept ask's page as %q %v, want %q", link, ok, asked)
	}
	w.advance(6 * time.Minute)
	if _, ok := again.OwnerAskLink(t.Context(), "ou_owner", calendarScope); ok {
		t.Fatal("still open after it ran out")
	}
}

// F1: the picker reloaded in an authorization's last 2 minutes (when AskOwner would replace it) reads its page and
// starts nothing: no second device code, and the page the owner is on is still polled and completes it.
func TestOwnerAskLinkInItsLastMinutesStartsNothing(t *testing.T) {
	w, a := newTwoCodeWorld(t)
	told := make(chan struct{}, 1)
	asked, err := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, func() { told <- struct{}{} })
	if err != nil {
		t.Fatal(err)
	}
	w.advance(4 * time.Minute) // 1 of its 5 minutes left: under ownerShareMin
	for range 3 {
		if link, ok := w.svc.OwnerAskLink(t.Context(), "ou_owner", calendarScope); !ok || link != asked {
			t.Fatalf("reload = %q %v, want the open page %q", link, ok, asked)
		}
	}
	if n := a.begunCount(); n != 1 {
		t.Fatalf("device authorizations begun = %d, want the one the owner is on", n)
	}
	before := a.pollsOf("device_1")
	waitFor(t, "the open page to be polled on", func() bool { return a.pollsOf("device_1") > before })
	a.complete("device_1")
	select {
	case <-told:
	case <-time.After(5 * time.Second):
		t.Fatal("the page the owner completed was not polled to the end")
	}
	if !grantHolds(t, w, calendarScope) {
		t.Fatal("the grant does not hold the calendar")
	}
}

// F4: two authorizations asked at once for different scopes (the meeting's and the calendar's) start one after the
// other: the second asks for the first's scopes too and replaces it, so one page grants both and both callers hear it.
func TestOwnerAsksStartedAtOnceCoverEachOther(t *testing.T) {
	w, a := newTwoCodeWorld(t)
	a.holdFirst = make(chan struct{})
	meetingTold, calendarTold := make(chan struct{}, 1), make(chan struct{}, 1)
	errs := make(chan error, 2)
	go func() {
		_, err := w.svc.AskOwner(t.Context(), "ou_owner", MeetingScope, func() { meetingTold <- struct{}{} })
		errs <- err
	}()
	waitFor(t, "the meeting's ask to begin", func() bool { return a.begunCount() == 1 })
	go func() {
		_, err := w.svc.AskOwner(t.Context(), "ou_owner", calendarScope, func() { calendarTold <- struct{}{} })
		errs <- err
	}()
	// The calendar's ask may not begin while the meeting's has not answered yet.
	deadline := time.After(100 * time.Millisecond)
	for waiting := true; waiting; {
		select {
		case <-deadline:
			waiting = false
		case <-time.After(2 * time.Millisecond):
			if a.begunCount() > 1 {
				t.Fatal("a second authorization began beside the one under way")
			}
		}
	}
	close(a.holdFirst)
	for range 2 {
		if err := <-errs; err != nil {
			t.Fatal(err)
		}
	}
	if got := a.asked("device_2"); !slices.Contains(got, MeetingScope) || !slices.Contains(got, calendarScope) {
		t.Fatalf("the second authorization asked for %v, want both scopes", got)
	}
	a.complete("device_2")
	for _, ch := range []chan struct{}{meetingTold, calendarTold} {
		select {
		case <-ch:
		case <-time.After(5 * time.Second):
			t.Fatal("a caller was not told when the page granting both was completed")
		}
	}
	if !grantHolds(t, w, MeetingScope, calendarScope) {
		t.Fatal("the grant does not hold both scopes")
	}
}
