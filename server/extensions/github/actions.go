package github

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/server/extensions/github/internal/wire"
)

func ActionNames() []string { return []string{"github_comment", "github_review"} }

// CanWrite rejects known read-only grants. Fine-grained tokens without a
// scope header rely on GitHub's repository permissions.
func CanWrite(scopes []string, known bool) bool {
	_, write, _ := ScopeCoverage(scopes)
	return !known || write
}

type writeArgs struct {
	Repo   string `json:"repo"`
	Number int    `json:"number"`
	Body   string `json:"body"`
	Event  string `json:"event"`
	// The thread page's reply (POST /api/v1/connectors/github/thread/reply): {chat: "owner/repo#12", text}.
	Chat string `json:"chat"`
	Text string `json:"text"`
}

func (a writeArgs) ref() string { return ThreadID(a.Repo, a.Number) }

func ParseWrite(name string, args json.RawMessage, validRepo func(string) bool) (writeArgs, error) {
	var a writeArgs
	if name != "github_comment" && name != "github_review" {
		return a, fmt.Errorf("unknown tool %s", name)
	}
	if err := json.Unmarshal(args, &a); err != nil {
		return a, fmt.Errorf("invalid arguments: %v", err)
	}
	a.Repo = strings.TrimSpace(a.Repo)
	a.Event = strings.TrimSpace(a.Event)
	a.Chat = strings.TrimSpace(a.Chat)
	if a.Chat != "" {
		repo, num, ok := CanonicalThread(a.Chat, validRepo)
		if !ok {
			return a, fmt.Errorf("chat must be owner/name#<number>")
		}
		if (a.Repo != "" && a.Repo != repo) || (a.Number != 0 && a.Number != num) {
			return a, fmt.Errorf("chat and repo/number disagree")
		}
		a.Repo, a.Number = repo, num
	}
	if a.Body == "" {
		a.Body = a.Text
	}
	a.Body = strings.TrimSpace(a.Body)
	switch {
	case !validRepo(a.Repo) || a.Number <= 0:
		return a, fmt.Errorf("repo must be owner/name and number a PR / issue number")
	case name == "github_comment" && a.Body == "":
		return a, fmt.Errorf("body is required")
	case name == "github_review" && a.Event != "APPROVE" && a.Event != "REQUEST_CHANGES" && a.Event != "COMMENT":
		return a, fmt.Errorf("event must be APPROVE, REQUEST_CHANGES or COMMENT")
	case name == "github_review" && a.Event != "APPROVE" && a.Body == "":
		return a, fmt.Errorf("body is required to %s", strings.ToLower(strings.ReplaceAll(a.Event, "_", " ")))
	}
	return a, nil
}

// Describe is the phone's card: the action, the PR / issue (with its title when GitHub answers quickly), the full
// text. Arguments it cannot read are listed as they are.
func (c Request) Describe(ctx context.Context, name string, args json.RawMessage, validRepo func(string) bool) (visible, summary string) {
	a, err := ParseWrite(name, args, validRepo)
	if err != nil {
		return "", name + " " + string(args)
	}
	where := a.ref()
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	var it struct {
		Title string `json:"title"`
	}
	if _, err := c.get(ctx, fmt.Sprintf("/repos/%s/issues/%d", a.Repo, a.Number), &it); err == nil && it.Title != "" {
		where += "「" + it.Title + "」"
	}
	// The text is GitHub Markdown: the card draws it as it will read there (#24196). The title goes in unescaped, as
	// GitHub shows it: escaping would put backslashes in a push and on a client that draws the card literally.
	visible = a.Repo + " 仓库能看到的所有人（公开仓库是所有人）"
	var head string
	switch {
	case name == "github_comment":
		head = "在 GitHub 上评论 " + where
	case a.Event == "APPROVE":
		head = "【批准】在 GitHub 上批准（approve）这个 PR：" + where
	case a.Event == "REQUEST_CHANGES":
		head = "在 GitHub 上要求修改（request changes）" + where
	default:
		head = "在 GitHub 上评审（comment）" + where
	}
	if a.Body == "" {
		return visible, head
	}
	return visible, head + "：\n\n" + a.Body
}

// Post is handed to an approved action only. A read-only source has no Post.
type Post func(ctx context.Context, path string, body []byte, out any) error

type WriteResult = wire.WriteResult

// DoRef sends one named action. Only the host can authorize a new attempt.
// A missing or unreadable id must not turn a successful write into a retry.
func (post Post) DoRef(ctx context.Context, name string, args json.RawMessage, validRepo func(string) bool) (WriteResult, error) {
	if post == nil {
		return WriteResult{}, fmt.Errorf("read-only GitHub source")
	}
	a, err := ParseWrite(name, args, validRepo)
	if err != nil {
		return WriteResult{}, err
	}
	path := fmt.Sprintf("/repos/%s/issues/%d/comments", a.Repo, a.Number)
	prefix := "Commented on "
	payload := map[string]string{}
	if a.Body != "" {
		payload["body"] = a.Body
	}
	if name == "github_review" {
		path = fmt.Sprintf("/repos/%s/pulls/%d/reviews", a.Repo, a.Number)
		prefix = "Review (" + a.Event + ") submitted on "
		payload["event"] = a.Event
	}
	body, _ := json.Marshal(payload)
	var out struct {
		ID      json.RawMessage `json:"id"`
		HTMLURL string          `json:"html_url"`
	}
	if err := post(ctx, path, body, &out); err != nil {
		return WriteResult{}, err
	}
	return WriteResult{Repo: a.Repo, Number: a.Number, Text: prefix + a.ref() + ": " + out.HTMLURL, MessageRef: wholeID(out.ID)}, nil
}

// wholeID is an id GitHub answered as a positive whole number, in decimal; "" for anything else (none, a string, a
// fraction, an object, one past int64): no message ref, not an error.
func wholeID(raw json.RawMessage) string {
	s := strings.TrimSpace(string(raw))
	n, err := strconv.ParseInt(s, 10, 64)
	if err != nil || n <= 0 || strconv.FormatInt(n, 10) != s {
		return ""
	}
	return s
}
