package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestArchiveResumeAfterInterruptedPage(t *testing.T) {
	const thread = "Example/Repo#7"
	now := time.Now().UTC().Truncate(time.Second)
	before := now.Add(-time.Hour).Format(time.RFC3339)
	stamp := now.Format(time.RFC3339)
	old := fmt.Sprintf(`{"since":%q,"threads":{"Example/Repo#7":%q},"rechecked":true}`, before, before)
	interrupted := true
	req := func(_ context.Context, method, path string, _ http.Header, out any) (int, http.Header, error) {
		u, err := url.Parse(path)
		if err != nil || method != http.MethodGet {
			t.Fatalf("request %s %q: %v", method, path, err)
		}
		var data string
		switch u.Path {
		case "/search/issues":
			if !strings.HasSuffix(u.Query().Get("q"), "updated:>="+before) {
				t.Fatalf("lost search cursor: %s", path)
			}
			data = fmt.Sprintf(`{"total_count":1,"items":[{"number":7,"repository_url":"https://api.github.com/repos/Example/Repo","created_at":%q,"updated_at":%q,"state":"closed","closed_at":%q}]}`, before, stamp, stamp)
		case "/repos/Example/Repo/issues/7/comments":
			if u.Query().Get("since") != before {
				t.Fatalf("lost message cursor: %s", path)
			}
			switch u.Query().Get("page") {
			case "1":
				var comments []string
				for n := 1; n <= 100; n++ {
					comments = append(comments, fmt.Sprintf(`{"id":%d,"body":"example","created_at":%q}`, n, stamp))
				}
				data = "[" + strings.Join(comments, ",") + "]"
			case "2":
				if interrupted {
					return 0, nil, context.Canceled
				}
				data = fmt.Sprintf(`[{"id":101,"body":"tail","created_at":%q}]`, stamp)
			default:
				t.Fatalf("unexpected page: %s", path)
			}
		default:
			t.Fatalf("unexpected request: %s", path)
		}
		return http.StatusOK, nil, json.Unmarshal([]byte(data), out)
	}
	low := func() bool { return false }
	reader := NewArchive(req, low, low, ArchiveListPages, ArchiveForget)
	batches, next, more, err := reader.Changes(t.Context(), old, 10, "me")
	if !errors.Is(err, context.Canceled) || more || next != old || len(batches) != 0 {
		t.Fatalf("interruption returned %d batches, %s, more=%t, %v", len(batches), next, more, err)
	}
	interrupted = false
	batches, next, more, err = reader.Changes(t.Context(), next, 10, "me")
	if err != nil || more || len(batches) != 1 || batches[0].Chat.ID != "Example-Repo-7" || len(batches[0].Messages) != 102 {
		t.Fatalf("resume returned %d batches, %s, more=%t, %v", len(batches), next, more, err)
	}
	messages := batches[0].Messages
	var cur ArchiveCursor
	if json.Unmarshal([]byte(next), &cur) != nil || !cur.Since.Equal(now) || !cur.Threads[thread].Equal(now) || cur.States[thread] != "closed" ||
		messages[0].ID != "c1" || messages[100].ID != "c101" || string(messages[101].ID) != fmt.Sprintf("state-closed-%d", now.Unix()) {
		t.Fatalf("lost the same-second tail or state: %s", next)
	}
}

func TestInboxCommitAndReplay(t *testing.T) {
	var inbox Inbox
	inbox.Reset(3, true)
	const thread = "Example/Repo#7"
	now := time.Now().UTC().Truncate(time.Second)
	stamp := now.Format(time.RFC3339)
	previous := fmt.Sprintf(`gh-message:{"at":%q,"ids":["comment:1"]}#3`, stamp)
	current := fmt.Sprintf(`gh-message:{"at":%q,"ids":["comment:1","comment:2"]}#3`, stamp)
	var n Notification
	n.ID, n.Reason, n.UpdatedAt = "7", "mention", now
	n.Subject.Type, n.Subject.URL = "Issue", "https://api.github.com/repos/Example/Repo/issues/7"
	n.Repository.FullName = "Example/Repo"
	muted := n
	muted.ID, muted.Repository.FullName, muted.Subject.URL = "8", "Example/Muted", "https://api.github.com/repos/Example/Muted/issues/8"
	notes := []Notification{n, muted, n}
	reads, saves := 0, 0
	req := func(_ context.Context, _, path string, _ http.Header, out any) (int, http.Header, error) {
		reads++
		data := `{"state":"open","comments":1}`
		switch path {
		case "/repos/Example/Repo/issues/7":
		case "/repos/Example/Repo/issues/7/comments?per_page=100&page=1":
			data = fmt.Sprintf(`[{"id":2,"user":{"login":"Example"},"body":"New","created_at":%q}]`, stamp)
		default:
			t.Fatalf("muted or unexpected read: %s", path)
		}
		return http.StatusOK, nil, json.Unmarshal([]byte(data), out)
	}
	hooks := InboxIO{
		Account:  func(context.Context) string { return "me" },
		RatesLow: func() bool { return false }, MaxDetails: DefaultMaxDetails,
		AvatarRef:    func(_ context.Context, login, address string) string { return AvatarRef(login, address) },
		PreviousLast: func(context.Context, string) string { return previous },
		SaveCursors: func(_ context.Context, updates map[string]MessageRecord, epoch uint64, _ time.Time) error {
			saves++
			if epoch != 3 || len(updates) != 1 || updates[thread].Last != current || len(inbox.seen)+len(inbox.marks)+len(inbox.Collect()) != 0 {
				t.Fatalf("early publication or lost cursor: %+v", updates)
			}
			if saves == 1 {
				return errors.New("write failed")
			}
			return nil
		},
	}
	p := inbox.Poller(req, NewRules("", []string{"example/muted"}, nil), hooks)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if moved, retry := p.ApplyNotifications(ctx, notes, true, now); moved || !retry || saves != 0 {
		t.Fatal("canceled poll saved a cursor")
	}
	if moved, retry := p.ApplyNotifications(t.Context(), notes, true, now); moved || !retry || saves != 1 || len(inbox.seen)+len(inbox.marks)+len(inbox.Collect()) != 0 {
		t.Fatal("failed save published the round")
	}
	reads = 0
	for run := 0; run < 2; run++ {
		moved, retry := p.ApplyNotifications(t.Context(), notes, true, now)
		rows := inbox.Collect()
		if retry || moved != (run == 0) || len(rows) != 1 || rows[0].Thread != thread || rows[0].Last != current || rows[0].Preview != "New" || reads != 2 || saves != 2 {
			t.Fatalf("round %d: rows=%+v moved=%t retry=%t reads=%d saves=%d", run, rows, moved, retry, reads, saves)
		}
	}
}

func TestRecallAfterLostDeleteResponse(t *testing.T) {
	const comment = "/repos/Example/Repo/issues/comments/42"
	const issue = "/repos/Example/Repo/issues/7"
	var calls []string
	req := Request(func(_ context.Context, method, path string, _ http.Header, _ any) (int, http.Header, error) {
		calls = append(calls, method+" "+path)
		if len(calls) == 1 {
			return 0, nil, context.DeadlineExceeded
		}
		if path == issue {
			return http.StatusOK, nil, nil
		}
		return http.StatusNotFound, nil, errors.New("not found")
	})
	opts := RecallOptions{Timeout: time.Minute, ProbeTimeout: time.Second, ValidRepo: validArchiveRepo,
		BeforeSending: func(error) bool { return false }, ErrRecallUnknown: errors.New("unknown")}
	target := json.RawMessage(`{"ref":"Example/Repo#7"}`)
	if err := req.Recall(t.Context(), "github_comment", "42", target, opts); !errors.Is(err, opts.ErrRecallUnknown) {
		t.Fatalf("lost reply: %v", err)
	}
	if err := req.Recall(t.Context(), "github_comment", "42", target, opts); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(calls, []string{"DELETE " + comment, "DELETE " + comment, "GET " + comment, "GET " + issue}) {
		t.Fatal(calls)
	}
}
