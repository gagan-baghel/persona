package cardpolicy

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/prompts"
)

const (
	maxInputBytes = 8 << 10
	maxDepth      = 24
	maxRunes      = 320
	modelTimeout  = 5 * time.Second
)

// A burst of cards or browser tabs must not saturate the shared Sorting model.
var modelSlots = make(chan struct{}, 2)

// Handler reads an existing card occurrence. It accepts no user-supplied model input.
func Handler(full func(*http.Request) bool, lookup func(context.Context, string, time.Time) (string, json.RawMessage),
	ask func(context.Context, ai.Request, any) error) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !full(r) {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		created, err := time.Parse(time.RFC3339Nano, r.URL.Query().Get("created_at"))
		if err != nil || created.IsZero() {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		tool, raw := lookup(r.Context(), r.PathValue("id"), created)
		lang := i18n.FromRequest(r).Or(i18n.Default)
		text := explain(r.Context(), tool, raw, lang, modelTimeout, ask)
		if text == "" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		apierr.WriteJSON(w, assistantwire.ApprovalExplanation{Explanation: text})
	}
}

func explain(ctx context.Context, tool string, raw json.RawMessage, lang i18n.Lang, timeout time.Duration,
	ask func(context.Context, ai.Request, any) error) string {
	input := modelInput(tool, raw)
	if len(input) == 0 || ask == nil || ctx.Err() != nil {
		return ""
	}
	select {
	case modelSlots <- struct{}{}:
		defer func() { <-modelSlots }()
	default:
		return ""
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var reply assistantwire.ApprovalExplanation
	err := ask(ctx, ai.Request{
		System:          prompts.RenderApprovalExplanation(lang.Name()),
		Messages:        []ai.Message{{Role: ai.RoleUser, Content: string(input)}},
		MaxTokens:       240,
		BoundOutput:     true,
		DisableThinking: true,
	}, &reply)
	if err != nil || ctx.Err() != nil {
		return ""
	}
	return cleanExplanation(reply.Explanation)
}

func modelInput(tool string, raw json.RawMessage) []byte {
	if strings.TrimSpace(tool) == "" || len(tool) > 256 || len(raw) > maxInputBytes || !json.Valid(raw) {
		return nil
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.UseNumber()
	var args map[string]any
	if dec.Decode(&args) != nil || !stripNarration(args, 0) || len(args) == 0 {
		return nil
	}
	encoded, err := json.Marshal(struct {
		ToolName string         `json:"tool_name"`
		Input    map[string]any `json:"input"`
	}{tool, args})
	if err != nil || len(encoded) > maxInputBytes {
		return nil
	}
	return encoded
}

// A runtime may nest command arguments inside a wrapper. Strip reserved narration and context fields at every level;
// strings such as a shell command stay opaque and reach the model only as untrusted data.
func stripNarration(v any, depth int) bool {
	if depth > maxDepth {
		return false
	}
	switch value := v.(type) {
	case map[string]any:
		for k, field := range value {
			switch strings.ToLower(k) {
			case "description", "summary", "toolsummary", "tool_summary", "reason", "justification", "context", "history", "conversation", "conversation_history", "chat_history", "external_context", "external_messages", "messages":
				delete(value, k)
				continue
			case "redacted", "password", "secret", "token", "api_key", "authorization", "private_key":
				return false
			}
			if !stripNarration(field, depth+1) {
				return false
			}
		}
	case []any:
		for _, field := range value {
			if !stripNarration(field, depth+1) {
				return false
			}
		}
	}
	return true
}

func cleanExplanation(text string) string {
	text = strings.TrimSpace(text)
	if !utf8.ValidString(text) || utf8.RuneCountInString(text) > maxRunes || strings.ContainsAny(text, "<>") ||
		strings.ContainsFunc(text, func(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) }) {
		return ""
	}
	return text
}
