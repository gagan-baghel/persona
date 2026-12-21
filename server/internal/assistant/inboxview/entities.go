package inboxview

import (
	"cmp"

	"github.com/nwverse/persona/sdk/go/mailwire"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/textfmt"
)

// EntityContext captures the source text that identifies a bindable Inbox entity.
type EntityContext struct {
	title, where, sender, account, preview string
}

func NewEntityContext(title, where, sender, account, preview string) EntityContext {
	return EntityContext{title: title, where: where, sender: sender, account: account, preview: preview}
}

// SubjectlessMailTitle is the Inbox title stored for an empty mail subject.
const SubjectlessMailTitle = "（无主题）" // i18n-ignore

// StripMailSubjectPrefix removes reply, forward, and mailing-list prefixes.
func StripMailSubjectPrefix(subject string) string {
	return mailwire.StripSubjectPrefix(subject)
}

// Describe gives the name and source context for the selected entity.
func (c EntityContext) Describe(ref assistantwire.ExternalRef) (name, detail string) {
	if c == (EntityContext{}) {
		return "", ""
	}
	title := textfmt.OneLine(c.title)
	kind := cmp.Or(ref.Item.Kind, ref.Container.Kind)
	switch ref.Provider {
	case "mail":
		if kind == "thread" {
			name = StripMailSubjectPrefix(title)
			if name == "" || name == SubjectlessMailTitle {
				name = textfmt.OneLine(c.sender)
			}
			account, mailbox := textfmt.OneLine(c.account), textfmt.OneLine(string(ref.Container.ID))
			if account != "" && mailbox != "" {
				return name, account + " · " + mailbox
			}
			return name, cmp.Or(account, mailbox)
		}
	case "lark":
		where := textfmt.OneLine(c.where)
		switch kind {
		case "chat":
			name = cmp.Or(where, title, textfmt.OneLine(c.sender))
			detail = textfmt.OneLine(c.account)
			if detail == name {
				detail = ""
			}
			return name, detail
		case "thread":
			if title != "" && title != where {
				return title, where
			}
			if preview := textfmt.OneLine(c.preview); preview != where {
				return preview, where
			}
			return "", where
		}
	case assistantwire.ExternalProviderGitHub, "gitlab":
		switch kind {
		case assistantwire.ExternalKindPull, assistantwire.ExternalKindIssue, "merge_request":
			return title, textfmt.OneLine(string(ref.Container.ID))
		}
	}
	return "", ""
}

// entities preserves the canonical path's order, from the source object to its enclosing entity.
func entities(lang i18n.Lang, path []assistantwire.ExternalRef, source EntityContext) []assistantwire.InboxExternalEntity {
	var out []assistantwire.InboxExternalEntity
	for _, ref := range path {
		node := ref.Item
		if node.ID == "" {
			node = ref.Container
		}
		if node.ID == "" {
			continue
		}
		option := assistantwire.InboxExternalEntity{Ref: ref, Kind: node.Kind, DeliveryRoute: assistantwire.InboxEntitySupervisorFirst}
		var key string
		switch ref.Provider {
		case assistantwire.ExternalProviderGitHub, "gitlab":
			switch node.Kind {
			case assistantwire.ExternalKindPull:
				key = "assistant-inbox.entity_pull_request"
				if ref.Provider == "gitlab" {
					key = "assistant-inbox.entity_merge_request"
				}
			case assistantwire.ExternalKindIssue:
				key = "assistant-inbox.entity_issue"
			}
			option.DefaultBind, option.DeliveryRoute = true, assistantwire.InboxEntityAgentIfLive
		case "lark":
			switch node.Kind {
			case "thread":
				key = "assistant-inbox.entity_chat_thread"
			case "chat":
				key = "assistant-inbox.entity_chat"
			}
		case "mail":
			if node.Kind == "thread" {
				key = "assistant-inbox.entity_email_thread"
			}
		}
		if key != "" {
			option.Label = i18n.T(lang, key, i18n.Args{"number": string(node.ID)})
			option.Name, option.Detail = source.Describe(ref)
			out = append(out, option)
		}
	}
	return out
}
