package program

import (
	"cmp"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
	ghwire "github.com/nwverse/persona/server/extensions/github/internal/wire"
)

// A pull request or issue opened in the app as GitHub's own thread:
// its header (state, author, labels, branches, description) and its timeline, a page at a time, newest page first:
// comments, reviews, comments on lines with the diff before them, CI checks (a failure with the end of its log) and
// the gray lines of what happened (labeled, merged, renamed). Every list is read with If-None-Match: GitHub answers
// 304 for what has not changed, which costs nothing of the hour's requests.

const (
	threadListPages = 5                // retain the newest 500 comments, reviews or events per list
	threadFresh     = 15 * time.Second // a list read this recently is not asked again (the next page of the same thread)
	etagKeep        = 400              // answers kept for If-None-Match
	avatarKeep      = 400              // avatar URLs kept for Media
	hunkLines       = 6                // lines of the diff shown above a comment on a line
	checkLogTail    = 8 << 10          // the end of a failed check's log
)

// etagCache keeps GitHub's answers by path with their ETag, the least recently used going first.
type etagCache struct {
	mu          sync.Mutex
	m           map[string]*etagEntry
	reads       uint64            // request admission order, shared by discovery, tail pages and forget
	forgotten   map[string]uint64 // per-thread prefix invalidated at cut; reads admitted before cut cannot repopulate m
	forgotFloor uint64            // highest cut evicted from forgotten so bounded eviction never lets stale reads back in
	logs        map[int64]string  // failed checks' log tails, by job id (a finished job's log does not change)
	// avatars: a login's avatar URL, as the lists gave it, for Media, bounded by avatarKeep (LRU).
	avatars   map[string]avatarEntry
	avatarSeq uint64
	// epoch is the account epoch (account.go) the answers were read under: one account's are never kept for,
	// or served to, another (reset).
	epoch uint64
}

type avatarEntry struct {
	url  string
	used uint64
}

// reset drops everything kept, for the account of epoch: what one account may read says nothing of what another
// may, and GitHub's 304 only says the answer has not changed, not that this token may see it. A read still in
// flight belongs to the epoch before: it finds the epoch moved and neither serves nor keeps its answer
// (cachedPageSince, checkLog, putAvatar, Media). c.mu is held (adopt).
func (e *etagCache) reset(epoch uint64) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.m, e.forgotten, e.forgotFloor, e.logs, e.avatars, e.avatarSeq, e.epoch = nil, nil, 0, nil, nil, 0, epoch
}

// putAvatar keeps login's avatar URL for Media under epoch, evicting the least recently used login past avatarKeep.
// Writes from an earlier epoch are dropped so an in-flight read cannot pollute another account's cache.
func (e *etagCache) putAvatar(epoch uint64, login, address string) {
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.epoch != epoch {
		return
	}
	e.putAvatarLocked(login, address)
}

func (e *etagCache) putAvatarLocked(login, address string) {
	if login == "" || address == "" {
		return
	}
	if e.avatars == nil {
		e.avatars = map[string]avatarEntry{}
	}
	e.avatarSeq++
	e.avatars[login] = avatarEntry{url: address, used: e.avatarSeq}
	for len(e.avatars) > avatarKeep {
		var oldest string
		var oldestUsed uint64
		hasOldest := false
		for k, v := range e.avatars {
			if !hasOldest || v.used < oldestUsed {
				oldest, oldestUsed, hasOldest = k, v.used, true
			}
		}
		delete(e.avatars, oldest)
	}
}

func (e *etagCache) avatarLocked(login string) string {
	entry, ok := e.avatars[login]
	if !ok {
		return ""
	}
	e.avatarSeq++
	entry.used = e.avatarSeq
	e.avatars[login] = entry
	return entry.url
}

type etagEntry struct {
	etag string
	link string // pagination belongs to the representation, including on fresh and 304 reads
	body []byte
	at   time.Time // response completion, for threadFresh
	used time.Time
	read uint64 // admission order of the request that validated this representation
}

// cachedGet reads path into out like Get, asking with If-None-Match for what it read before and not asking at all
// within threadFresh.
func (c *connector) cachedGet(ctx context.Context, path string, out any) error {
	_, err := c.cachedPage(ctx, path, out, false)
	return err
}

// discover requires current pagination metadata on revalidation. An unchanged first-page
// body can have a new last page; a 304 without Link cannot confirm the old page count.
func (c *connector) cachedPage(ctx context.Context, path string, out any, discover bool) (string, error) {
	link, _, err := c.cachedPageSince(ctx, path, out, discover, 0)
	return link, err
}

// Discovery establishes the earliest acceptable request admission for its tail
// pages. Completion times cannot order reads: an older partial tail can finish late.
func (c *connector) cachedPageSince(ctx context.Context, path string, out any, discover bool, freshSince uint64) (string, uint64, error) {
	if err := ctx.Err(); err != nil {
		return "", 0, err
	}
	known := c.current().Known() // before e.mu: c.mu is never taken under it (adopt)
	e := &c.etags
	e.mu.Lock()
	// The read is one account's from here on: what it finds kept, the request (asEpoch) and what it keeps.
	epoch, bound := gh.BoundEpoch(ctx)
	if !bound {
		epoch = e.epoch
		ctx = gh.AsEpoch(ctx, epoch)
	} else if epoch != e.epoch {
		e.mu.Unlock()
		return "", 0, gh.ErrAccountChanged
	}
	old := e.m[path]
	var hdr http.Header
	if old != nil {
		old.used = time.Now()
		if known && time.Since(old.at) < threadFresh && old.read >= freshSince {
			body, link, read := old.body, old.link, old.read
			e.mu.Unlock()
			return link, read, gh.DecodeBody(path, body, out)
		}
		hdr = http.Header{"If-None-Match": {old.etag}}
	}
	e.reads++
	read := e.reads
	e.mu.Unlock()
	var body []byte
	code, h, err := c.request(ctx, http.MethodGet, path, hdr, nil, &body)
	if err != nil {
		return "", 0, err
	}
	if discover && code == http.StatusNotModified && h.Values("Link") == nil {
		// One unconditional discovery read is bounded independently of thread size.
		e.mu.Lock()
		if e.epoch != epoch {
			e.mu.Unlock()
			return "", 0, gh.ErrAccountChanged
		}
		e.reads++
		read = e.reads
		e.mu.Unlock()
		code, h, err = c.request(ctx, http.MethodGet, path, nil, nil, &body)
		if err != nil {
			return "", 0, err
		}
	}
	link := strings.Join(h.Values("Link"), ", ")
	tag := h.Get("ETag")
	if code == http.StatusNotModified && old != nil {
		// Published representations are immutable; a delayed 304 belongs to the body
		// and metadata captured when its conditional request was admitted.
		body = old.body
		if h.Values("Link") == nil {
			link = old.link
		}
		if tag == "" {
			tag = old.etag
		}
	}
	at := time.Now()
	e.mu.Lock()
	if e.epoch != epoch {
		// The account changed while GitHub answered: the answer is the account before's.
		e.mu.Unlock()
		return "", 0, gh.ErrAccountChanged
	}
	if e.m == nil {
		e.m = map[string]*etagEntry{}
	}
	// Never let an older or pre-forget in-flight response overwrite or repopulate the cache.
	if !e.wasForgottenLocked(path, read) {
		if current := e.m[path]; current == nil || current.read <= read {
			if tag != "" {
				e.m[path] = &etagEntry{etag: tag, link: link, body: body, at: at, used: at, read: read}
				if len(e.m) > etagKeep {
					oldest := ""
					for k, v := range e.m {
						if oldest == "" || v.used.Before(e.m[oldest].used) {
							oldest = k
						}
					}
					delete(e.m, oldest)
				}
			} else {
				// A new response without an ETag must not leave an older tagged body fresh.
				delete(e.m, path)
			}
		}
	}
	e.mu.Unlock()
	return link, read, gh.DecodeBody(path, body, out)
}

func hasThreadCachePrefix(path, prefix string) bool {
	return path == prefix || strings.HasPrefix(path, prefix+"/") || strings.HasPrefix(path, prefix+"?")
}

func (e *etagCache) wasForgottenLocked(path string, read uint64) bool {
	if read < e.forgotFloor {
		return true
	}
	for p, cut := range e.forgotten {
		if read < cut && hasThreadCachePrefix(path, p) {
			return true
		}
	}
	return false
}

// forget drops what is kept for repo's PR / issue number: a comment was just posted, the page reads it again.
func (c *connector) forget(repo string, number int) {
	e := &c.etags
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.forgotten == nil {
		e.forgotten = map[string]uint64{}
	}
	e.reads++
	cut := e.reads
	for _, p := range []string{fmt.Sprintf("/repos/%s/issues/%d", repo, number), fmt.Sprintf("/repos/%s/pulls/%d", repo, number)} {
		for k := range e.m {
			if hasThreadCachePrefix(k, p) {
				delete(e.m, k)
			}
		}
		e.forgotten[p] = cut
	}
	for len(e.forgotten) > etagKeep {
		var oldest string
		var oldestCut uint64
		hasOldest := false
		for p, cut := range e.forgotten {
			if !hasOldest || cut < oldestCut {
				oldest, oldestCut, hasOldest = p, cut, true
			}
		}
		delete(e.forgotten, oldest)
		if oldestCut > e.forgotFloor {
			e.forgotFloor = oldestCut
		}
	}
}

// cachedList reads a bounded tail of GitHub's ascending lists. A partial final
// page needs up to six physical pages before trimming to the newest 500 entries.
func cachedList[T any](c *connector, ctx context.Context, path string) ([]T, error) {
	u, err := url.Parse(path)
	if err != nil {
		return nil, err
	}
	var first []T
	link, discoveredAt, err := c.cachedPageSince(ctx, gh.ListPage(*u, 1), &first, true, 0)
	if err != nil {
		return nil, err
	}
	last, err := gh.ListLastPage(link)
	if err != nil {
		return nil, err
	}
	if last == 1 {
		return first, nil
	}
	var tail []T
	if _, _, err := c.cachedPageSince(ctx, gh.ListPage(*u, last), &tail, false, discoveredAt); err != nil {
		return nil, err
	}
	const window = threadListPages * 100
	start := max(1, last-(window-len(tail)+99)/100)
	var all []T
	for page := start; page < last; page++ {
		var batch []T
		if page == 1 {
			batch = first
		} else if _, _, err := c.cachedPageSince(ctx, gh.ListPage(*u, page), &batch, false, discoveredAt); err != nil {
			return nil, err
		}
		all = append(all, batch...)
	}
	all = append(all, tail...)
	if len(all) > window {
		all = all[len(all)-window:]
	}
	return all, nil
}

type person struct {
	Login string `json:"login"`

	AvatarURL string `json:"avatar_url"`
}

type threadIssue struct {
	Title     string             `json:"title"`
	State     ghwire.ThreadState `json:"state"`
	User      person             `json:"user"`
	Body      string             `json:"body"`
	HTMLURL   string             `json:"html_url"`
	Locked    bool               `json:"locked"`
	CreatedAt time.Time          `json:"created_at"`
	Labels    []struct {
		Name  string `json:"name"`
		Color string `json:"color"`
	} `json:"labels"`
	PullRequest *struct {
		MergedAt *time.Time `json:"merged_at"`
	} `json:"pull_request"`
}

type threadPull struct {
	Draft  bool `json:"draft"`
	Merged bool `json:"merged"`
	Head   struct {
		Ref string `json:"ref"`
		SHA string `json:"sha"`
	} `json:"head"`
	Base struct {
		Ref string `json:"ref"`
	} `json:"base"`
}

type threadComment struct {
	ID        int64     `json:"id"`
	User      person    `json:"user"`
	Body      string    `json:"body"`
	HTMLURL   string    `json:"html_url"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
	// reviews
	State       ghwire.ReviewState `json:"state"`
	SubmittedAt time.Time          `json:"submitted_at"`
	// comments on a line
	Path         string `json:"path"`
	Line         int    `json:"line"`
	OriginalLine int    `json:"original_line"`
	DiffHunk     string `json:"diff_hunk"`
	InReplyTo    int64  `json:"in_reply_to_id"`
}

type threadEvent struct {
	ID        int64     `json:"id"`
	Event     string    `json:"event"`
	Actor     person    `json:"actor"`
	CreatedAt time.Time `json:"created_at"`
	Label     struct {
		Name string `json:"name"`
	} `json:"label"`
	Assignee          person `json:"assignee"`
	RequestedReviewer person `json:"requested_reviewer"`
	RequestedTeam     struct {
		Name string `json:"name"`
	} `json:"requested_team"`
	Rename struct {
		From string `json:"from"`
		To   string `json:"to"`
	} `json:"rename"`
}

type threadCheckRun struct {
	ID          int64              `json:"id"`
	Name        string             `json:"name"`
	Status      ghwire.CheckStatus `json:"status"`
	Conclusion  string             `json:"conclusion"`
	HTMLURL     string             `json:"html_url"`
	StartedAt   *time.Time         `json:"started_at"`
	CompletedAt *time.Time         `json:"completed_at"`
	App         struct {
		Slug string `json:"slug"`
	} `json:"app"`
}

// Thread is a page of a PR's or issue's timeline ("example-org/example-repo#12"), oldest first: the newest limit
// entries for before "", else those before the entry before names.
func (c *connector) Thread(ctx context.Context, thread, before string, limit int) (wire.ConnectorThreadPage, error) {
	repo, number, ok := gh.ParseThread(thread, validRepo)
	if !ok {
		return wire.ConnectorThreadPage{}, fmt.Errorf("%s is not a pull request or an issue", thread)
	}
	// The page is one account's: every list below is read under the epoch it began in, or the page fails.
	epoch := c.current().Epoch()
	ctx = gh.AsEpoch(ctx, epoch)
	base := fmt.Sprintf("/repos/%s/issues/%s", repo, number)
	var it threadIssue
	if err := c.cachedGet(ctx, base, &it); err != nil {
		return wire.ConnectorThreadPage{}, err
	}
	me := c.current().Login()
	chat := wire.ConnectorThreadChat{ID: thread, Name: it.Title, Kind: "issue", URL: it.HTMLURL, State: string(it.State),
		Author: c.threadPerson(ctx, it.User), Body: strings.TrimSpace(it.Body), BodyFormat: "markdown"}
	if !it.Locked && c.canWrite(c.current()) {
		chat.Reply = "github_comment"
	}
	for _, l := range it.Labels {
		chat.Labels = append(chat.Labels, wire.ConnectorThreadLabel{Name: l.Name, Color: l.Color})
	}
	var all []wire.ConnectorThreadMessage
	add := func(ms ...wire.ConnectorThreadMessage) { all = append(all, ms...) }

	comments, err := cachedList[threadComment](c, ctx, base+"/comments")
	if err != nil {
		return wire.ConnectorThreadPage{}, err
	}
	for _, cm := range comments {
		add(wire.ConnectorThreadMessage{ID: "c" + strconv.FormatInt(cm.ID, 10), At: cm.CreatedAt, Sender: *c.threadPerson(ctx, cm.User),
			Mine: gh.Mine(cm.User.Login, me), Text: cm.Body, Format: "markdown", Edited: edited(cm), URL: cm.HTMLURL})
	}
	events, err := cachedList[threadEvent](c, ctx, base+"/events")
	if err != nil {
		return wire.ConnectorThreadPage{}, err
	}
	merged := map[int64]bool{} // a merge's second: GitHub adds a closed event to it, said by the merge
	for _, ev := range events {
		if ev.Event == "merged" {
			merged[ev.CreatedAt.Unix()] = true
		}
	}
	for _, ev := range events {
		if ev.Event == "closed" && (merged[ev.CreatedAt.Unix()] || merged[ev.CreatedAt.Unix()-1] || merged[ev.CreatedAt.Unix()+1]) {
			continue
		}
		if text := c.eventText(ev); text != "" {
			add(wire.ConnectorThreadMessage{ID: "e" + strconv.FormatInt(ev.ID, 10), At: ev.CreatedAt, Sender: *c.threadPerson(ctx, ev.Actor),
				Mine: gh.Mine(ev.Actor.Login, me), Event: true, Text: text})
		}
	}

	if it.PullRequest != nil {
		chat.Kind = "pr"
		pulls := fmt.Sprintf("/repos/%s/pulls/%s", repo, number)
		var pr threadPull
		if err := c.cachedGet(ctx, pulls, &pr); err != nil {
			return wire.ConnectorThreadPage{}, err
		}
		chat.Branch = &wire.ConnectorThreadBranch{Head: pr.Head.Ref, Base: pr.Base.Ref}
		switch {
		case pr.Merged:
			chat.State = "merged"
		case pr.Draft && it.State == "open":
			chat.State = "draft"
		}
		ms, err := c.reviewMessages(ctx, pulls, me)
		if err != nil {
			return wire.ConnectorThreadPage{}, err
		}
		add(ms...)
		if it.State == "open" && pr.Head.SHA != "" {
			// The checks of the head commit; a list that cannot be read leaves the rest of the thread as it is.
			if ms, err := c.checkMessages(ctx, repo, pr.Head.SHA, it.CreatedAt); err == nil {
				add(ms...)
			} else if errors.Is(err, context.Canceled) || errors.Is(err, gh.ErrAccountChanged) {
				return wire.ConnectorThreadPage{}, err
			}
		}
	}
	slices.SortStableFunc(all, func(a, b wire.ConnectorThreadMessage) int { return a.At.Compare(b.At) })
	if c.current().Epoch() != epoch {
		return wire.ConnectorThreadPage{}, gh.ErrAccountChanged // the last read answered as the account before: not a page to show
	}

	end := len(all)
	if before != "" {
		end = slices.IndexFunc(all, func(m wire.ConnectorThreadMessage) bool { return m.ID == before })
		if end < 0 {
			return wire.ConnectorThreadPage{}, fmt.Errorf("%s: no entry %s (the thread changed: read it again)", thread, before)
		}
	}
	limit = min(max(limit, 1), 50)
	start := max(0, end-limit)
	page := wire.ConnectorThreadPage{Chat: chat, Messages: slices.Clone(all[start:end])}
	if start > 0 {
		page.Before = all[start].ID
	}
	return page, nil
}

// reviewMessages are a PR's reviews (not the empty ones that only hold comments on lines) and its comments on lines.
func (c *connector) reviewMessages(ctx context.Context, pulls, me string) ([]wire.ConnectorThreadMessage, error) {
	reviews, err := cachedList[threadComment](c, ctx, pulls+"/reviews")
	if err != nil {
		return nil, err
	}
	var out []wire.ConnectorThreadMessage
	for _, r := range reviews {
		state := strings.ToLower(string(r.State))
		if state == "pending" || state == "" || state == "commented" && strings.TrimSpace(r.Body) == "" {
			continue
		}
		out = append(out, wire.ConnectorThreadMessage{ID: "r" + strconv.FormatInt(r.ID, 10), At: r.SubmittedAt, Sender: *c.threadPerson(ctx, r.User),
			Mine: gh.Mine(r.User.Login, me), Kind: "review", Review: state, Text: r.Body, Format: "markdown", URL: r.HTMLURL})
	}
	lines, err := cachedList[threadComment](c, ctx, pulls+"/comments")
	if err != nil {
		return nil, err
	}
	byID := map[int64]threadComment{}
	for _, cm := range lines {
		byID[cm.ID] = cm
	}
	for _, cm := range lines {
		line := cm.Line
		if line == 0 {
			line = cm.OriginalLine // on a line the PR no longer has
		}
		msg := wire.ConnectorThreadMessage{ID: "rc" + strconv.FormatInt(cm.ID, 10), At: cm.CreatedAt, Sender: *c.threadPerson(ctx, cm.User),
			Mine: gh.Mine(cm.User.Login, me), Kind: "code", Text: cm.Body, Format: "markdown", Edited: edited(cm), URL: cm.HTMLURL,
			Code: &wire.ConnectorThreadCode{Path: cm.Path, Line: line}}
		if q, ok := byID[cm.InReplyTo]; ok {
			msg.ReplyTo = &wire.ConnectorThreadQuote{ID: "rc" + strconv.FormatInt(q.ID, 10), From: q.User.Login, Text: gh.FirstLine(q.Body)}
		} else {
			msg.Code.Hunk = lastLines(cm.DiffHunk, hunkLines) // the first of a conversation shows the code; answers do not repeat it
		}
		out = append(out, msg)
	}
	return out, nil
}

// checkMessages are the head commit's checks, each at the time it finished (or started); a failed Actions job carries
// the end of its log.
func (c *connector) checkMessages(ctx context.Context, repo, sha string, opened time.Time) ([]wire.ConnectorThreadMessage, error) {
	var res struct {
		Runs []threadCheckRun `json:"check_runs"`
	}
	if err := c.cachedGet(ctx, fmt.Sprintf("/repos/%s/commits/%s/check-runs?per_page=100", repo, url.PathEscape(sha)), &res); err != nil {
		return nil, err
	}
	var out []wire.ConnectorThreadMessage
	logs := 0
	for _, r := range res.Runs {
		state := checkState(r)
		at := opened
		switch {
		case r.CompletedAt != nil:
			at = *r.CompletedAt
		case r.StartedAt != nil:
			at = *r.StartedAt
		}
		ck := &wire.ConnectorThreadCheck{Name: r.Name, State: state, URL: r.HTMLURL}
		if state == "failure" && r.App.Slug == "github-actions" && logs < gh.FailedLogs {
			logs++
			ck.Log = c.checkLog(ctx, repo, r.ID)
		}
		out = append(out, wire.ConnectorThreadMessage{ID: "ck" + strconv.FormatInt(r.ID, 10), At: at,
			Sender: wire.ConnectorThreadPerson{Name: cmp.Or(r.App.Slug, "checks")}, Kind: "check", Check: ck, URL: r.HTMLURL})
	}
	return out, nil
}

// checkLog is the end of a failed job's log, read once per job; "" when it cannot be read.
func (c *connector) checkLog(ctx context.Context, repo string, job int64) string {
	known := c.current().Known()
	e := &c.etags
	e.mu.Lock()
	log, ok := e.logs[job]
	epoch := e.epoch
	e.mu.Unlock()
	if bound, scoped := gh.BoundEpoch(ctx); scoped && bound != epoch {
		return "" // the page began as another account (Thread fails it)
	}
	if ok && known {
		return log
	}
	var raw []byte
	_, _, err := c.read(gh.AsEpoch(ctx, epoch), http.MethodGet, fmt.Sprintf("/repos/%s/actions/jobs/%d/logs", repo, job), nil, &raw)
	if err != nil {
		return ""
	}
	log = gh.Tail(string(raw), checkLogTail)
	e.mu.Lock()
	if e.epoch != epoch {
		e.mu.Unlock()
		return "" // the account changed meanwhile: not a log to show or keep
	}
	if e.logs == nil || len(e.logs) > etagKeep {
		e.logs = map[int64]string{}
	}
	e.logs[job] = log
	e.mu.Unlock()
	return log
}

func checkState(r threadCheckRun) string {
	if r.Status != "completed" {
		return "pending"
	}
	switch r.Conclusion {
	case "success", "neutral":
		return "success"
	case "failure", "timed_out", "action_required", "startup_failure":
		return "failure"
	case "cancelled":
		return "cancelled"
	}
	return "skipped" // skipped, stale
}

func (c *connector) eventText(ev threadEvent) string {
	template := c.messages[ev.Event]
	if template == "" {
		return ""
	}
	return strings.NewReplacer("{actor}", cmp.Or(ev.Actor.Login, c.messages["someone"]), "{label}", ev.Label.Name, "{assignee}", ev.Assignee.Login, "{reviewer}", cmp.Or(ev.RequestedReviewer.Login, ev.RequestedTeam.Name), "{from}", ev.Rename.From, "{to}", ev.Rename.To).Replace(template)
}

// threadPerson is who wrote something, with their avatar's media ref ("avatar:<login>:<version>").
func (c *connector) threadPerson(ctx context.Context, p person) *wire.ConnectorThreadPerson {
	tp := &wire.ConnectorThreadPerson{ID: p.Login, Name: p.Login}
	if p.Login == "" {
		tp.Name = c.messages["deleted_user"]
		return tp
	}
	tp.Avatar = c.avatarRef(ctx, p.Login, p.AvatarURL)
	return tp
}

// Media is an avatar ("avatar:<login>:<version>"), small; GitHub's avatar host gets no token.
func (c *connector) Media(ctx context.Context, ref string) (wire.ConnectorMedia, error) {
	login, ok := gh.AvatarLogin(ref)
	if !ok {
		return wire.ConnectorMedia{}, fmt.Errorf("no media %q", ref)
	}
	if err := ctx.Err(); err != nil {
		return wire.ConnectorMedia{}, err
	}
	account := c.current() // before e.mu: c.mu is never taken under it (adopt)
	e := &c.etags
	e.mu.Lock()
	epoch, bound := gh.BoundEpoch(ctx)
	if !bound {
		epoch = e.epoch
		ctx = gh.AsEpoch(ctx, epoch)
	} else if epoch != e.epoch {
		e.mu.Unlock()
		return wire.ConnectorMedia{}, gh.ErrAccountChanged
	}
	var src string
	if account.Known() && epoch == account.Epoch() {
		src = e.avatarLocked(login)
	}
	e.mu.Unlock()
	fromLookup := false
	if src == "" { // not seen under this account yet (or account not yet verified): ask GitHub where it is
		var u person
		if err := c.cachedGet(ctx, "/users/"+url.PathEscape(login), &u); err != nil {
			return wire.ConnectorMedia{}, err
		}
		src = u.AvatarURL
		fromLookup = true
	}
	au, err := url.Parse(src)
	if err != nil || au.Scheme != "https" {
		return wire.ConnectorMedia{}, fmt.Errorf("no avatar for %s", login)
	}
	q := au.Query()
	q.Set("s", "96")
	au.RawQuery = q.Encode()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, au.String(), nil)
	if err != nil {
		return wire.ConnectorMedia{}, err
	}
	resp, err := c.client.Do(req)
	if err != nil {
		return wire.ConnectorMedia{}, errors.New("avatar request failed")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return wire.ConnectorMedia{}, fmt.Errorf("avatar of %s: %d", login, resp.StatusCode)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, (4<<20)+1))
	if err != nil {
		return wire.ConnectorMedia{}, err
	}
	if len(data) > (4 << 20) {
		return wire.ConnectorMedia{}, fmt.Errorf("avatar of %s is too big", login)
	}
	e.mu.Lock()
	if e.epoch != epoch {
		e.mu.Unlock()
		return wire.ConnectorMedia{}, gh.ErrAccountChanged
	}
	if fromLookup {
		e.putAvatarLocked(login, src)
	}
	e.mu.Unlock()
	return wire.ConnectorMedia{Mime: resp.Header.Get("Content-Type"), Data: base64.StdEncoding.EncodeToString(data)}, nil
}

func edited(cm threadComment) bool { return cm.UpdatedAt.Sub(cm.CreatedAt) > time.Minute }

// lastLines is the last n lines of s.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	return strings.Join(lines, "\n")
}

func (c *connector) avatarRef(ctx context.Context, login, address string) string {
	ref := gh.AvatarRef(login, address)
	if ref == "" {
		return ""
	}
	if ctx != nil {
		if epoch, bound := gh.BoundEpoch(ctx); bound {
			c.etags.putAvatar(epoch, login, address)
		}
	}
	return ref
}
