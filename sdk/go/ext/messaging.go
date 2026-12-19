package ext

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/nwverse/persona/sdk/go/wire"
)

// MessagingConversationsRequest holds the query parameters for GET /api/v1/messaging/{source}/conversations.
type MessagingConversationsRequest struct {
	Account string
	Cursor  string
	Limit   int
}

// MessagingMessagesRequest holds the path and query parameters for GET /api/v1/messaging/{source}/conversations/{id}/messages.
type MessagingMessagesRequest struct {
	Account        string
	ConversationID string
	Before         string
	After          string
	Around         string
	Limit          int
	Topic          bool
}

// MessagingMembersRequest holds the path and query parameters for GET /api/v1/messaging/{source}/conversations/{id}/members.
// Query is the optional mention search text ("q"); an empty Query asks for the whole member list.
type MessagingMembersRequest struct {
	Account        string
	ConversationID string
	Query          string
	Limit          int
}

// MessagingError reports a structured messaging protocol error (docs/extensions/extension-messaging.md "4. Endpoints").
// Code should be one of the protocol's documented error codes (not_signed_in, account_changed, input_required,
// result_unknown, unsupported, rate_limited) or empty for a generic error.
type MessagingError struct {
	Status  int
	Code    string
	Message string
	View    *wire.View
}

func (e *MessagingError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	return http.StatusText(e.Status)
}

// MessagingProvider is the minimal interface an extension implements to surface conversations and messages
// in Persona's Messages tab (docs/extensions/extension-messaging.md "Minimal profile").
//
// Optional capabilities are opt-in via sibling interfaces (MessagingSender, MessagingReadReporter,
// MessagingPinnedProvider, MessagingAccountsProvider, MessagingIdentityProvider, MessagingMediaProvider).
// Any unimplemented optional route automatically answers 501 with code "unsupported".
type MessagingProvider interface {
	// Status reports whether the source is configured, connected, and signed in (GET /status).
	Status(ctx context.Context, account string) (wire.MessagingStatus, error)
	// Conversations returns one page of conversations (GET /conversations).
	Conversations(ctx context.Context, req MessagingConversationsRequest) (wire.MessagingConversationPage, error)
	// Messages returns one page of messages for a conversation (GET /conversations/{id}/messages).
	Messages(ctx context.Context, req MessagingMessagesRequest) (wire.MessagingMessagePage, error)
}

// MessagingIdentityProvider optionally answers GET /me for outbox identity checks and multi-account disambiguation.
type MessagingIdentityProvider interface {
	Me(ctx context.Context, account string) (wire.MessagingMe, error)
}

// MessagingSender optionally enables sending text messages (capability "send", POST /conversations/{id}/messages).
type MessagingSender interface {
	Send(ctx context.Context, account, conversationID string, out wire.MessagingOutgoing) (wire.MessagingSendReceipt, error)
}

// MessagingReadReporter optionally enables reporting read state (capability "read", POST /conversations/{id}/read).
type MessagingReadReporter interface {
	MarkRead(ctx context.Context, account, conversationID string, report wire.MessagingReadReport) error
}

// MessagingPinnedProvider optionally provides pinned conversations (capability "pinned", GET /pinned).
type MessagingPinnedProvider interface {
	Pinned(ctx context.Context, account string) (wire.MessagingConversationPage, error)
}

// MessagingAccountsProvider optionally lists multiple signed-in accounts (capability "accounts", GET /accounts).
type MessagingAccountsProvider interface {
	Accounts(ctx context.Context) (wire.MessagingAccounts, error)
}

// MessagingMediaProvider optionally serves relative media assets (GET /media/{key}).
type MessagingMediaProvider interface {
	ServeMedia(w http.ResponseWriter, r *http.Request, account, key string)
}

// MessagingMembersProvider optionally lists a conversation's members for the mention picker (capability "mentions",
// GET /conversations/{id}/members).
type MessagingMembersProvider interface {
	Members(ctx context.Context, req MessagingMembersRequest) (wire.MessagingMembers, error)
}

// MessagingProfileProvider optionally answers one person's profile (capability "profiles", GET /users/{id}).
// conversation is the optional "conversation" query: the chat the profile was opened from, empty when there is none.
type MessagingProfileProvider interface {
	Profile(ctx context.Context, account, userID, conversation string) (wire.MessagingProfile, error)
}

// MessagingChatOpener optionally opens or creates the one-to-one conversation with a person (capability "profiles",
// POST /users/{id}/chat).
type MessagingChatOpener interface {
	OpenChat(ctx context.Context, account, userID string) (wire.MessagingChatOpened, error)
}

// MessagingCapabilities derives the manifest capabilities advertised by provider based on the optional
// interfaces it implements. A provider that does not implement MessagingSender advertises "read_only".
func MessagingCapabilities(provider MessagingProvider) []string {
	var caps []string
	if _, ok := provider.(MessagingSender); ok {
		caps = append(caps, wire.MessagingCapabilitySend)
	} else {
		caps = append(caps, wire.MessagingCapabilityReadOnly)
	}
	if _, ok := provider.(MessagingReadReporter); ok {
		caps = append(caps, wire.MessagingCapabilityRead)
	}
	if _, ok := provider.(MessagingAccountsProvider); ok {
		caps = append(caps, wire.MessagingCapabilityAccounts)
	}
	if _, ok := provider.(MessagingPinnedProvider); ok {
		caps = append(caps, wire.MessagingCapabilityPinned)
	}
	if _, ok := provider.(MessagingMembersProvider); ok {
		caps = append(caps, wire.MessagingCapabilityMentions)
	}
	if _, ok := provider.(MessagingProfileProvider); ok {
		caps = append(caps, wire.MessagingCapabilityProfiles)
	} else if _, ok := provider.(MessagingChatOpener); ok {
		caps = append(caps, wire.MessagingCapabilityProfiles)
	}
	return caps
}

// MessagingChanged notifies the hub that conversations or settings for a messaging source changed.
func (h *Hub) MessagingChanged(ev wire.MessagingChanged) error {
	return h.Notify("messaging.changed", ev)
}

// MountMessaging registers MessagingHandler(sourceID, provider) on mux at /api/v1/messaging/{sourceID}/.
func MountMessaging(mux *http.ServeMux, sourceID string, provider MessagingProvider) {
	prefix := "/api/v1/messaging/" + sourceID + "/"
	mux.Handle(prefix, MessagingHandler(sourceID, provider))
}

// MessagingHandler returns an http.Handler serving /api/v1/messaging/{sourceID}/... for provider.
// Required minimal routes (GET status, GET conversations, GET conversations/{id}/messages) always dispatch
// to provider; optional routes dispatch when provider implements the matching optional interface and otherwise
// return 501 with code "unsupported".
func MessagingHandler(sourceID string, provider MessagingProvider) http.Handler {
	prefix := "/api/v1/messaging/" + sourceID + "/"
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		rawPath := r.URL.EscapedPath()
		if !strings.HasPrefix(rawPath, prefix) {
			writeMessagingError(w, http.StatusNotFound, "not_found", "unknown messaging source path", nil)
			return
		}
		rest := strings.TrimPrefix(rawPath, prefix)
		account := r.URL.Query().Get("account")

		switch {
		case r.Method == http.MethodGet && rest == "status":
			st, err := provider.Status(r.Context(), account)
			writeMessagingResult(w, st, err)
			return

		case r.Method == http.MethodGet && rest == "me":
			idp, ok := provider.(MessagingIdentityProvider)
			if !ok {
				writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not implement identity lookup", nil)
				return
			}
			me, err := idp.Me(r.Context(), account)
			writeMessagingResult(w, me, err)
			return

		case r.Method == http.MethodGet && rest == "accounts":
			ap, ok := provider.(MessagingAccountsProvider)
			if !ok {
				writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not support multiple accounts", nil)
				return
			}
			accounts, err := ap.Accounts(r.Context())
			if err == nil && accounts.Accounts == nil {
				accounts.Accounts = []wire.MessagingAccount{}
			}
			writeMessagingResult(w, accounts, err)
			return

		case r.Method == http.MethodGet && rest == "conversations":
			page, err := provider.Conversations(r.Context(), MessagingConversationsRequest{
				Account: account,
				Cursor:  r.URL.Query().Get("cursor"),
				Limit:   parseMessagingLimit(r.URL.Query().Get("limit"), 60, 100),
			})
			if err == nil && page.Conversations == nil {
				page.Conversations = []wire.MessagingConversation{}
			}
			writeMessagingResult(w, page, err)
			return

		case r.Method == http.MethodGet && rest == "pinned":
			pp, ok := provider.(MessagingPinnedProvider)
			if !ok {
				writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not support pinned conversations", nil)
				return
			}
			page, err := pp.Pinned(r.Context(), account)
			if err == nil && page.Conversations == nil {
				page.Conversations = []wire.MessagingConversation{}
			}
			writeMessagingResult(w, page, err)
			return

		case r.Method == http.MethodGet && strings.HasPrefix(rest, "media/"):
			mp, ok := provider.(MessagingMediaProvider)
			if !ok {
				writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not serve media", nil)
				return
			}
			key, err := url.PathUnescape(strings.TrimPrefix(rest, "media/"))
			if err != nil || key == "" {
				writeMessagingError(w, http.StatusBadRequest, "", "invalid media key", nil)
				return
			}
			mp.ServeMedia(w, r, account, key)
			return
		}

		// Conversation-scoped routes: conversations/{id}/{action}
		if convID, action, ok := splitConversationRoute(rest); ok {
			switch {
			case r.Method == http.MethodGet && action == "messages":
				q := r.URL.Query()
				page, err := provider.Messages(r.Context(), MessagingMessagesRequest{
					Account:        account,
					ConversationID: convID,
					Before:         q.Get("before"),
					After:          q.Get("after"),
					Around:         q.Get("around"),
					Limit:          parseMessagingLimit(q.Get("limit"), 40, 100),
					Topic:          q.Get("topic") == "1" || q.Get("topic") == "true",
				})
				if err == nil && page.Messages == nil {
					page.Messages = []wire.MessagingMessage{}
				}
				writeMessagingResult(w, page, err)
				return

			case r.Method == http.MethodPost && action == "messages":
				sender, ok := provider.(MessagingSender)
				if !ok {
					writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source is read-only", nil)
					return
				}
				var out wire.MessagingOutgoing
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&out); err != nil {
					writeMessagingError(w, http.StatusBadRequest, "", "invalid outgoing message body", nil)
					return
				}
				receipt, err := sender.Send(r.Context(), account, convID, out)
				writeMessagingResult(w, receipt, err)
				return

			case r.Method == http.MethodPost && action == "read":
				reporter, ok := provider.(MessagingReadReporter)
				if !ok {
					writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not support read reporting", nil)
					return
				}
				var report wire.MessagingReadReport
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&report); err != nil {
					writeMessagingError(w, http.StatusBadRequest, "", "invalid read report body", nil)
					return
				}
				if err := reporter.MarkRead(r.Context(), account, convID, report); err != nil {
					writeMessagingResult(w, nil, err)
					return
				}
				writeMessagingJSON(w, http.StatusOK, struct{}{})
				return

			case r.Method == http.MethodGet && action == "members":
				mp, ok := provider.(MessagingMembersProvider)
				if !ok {
					writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not support member lookup", nil)
					return
				}
				q := r.URL.Query()
				members, err := mp.Members(r.Context(), MessagingMembersRequest{
					Account:        account,
					ConversationID: convID,
					Query:          q.Get("q"),
					Limit:          parseMessagingLimit(q.Get("limit"), 30, 200),
				})
				if err == nil && members.Members == nil {
					members.Members = []wire.MessagingPerson{}
				}
				writeMessagingResult(w, members, err)
				return
			}
		}

		// Person-scoped routes: users/{id} and users/{id}/chat.
		if userID, action, ok := splitUserRoute(rest); ok {
			switch {
			case r.Method == http.MethodGet && action == "":
				pp, ok := provider.(MessagingProfileProvider)
				if !ok {
					writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not support user profiles", nil)
					return
				}
				profile, err := pp.Profile(r.Context(), account, userID, r.URL.Query().Get("conversation"))
				writeMessagingResult(w, profile, err)
				return

			case r.Method == http.MethodPost && action == "chat":
				opener, ok := provider.(MessagingChatOpener)
				if !ok {
					writeMessagingError(w, http.StatusNotImplemented, "unsupported", "source does not support opening chats", nil)
					return
				}
				// The protocol request body is an empty object; anything that does not decode as one is a bad request.
				var body struct{}
				if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&body); err != nil {
					writeMessagingError(w, http.StatusBadRequest, "", "invalid chat open body", nil)
					return
				}
				opened, err := opener.OpenChat(r.Context(), account, userID)
				writeMessagingResult(w, opened, err)
				return
			}
		}

		writeMessagingError(w, http.StatusNotImplemented, "unsupported", "route not implemented by source", nil)
	})
}

func splitConversationRoute(rest string) (id, action string, ok bool) {
	parts := strings.Split(rest, "/")
	if len(parts) != 3 || parts[0] != "conversations" || parts[1] == "" || parts[2] == "" {
		return "", "", false
	}
	unescaped, err := url.PathUnescape(parts[1])
	if err != nil || unescaped == "" {
		return "", "", false
	}
	return unescaped, parts[2], true
}

// splitUserRoute splits "users/{id}" (action "") or "users/{id}/{action}" such as "users/{id}/chat" (action "chat"),
// matching the hub protocol routes "users/*" and "users/*/chat". Like splitConversationRoute, the id stays one
// escaped segment until it is unescaped here.
func splitUserRoute(rest string) (id, action string, ok bool) {
	parts := strings.Split(rest, "/")
	if len(parts) < 2 || len(parts) > 3 || parts[0] != "users" || parts[1] == "" {
		return "", "", false
	}
	unescaped, err := url.PathUnescape(parts[1])
	if err != nil || unescaped == "" {
		return "", "", false
	}
	switch len(parts) {
	case 2:
		return unescaped, "", true
	case 3:
		if parts[2] == "" {
			return "", "", false
		}
		return unescaped, parts[2], true
	default:
		return "", "", false
	}
}

func parseMessagingLimit(raw string, fallback, max int) int {
	if raw == "" {
		return fallback
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n <= 0 {
		return fallback
	}
	if n > max {
		return max
	}
	return n
}

func writeMessagingResult(w http.ResponseWriter, body any, err error) {
	if err != nil {
		var me *MessagingError
		if errors.As(err, &me) {
			status := me.Status
			if status == 0 {
				status = http.StatusBadGateway
			}
			writeMessagingError(w, status, me.Code, me.Error(), me.View)
			return
		}
		writeMessagingError(w, http.StatusBadGateway, "", err.Error(), nil)
		return
	}
	writeMessagingJSON(w, http.StatusOK, body)
}

func writeMessagingError(w http.ResponseWriter, status int, code, msg string, view *wire.View) {
	payload := struct {
		Error string     `json:"error"`
		Code  string     `json:"code,omitempty"`
		View  *wire.View `json:"view,omitempty"`
	}{
		Error: msg,
		Code:  code,
		View:  view,
	}
	writeMessagingJSON(w, status, payload)
}

func writeMessagingJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
