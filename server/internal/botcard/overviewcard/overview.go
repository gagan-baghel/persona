// Package overviewcard renders the server-owned overview digest with Feishu
// primitives. It is a leaf library shared by the Lark and briefing modules: no
// priority scoring or reordering happens here.
//
//persona:layer library
package overviewcard

import (
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/i18n"
)

const (
	maxTopItems = 10
	maxTitle    = 48

	// Briefings append a note and may append one button row after the digest.
	// The row recursively counts as a column set, column and button.
	chromeBytes      = 1024
	chromeComponents = 4
)

type bucket struct {
	key   string
	label string
	count int
}

// Append adds the digest's Top-N table and lifecycle distribution to base. The
// degradation order is native chart -> distribution table -> compact Markdown.
// The returned fallback is plain text (no Markdown/HTML entities). If every
// candidate would exceed Feishu's limits, base is returned unchanged with the
// plain-text fallback so the caller can still deliver the information safely.
func Append(base *botcard.Card, digest assistantwire.OverviewDigest, lang i18n.Lang, webBase string, charts bool) (*botcard.Card, string) {
	items := digest.TopN
	if len(items) > maxTopItems {
		items = items[:maxTopItems]
	}
	distribution := lifecycleBuckets(digest)
	fallback := plainFallback(lang, items, distribution)
	if len(items) == 0 && len(distribution) == 0 {
		return base, ""
	}
	for _, mode := range []string{"chart", "table", "compact"} {
		candidate := cloneCard(base)
		if candidate == nil {
			title := i18n.T(lang, "assistant-feishu_cards.overview_review_title")
			candidate = botcard.NewCard(title, botcard.Orange, title)
		}
		appendReview(candidate, lang, webBase, items, mode == "compact")
		appendDistribution(candidate, lang, distribution, charts, mode)
		if fits(candidate) {
			return candidate, fallback
		}
	}
	return base, fallback
}

// Signature is the quiet-refresh fingerprint. GeneratedAt is deliberately left
// out: a fresh read with identical content must not edit the standing card.
func Signature(digest assistantwire.OverviewDigest, charts bool) string {
	raw, _ := json.Marshal(struct {
		Axis     string                               `json:"axis"`
		TopN     []assistantwire.OverviewPriorityItem `json:"top_n,omitempty"`
		Clusters []assistantwire.OverviewCluster      `json:"clusters,omitempty"`
		Totals   *assistantwire.OverviewDigestTotals  `json:"totals,omitempty"`
		Charts   bool                                 `json:"charts"`
	}{digest.Axis, digest.TopN, digest.Clusters, digest.Totals, charts})
	return string(raw)
}

func cloneCard(base *botcard.Card) *botcard.Card {
	if base == nil {
		return nil
	}
	out := *base
	out.Body.Elements = append([]any(nil), base.Body.Elements...)
	return &out
}

func fits(card *botcard.Card) bool {
	if card == nil {
		return false
	}
	raw := card.JSON()
	return len(raw) <= assistantwire.AnswerCardMaxBytes-chromeBytes &&
		botcard.CountComponents(card.Body.Elements) <= botcard.MaxFeishuCardComponents-chromeComponents &&
		botcard.ValidateCardNesting(raw) == nil
}

func appendReview(card *botcard.Card, lang i18n.Lang, webBase string, items []assistantwire.OverviewPriorityItem, compact bool) {
	if len(items) == 0 {
		return
	}
	card.Markdown("**" + botcard.EscapeMarkdown(i18n.T(lang, "assistant-feishu_cards.overview_review_title")) + "**")
	if compact {
		for _, item := range items {
			card.Markdown(compactItem(lang, webBase, item))
		}
		return
	}
	columns := []botcard.TableColumn{
		botcard.NewTableColumnWith("status", i18n.T(lang, "assistant-feishu_cards.task_col_status"), botcard.WithTableColumnDataType("options")),
		botcard.NewTableColumn("item", i18n.T(lang, "assistant-feishu_cards.overview_col_item")),
		botcard.NewTableColumn("age", i18n.T(lang, "assistant-feishu_cards.overview_col_age")),
	}
	rows := make([]map[string]any, 0, len(items))
	for _, item := range items {
		label, color := statusLabel(lang, item)
		rows = append(rows, map[string]any{
			"status": botcard.NewTableOptionCell(label, color),
			"item":   botcard.NewTableLinkCell(cleanClip(item.Title, maxTitle), itemLink(webBase, item)),
			"age":    duration(lang, item),
		})
	}
	if table := botcard.TableBlock(columns, rows, botcard.WithTablePageSize(len(rows))); table != nil {
		card.Body.Elements = append(card.Body.Elements, table)
	}
}

func compactItem(lang i18n.Lang, webBase string, item assistantwire.OverviewPriorityItem) string {
	label, color := statusLabel(lang, item)
	title := botcard.EscapeMarkdownSafe(cleanClip(item.Title, maxTitle))
	if link := itemLink(webBase, item); link != "" {
		title = "[" + title + "](" + link + ")"
	}
	return botcard.InlineTag(label, color) + " " + title + " · " + botcard.EscapeMarkdownSafe(duration(lang, item))
}

func appendDistribution(card *botcard.Card, lang i18n.Lang, buckets []bucket, charts bool, mode string) {
	if len(buckets) == 0 {
		return
	}
	card.Markdown("**" + botcard.EscapeMarkdown(i18n.T(lang, "assistant-feishu_cards.overview_distribution_title")) + "**")
	if mode == "compact" {
		for _, b := range buckets {
			card.Markdown(botcard.InlineTag(displayBucket(lang, b), lifecycleColor(b.key)) + " " + strconv.Itoa(b.count))
		}
		return
	}
	if mode == "chart" && charts {
		points := make([]botcard.ChartPoint, 0, len(buckets))
		series := i18n.T(lang, "assistant-feishu_cards.overview_series_open")
		for _, b := range buckets {
			points = append(points, botcard.NewChartPoint(series, displayBucket(lang, b), float64(b.count)))
		}
		if chart := botcard.ChartBlock("pie", points, botcard.WithChartHeaders(
			i18n.T(lang, "assistant-feishu_cards.overview_col_state"), "",
			i18n.T(lang, "assistant-feishu_cards.overview_col_count"))); chart != nil {
			card.Body.Elements = append(card.Body.Elements, chart)
		}
		return
	}
	columns := []botcard.TableColumn{
		botcard.NewTableColumn("state", i18n.T(lang, "assistant-feishu_cards.overview_col_state")),
		botcard.NewTableColumn("count", i18n.T(lang, "assistant-feishu_cards.overview_col_count")),
	}
	rows := make([]map[string]any, 0, len(buckets))
	for _, b := range buckets {
		rows = append(rows, map[string]any{"state": displayBucket(lang, b), "count": b.count})
	}
	if table := botcard.TableBlock(columns, rows, botcard.WithTablePageSize(min(10, len(rows)))); table != nil {
		card.Body.Elements = append(card.Body.Elements, table)
	}
}

func lifecycleBuckets(digest assistantwire.OverviewDigest) []bucket {
	totals := map[string]int{}
	for _, cluster := range digest.Clusters {
		for state, count := range cluster.Lifecycle {
			if count > 0 {
				totals[state] += count
			}
		}
	}
	if len(totals) == 0 {
		// Older digest writers may omit Lifecycle. Cluster Open is still the same
		// server projection, so use it rather than deriving any priority signal.
		out := make([]bucket, 0, len(digest.Clusters))
		for _, cluster := range digest.Clusters {
			if cluster.Open <= 0 {
				continue
			}
			label := strings.TrimSpace(cluster.Label)
			if label == "" {
				label = cluster.Key
			}
			out = append(out, bucket{key: cluster.Key, label: cleanClip(label, 40), count: cluster.Open})
		}
		return out
	}
	known := []string{
		string(assistantwire.OverviewLifecycleActive),
		string(assistantwire.OverviewLifecycleNeedsRecheck),
		string(assistantwire.OverviewLifecycleExpired),
		string(assistantwire.OverviewLifecycleRecipientInvalid),
		string(assistantwire.OverviewLifecycleUnset),
	}
	out := make([]bucket, 0, len(totals))
	seen := map[string]bool{}
	for _, state := range known {
		if count := totals[state]; count > 0 {
			out = append(out, bucket{key: state, label: state, count: count})
			seen[state] = true
		}
	}
	unknown := make([]string, 0)
	for state := range totals {
		if !seen[state] {
			unknown = append(unknown, state)
		}
	}
	sort.Strings(unknown)
	for _, state := range unknown {
		out = append(out, bucket{key: state, label: cleanClip(state, 40), count: totals[state]})
	}
	return out
}

func displayBucket(lang i18n.Lang, b bucket) string {
	if isLifecycleKey(b.key) {
		return localizedLifecycleLabel(lang, b.key)
	}
	return b.label
}

func localizedLifecycleLabel(lang i18n.Lang, key string) string {
	switch key {
	case string(assistantwire.OverviewLifecycleActive):
		return i18n.T(lang, "assistant-feishu_cards.overview_status_active")
	case string(assistantwire.OverviewLifecycleNeedsRecheck):
		return i18n.T(lang, "assistant-feishu_cards.overview_status_needs_recheck")
	case string(assistantwire.OverviewLifecycleExpired):
		return i18n.T(lang, "assistant-feishu_cards.overview_status_expired")
	case string(assistantwire.OverviewLifecycleRecipientInvalid):
		return i18n.T(lang, "assistant-feishu_cards.overview_status_recipient_invalid")
	default:
		return i18n.T(lang, "assistant-feishu_cards.overview_status_unset")
	}
}

func statusLabel(lang i18n.Lang, item assistantwire.OverviewPriorityItem) (string, string) {
	state := string(item.LifecycleState)
	if state != "" && state != string(assistantwire.OverviewLifecycleActive) {
		return localizedLifecycleLabel(lang, state), lifecycleColor(state)
	}
	key := "todo"
	switch item.Kind {
	case assistantwire.OverviewDigestKindAsk:
		key = "ask"
	case assistantwire.OverviewDigestKindAcceptance:
		key = "acceptance"
	case assistantwire.OverviewDigestKindDecision:
		key = "decision"
	case assistantwire.OverviewDigestKindTask:
		key = "task"
	}
	color := botcard.Blue
	if item.Kind == assistantwire.OverviewDigestKindAsk || item.Kind == assistantwire.OverviewDigestKindAcceptance || item.Kind == assistantwire.OverviewDigestKindDecision {
		color = botcard.Orange
	}
	return i18n.T(lang, "assistant-feishu_cards.overview_kind_"+key), color
}

func lifecycleColor(state string) string {
	switch state {
	case string(assistantwire.OverviewLifecycleExpired), string(assistantwire.OverviewLifecycleRecipientInvalid):
		return botcard.Red
	case string(assistantwire.OverviewLifecycleNeedsRecheck):
		return botcard.Orange
	case string(assistantwire.OverviewLifecycleActive):
		return botcard.Green
	default:
		return botcard.Grey
	}
}

func duration(lang i18n.Lang, item assistantwire.OverviewPriorityItem) string {
	seconds := item.AgeSeconds
	if item.WaitingSeconds > 0 {
		seconds = item.WaitingSeconds
	}
	d := time.Duration(seconds) * time.Second
	switch {
	case d < time.Hour:
		return i18n.T(lang, "assistant-feishu_cards.board_wait_minutes", i18n.Args{"count": max(0, int(d.Minutes()))})
	case d < 24*time.Hour:
		return i18n.T(lang, "assistant-feishu_cards.board_wait_hours", i18n.Args{"count": int(d.Hours())})
	default:
		return i18n.T(lang, "assistant-feishu_cards.board_wait_days", i18n.Args{"count": int(d.Hours() / 24)})
	}
}

func itemLink(webBase string, item assistantwire.OverviewPriorityItem) string {
	if item.DeepLink == nil {
		return ""
	}
	var path string
	switch {
	case item.DeepLink.TodoID != "":
		path = deeplink.Todo(string(item.DeepLink.TodoID))
	case item.DeepLink.ConversationID != "":
		path = deeplink.Conversation(string(item.DeepLink.ConversationID))
	case item.DeepLink.TaskID != "":
		path = "/routines"
	}
	link := deeplink.Web(webBase, path)
	if link == "" {
		return ""
	}
	if normalized, ok := botcard.NormalizeVisualURL(link); ok {
		return normalized
	}
	return ""
}

func plainFallback(lang i18n.Lang, items []assistantwire.OverviewPriorityItem, buckets []bucket) string {
	var b strings.Builder
	if len(items) > 0 {
		b.WriteString(i18n.T(lang, "assistant-feishu_cards.overview_review_title"))
		for _, item := range items {
			label, _ := statusLabel(lang, item)
			fmt.Fprintf(&b, "\n· %s · %s · %s", cleanClip(label, 24), cleanClip(item.Title, maxTitle), duration(lang, item))
		}
	}
	if len(buckets) > 0 {
		if b.Len() > 0 {
			b.WriteString("\n")
		}
		b.WriteString(i18n.T(lang, "assistant-feishu_cards.overview_distribution_title"))
		for _, bucket := range buckets {
			label := bucket.label
			if isLifecycleKey(bucket.key) {
				label = localizedLifecycleLabel(lang, bucket.key)
			}
			fmt.Fprintf(&b, "\n· %s · %d", cleanClip(label, 40), bucket.count)
		}
	}
	return strings.TrimSpace(b.String())
}

func isLifecycleKey(key string) bool {
	switch key {
	case string(assistantwire.OverviewLifecycleActive), string(assistantwire.OverviewLifecycleNeedsRecheck),
		string(assistantwire.OverviewLifecycleExpired), string(assistantwire.OverviewLifecycleRecipientInvalid),
		string(assistantwire.OverviewLifecycleUnset):
		return true
	default:
		return false
	}
}

func cleanClip(s string, limit int) string {
	s = strings.Map(func(r rune) rune {
		if r == '\r' || r == '\n' || r == '\t' {
			return ' '
		}
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= limit {
		return s
	}
	return string(r[:max(0, limit-1)]) + "…"
}
