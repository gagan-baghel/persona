package program

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	gh "github.com/nwverse/persona/server/extensions/github"
)

// fakeNotifications is GitHub's notifications and the threads they are about, on made-up data. The test changes
// notifications, prs and comments between polls; the server counts what it was asked.
type fakeNotifications struct {
	mu            sync.Mutex
	notifications string
	prs           map[string]string   // path -> JSON
	comments      map[string]string   // path -> JSON
	pages         map[string][]string // path -> JSON of each page, served with GitHub's Link header
	notModified   bool                // answer 304 when If-Modified-Since comes
	sinceSeen     []string
	requests      []string
	posted        []string
}

func (f *fakeNotifications) server(t *testing.T) *connector {
	c := testConnector(t, f.api(t))
	checkLogin(t, c)
	return c
}

func (f *fakeNotifications) api(t *testing.T) string {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/" {
			http.NotFound(w, r)
			return
		}
		f.mu.Lock()
		defer f.mu.Unlock()
		f.requests = append(f.requests, r.Method+" "+r.URL.Path)
		w.Header().Set("X-RateLimit-Limit", "5000")
		w.Header().Set("X-RateLimit-Remaining", "4000")
		switch {
		case r.URL.Path == "/user":
			_, _ = w.Write([]byte(`{"login":"me"}`))
		case r.URL.Path == "/notifications":
			f.sinceSeen = append(f.sinceSeen, r.Header.Get("If-Modified-Since"))
			w.Header().Set("X-Poll-Interval", "90")
			if f.notModified && r.Header.Get("If-Modified-Since") != "" {
				w.WriteHeader(http.StatusNotModified)
				return
			}
			w.Header().Set("Last-Modified", "Mon, 02 Nov 2026 10:00:00 GMT")
			_, _ = w.Write([]byte(f.notifications))
		case r.Method == http.MethodPost:
			b, _ := io.ReadAll(r.Body)
			f.posted = append(f.posted, r.URL.Path+" "+string(b))
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{}`))
		case len(f.pages[r.URL.Path]) > 0:
			ps := f.pages[r.URL.Path]
			n, _ := strconv.Atoi(r.URL.Query().Get("page"))
			n = max(1, min(n, len(ps)))
			if len(ps) > 1 {
				w.Header().Set("Link", fmt.Sprintf(`<%s?per_page=100&page=%d>; rel="last"`, r.URL.Path, len(ps)))
			}
			_, _ = w.Write([]byte(ps[n-1]))
		case f.prs[r.URL.Path] != "":
			_, _ = w.Write([]byte(f.prs[r.URL.Path]))
		case f.comments[r.URL.Path] != "":
			_, _ = w.Write([]byte(f.comments[r.URL.Path]))
		case strings.HasSuffix(r.URL.Path, "/comments") || strings.HasSuffix(r.URL.Path, "/reviews"):
			_, _ = w.Write([]byte(`[]`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func note(id, reason, typ, url, updated string) string {
	b, _ := json.Marshal(map[string]any{"id": id, "reason": reason, "updated_at": updated,
		"subject":    map[string]string{"title": "Subject " + id, "url": url, "type": typ},
		"repository": map[string]string{"full_name": "example-org/example-repo", "html_url": "https://github.com/example-org/example-repo"}})
	return string(b)
}

// openPR is the pull request named by the review notification.
func openPR(reviewers string) string {
	// i18n-ignore: synthetic GitHub description
	return `{"title":"Add the example","state":"open","merged":false,"user":{"login":"alice"},"body":"示例描述\n第二行",
		"head":{"sha":"0123456789abcdef0123456789abcdef01234567"},
		"html_url":"https://github.com/example-org/example-repo/pull/12","requested_reviewers":[` + reviewers + `]}`
}

// notifications supplies a review request, an assignment and a subscription the Inbox rules leave out.
func notifications(day time.Time) (list string, prs, comments map[string]string) {
	const api12 = "/repos/example-org/example-repo/pulls/12"
	const api7 = "/repos/example-org/example-repo/issues/7"
	t1 := day.Add(9 * time.Hour).Format(time.RFC3339)
	prs = map[string]string{
		api12: openPR(`{"login":"me"}`),
		"/repos/example-org/example-repo/issues/12": `{"comments":1}`,
		// i18n-ignore: synthetic GitHub issue
		api7: `{"title":"Example bug","state":"open","user":{"login":"bob"},"body":"出错了","html_url":"https://github.com/example-org/example-repo/issues/7","comments":0}`,
	}
	comments = map[string]string{
		// i18n-ignore: synthetic GitHub comment
		"/repos/example-org/example-repo/issues/12/comments": `[{"user":{"login":"bob"},"body":"请看一下示例","created_at":"` + day.Add(8*time.Hour+59*time.Minute).Format(time.RFC3339) + `"}]`,
	}
	list = "[" + strings.Join([]string{
		note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, t1),
		note("2", "assign", "Issue", "https://api.github.com"+api7, t1),
		note("4", "subscribed", "Issue", "https://api.github.com/repos/example-org/example-repo/issues/8", t1),
	}, ",") + "]"
	return list, prs, comments
}

const (
	api12 = "/repos/example-org/example-repo/pulls/12"
	api7  = "/repos/example-org/example-repo/issues/7"
)

// fixtureDay is midnight UTC the day before the test run, and fixture times are offsets from it (from dayBefore for
// times on the day before that). Fixed dates would age past the windows the code measures against the clock
// (forgetAfter, archiveFirstDays, archiveForget) and fail the tests once the real date moves on.
var fixtureDay = time.Now().UTC().Truncate(24 * time.Hour).Add(-24 * time.Hour)

const dayBefore = -24 * time.Hour

// fixtureAt is fixtureDay plus d, as GitHub writes times.
func fixtureAt(d time.Duration) string { return fixtureDay.Add(d).Format(time.RFC3339) }

var (
	t1 = fixtureAt(9 * time.Hour)
	t2 = fixtureAt(9*time.Hour + 30*time.Minute)
)

func things(t *testing.T, c *connector) map[string]wire.ConnectorInboxThing {
	out := map[string]wire.ConnectorInboxThing{}
	res, err := c.collect(t.Context(), wire.ConnectorParams{})
	if err != nil {
		t.Fatal(err)
	}
	for _, th := range res.Things {
		out[th.Thread] = th
	}
	return out
}

func notificationsFixture() *fakeNotifications {
	list, prs, comments := notifications(fixtureDay)
	return &fakeNotifications{notifications: list, prs: prs, comments: comments}
}

func TestNotificationsBecomeThings(t *testing.T) {
	f := notificationsFixture()
	c := f.server(t)

	wait, moved, err := c.poller().Poll(context.Background())
	if err != nil || !moved || wait != 90*time.Second {
		t.Fatalf("poll: %v %v %v", wait, moved, err)
	}
	got := things(t, c)
	if len(got) != 2 {
		t.Fatalf("%d things: %+v", len(got), got)
	}
	pr := got["example-org/example-repo#12"]
	if pr.Kind != "review_requested" || pr.Label != "请你 review" || pr.Tier != "action" || pr.Done != "" || !pr.CanReply ||
		pr.Sender != "bob" || pr.Preview != "请看一下示例" || pr.URL != "https://github.com/example-org/example-repo/pull/12" ||
		pr.HeadOid != "0123456789abcdef0123456789abcdef01234567" ||
		pr.ReplyTo != "评论到 example-org/example-repo#12（仓库可见的人都能看到）" || messageLastTime(t, pr.Last) != fixtureAt(8*time.Hour+59*time.Minute) ||
		pr.Why != "规则：请你 review" {
		t.Errorf("review request: %+v", pr)
	}
	if !strings.Contains(pr.Context, "GitHub PR example-org/example-repo#12：Add the example") || !strings.Contains(pr.Context, "等这些人 review：me") ||
		!strings.Contains(pr.Context, "bob：\n请看一下示例") {
		t.Errorf("context:\n%s", pr.Context)
	}
	if is := got["example-org/example-repo#7"]; is.Kind != "assign" || is.Sender != "bob" || is.Preview != "出错了" || is.Tier != "action" ||
		is.Last != t1 { // no comment or review yet: the notification names the move
		t.Errorf("assignment: %+v", is)
	}

	// Nothing changed: GitHub answers 304 to If-Modified-Since, nothing is read.
	f.notModified = true
	before := len(f.requests)
	if _, moved, _ := c.poller().Poll(context.Background()); moved || len(f.requests) != before+1 || f.sinceSeen[len(f.sinceSeen)-1] == "" {
		t.Fatalf("304: moved %v, %d requests, since %q", moved, len(f.requests)-before, f.sinceSeen)
	}

	// Answered: my comment is the newest; the review request withdrawn without a review: read; the issue is gone
	// from the unread list: read elsewhere, at the second read it is missing from (inbox_read_test.go).
	f.notModified = false
	c.inbox.Refresh()
	f.comments["/repos/example-org/example-repo/issues/12/comments"] = `[{"user":{"login":"bob"},"body":"请看一下示例","created_at":"` + fixtureAt(8*time.Hour+59*time.Minute) + `"},
		{"user":{"login":"me"},"body":"看过了","created_at":"` + fixtureAt(9*time.Hour+29*time.Minute) + `"}]`
	f.notifications = "[" + note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, t2) + "]"
	c.poller().Poll(context.Background())
	got = things(t, c)
	if got["example-org/example-repo#12"].Done != "replied" {
		t.Errorf("answered: %+v", got["example-org/example-repo#12"])
	}
	if got["example-org/example-repo#7"].Read {
		t.Errorf("read at the first list it is missing from: %+v", got["example-org/example-repo#7"])
	}
	c.poller().Poll(context.Background())
	if got = things(t, c); !got["example-org/example-repo#7"].Read {
		t.Errorf("no longer unread: %+v", got)
	}
	if since := f.sinceSeen[len(f.sinceSeen)-1]; since != "" {
		t.Errorf("the read that settles #7 asked If-Modified-Since %q", since)
	}
}

func TestReviewRequestWithdrawnOrMerged(t *testing.T) {
	f := &fakeNotifications{prs: map[string]string{api12: openPR(""), "/repos/example-org/example-repo/issues/12": `{"comments":0}`},
		comments: map[string]string{}}
	f.notifications = "[" + note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, t1) + "]"
	c := f.server(t)
	c.poller().Poll(context.Background())
	if th := things(t, c)["example-org/example-repo#12"]; th.Done != "read" || th.ThreadState != "open" {
		t.Errorf("withdrawn: %+v", th)
	}

	f.comments["/repos/example-org/example-repo/pulls/12/reviews"] = `[{"user":{"login":"me"},"state":"APPROVED","body":"","submitted_at":"` + fixtureAt(9*time.Hour+10*time.Minute) + `"}]`
	f.notifications = "[" + note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, t2) + "]"
	c.inbox.Refresh()
	c.poller().Poll(context.Background())
	if th := things(t, c)["example-org/example-repo#12"]; th.Done != "replied" {
		t.Errorf("reviewed: %+v", th)
	}

	f.prs[api12] = strings.Replace(openPR(`{"login":"me"}`), `"merged":false`, `"merged":true`, 1)
	f.notifications = "[" + note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, fixtureAt(10*time.Hour)) + "]"
	c.inbox.Refresh()
	c.poller().Poll(context.Background())
	if th := things(t, c)["example-org/example-repo#12"]; th.Done != "read" || th.ThreadState != "merged" {
		t.Errorf("merged: %+v", th)
	}
}

// With requests running low only the notifications are read.
func TestFewRequestsLeftReadsNoThreads(t *testing.T) {
	f := &fakeNotifications{prs: map[string]string{api12: openPR(`{"login":"me"}`)}, comments: map[string]string{}}
	f.notifications = "[" + note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, t1) + "]"
	c := f.server(t)
	h := http.Header{}
	h.Set("X-RateLimit-Limit", "5000")
	h.Set("X-RateLimit-Remaining", "100")
	h.Set("X-RateLimit-Reset", "9999999999")
	c.noteRate(h)
	if !c.ratesLow() {
		t.Fatal("low quota was not recorded")
	}
	f.mu.Lock()
	before := len(f.requests)
	f.mu.Unlock()
	var ns []notification
	_ = json.Unmarshal([]byte(f.notifications), &ns)
	c.poller().ApplyNotifications(context.Background(), ns, true, time.Now())
	if len(f.requests) != before {
		t.Fatalf("threads were read with few requests left: %v", f.requests[before:])
	}
}

func TestReplyComments(t *testing.T) {
	f := &fakeNotifications{prs: map[string]string{}, comments: map[string]string{}}
	f.notifications = "[]"
	c := f.server(t)
	if _, err := c.reply(context.Background(), wire.ConnectorInboxReply{Thread: "example-org/example-repo#12", Text: "看过了"}); err != nil {
		t.Fatal(err)
	}
	if len(f.posted) != 1 || f.posted[0] != `/repos/example-org/example-repo/issues/12/comments {"body":"看过了"}` {
		t.Fatalf("%v", f.posted)
	}
	for _, bad := range []string{"notification:3", "../x#1", "example-org/example-repo#x"} {
		if _, err := c.reply(context.Background(), wire.ConnectorInboxReply{Thread: bad, Text: "x"}); err == nil {
			t.Errorf("%s was replied to", bad)
		}
	}
}

// A push or an edit bumps a PR's notification but adds no comment or review: the thing keeps its Last, so the hub
// takes no new message from it (#7471); a new review moves Last.
func TestPushOrEditIsNoNewMessage(t *testing.T) {
	f := notificationsFixture()
	reviewAt := fixtureAt(9*time.Hour + 10*time.Minute)
	f.comments["/repos/example-org/example-repo/pulls/12/reviews"] = `[{"user":{"login":"carol"},"state":"COMMENTED",` +
		`"body":"Automated review found 2 issues.","submitted_at":"` + reviewAt + `"}]`
	f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t1) + "]"
	c := f.server(t)
	c.poller().Poll(context.Background())
	pr := things(t, c)["example-org/example-repo#12"]
	if messageLastTime(t, pr.Last) != reviewAt || pr.Preview != "评审了 Automated review found 2 issues." {
		t.Fatalf("after the review: %+v", pr)
	}

	// The author pushes a commit and edits the body: a later notification, no new comment or review.
	f.prs[api12] = strings.Replace(openPR(""), "示例描述", "示例描述（改过）", 1)
	f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t2) + "]"
	c.inbox.Refresh()
	c.poller().Poll(context.Background())
	if again := things(t, c)["example-org/example-repo#12"]; again.Last != pr.Last || !strings.Contains(again.Context, "示例描述（改过）") {
		t.Fatalf("a push or edit counted as a new message: Last %q → %q\n%s", pr.Last, again.Last, again.Context)
	}

	// A new review is a new message.
	newer := fixtureAt(9*time.Hour + 40*time.Minute)
	f.comments["/repos/example-org/example-repo/pulls/12/reviews"] = `[{"user":{"login":"carol"},"state":"COMMENTED",` +
		`"body":"Automated review found 2 issues.","submitted_at":"` + reviewAt + `"},{"user":{"login":"carol"},"state":"APPROVED",` +
		`"body":"Looks good now.","submitted_at":"` + newer + `"}]`
	f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, fixtureAt(9*time.Hour+41*time.Minute)) + "]"
	c.inbox.Refresh()
	c.poller().Poll(context.Background())
	if last := things(t, c)["example-org/example-repo#12"]; messageLastTime(t, last.Last) != newer {
		t.Fatalf("a new review kept Last %q", last.Last)
	}
}

// A PR with more than 100 reviews: the newest review is on the last page, and it is the new message (#7481).
func TestNewestReviewBeyondTheFirstPage(t *testing.T) {
	f := notificationsFixture()
	review := func(i int) string {
		return `{"user":{"login":"carol"},"state":"COMMENTED","body":"Review ` + strconv.Itoa(i) +
			`","submitted_at":"` + fixtureAt(time.Duration(i)*time.Minute) + `"}`
	}
	var first []string
	for i := range 100 {
		first = append(first, review(i))
	}
	path := "/repos/example-org/example-repo/pulls/12/reviews"
	f.comments["/repos/example-org/example-repo/issues/12/comments"] = `[{"user":{"login":"dave"},"body":"A comment.","created_at":"` +
		fixtureAt(150*time.Minute) + `"}]`
	f.pages = map[string][]string{path: {"[" + strings.Join(first, ",") + "]", "[" + review(100) + "]"}}
	f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t1) + "]"
	c := f.server(t)
	c.poller().Poll(context.Background())
	if pr := things(t, c)["example-org/example-repo#12"]; messageLastTime(t, pr.Last) != fixtureAt(150*time.Minute) {
		t.Fatalf("before the new review: %+v", pr)
	}

	newer := fixtureAt(200 * time.Minute)
	f.mu.Lock()
	f.pages[path][1] = "[" + review(100) + `,{"user":{"login":"carol"},"state":"APPROVED","body":"Looks good now.","submitted_at":"` + newer + `"}]`
	f.notifications = "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t2) + "]"
	f.mu.Unlock()
	c.inbox.Refresh()
	c.poller().Poll(context.Background())
	if pr := things(t, c)["example-org/example-repo#12"]; messageLastTime(t, pr.Last) != newer || pr.Preview != "批准了 Looks good now." {
		t.Fatalf("a review on the second page was not the newest message: %+v", pr)
	}
}

func messageLastTime(t *testing.T, last string) string {
	t.Helper()
	var head messageHead
	if !strings.HasPrefix(gh.UnmarkedLast(last), messageLastPrefix) ||
		json.Unmarshal([]byte(strings.TrimPrefix(gh.UnmarkedLast(last), messageLastPrefix)), &head) != nil {
		t.Fatalf("invalid message identity: %q", last)
	}
	return head.At.UTC().Format(time.RFC3339)
}

func TestInboxNotificationIncludesInlineReviewFeedback(t *testing.T) {
	f := &fakeNotifications{
		prs: map[string]string{
			api12: strings.Replace(openPR(""), "{", `{"review_comments":1,`, 1),
			"/repos/example-org/example-repo/issues/12": `{"comments":0}`,
		},
		comments: map[string]string{
			api12 + "/reviews":  `[{"id":8,"user":{"login":"example-reviewer[bot]","type":"Bot"},"state":"COMMENTED","body":"","submitted_at":"` + fixtureAt(9*time.Hour) + `"}]`,
			api12 + "/comments": `[{"id":9,"user":{"login":"example-reviewer[bot]","type":"Bot"},"body":"Cover the empty result before returning.","created_at":"` + fixtureAt(9*time.Hour) + `"}]`,
		},
		notifications: "[" + note("1", "author", "PullRequest", "https://api.github.com"+api12, t2) + "]",
	}
	c := f.server(t)
	if _, moved, err := c.poller().Poll(context.Background()); err != nil || !moved {
		t.Fatalf("poll moved=%v err=%v", moved, err)
	}
	item := things(t, c)["example-org/example-repo#12"]
	if !strings.Contains(item.Preview, "Cover the empty result") || !strings.Contains(item.Context, "Cover the empty result") ||
		!strings.Contains(item.Sender, "example-reviewer") || item.ThreadState != "open" {
		t.Fatalf("inline-only review was not surfaced: %+v", item)
	}
}

func TestClosedIssuePopulatesThreadState(t *testing.T) {
	openPath := "/repos/example-org/example-repo/issues/21"
	closedPath := "/repos/example-org/example-repo/issues/22"
	t3 := fixtureAt(10 * time.Hour)
	f := &fakeNotifications{
		prs: map[string]string{
			openPath:   `{"number":21,"title":"Open issue","state":"open","html_url":"https://github.com/example-org/example-repo/issues/21","user":{"login":"alice"},"body":"open body","comments":0,"updated_at":"` + t1 + `"}`,
			closedPath: `{"number":22,"title":"Closed issue","state":"closed","html_url":"https://github.com/example-org/example-repo/issues/22","user":{"login":"alice"},"body":"closed body","comments":0,"updated_at":"` + t2 + `"}`,
		},
		comments: map[string]string{},
		notifications: "[" +
			note("21", "mention", "Issue", "https://api.github.com"+openPath, t1) + "," +
			note("22", "mention", "Issue", "https://api.github.com"+closedPath, t2) +
			"]",
	}
	c := f.server(t)
	if _, _, err := c.poller().Poll(context.Background()); err != nil {
		t.Fatalf("poll: %v", err)
	}
	got := things(t, c)
	if open := got["example-org/example-repo#21"]; open.ThreadState != "open" || open.Done != "" {
		t.Fatalf("open issue should set ThreadState=open and empty Done, got %+v", open)
	}
	if closed := got["example-org/example-repo#22"]; closed.ThreadState != "closed" || closed.Done != "read" {
		t.Fatalf("closed issue should set ThreadState=closed and Done=read, got %+v", closed)
	}

	// Reopening issue #22 must overwrite ThreadState back to "open" and clear Done.
	f.mu.Lock()
	f.prs[closedPath] = `{"number":22,"title":"Closed issue","state":"open","html_url":"https://github.com/example-org/example-repo/issues/22","user":{"login":"alice"},"body":"reopened body","comments":0,"updated_at":"` + t3 + `"}`
	f.notifications = "[" + note("22", "mention", "Issue", "https://api.github.com"+closedPath, t3) + "]"
	f.mu.Unlock()
	if _, _, err := c.poller().Poll(context.Background()); err != nil {
		t.Fatalf("reopen poll: %v", err)
	}
	if reopened := things(t, c)["example-org/example-repo#22"]; reopened.ThreadState != "open" || reopened.Done != "" {
		t.Fatalf("reopened issue should restore ThreadState=open and empty Done, got %+v", reopened)
	}
}

func TestDescribeCommentsPagination(t *testing.T) {
	makeCommentPage := func(startID, count int, login string, base time.Duration) string {
		items := make([]string, 0, count)
		for i := range count {
			id := startID + i
			items = append(items, fmt.Sprintf(`{"id":%d,"user":{"login":%q},"body":"comment-%d","created_at":%q}`,
				id, login, id, fixtureAt(base+time.Duration(i)*time.Second)))
		}
		return "[" + strings.Join(items, ",") + "]"
	}

	newServer := func(t *testing.T, handler http.HandlerFunc) *connector {
		t.Helper()
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("X-RateLimit-Limit", "5000")
			w.Header().Set("X-RateLimit-Remaining", "4000")
			if r.URL.Path == "/user" {
				_, _ = w.Write([]byte(`{"login":"me"}`))
				return
			}
			handler(w, r)
		}))
		t.Cleanup(srv.Close)
		c := testConnector(t, srv.URL)
		checkLogin(t, c)
		return c
	}

	t.Run("follows Link rel last when issue comment count lags behind new page", func(t *testing.T) {
		var commentPages []string
		newestAt := fixtureAt(9*time.Hour + 5*time.Minute)
		c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/notifications":
				_, _ = w.Write([]byte("[" + note("31", "mention", "Issue", "https://api.github.com/repos/example-org/example-repo/issues/31", t2) + "]"))
			case "/repos/example-org/example-repo/issues/31":
				_, _ = w.Write([]byte(`{"title":"Lagging count","state":"open","user":{"login":"alice"},"body":"opener","html_url":"https://github.com/example-org/example-repo/issues/31","comments":100}`))
			case "/repos/example-org/example-repo/issues/31/comments":
				page := r.URL.Query().Get("page")
				commentPages = append(commentPages, page)
				if page == "2" {
					_, _ = w.Write([]byte(`[{"id":101,"user":{"login":"carol"},"body":"newest page-2 reply","created_at":"` + newestAt + `"}]`))
					return
				}
				w.Header().Set("Link", `<https://api.github.com/repos/example-org/example-repo/issues/31/comments?per_page=100&page=2>; rel="next", <https://api.github.com/repos/example-org/example-repo/issues/31/comments?per_page=100&page=2>; rel="last"`)
				_, _ = w.Write([]byte(makeCommentPage(1, 100, "bob", 8*time.Hour)))
			default:
				http.NotFound(w, r)
			}
		})

		if _, moved, err := c.poller().Poll(context.Background()); err != nil || !moved {
			t.Fatalf("poll moved=%v err=%v", moved, err)
		}
		got := things(t, c)["example-org/example-repo#31"]
		if got.Sender != "carol" || got.Preview != "newest page-2 reply" || messageLastTime(t, got.Last) != newestAt {
			t.Fatalf("stale comment state: %+v", got)
		}
		for _, want := range []string{"newest page-2 reply", "comment-100", "comment-94"} {
			if !strings.Contains(got.Context, want) {
				t.Errorf("context missing %q:\n%s", want, got.Context)
			}
		}
		if len(commentPages) != 2 || commentPages[0] != "1" || commentPages[1] != "2" {
			t.Errorf("comment pages fetched = %v, want [1 2] without refetching page 1", commentPages)
		}
	})

	t.Run("recovers when issue comment count overcounts past actual last page", func(t *testing.T) {
		replyAt := fixtureAt(9*time.Hour + 10*time.Minute)
		c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/notifications":
				_, _ = w.Write([]byte("[" + note("32", "mention", "Issue", "https://api.github.com/repos/example-org/example-repo/issues/32", t2) + "]"))
			case "/repos/example-org/example-repo/issues/32":
				_, _ = w.Write([]byte(`{"title":"Deleted comments","state":"open","user":{"login":"alice"},"body":"opener","html_url":"https://github.com/example-org/example-repo/issues/32","comments":201}`))
			case "/repos/example-org/example-repo/issues/32/comments":
				if r.URL.Query().Get("page") == "1" {
					_, _ = w.Write([]byte(`[{"id":3201,"user":{"login":"me"},"body":"already handled","created_at":"` + replyAt + `"}]`))
					return
				}
				_, _ = w.Write([]byte(`[]`))
			default:
				http.NotFound(w, r)
			}
		})

		if _, moved, err := c.poller().Poll(context.Background()); err != nil || !moved {
			t.Fatalf("poll moved=%v err=%v", moved, err)
		}
		got := things(t, c)["example-org/example-repo#32"]
		if got.Sender != "me" || got.Preview != "already handled" || got.Done != "replied" || messageLastTime(t, got.Last) != replyAt {
			t.Fatalf("overcounted empty page dropped surviving reply: %+v", got)
		}
		if !strings.Contains(got.Context, "already handled") {
			t.Errorf("context missing surviving reply:\n%s", got.Context)
		}
	})

	t.Run("recovers multi-page overcount and backfills short final page without refetching page 1", func(t *testing.T) {
		var commentPages []string
		tailAt := fixtureAt(9*time.Hour + 20*time.Minute)
		c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/notifications":
				_, _ = w.Write([]byte("[" + note("33", "mention", "Issue", "https://api.github.com/repos/example-org/example-repo/issues/33", t2) + "]"))
			case "/repos/example-org/example-repo/issues/33":
				_, _ = w.Write([]byte(`{"title":"Overcounted multi-page","state":"open","user":{"login":"alice"},"body":"opener","html_url":"https://github.com/example-org/example-repo/issues/33","comments":301}`))
			case "/repos/example-org/example-repo/issues/33/comments":
				page := r.URL.Query().Get("page")
				commentPages = append(commentPages, page)
				switch page {
				case "1":
					w.Header().Set("Link", `<https://api.github.com/repos/example-org/example-repo/issues/33/comments?per_page=100&page=2>; rel="next", <https://api.github.com/repos/example-org/example-repo/issues/33/comments?per_page=100&page=2>; rel="last"`)
					_, _ = w.Write([]byte(makeCommentPage(1, 100, "bob", 8*time.Hour)))
				case "2":
					_, _ = w.Write([]byte(`[{"id":101,"user":{"login":"bob"},"body":"comment-101","created_at":"` + fixtureAt(9*time.Hour+19*time.Minute) + `"},{"id":102,"user":{"login":"carol"},"body":"second page tail","created_at":"` + tailAt + `"}]`))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			default:
				http.NotFound(w, r)
			}
		})

		if _, moved, err := c.poller().Poll(context.Background()); err != nil || !moved {
			t.Fatalf("poll moved=%v err=%v", moved, err)
		}
		got := things(t, c)["example-org/example-repo#33"]
		if got.Sender != "carol" || got.Preview != "second page tail" || messageLastTime(t, got.Last) != tailAt {
			t.Fatalf("multi-page overcount state: %+v", got)
		}
		for _, want := range []string{"second page tail", "comment-101", "comment-100", "comment-95"} {
			if !strings.Contains(got.Context, want) {
				t.Errorf("context missing %q:\n%s", want, got.Context)
			}
		}
		if len(commentPages) != 3 || commentPages[0] != "4" || commentPages[1] != "1" || commentPages[2] != "2" {
			t.Errorf("comment pages fetched = %v, want [4 1 2]", commentPages)
		}
	})

	t.Run("backfills preceding page when final page has fewer than contextMoves comments", func(t *testing.T) {
		tailAt := fixtureAt(9*time.Hour + 25*time.Minute)
		c := newServer(t, func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/notifications":
				_, _ = w.Write([]byte("[" + note("34", "mention", "Issue", "https://api.github.com/repos/example-org/example-repo/issues/34", t2) + "]"))
			case "/repos/example-org/example-repo/issues/34":
				_, _ = w.Write([]byte(`{"title":"Short final page","state":"open","user":{"login":"alice"},"body":"opener","html_url":"https://github.com/example-org/example-repo/issues/34","comments":102}`))
			case "/repos/example-org/example-repo/issues/34/comments":
				switch r.URL.Query().Get("page") {
				case "2":
					w.Header().Set("Link", `<https://api.github.com/repos/example-org/example-repo/issues/34/comments?per_page=100&page=1>; rel="prev", <https://api.github.com/repos/example-org/example-repo/issues/34/comments?per_page=100&page=1>; rel="first"`)
					_, _ = w.Write([]byte(`[{"id":101,"user":{"login":"bob"},"body":"comment-101","created_at":"` + fixtureAt(9*time.Hour+24*time.Minute) + `"},{"id":102,"user":{"login":"carol"},"body":"comment-102","created_at":"` + tailAt + `"}]`))
				case "1":
					_, _ = w.Write([]byte(makeCommentPage(1, 100, "bob", 8*time.Hour)))
				default:
					_, _ = w.Write([]byte(`[]`))
				}
			default:
				http.NotFound(w, r)
			}
		})

		if _, moved, err := c.poller().Poll(context.Background()); err != nil || !moved {
			t.Fatalf("poll moved=%v err=%v", moved, err)
		}
		got := things(t, c)["example-org/example-repo#34"]
		if got.Sender != "carol" || got.Preview != "comment-102" {
			t.Fatalf("short final page state: %+v", got)
		}
		for _, want := range []string{"comment-102", "comment-101", "comment-100", "comment-95"} {
			if !strings.Contains(got.Context, want) {
				t.Errorf("context missing %q:\n%s", want, got.Context)
			}
		}
	})
}

func TestReviewRequestInlineOnlyCommentedReviewMarksReplied(t *testing.T) {
	reviewAt := fixtureAt(9*time.Hour + 10*time.Minute)
	replyAt := fixtureAt(9*time.Hour + 20*time.Minute)
	f := &fakeNotifications{
		prs: map[string]string{
			api12: strings.Replace(openPR(""), "{", `{"review_comments":1,`, 1),
			"/repos/example-org/example-repo/issues/12": `{"comments":1}`,
		},
		comments: map[string]string{
			api12 + "/reviews":  `[{"id":10,"user":{"login":"me"},"state":"COMMENTED","body":"","submitted_at":"` + reviewAt + `"}]`,
			api12 + "/comments": `[{"id":11,"user":{"login":"me"},"body":"Please handle the empty case.","created_at":"` + reviewAt + `"}]`,
			"/repos/example-org/example-repo/issues/12/comments": `[{"id":12,"user":{"login":"alice"},"body":"Updated, thanks.","created_at":"` + replyAt + `"}]`,
		},
		notifications: "[" + note("1", "review_requested", "PullRequest", "https://api.github.com"+api12, t2) + "]",
	}
	c := f.server(t)
	if _, moved, err := c.poller().Poll(context.Background()); err != nil || !moved {
		t.Fatalf("poll moved=%v err=%v", moved, err)
	}
	got := things(t, c)["example-org/example-repo#12"]
	if got.Done != "replied" {
		t.Fatalf("inline-only COMMENTED review followed by another comment: Done=%q, want %q", got.Done, "replied")
	}
}

type notification = gh.Notification
type messageHead = gh.MessageHead

const (
	messageLastPrefix    = gh.MessageLastPrefix
	forgetAfter          = gh.ForgetAfter
	notificationsPage    = gh.NotificationsPage
	maxNotificationPages = gh.MaxNotificationPages
	readAfter            = gh.ReadAfter
)
