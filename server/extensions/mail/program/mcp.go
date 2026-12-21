package program

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
	portable "github.com/nwverse/persona/server/extensions/mail"
	"github.com/nwverse/persona/server/extensions/mail/program/internal/i18n"
)

//go:embed tools.json
var toolsJSON []byte

func (*Service) Tools() []wire.ConnectorTool {
	var tools []wire.ConnectorTool
	if err := json.Unmarshal(toolsJSON, &tools); err != nil {
		panic(err)
	}
	return tools
}

// toolResult keeps the text response and its success flag together across stdio.
type toolResult struct {
	Content []struct{ Text string }
	IsError bool
}

func textResult(text string, failed bool) toolResult {
	return toolResult{[]struct{ Text string }{{text}}, failed}
}

// Call dispatches one MCP tool invocation. approve is called before sending a
// mail and must return false if the user declined.
func (s *Service) Call(ctx context.Context, name string, args json.RawMessage, approve func(ctx context.Context, summary string, input json.RawMessage) bool) toolResult {
	switch name {
	case ToolAccounts:
		accounts, err := s.ListAccounts()
		if err != nil {
			return textResult(err.Error(), true)
		}
		if len(accounts) == 0 {
			return textResult(noAccounts, true)
		}
		var b strings.Builder
		for _, a := range accounts {
			fmt.Fprintf(&b, "- %s (%s), provider %s, address %s\n", a.Name, a.ID, a.Provider, a.Email)
		}
		return textResult(strings.TrimSpace(b.String()), false)

	case ToolSearch:
		res, err := s.search(ctx, args)
		if err != nil {
			return textResult(toolError(ctx, err), true)
		}
		var b strings.Builder
		switch {
		case len(res.Messages) > 0:
			for _, m := range res.Messages {
				fmt.Fprintf(&b, "- uid=%d account=%s mailbox=%s date=%s from=%s <%s> subject=%q\n  %s\n",
					m.UID, m.AccountID, m.Mailbox, m.Date, m.From.Name, m.From.Email, m.Subject, m.Snippet)
			}
			switch {
			case res.HasMore && res.NextBeforeUID > 0:
				fmt.Fprintf(&b, "(more results available; pass before_uid=%d to continue)\n", res.NextBeforeUID)
			case res.HasMore:
				// Every account's inbox at once: a UID only means something in its own account, so there is no
				// before_uid that continues them all.
				b.WriteString("(more results available; search one account with account_id to page further back)\n")
			}
		case res.HasMore && res.NextBeforeUID > 0:
			fmt.Fprintf(&b, "No messages matched among the ones looked at; the headers of older messages were not "+
				"matched yet (pass before_uid=%d to continue).\n", res.NextBeforeUID)
		case res.HasMore:
			b.WriteString("No messages matched among the ones looked at; the headers of older messages were not " +
				"matched yet (search one account with account_id to continue).\n")
		default:
			b.WriteString("No messages matched.\n")
		}
		if res.UIDValidity != 0 {
			fmt.Fprintf(&b, "uid_validity=%d\n", res.UIDValidity)
		}
		if res.HeadersOnly {
			b.WriteString("(The server's search found nothing for this query (some servers, such as NetEase 163, do not search " +
				"at all), so subjects, senders and recipients were matched here instead; that does not look into message bodies.)\n")
		}
		return textResult(b.String(), false)

	case ToolRead:
		var req struct {
			AccountID string `json:"account_id"`
			UID       uint32 `json:"uid"`
			Mailbox   string `json:"mailbox"`
		}
		if err := json.Unmarshal(args, &req); err != nil {
			return textResult("invalid arguments: "+err.Error(), true)
		}
		msg, err := s.GetMessage(ctx, req.AccountID, req.UID, req.Mailbox)
		if err != nil {
			return textResult(toolError(ctx, err), true)
		}
		var b strings.Builder
		fmt.Fprintf(&b, "From: %s <%s>\n", msg.From.Name, msg.From.Email)
		fmt.Fprintf(&b, "To: %s\n", formatAddresses(msg.To))
		if len(msg.Cc) > 0 {
			fmt.Fprintf(&b, "Cc: %s\n", formatAddresses(msg.Cc))
		}
		fmt.Fprintf(&b, "Date: %s\nSubject: %s\nMessage-ID: <%s>\n", msg.Date, msg.Subject, msg.MessageID)
		if msg.InReplyTo != "" {
			fmt.Fprintf(&b, "In-Reply-To: <%s>\n", msg.InReplyTo)
		}
		if len(msg.References) > 0 {
			fmt.Fprintf(&b, "References: %s\n", strings.Join(wrapIDs(msg.References), " "))
		}
		if len(msg.Attachments) > 0 {
			b.WriteString("Attachments:\n")
			for _, att := range msg.Attachments {
				fmt.Fprintf(&b, "- %s (%s, %d bytes) id=%s\n", att.Filename, att.Mime, att.Size, att.ID)
			}
		}
		b.WriteString("\n")
		body := msg.Text
		if strings.TrimSpace(body) == "" {
			body = stripHTML(msg.HTML)
		}
		b.WriteString(strings.TrimSpace(body))
		if msg.HTML != "" && msg.Text != "" {
			b.WriteString("\n\n[An HTML version of this message also exists.]")
		}
		return textResult(b.String(), false)

	case ToolSaveAttachment:
		// Only a caller with no node of its own gets here (the node on the agent's machine answers it otherwise).
		return textResult(ToolSaveAttachment+" saves files on the computer the agent runs on and is not available here.", true)

	case ToolMove:
		return s.callMove(ctx, args, approve)
	case ToolSend:
		res, _ := s.callSend(ctx, args, approve)
		return res
	}
	return textResult("unknown tool "+name, true)
}

// toolError is a failed search's or read's answer: the errors that say what happened in words (an incomplete
// search of every account, an account that could not be reached) in the caller's language, any other as it is.
func toolError(ctx context.Context, err error) string {
	var incomplete *IncompleteSearchError
	if errors.As(err, &incomplete) {
		return i18n.Localize(incomplete, i18n.From(ctx))
	}
	var unreachable *UnreachableError
	if errors.As(err, &unreachable) {
		return i18n.Localize(unreachable, i18n.From(ctx))
	}
	return err.Error()
}

// noAccounts is mail_accounts' answer without an account.
const noAccounts = "No mail accounts are configured. Ask the user to add one in the Persona app."

// search runs mail_search: its arguments, at most 20 messages unless they say otherwise.
func (s *Service) search(ctx context.Context, args json.RawMessage) (*ListResult, error) {
	var req struct {
		AccountID string `json:"account_id"`
		Mailbox   string `json:"mailbox"`
		Query     string `json:"query"`
		Limit     int    `json:"limit"`
		BeforeUID uint32 `json:"before_uid"`
	}
	if err := json.Unmarshal(args, &req); err != nil {
		return nil, fmt.Errorf("invalid arguments: %w", err)
	}
	if req.Limit == 0 {
		req.Limit = 20
	}
	return s.ListMessages(ctx, ListOptions{
		AccountID: MailAccountID(req.AccountID), Mailbox: req.Mailbox, Query: req.Query, Limit: req.Limit, BeforeUID: req.BeforeUID,
	})
}

// CallRef is Call that also says the Message-ID of the mail mail_send handed to the transport (SendMessage, without the
// angle brackets): empty for any other tool, and when nothing was sent.
func (s *Service) CallRef(ctx context.Context, name string, args json.RawMessage, approve func(ctx context.Context, summary string, input json.RawMessage) bool) (toolResult, string) {
	if name == ToolSend {
		return s.callSend(ctx, args, approve)
	}
	return s.Call(ctx, name, args, approve), ""
}

// callSend is mail_send.
func (s *Service) callSend(ctx context.Context, args json.RawMessage, approve func(ctx context.Context, summary string, input json.RawMessage) bool) (toolResult, string) {
	if approve == nil {
		return textResult(i18n.T(i18n.From(ctx), "mail-errors.send_approval_required"), true), ""
	}
	return s.sendTool(ctx, args, approve, approve)
}

func formatAddresses(addrs []Address) string { return portable.FormatAddresses(addrs) }

func wrapIDs(ids []string) []string {
	out := make([]string, len(ids))
	for i, id := range ids {
		out[i] = "<" + id + ">"
	}
	return out
}
