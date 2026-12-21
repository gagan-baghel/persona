package schedule

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/deeplink"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	waitingSkipTargetRunes   = 48
	waitingSkipQuestionRunes = 80
)

type waitingSkipIxReq struct {
	InteractionID wireids.InteractionID `json:"interaction_id"`
}

type waitingSkipIxResp struct {
	OK          bool              `json:"ok"`
	Interaction proto.Interaction `json:"interaction"`
}

// waitingSkipLink builds the validated in-app deep link path for the conversation blocking a scheduled run.
func waitingSkipLink(machine, session string, sess proto.Session, continuesSource bool) string {
	session = strings.TrimSpace(session)
	if session == "" {
		return ""
	}
	var link string
	if !continuesSource || sess.Assistant || strings.TrimSpace(machine) == "" {
		link = deeplink.Conversation(session)
	} else {
		link = deeplink.Session(machine, session)
	}
	if !assistantwire.PushLinkOK(link) {
		return ""
	}
	return link
}

// blockingInteractionIDs extracts pending interaction IDs encoded by waitKey ("<session>|<id1>,<id2>").
// State-only waits ("<session>|<state>@<rfc3339>") carry "@" and return nil.
func blockingInteractionIDs(waitKey, session string) []string {
	prefix := session + "|"
	rest, ok := strings.CutPrefix(waitKey, prefix)
	if !ok {
		if _, after, hasPipe := strings.Cut(waitKey, "|"); hasPipe {
			rest = after
		} else {
			return nil
		}
	}
	rest = strings.TrimSpace(rest)
	if rest == "" || strings.Contains(rest, "@") {
		return nil
	}
	parts := strings.Split(rest, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if id := strings.TrimSpace(p); id != "" {
			out = append(out, id)
		}
	}
	return out
}

func waitingSkipWebURL(webBase, link string) string {
	webBase = strings.TrimRight(strings.TrimSpace(webBase), "/")
	if webBase == "" || link == "" || strings.ContainsAny(webBase, " \t\r\n") {
		return ""
	}
	u, err := url.Parse(webBase)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return ""
	}
	return deeplink.Web(webBase, link)
}

func waitingSkipBody(ctx context.Context, host Host, l i18n.Lang, t Task, key, link string, redacted bool) string {
	base := i18n.T(l, "assistant-schedule.waiting_skipped_body")
	if redacted {
		return base
	}
	var lines []string
	lines = append(lines, base)
	if detail := waitingSkipBlockingLine(ctx, host, l, t, key); detail != "" {
		lines = append(lines, detail)
	}
	if webURL := waitingSkipWebURL(host.WebBase(ctx), link); webURL != "" {
		lines = append(lines, i18n.T(l, "assistant-schedule.waiting_skipped_open_link", i18n.Args{"url": webURL}))
	}
	return strings.Join(lines, "\n")
}

func waitingSkipBlockingLine(ctx context.Context, host Host, l i18n.Lang, t Task, key string) string {
	ids := blockingInteractionIDs(key, t.RunSessionID)
	if len(ids) == 0 {
		return ""
	}
	var got waitingSkipIxResp
	if err := host.AppCall(ctx, assistantwire.AppInteractions, assistantwire.InteractionsGet,
		waitingSkipIxReq{InteractionID: wireids.InteractionID(ids[0])}, &got); err != nil || !got.OK {
		return ""
	}
	ix := got.Interaction
	if ix.Private || ix.Secret {
		return ""
	}
	var line string
	switch ix.Kind {
	case proto.IxPermission:
		tool := textfmt.Clip(textfmt.OneLine(ix.ToolName), 48)
		if tool == "" {
			return ""
		}
		if isWaitingSkipOutboundPermission(ix) {
			if target := waitingSkipOutboundTarget(ix); target != "" {
				line = i18n.T(l, "assistant-schedule.waiting_skipped_blocking_tool_target",
					i18n.Args{"tool": tool, "target": target})
			}
		}
		if line == "" {
			line = i18n.T(l, "assistant-schedule.waiting_skipped_blocking_tool", i18n.Args{"tool": tool})
		}
	case proto.IxQuestion:
		if len(ix.Questions) > 0 {
			q := textfmt.Clip(textfmt.OneLine(ix.Questions[0].Question), waitingSkipQuestionRunes)
			if q != "" {
				line = i18n.T(l, "assistant-schedule.waiting_skipped_blocking_question", i18n.Args{"question": q})
			}
		}
	}
	if line == "" || host.ExitRedact(ctx, line, t.RunSessionID, t.Space) {
		return ""
	}
	return line
}

func isWaitingSkipOutboundPermission(ix proto.Interaction) bool {
	return ix.Kind == proto.IxPermission &&
		(ix.OutwardWrite || ix.ToolName == "message_send" || ix.EditableText != "" || len(ix.SenderOptions) > 0) &&
		!ix.Secret && !ix.Private && len(ix.Fields) == 0
}

var (
	skipTargetPrefixesOnce sync.Once
	skipChatPrefixes       []string
	skipChannelPrefixes    []string
)

func loadSkipTargetPrefixes() ([]string, []string) {
	skipTargetPrefixesOnce.Do(func() {
		add := func(dst *[]string, s string) {
			s = strings.TrimSpace(s)
			if s == "" {
				return
			}
			for _, cur := range *dst {
				if cur == s {
					return
				}
			}
			*dst = append(*dst, s)
		}
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			confirm := i18n.T(lang, "assistant-outbound.send_confirm", i18n.Args{
				"channel":  "__CH__",
				"target":   "__TG__",
				"identity": "__ID__",
			})
			for _, line := range strings.Split(confirm, "\n") {
				trimmed := strings.TrimSpace(line)
				if strings.Contains(trimmed, "__TG__") {
					if pre, _, ok := strings.Cut(trimmed, "__TG__"); ok {
						add(&skipChatPrefixes, pre)
					}
				} else if strings.Contains(trimmed, "__CH__") {
					if pre, _, ok := strings.Cut(trimmed, "__CH__"); ok {
						add(&skipChannelPrefixes, pre)
					}
				}
			}
		}
		for _, pre := range []string{"To:", "Recipient:", "Chat:"} {
			add(&skipChatPrefixes, pre)
		}
		add(&skipChannelPrefixes, "Channel:")
	})
	return skipChatPrefixes, skipChannelPrefixes
}

func waitingSkipOutboundTarget(ix proto.Interaction) string {
	chatPrefixes, channelPrefixes := loadSkipTargetPrefixes()
	var channelFallback string
	for _, raw := range strings.Split(ix.Summary, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		for _, pre := range chatPrefixes {
			if rest, ok := strings.CutPrefix(line, pre); ok {
				if v := strings.TrimSpace(rest); v != "" {
					return textfmt.Clip(textfmt.OneLine(v), waitingSkipTargetRunes)
				}
			}
		}
		if channelFallback == "" {
			for _, pre := range channelPrefixes {
				if rest, ok := strings.CutPrefix(line, pre); ok {
					if v := strings.TrimSpace(rest); v != "" {
						channelFallback = v
					}
				}
			}
		}
	}
	if redacted := proto.RedactArgs(ix.ToolInput); redacted != "" {
		var m map[string]any
		if json.Unmarshal([]byte(redacted), &m) == nil {
			for _, key := range []string{"chat_name", "chat_title", "recipient_name", "recipient", "to", "target", "chat", "repo", "channel", "chat_id"} {
				v, ok := m[key]
				if !ok || v == nil {
					continue
				}
				switch x := v.(type) {
				case string:
					if s := strings.TrimSpace(x); s != "" {
						return textfmt.Clip(textfmt.OneLine(s), waitingSkipTargetRunes)
					}
				case []any:
					var parts []string
					for _, elem := range x {
						if s, ok := elem.(string); ok && strings.TrimSpace(s) != "" {
							parts = append(parts, strings.TrimSpace(s))
						}
					}
					if len(parts) > 0 {
						return textfmt.Clip(textfmt.OneLine(strings.Join(parts, ", ")), waitingSkipTargetRunes)
					}
				}
			}
		}
	}
	if channelFallback != "" {
		return textfmt.Clip(textfmt.OneLine(channelFallback), waitingSkipTargetRunes)
	}
	return ""
}
