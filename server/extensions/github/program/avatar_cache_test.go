package program

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
)

func avatarTLSServer(t *testing.T, holdPath string) (*httptest.Server, *heldAnswer, func() []string) {
	t.Helper()
	var mu sync.Mutex
	var paths []string
	var held *heldAnswer
	var let func()
	if holdPath != "" {
		held = &heldAnswer{entered: make(chan struct{}), release: make(chan struct{})}
		let = held.let
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		h := held
		if h != nil && r.URL.Path == holdPath {
			held = nil
		} else {
			h = nil
		}
		mu.Unlock()
		if h != nil {
			close(h.entered)
			select {
			case <-h.release:
			case <-r.Context().Done():
				return
			}
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG" + r.URL.Path))
	}))
	t.Cleanup(srv.Close)
	if let != nil {
		t.Cleanup(let) // LIFO: release any blocked handler before srv.Close waits on it
	}
	return srv, held, func() []string {
		mu.Lock()
		defer mu.Unlock()
		return append([]string(nil), paths...)
	}
}

func avatarCacheSnapshot(c *connector) map[string]string {
	c.etags.mu.Lock()
	defer c.etags.mu.Unlock()
	out := make(map[string]string, len(c.etags.avatars))
	for k, v := range c.etags.avatars {
		out[k] = v.url
	}
	return out
}

func readCount(f *twoAccounts, login, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.reads[login+" "+path]
}

func TestAvatarCacheEvictsLRUAtCap(t *testing.T) {
	img, _, fetched := avatarTLSServer(t, "")
	f := newTwoAccounts(t)
	c := f.connector(t, tokenA)
	c.client = img.Client()
	ctx := context.Background()
	boundCtx := gh.AsEpoch(ctx, c.current().Epoch())

	for i := range avatarKeep {
		login := fmt.Sprintf("user-%04d", i)
		ref := c.avatarRef(boundCtx, login, fmt.Sprintf("%s/a/%s?v=4", img.URL, login))
		if ref != "avatar:"+login+":4" {
			t.Fatalf("avatarRef(%s) = %q", login, ref)
		}
	}
	snap := avatarCacheSnapshot(c)
	if len(snap) != avatarKeep {
		t.Fatalf("cached avatars = %d, want %d", len(snap), avatarKeep)
	}

	// Updating an existing login refreshes its recency without evicting another entry.
	updatedURL := img.URL + "/a/user-0000-new?v=5"
	if ref := c.avatarRef(boundCtx, "user-0000", updatedURL); ref != "avatar:user-0000:5" {
		t.Fatalf("updated avatarRef = %q", ref)
	}
	snap = avatarCacheSnapshot(c)
	if len(snap) != avatarKeep || snap["user-0000"] != updatedURL {
		t.Fatalf("after update: len=%d user-0000=%q", len(snap), snap["user-0000"])
	}

	// A cache hit in Media refreshes recency, so user-0002 becomes the least recently used entry.
	m, err := c.Media(ctx, "avatar:user-0001:4")
	if err != nil || mediaText(t, m) != "\x89PNG/a/user-0001" {
		t.Fatalf("Media(user-0001) = %+v %v", m, err)
	}
	if readCount(f, loginA, "/users/user-0001") != 0 {
		t.Fatalf("Media cache hit unexpectedly called /users/user-0001")
	}

	// Inserting one more login must deterministically evict user-0002 while keeping user-0000 and user-0001.
	c.avatarRef(boundCtx, "user-extra-0", img.URL+"/a/user-extra-0?v=4")
	snap = avatarCacheSnapshot(c)
	if len(snap) != avatarKeep {
		t.Fatalf("len after single eviction = %d, want %d", len(snap), avatarKeep)
	}
	if _, ok := snap["user-0002"]; ok {
		t.Fatalf("expected user-0002 (LRU) to be evicted")
	}
	if snap["user-0000"] != updatedURL {
		t.Fatalf("expected recently updated user-0000 to stay cached, got %q", snap["user-0000"])
	}
	if _, ok := snap["user-0001"]; !ok {
		t.Fatalf("expected Media-touched user-0001 to stay cached")
	}
	if _, ok := snap["user-extra-0"]; !ok {
		t.Fatalf("expected newly inserted user-extra-0 to be cached")
	}

	// Media fallback lookup at cap also caches the new login and evicts the next LRU entry (user-0003).
	f.mu.Lock()
	f.visible[loginA]["/users/lookup-user"] = `{"login":"lookup-user","avatar_url":"` + img.URL + `/a/lookup-user?v=4"}`
	f.mu.Unlock()
	m, err = c.Media(ctx, "avatar:lookup-user:4")
	if err != nil || mediaText(t, m) != "\x89PNG/a/lookup-user" {
		t.Fatalf("Media(lookup-user) = %+v %v", m, err)
	}
	snap = avatarCacheSnapshot(c)
	if len(snap) != avatarKeep {
		t.Fatalf("len after Media fallback eviction = %d, want %d", len(snap), avatarKeep)
	}
	if _, ok := snap["user-0003"]; ok {
		t.Fatalf("expected user-0003 (next LRU) to be evicted by Media fallback")
	}
	if snap["lookup-user"] != img.URL+"/a/lookup-user?v=4" {
		t.Fatalf("expected lookup-user to be cached, got %q", snap["lookup-user"])
	}

	// Additional distinct logins never grow the cache beyond avatarKeep.
	for i := 1; i <= 60; i++ {
		login := fmt.Sprintf("user-extra-%d", i)
		c.avatarRef(boundCtx, login, fmt.Sprintf("%s/a/%s?v=4", img.URL, login))
		c.etags.mu.Lock()
		n := len(c.etags.avatars)
		c.etags.mu.Unlock()
		if n > avatarKeep {
			t.Fatalf("avatar cache exceeded cap after %s: %d > %d", login, n, avatarKeep)
		}
	}
	if len(fetched()) != 2 {
		t.Fatalf("expected 2 avatar image fetches, got %v", fetched())
	}
}

func TestAvatarRefAndThreadPersonDoNotPolluteNewEpoch(t *testing.T) {
	img, _, _ := avatarTLSServer(t, "")
	f := newTwoAccounts(t)
	c := f.connector(t, tokenA)
	c.client = img.Client()
	ctx := context.Background()

	epochA := c.current().Epoch()
	ctxA := gh.AsEpoch(ctx, epochA)
	c.avatarRef(ctxA, "shared", img.URL+"/a/shared?v=4")
	if got := avatarCacheSnapshot(c)["shared"]; got != img.URL+"/a/shared?v=4" {
		t.Fatalf("account A cached avatar = %q", got)
	}

	switchTo(c, tokenB)
	if snap := avatarCacheSnapshot(c); len(snap) != 0 {
		t.Fatalf("account switch did not clear avatar cache: %v", snap)
	}

	// Stale epoch writes from avatarRef, threadPerson, and unbound contexts must not populate epoch B.
	if ref := c.avatarRef(ctxA, "shared", img.URL+"/a/stale?v=4"); ref != "avatar:shared:4" {
		t.Fatalf("stale avatarRef returned %q", ref)
	}
	if tp := c.threadPerson(ctxA, person{Login: "carol", AvatarURL: img.URL + "/a/carol?v=4"}); tp.Avatar != "avatar:carol:4" {
		t.Fatalf("stale threadPerson avatar = %q", tp.Avatar)
	}
	if ref := c.avatarRef(ctx, "unbound-user", img.URL+"/a/unbound?v=4"); ref != "avatar:unbound-user:4" {
		t.Fatalf("unbound avatarRef returned %q", ref)
	}
	if snap := avatarCacheSnapshot(c); len(snap) != 0 {
		t.Fatalf("stale or unbound writes polluted epoch B avatar cache: %v", snap)
	}

	// Account B populates its own entry; a later stale write from epoch A must not overwrite it.
	ctxB := gh.AsEpoch(ctx, c.current().Epoch())
	c.avatarRef(ctxB, "shared", img.URL+"/b/shared?v=4")
	c.threadPerson(ctxA, person{Login: "shared", AvatarURL: img.URL + "/a/overwrite?v=4"})
	if got := avatarCacheSnapshot(c)["shared"]; got != img.URL+"/b/shared?v=4" {
		t.Fatalf("stale epoch A write overwrote epoch B avatar: got %q", got)
	}

	// In-flight Thread read across account switch must fail and leave epoch B's avatar cache clean.
	f.mu.Lock()
	f.visible[loginA][issue12] = `{"title":"as A","state":"open","user":{"login":"author-a","avatar_url":"` + img.URL + `/a/author?v=4"},"created_at":"` + t1 + `"}`
	f.visible[loginA][issue12+"/comments"] = `[{"id":1,"user":{"login":"commenter-a","avatar_url":"` + img.URL + `/a/commenter?v=4"},"body":"hi","created_at":"` + t1 + `","updated_at":"` + t1 + `"}]`
	f.visible[loginA][issue12+"/events"] = `[]`
	f.mu.Unlock()
	switchTo(c, tokenA)
	held := f.hold(t, tokenA, issue12+"/comments")
	threadErr := make(chan error, 1)
	go func() {
		_, err := c.Thread(ctx, thread12, "", 20)
		threadErr <- err
	}()
	await(t, held.entered, "account A Thread comments request")
	switchTo(c, tokenB)
	held.let()
	if err := await(t, threadErr, "in-flight Thread to finish"); !errors.Is(err, gh.ErrAccountChanged) {
		t.Fatalf("in-flight Thread across switch = %v, want gh.ErrAccountChanged", err)
	}
	if snap := avatarCacheSnapshot(c); len(snap) != 0 {
		t.Fatalf("in-flight Thread left stale avatars in epoch B: %v", snap)
	}
}

func TestMediaDoesNotUseOldAccountAvatarCacheAcrossSwitch(t *testing.T) {
	setup := func(t *testing.T, holdImgPath string) (*twoAccounts, *connector, *httptest.Server, *heldAnswer, func() []string) {
		t.Helper()
		img, held, fetched := avatarTLSServer(t, holdImgPath)
		f := newTwoAccounts(t)
		f.mu.Lock()
		f.visible[loginA]["/users/shared"] = `{"login":"shared","avatar_url":"` + img.URL + `/a/shared?v=4"}`
		f.visible[loginB]["/users/shared"] = `{"login":"shared","avatar_url":"` + img.URL + `/b/shared?v=4"}`
		f.visible[loginA][api7] = `{"title":"as A"}`
		f.visible[loginB][api7] = `{"title":"as B"}`
		f.mu.Unlock()
		c := f.connector(t, tokenA, tokenB)
		c.client = img.Client()
		return f, c, img, held, fetched
	}

	t.Run("switch resets cache and fetches new account avatar", func(t *testing.T) {
		f, c, img, _, _ := setup(t, "")
		ctx := context.Background()
		c.avatarRef(gh.AsEpoch(ctx, c.current().Epoch()), "shared", img.URL+"/a/shared?v=4")

		m, err := c.Media(ctx, "avatar:shared:4")
		if err != nil || mediaText(t, m) != "\x89PNG/a/shared" {
			t.Fatalf("Media as A = %+v %v", m, err)
		}
		if readCount(f, loginA, "/users/shared") != 0 {
			t.Fatalf("expected cache hit for A, got %d /users/shared reads", readCount(f, loginA, "/users/shared"))
		}

		switchTo(c, tokenB)
		m, err = c.Media(ctx, "avatar:shared:4")
		if err != nil || mediaText(t, m) != "\x89PNG/b/shared" {
			t.Fatalf("Media as B = %+v %v", m, err)
		}
		if readCount(f, loginB, "/users/shared") != 1 {
			t.Fatalf("expected 1 fallback /users/shared read for B, got %d", readCount(f, loginB, "/users/shared"))
		}

		// Subsequent read as B hits B's newly populated avatar cache.
		m, err = c.Media(ctx, "avatar:shared:4")
		if err != nil || mediaText(t, m) != "\x89PNG/b/shared" {
			t.Fatalf("second Media as B = %+v %v", m, err)
		}
		if readCount(f, loginB, "/users/shared") != 1 {
			t.Fatalf("expected cache hit on second Media as B, got %d reads", readCount(f, loginB, "/users/shared"))
		}
	})

	t.Run("a token refresh cannot serve an old cached avatar", func(t *testing.T) {
		f, c, img, _, fetched := setup(t, "")
		ctx := context.Background()
		c.avatarRef(gh.AsEpoch(ctx, c.current().Epoch()), "shared", img.URL+"/a/shared?v=4")

		// A tool read verifies the refreshed credential before returning.
		stale := gh.AsEpoch(ctx, c.current().Epoch())
		f.revoke(tokenA)
		var it struct {
			Title string `json:"title"`
		}
		if _, _, err := c.read(ctx, http.MethodGet, api7, nil, &it); err != nil || it.Title != "as B" {
			t.Fatalf("tool read after token swap = %q %v", it.Title, err)
		}

		if _, err := c.Media(stale, "avatar:shared:4"); !errors.Is(err, gh.ErrAccountChanged) {
			t.Fatalf("stale media after refresh: %v", err)
		}
		if got := fetched(); len(got) != 0 {
			t.Fatalf("Media fetched old account avatar before verifying account: %v", got)
		}

		// Next Media call runs under account B's epoch and serves B's avatar.
		m, err := c.Media(ctx, "avatar:shared:4")
		if err != nil || mediaText(t, m) != "\x89PNG/b/shared" {
			t.Fatalf("Media retry as B = %+v %v", m, err)
		}
	})

	t.Run("restart before check restores epoch and rejects stale account", func(t *testing.T) {
		img, _, fetched := avatarTLSServer(t, "")
		f := newTwoAccounts(t)
		f.mu.Lock()
		f.visible[loginA]["/users/shared"] = `{"login":"shared","avatar_url":"` + img.URL + `/a/shared?v=4"}`
		f.visible[loginB]["/users/shared"] = `{"login":"shared","avatar_url":"` + img.URL + `/b/shared?v=4"}`
		f.mu.Unlock()
		kept := &checkpoints{}

		c1 := f.connectorWith(t, kept, tokenA)
		switchTo(c1, tokenB) // persists loginB, epoch 1

		// New process starts with tokenA (switched while stopped), before check or restore has run.
		c2, _ := f.session(t, kept, tokenA)
		c2.client = img.Client()
		ctx := context.Background()
		if _, err := c2.Media(ctx, "avatar:shared:4"); !errors.Is(err, gh.ErrAccountChanged) {
			t.Fatalf("Media after restart to another account = %v, want gh.ErrAccountChanged", err)
		}
		if got := fetched(); len(got) != 0 {
			t.Fatalf("unexpected image fetch during epoch transition: %v", got)
		}
		m, err := c2.Media(ctx, "avatar:shared:4")
		if err != nil || mediaText(t, m) != "\x89PNG/a/shared" {
			t.Fatalf("Media as A after restore = %+v %v", m, err)
		}
	})

	t.Run("stale bound context rejected without network", func(t *testing.T) {
		f, c, _, _, fetched := setup(t, "")
		ctx := context.Background()
		staleCtx := gh.AsEpoch(ctx, c.current().Epoch())
		switchTo(c, tokenB)

		if _, err := c.Media(staleCtx, "avatar:shared:4"); !errors.Is(err, gh.ErrAccountChanged) {
			t.Fatalf("Media with stale bound epoch = %v, want gh.ErrAccountChanged", err)
		}
		if len(fetched()) != 0 || readCount(f, loginB, "/users/shared") != 0 {
			t.Fatalf("stale bound Media made network calls: fetched=%v reads=%d", fetched(), readCount(f, loginB, "/users/shared"))
		}
	})

	t.Run("account switch during avatar fetch drops response and cache write", func(t *testing.T) {
		_, c, _, held, _ := setup(t, "/a/shared")
		ctx := context.Background()

		resCh := make(chan error, 1)
		go func() {
			_, err := c.Media(ctx, "avatar:shared:4")
			resCh <- err
		}()
		await(t, held.entered, "Media image request for A")
		switchTo(c, tokenB)
		held.let()

		if err := await(t, resCh, "in-flight Media to finish"); !errors.Is(err, gh.ErrAccountChanged) {
			t.Fatalf("in-flight Media across switch = %v, want gh.ErrAccountChanged", err)
		}
		if snap := avatarCacheSnapshot(c); len(snap) != 0 {
			t.Fatalf("in-flight Media polluted B's avatar cache: %v", snap)
		}
	})

	t.Run("same-account refresh still serves avatar", func(t *testing.T) {
		img, _, _ := avatarTLSServer(t, "")
		f := newTwoAccounts(t)
		f.mu.Lock()
		f.visible[loginA]["/users/shared"] = `{"login":"shared","avatar_url":"` + img.URL + `/a/shared?v=4"}`
		f.visible[loginA][api7] = `{"title":"as A"}`
		f.mu.Unlock()
		c := f.connector(t, tokenA, tokenA2)
		c.client = img.Client()
		ctx := context.Background()
		c.avatarRef(gh.AsEpoch(ctx, c.current().Epoch()), "shared", img.URL+"/a/shared?v=4")

		f.revoke(tokenA)
		var it struct {
			Title string `json:"title"`
		}
		if _, _, err := c.read(ctx, http.MethodGet, api7, nil, &it); err != nil {
			t.Fatalf("same-account refresh read: %v", err)
		}
		m, err := c.Media(ctx, "avatar:shared:4")
		if err != nil || mediaText(t, m) != "\x89PNG/a/shared" {
			t.Fatalf("Media after same-account refresh = %+v %v", m, err)
		}
	})

	t.Run("logout does not serve previously cached avatar", func(t *testing.T) {
		img, _, fetched := avatarTLSServer(t, "")
		f := newTwoAccounts(t)
		d := &deviceWeb{}
		c := f.deviceConnector(t, d, tokenA)
		c.client = img.Client()
		ctx := context.Background()
		c.avatarRef(gh.AsEpoch(ctx, c.current().Epoch()), "shared", img.URL+"/a/shared?v=4")

		if _, err := c.logout(ctx, wire.ConnectorParams{}); err != nil {
			t.Fatal(err)
		}
		if _, err := c.Media(ctx, "avatar:shared:4"); err == nil {
			t.Fatalf("Media succeeded after Logout using cached avatar")
		}
		if got := fetched(); len(got) != 0 {
			t.Fatalf("Media fetched cached avatar after Logout: %v", got)
		}
	})
}

func TestAvatarCacheConcurrentAccountSwitchRace(t *testing.T) {
	img, _, _ := avatarTLSServer(t, "")
	f := newTwoAccounts(t)
	setupAccount := func(login, tag string) {
		f.mu.Lock()
		defer f.mu.Unlock()
		av := img.URL + "/" + tag + "/shared?v=4"
		ownerAv := img.URL + "/" + tag + "/owner?v=4"
		f.visible[login]["/users/shared"] = `{"login":"shared","avatar_url":"` + av + `"}`
		f.visible[login][issue12] = `{"title":"as ` + tag + `","state":"open","user":{"login":"shared","avatar_url":"` + av + `"},"pull_request":{},"created_at":"` + t1 + `"}`
		f.visible[login][issue12+"/events"] = `[]`
		f.visible[login][api12] = `{"title":"as ` + tag + `","state":"open","user":{"login":"shared","avatar_url":"` + av + `"},"head":{"ref":"feat","sha":"abc"},"base":{"ref":"main"}}`
		f.visible[login][api7] = `{"title":"own issue ` + tag + `","state":"open","user":{"login":"` + login + `","avatar_url":"` + av + `"},"comments":0}`
		f.visible[login][repoPath+"/commits/abc/check-runs"] = `{"check_runs":[]}`
		f.feeds[login] = `[{"id":"1","reason":"review_requested","updated_at":"` + t1 + `","subject":{"title":"PR","url":"https://api.github.com` + api12 + `","type":"PullRequest"},"repository":{"full_name":"example-org/example-repo","html_url":"https://github.com/example-org/example-repo","owner":{"login":"org-owner","avatar_url":"` + ownerAv + `"}}},` +
			`{"id":"2","reason":"author","updated_at":"` + t1 + `","subject":{"title":"Own Issue","url":"https://api.github.com` + api7 + `","type":"Issue"},"repository":{"full_name":"example-org/example-repo","html_url":"https://github.com/example-org/example-repo","owner":{"login":"org-owner","avatar_url":"` + ownerAv + `"}}}]`
	}
	setupAccount(loginA, "a")
	setupAccount(loginB, "b")

	c := f.connector(t, tokenA)
	c.client = img.Client()
	ctx := context.Background()
	wantTag := map[string]string{loginA: "a", loginB: "b"}

	stop := make(chan struct{})
	mediaEpoch := make(chan uint64, 1)
	wrong := make(chan string, 8)
	fail := func(msg string) {
		select {
		case wrong <- msg:
		default:
		}
	}

	var wg sync.WaitGroup
	wg.Add(4)

	// Thread reader + avatarRef / threadPerson writers across epochs.
	go func() {
		defer wg.Done()
		for i := 0; ; i++ {
			select {
			case <-stop:
				return
			default:
			}
			_, _ = c.Thread(ctx, thread12, "", 20)
			// Also stress epoch-bound avatarRef & eviction under concurrent switches.
			c.mu.Lock()
			acct, ep := c.acct.Login(), c.acct.Epoch()
			c.mu.Unlock()
			if tag := wantTag[acct]; tag != "" {
				login := fmt.Sprintf("stress-%d", i%(avatarKeep+32))
				c.threadPerson(gh.AsEpoch(ctx, ep), person{
					Login:     login,
					AvatarURL: fmt.Sprintf("%s/%s/%s?v=4", img.URL, tag, login),
				})
			}
		}
	}()

	// Inbox poller exercising rowAvatar / ownerAvatar.
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			_, _, _ = c.poller().Poll(ctx)
		}
	}()

	// Media readers verifying no cross-account avatar is ever served.
	for range 2 {
		go func() {
			defer wg.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				c.mu.Lock()
				beforeEpoch, beforeAcct, beforeKnown := c.acct.Epoch(), c.acct.Login(), c.acct.Known()
				c.mu.Unlock()
				m, err := c.Media(ctx, "avatar:shared:4")
				afterEpoch := c.current().Epoch()
				if err != nil || !beforeKnown || beforeAcct == "" || beforeEpoch != afterEpoch {
					continue
				}
				want := "\x89PNG/" + wantTag[beforeAcct] + "/shared"
				if mediaText(t, m) != want {
					fail(fmt.Sprintf("Media as %s (epoch %d) returned %q, want %q", beforeAcct, beforeEpoch, mediaText(t, m), want))
				}
				select {
				case mediaEpoch <- afterEpoch:
				default:
				}
			}
		}()
	}

	const rounds = 40
	for i := range rounds {
		switchTo(c, []string{tokenB, tokenA}[i%2])
		wantEpoch := c.current().Epoch()
		for {
			if got := await(t, mediaEpoch, "Media read under switched account"); got >= wantEpoch {
				break
			}
		}
	}

	close(stop)
	wg.Wait()
	close(wrong)
	for msg := range wrong {
		t.Error(msg)
	}

	finalAcct := accountStatus(c).Account
	wantPrefix := img.URL + "/" + wantTag[finalAcct] + "/"
	snap := avatarCacheSnapshot(c)
	if len(snap) > avatarKeep {
		t.Fatalf("avatar cache size %d exceeded cap %d", len(snap), avatarKeep)
	}
	for login, rawURL := range snap {
		if !strings.HasPrefix(rawURL, wantPrefix) {
			t.Errorf("avatar cache entry %q=%q belongs to another account (final account %s)", login, rawURL, finalAcct)
		}
	}
}
