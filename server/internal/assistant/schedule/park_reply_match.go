package schedule

import (
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/connectorwire"
)

// LarkReplyID reports whether id is a valid non-empty Lark identifier token.
func LarkReplyID(id string) bool {
	return id != "" && len(id) <= 200 && strings.IndexFunc(id, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-')
	}) < 0
}

// LarkReplyURL verifies that raw is the exact Feishu/Lark topic AppLink matching w and returns its canonical URL.
func LarkReplyURL(raw string, w connectorwire.LarkReplyWatch) string {
	u, err := url.Parse(raw)
	host := "applink.feishu.cn"
	if w.Brand == "lark" {
		host = "applink.larksuite.com"
	}
	if err != nil || u.Scheme != "https" || u.Host != host || u.User != nil || u.Path != "/client/thread/open" || u.Fragment != "" {
		return ""
	}
	q, err := url.ParseQuery(u.RawQuery)
	if err != nil || len(q["open_chat_id"]) != 1 || connectorwire.LarkChatID(q.Get("open_chat_id")) != w.ChatID ||
		len(q["open_thread_id"]) != 1 || connectorwire.LarkThreadID(q.Get("open_thread_id")) != w.ThreadID {
		return ""
	}
	if ids, present := q["message_id"]; present && (len(ids) != 1 || connectorwire.LarkMessageID(ids[0]) != w.RequestMessageID) {
		return ""
	}
	u.RawQuery = q.Encode()
	return u.String()
}

// LarkReplyBinding reports whether w is a valid exact lark-cli topic reply binding matching contactURL.
func LarkReplyBinding(contactURL string, w *connectorwire.LarkReplyWatch) bool {
	if w == nil || w.Source != "larkcli" || w.Brand != "feishu" && w.Brand != "lark" || w.AccountOpenID == w.PersonOpenID {
		return false
	}
	for _, id := range []string{w.AppID.String(), w.AccountOpenID.String(), w.PersonOpenID.String(), w.ChatID.String(), w.ThreadID.String(), w.RequestMessageID.String()} {
		if !LarkReplyID(id) {
			return false
		}
	}
	return LarkReplyURL(contactURL, *w) != ""
}

// LarkReplyMatches verifies an observed lark-cli topic reply against the saved person_reply park binding and times.
func LarkReplyMatches(parkAt time.Time, contactURL, contactStatus string, sentAt time.Time, w *connectorwire.LarkReplyWatch, hasReply bool, o connectorwire.LarkReplyObservation, now time.Time) bool {
	if parkAt.IsZero() || !LarkReplyBinding(contactURL, w) || hasReply {
		return false
	}
	q, r := o.Request, o.Reply
	if o.Watch != *w || o.CheckedAt.Before(parkAt) || o.CheckedAt.After(now) || q.ID != w.RequestMessageID ||
		!LarkReplyID(r.ID.String()) || r.ID == q.ID || contactStatus != "sent" || sentAt.IsZero() ||
		r.SenderType != connectorwire.LarkSenderTypeUser || r.IDType != connectorwire.LarkSenderIDTypeOpenID || r.SenderID != connectorwire.LarkSenderID(w.PersonOpenID) ||
		r.AppID != "" || q.ChatID != w.ChatID || r.ChatID != w.ChatID || q.ThreadID != w.ThreadID || r.ThreadID != w.ThreadID {
		return false
	}
	askedByUser := q.SenderType == connectorwire.LarkSenderTypeUser && q.IDType == connectorwire.LarkSenderIDTypeOpenID && q.SenderID == connectorwire.LarkSenderID(w.AccountOpenID) && q.AppID == ""
	askedByBot := q.SenderType == connectorwire.LarkSenderTypeApp && q.SenderID != "" &&
		(q.IDType == connectorwire.LarkSenderIDTypeAppID && q.SenderID == connectorwire.LarkSenderID(w.AppID) || q.AppID == w.AppID)
	if !askedByUser && !askedByBot || LarkReplyURL(q.URL, *w) != LarkReplyURL(contactURL, *w) {
		return false
	}
	for _, m := range []connectorwire.LarkReplyMessage{q, r} {
		if m.At.IsZero() || !m.Before.After(m.At) || m.Before.Sub(m.At) > time.Minute || m.Before.After(o.CheckedAt) {
			return false
		}
	}
	return !sentAt.Before(q.At) && sentAt.Before(q.Before) && !q.Before.After(parkAt) &&
		r.At.After(parkAt) && !r.At.Before(q.Before)
}

// ParkSourceURL reports whether raw is a non-root http(s) URL without whitespace or userinfo.
func ParkSourceURL(raw string) bool {
	if len(raw) > 2000 || strings.IndexFunc(raw, unicode.IsSpace) >= 0 {
		return false
	}
	u, err := url.Parse(raw)
	return err == nil && (u.Scheme == "https" || u.Scheme == "http") && u.Hostname() != "" && u.User == nil &&
		u.Path != "" && u.Path != "/"
}

// ParkPathSegments normalizes dot segments and decodes path segments like the web router.
func ParkPathSegments(path string) []string {
	var segments []string
	for segment := range strings.SplitSeq(strings.TrimPrefix(path, "/"), "/") {
		decoded, err := url.PathUnescape(segment)
		if err != nil || !utf8.ValidString(decoded) {
			decoded = segment
		}
		switch decoded {
		case ".":
		case "..":
			if len(segments) > 0 {
				segments = segments[:len(segments)-1]
			}
		default:
			segments = append(segments, decoded)
		}
	}
	return slices.DeleteFunc(segments, func(segment string) bool { return segment == "" })
}

// ParkReviewURL reports whether raw is a valid pull request or merge request URL.
func ParkReviewURL(raw string) bool {
	if !ParkSourceURL(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	if len(p) < 4 {
		return false
	}
	n, err := strconv.Atoi(p[len(p)-1])
	return err == nil && n > 0 && (p[len(p)-2] == "pull" ||
		p[len(p)-2] == "merge_requests" && (p[len(p)-3] != "-" || len(p) >= 5))
}

// BareMergeRequestURL recognizes the MR object path without the GitLab route separator.
func BareMergeRequestURL(raw string) bool {
	if !ParkReviewURL(raw) {
		return false
	}
	u, _ := url.Parse(raw)
	p := strings.Split(strings.Trim(u.Path, "/"), "/")
	return p[len(p)-2] == "merge_requests" && p[len(p)-3] != "-"
}
