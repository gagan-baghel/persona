package outboundtext

import (
	"strings"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// EffectivePreviewMentions splits a message_send's @mentions into the labels its approval card shows as real
// mentions and those it shows as plain text, for the sender the send will use: the default sender when it is on,
// else the first enabled option (lark-cli options read their degraded-mention hint).
func EffectivePreviewMentions(channel string, options []assistantwire.InboxOutboundOption, defaultSender proto.SenderKey, bindings []Binding) (boundLabels, plainLabels []string) {
	if len(bindings) == 0 {
		return nil, nil
	}
	if len(options) == 0 {
		return PreviewLabels(bindings, channel == "larkcli")
	}
	if defaultSender != "" {
		for _, opt := range options {
			if opt.Key == defaultSender && !opt.Disabled {
				if opt.Connector == "larkcli" {
					return LarkCLIOptionPreviewMentions(opt, bindings)
				}
				return PreviewLabels(bindings, false)
			}
		}
	}
	var firstLarkCLI *assistantwire.InboxOutboundOption
	for i := range options {
		if options[i].Disabled {
			continue
		}
		if options[i].Connector != "larkcli" {
			return PreviewLabels(bindings, false)
		}
		if firstLarkCLI == nil {
			firstLarkCLI = &options[i]
		}
	}
	if firstLarkCLI != nil {
		return LarkCLIOptionPreviewMentions(*firstLarkCLI, bindings)
	}
	return PreviewLabels(bindings, false)
}

// LarkCLIOptionPreviewMentions is EffectivePreviewMentions for one lark-cli sender option, read from its hint.
func LarkCLIOptionPreviewMentions(opt assistantwire.InboxOutboundOption, bindings []Binding) (boundLabels, plainLabels []string) {
	list, hasHint, truncated := ParseLarkCLIDegradedHint(opt.Hint)
	if !hasHint {
		return PreviewLabels(bindings, false)
	}
	isDM := opt.ChatScope == connectorwire.OutboundChatScopeOwnerDM || opt.ChatScope == connectorwire.OutboundChatScopeBotDM
	for _, b := range bindings {
		label := "@" + b.Token
		sanitized := "@" + strings.TrimPrefix(SanitizeDisplay(b.Token, MaxMentionNameRunes), "@")
		if MentionListContainsLabel(list, label) || MentionListContainsLabel(list, sanitized) ||
			(truncated && (!b.SupportsLarkAt || (isDM && b.IsAll))) {
			plainLabels = append(plainLabels, label)
		} else {
			boundLabels = append(boundLabels, label)
		}
	}
	return boundLabels, plainLabels
}

// FormatTarget is the target a card shows: the chat's sanitized title with its id, or the id alone when the title
// is empty or only repeats it.
func FormatTarget(l i18n.Lang, target, title string) string {
	title = SanitizeDisplay(title, MaxChatTitleRunes)
	if title == "" || strings.EqualFold(title, strings.TrimSpace(target)) {
		return target
	}
	return i18n.T(l, "assistant-outbound.target_with_name", i18n.Args{"name": title, "target": target})
}
