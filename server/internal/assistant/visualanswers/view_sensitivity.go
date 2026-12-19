package visualanswers

import (
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
)

// viewSensitivityContext describes the conversation/turn provenance used to classify an assistant HTML or MCP card
// as "sensitive" vs "non_sensitive" (RFC 5.2, ADR-3).
//
// Fail-closed invariant: any unknown, unclassified, or partially populated context returns wire.ViewSensitivitySensitive
// so sensitive data can never enter pure-Web Lane 2B.
type viewSensitivityContext struct {
	// ExplicitlyClassified must be true to ever allow non_sensitive classification.
	ExplicitlyClassified bool
	// Channel names the conversation channel (e.g. "feishu", "lark", "mail", "chat").
	Channel string
	// Sources lists data/context sources touched in the conversation (e.g. "kb", "local_files", "todos", "mail").
	Sources []string
	// ToolsUsed lists tool names invoked during the turn or conversation.
	ToolsUsed []string
	// Links lists URIs referenced in the card or conversation context.
	Links []string
	// HasLocalFiles indicates local filesystem content entered the conversation context.
	HasLocalFiles bool
	// HasPrivateKB indicates private knowledge-base notes entered the context.
	HasPrivateKB bool
	// HasCredentials indicates credentials, tokens, or secrets were referenced.
	HasCredentials bool
	// HasPersonalTodos indicates personal to-dos or tasks entered the context.
	HasPersonalTodos bool
}

var sensitiveKeywords = []string{
	"feishu", "lark",
	"mail", "email", "imap", "smtp",
	"local_file", "localfile", "filesystem", "file_transfer",
	"private_kb", "kb", "knowledge",
	"credential", "secret", "token", "password", "keychain", "cookie", "env",
	"todo", "todos", "inbox", "calendar", "contact", "health", "recording", "meeting",
}

var sensitiveToolPrefixes = []string{
	"lark_", "feishu_", "chat_reply",
	"mail_", "email_",
	"kb_", "knowledge_",
	"todo_", "task_",
	"phone_", "health_", "meeting_", "recording_", "inbox_",
	"secret_", "credential_", "auth_",
	"read_file", "write_file", "edit_file", "list_dir", "bash", "shell", "run_command",
}

var sensitiveLinkPrefixes = []string{
	"persona://file/",
	"persona://kb/",
	"persona://task/",
	"persona://inbox/",
	"file://",
}

// classifyViewSensitivity returns wire.ViewSensitivitySensitive or wire.ViewSensitivityNonSensitive.
// Fail-closed: any conversation involving Feishu/Lark, mail, local files, private KB notes, credentials,
// personal to-dos, or unclassified provenance is classified as "sensitive".
func classifyViewSensitivity(ctx viewSensitivityContext) string {
	if !ctx.ExplicitlyClassified {
		return wire.ViewSensitivitySensitive
	}
	if ctx.HasLocalFiles || ctx.HasPrivateKB || ctx.HasCredentials || ctx.HasPersonalTodos {
		return wire.ViewSensitivitySensitive
	}
	if hasSensitiveToken(ctx.Channel) {
		return wire.ViewSensitivitySensitive
	}
	for _, src := range ctx.Sources {
		if hasSensitiveToken(src) {
			return wire.ViewSensitivitySensitive
		}
	}
	for _, tool := range ctx.ToolsUsed {
		if isSensitiveToolName(tool) {
			return wire.ViewSensitivitySensitive
		}
	}
	for _, link := range ctx.Links {
		if isSensitiveLink(link) {
			return wire.ViewSensitivitySensitive
		}
	}
	return wire.ViewSensitivityNonSensitive
}

// ClassifyViewSensitivityForView classifies a stored view with no conversation context: one not explicitly classified,
// so sensitive (classifyViewSensitivityForView).
func ClassifyViewSensitivityForView(v *wire.View) string {
	return classifyViewSensitivityForView(v, viewSensitivityContext{})
}

// classifyViewSensitivityForView classifies sensitivity from both conversation provenance and the card's own actions.
func classifyViewSensitivityForView(v *wire.View, ctx viewSensitivityContext) string {
	if classifyViewSensitivity(ctx) == wire.ViewSensitivitySensitive {
		return wire.ViewSensitivitySensitive
	}
	if v == nil {
		return wire.ViewSensitivitySensitive
	}
	for _, a := range wire.Actions(v) {
		if a.Open != "" && isSensitiveLink(a.Open) {
			return wire.ViewSensitivitySensitive
		}
	}
	for _, page := range v.Pages {
		p := page
		for _, a := range wire.Actions(&p) {
			if a.Open != "" && isSensitiveLink(a.Open) {
				return wire.ViewSensitivitySensitive
			}
		}
	}
	return wire.ViewSensitivityNonSensitive
}

func hasSensitiveToken(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	for _, kw := range sensitiveKeywords {
		if s == kw || strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

func isSensitiveToolName(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" {
		return false
	}
	for _, prefix := range sensitiveToolPrefixes {
		if strings.HasPrefix(s, prefix) || s == strings.TrimSuffix(prefix, "_") {
			return true
		}
	}
	return hasSensitiveToken(s)
}

func isSensitiveLink(raw string) bool {
	s := strings.ToLower(strings.TrimSpace(raw))
	for _, prefix := range sensitiveLinkPrefixes {
		if strings.HasPrefix(s, prefix) {
			return true
		}
	}
	return false
}
