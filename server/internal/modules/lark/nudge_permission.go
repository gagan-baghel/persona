package lark

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

const (
	nudgeTargetRunes  = 48
	nudgePreviewRunes = 80
)

// isOutboundPermissionNudge reports whether ix is an outbound-write permission approval whose Feishu nudge should
// carry recipient/preview context, a direct open link, and inline action buttons tied to the same interaction_id.
// Shell/local permissions, secret cards, private cards, and field forms stay on the tool-only text nudge.
func isOutboundPermissionNudge(ix proto.Interaction) bool {
	return ix.Kind == proto.IxPermission &&
		(ix.OutwardWrite || isProsePermission(ix)) &&
		!ix.Secret && !ix.Private && len(ix.Fields) == 0
}

type outboundSummaryLabels struct {
	chatPrefixes    []string
	channelPrefixes []string
	bodyMarkers     []string
	skipPrefixes    []string
}

var (
	outboundLabelsOnce sync.Once
	outboundLabels     outboundSummaryLabels
)

func loadOutboundSummaryLabels() outboundSummaryLabels {
	outboundLabelsOnce.Do(func() {
		addUnique := func(dst *[]string, s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				return
			}
			for _, existing := range *dst {
				if existing == s {
					return
				}
			}
			*dst = append(*dst, s)
		}
		// Derive localized summary line prefixes from the i18n catalogs so parsing stays in sync with
		// FormatOutboundSendSummary across en, zh-Hans, and ja without hardcoding localized text in Go.
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			confirm := i18n.T(lang, "assistant-outbound.send_confirm", i18n.Args{
				"channel":  "__CH__",
				"target":   "__TG__",
				"identity": "__ID__",
			})
			for _, line := range strings.Split(confirm, "\n") {
				trimmed := strings.TrimSpace(line)
				switch {
				case strings.Contains(trimmed, "__TG__"):
					if pre, _, ok := strings.Cut(trimmed, "__TG__"); ok {
						addUnique(&outboundLabels.chatPrefixes, pre)
						addUnique(&outboundLabels.skipPrefixes, pre)
					}
				case strings.Contains(trimmed, "__CH__"):
					if pre, _, ok := strings.Cut(trimmed, "__CH__"); ok {
						addUnique(&outboundLabels.channelPrefixes, pre)
						addUnique(&outboundLabels.skipPrefixes, pre)
					}
				case strings.Contains(trimmed, "__ID__"):
					if pre, _, ok := strings.Cut(trimmed, "__ID__"); ok {
						addUnique(&outboundLabels.skipPrefixes, pre)
					}
				default:
					addUnique(&outboundLabels.skipPrefixes, trimmed)
				}
			}
			for _, key := range []string{"assistant-outbound.send_scope", "assistant-outbound.send_mentions", "assistant-outbound.send_mentions_plain_text"} {
				rendered := i18n.T(lang, key, i18n.Args{"scope": "__V__", "mentions": "__V__"})
				if pre, _, ok := strings.Cut(strings.TrimSpace(rendered), "__V__"); ok {
					addUnique(&outboundLabels.skipPrefixes, pre)
				}
			}
			body := i18n.T(lang, "assistant-outbound.send_body", i18n.Args{"text": "__TX__"})
			if pre, _, ok := strings.Cut(body, "__TX__"); ok {
				addUnique(&outboundLabels.bodyMarkers, strings.TrimSpace(pre))
			}
		}
		for _, pre := range []string{"To:", "Recipient:", "Chat:"} {
			addUnique(&outboundLabels.chatPrefixes, pre)
			addUnique(&outboundLabels.skipPrefixes, pre)
		}
		for _, pre := range []string{"Channel:"} {
			addUnique(&outboundLabels.channelPrefixes, pre)
			addUnique(&outboundLabels.skipPrefixes, pre)
		}
	})
	return outboundLabels
}

// outboundNudgeContext extracts a concise, redacted target recipient/chat name and short one-line preview for an
// outbound-write permission card. It returns ("", "") for non-outbound, secret, or private interactions.
func outboundNudgeContext(ix proto.Interaction) (target, preview string) {
	if !isOutboundPermissionNudge(ix) {
		return "", ""
	}
	labels := loadOutboundSummaryLabels()
	summaryTarget, summaryBody, summaryFallback := parseOutboundSummary(ix.Summary, labels)
	inputTarget, inputPreview := parseOutboundToolInput(ix.ToolInput)

	target = firstNonEmpty(summaryTarget, inputTarget)
	preview = firstNonEmpty(strings.TrimSpace(ix.EditableText), summaryBody, inputPreview, summaryFallback)

	target = clip(oneLine(target), nudgeTargetRunes)
	preview = clip(oneLine(preview), nudgePreviewRunes)
	if preview != "" && preview == target {
		preview = ""
	}
	return target, preview
}

func parseOutboundSummary(summary string, labels outboundSummaryLabels) (target, body, fallback string) {
	summary = strings.TrimSpace(summary)
	if summary == "" {
		return "", "", ""
	}
	lines := strings.Split(summary, "\n")
	var channelFallback string
	for i, raw := range lines {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if body == "" {
			for _, marker := range labels.bodyMarkers {
				if line == marker {
					body = firstNonEmptyLine(lines[i+1:])
					break
				}
				if rest, ok := strings.CutPrefix(line, marker); ok {
					if v := strings.TrimSpace(rest); v != "" {
						body = v
					} else {
						body = firstNonEmptyLine(lines[i+1:])
					}
					break
				}
			}
			if body != "" {
				continue
			}
		}
		if target == "" {
			for _, pre := range labels.chatPrefixes {
				if rest, ok := strings.CutPrefix(line, pre); ok {
					if v := strings.TrimSpace(rest); v != "" {
						target = v
						break
					}
				}
			}
		}
		if channelFallback == "" {
			for _, pre := range labels.channelPrefixes {
				if rest, ok := strings.CutPrefix(line, pre); ok {
					if v := strings.TrimSpace(rest); v != "" {
						channelFallback = v
						break
					}
				}
			}
		}
		if fallback == "" && !hasAnyPrefix(line, labels.skipPrefixes) && !hasAnyPrefix(line, labels.bodyMarkers) {
			fallback = line
		}
	}
	if target == "" {
		target = channelFallback
	}
	return target, body, fallback
}

func parseOutboundToolInput(raw json.RawMessage) (target, preview string) {
	redacted := proto.RedactArgs(raw)
	if redacted == "" {
		return "", ""
	}
	var m map[string]any
	if json.Unmarshal([]byte(redacted), &m) != nil || len(m) == 0 {
		return "", ""
	}
	target = firstJSONField(m, "chat_name", "chat_title", "recipient_name", "recipient", "to", "target", "chat", "repo", "channel", "chat_id")
	preview = firstJSONField(m, "subject", "text", "body", "message", "content", "title", "comment")
	return target, preview
}

func firstJSONField(m map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := m[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				return s
			}
		case []any:
			var parts []string
			for _, elem := range x {
				if s, ok := elem.(string); ok {
					if s = strings.TrimSpace(s); s != "" {
						parts = append(parts, s)
					}
				}
			}
			if len(parts) > 0 {
				return strings.Join(parts, ", ")
			}
		}
	}
	return ""
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func firstNonEmptyLine(lines []string) string {
	for _, raw := range lines {
		if s := strings.TrimSpace(raw); s != "" {
			return s
		}
	}
	return ""
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}

func outboundNudgeDetail(target, preview string) string {
	switch {
	case target != "" && preview != "":
		return target + " · " + preview
	case target != "":
		return target
	default:
		return preview
	}
}

func outboundNudgeSenderLabel(ix proto.Interaction) (proto.SenderOption, bool) {
	if len(ix.SenderOptions) == 0 {
		return proto.SenderOption{}, false
	}
	return defaultAvailableSender(ix)
}

func canOneClickAllowNudge(ix proto.Interaction) (senderKey string, ok bool) {
	if ix.Secret || ix.Private || len(ix.Fields) > 0 || ix.HasVoiceLintHardBlocks() {
		return "", false
	}
	if len(ix.SenderOptions) == 0 {
		return "", true
	}
	defOpt, found := defaultAvailableSender(ix)
	if !found {
		return "", false
	}
	return string(defOpt.Key), true
}

func cardMentionOwner(openID string) string {
	clean := strings.NewReplacer(`"`, "", "<", "", ">", "", " ", "").Replace(strings.TrimSpace(openID))
	if clean == "" {
		return ""
	}
	return "<at id=" + clean + "></at>"
}

// permissionNudgeCard builds a compact, actionable Feishu reminder card for an outbound-write permission approval.
// Inline Allow/Deny buttons carry the same interaction_id and created_at as the original card so answering either card
// idempotently settles both.
func permissionNudgeCard(l i18n.Lang, ix proto.Interaction, v assistantwire.AskView, owner string, inTopic, sensitive bool, summary string) *botcard.Card {
	c := ixCard(l, v, "assistant-feishu_cards.nudge_tag", summary)
	tool := strings.TrimSpace(v.Tool)
	if tool == "" {
		tool = ix.ToolName
	}

	var lines []string
	if inTopic {
		if mention := cardMentionOwner(owner); mention != "" {
			lines = append(lines, mention)
		}
	}
	if tool != "" {
		lines = append(lines, "**"+botcard.EscapeMarkdown(tool)+"**")
	}
	if !sensitive {
		target, preview := outboundNudgeContext(ix)
		if target != "" {
			lines = append(lines, botcard.EscapeMarkdown(i18n.T(l, "assistant-feishu_cards.nudge_permission_target", i18n.Args{"target": target})))
		}
		if defOpt, ok := outboundNudgeSenderLabel(ix); ok && strings.TrimSpace(defOpt.Label) != "" {
			lines = append(lines, botcard.EscapeMarkdown(i18n.T(l, "assistant-feishu_cards.nudge_permission_sender", i18n.Args{"sender": defOpt.Label})))
		}
		if preview != "" {
			lines = append(lines, botcard.EscapeMarkdown(i18n.T(l, "assistant-feishu_cards.nudge_permission_preview", i18n.Args{"preview": preview})))
		}
	}
	if len(lines) > 0 {
		c.Markdown(strings.Join(lines, "\n"))
	}

	val := func(extra map[string]any) map[string]any {
		out := map[string]any{"a": "ix", "id": ix.ID}
		if !ix.CreatedAt.IsZero() {
			out["created_at"] = ix.CreatedAt.Format(time.RFC3339Nano)
		}
		for k, x := range extra {
			out[k] = x
		}
		return out
	}

	var bs []botcard.Button
	if senderKey, allowOK := canOneClickAllowNudge(ix); allowOK {
		extra := map[string]any{"allow": "1"}
		if senderKey != "" {
			extra["sender"] = senderKey
		}
		bs = append(bs, botcard.Btn(i18n.T(l, "assistant-feishu_cards.allow"), botcard.Primary, val(extra)))
	} else {
		c.Note(i18n.T(l, "assistant-feishu_cards.nudge_permission_open_to_approve"))
	}
	deny := botcard.Btn(i18n.T(l, "assistant-feishu_cards.deny"), botcard.Danger, val(map[string]any{"allow": "0"}))
	bs = append(bs, deny)
	c.Buttons(bs...)

	open, hint := openPage(l, v)
	c.AppendToLinks(open)
	c.Note(hint)
	return safeCard(l, c, deny, open)
}

// cardMessageIDs returns all unique non-empty Feishu card message IDs associated with c (original card and any posted
// ordinary or deadline nudge cards), omitting exclude.
func cardMessageIDs(c botCard, exclude string) []string {
	candidates := []string{c.MessageID, string(c.NudgeMessageID), string(c.DeadlineNudge.MessageID)}
	out := make([]string, 0, len(candidates))
	for _, mid := range candidates {
		if mid == "" || mid == exclude {
			continue
		}
		seen := false
		for _, prev := range out {
			if prev == mid {
				seen = true
				break
			}
		}
		if !seen {
			out = append(out, mid)
		}
	}
	return out
}

func (s core) closeCardMessagesAsync(ids []string, ix proto.Interaction, how string) {
	if len(ids) == 0 {
		return
	}
	s.t.workers.Add(1)
	go func() {
		defer s.t.workers.Done()
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		for _, mid := range ids {
			s.botCardDone(ctx, mid, ix, how)
		}
	}()
}
