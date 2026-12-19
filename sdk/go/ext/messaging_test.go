package ext

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"slices"
	"strings"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

type minimalMessagingProvider struct {
	conversations []wire.MessagingConversation
	messages      map[string][]wire.MessagingMessage
}

func (p *minimalMessagingProvider) Status(context.Context, string) (wire.MessagingStatus, error) {
	return wire.MessagingStatus{Configured: true, Connected: true, SignedIn: true, Name: "Community DM"}, nil
}

func (p *minimalMessagingProvider) Conversations(context.Context, MessagingConversationsRequest) (wire.MessagingConversationPage, error) {
	return wire.MessagingConversationPage{Conversations: p.conversations}, nil
}

func (p *minimalMessagingProvider) Messages(_ context.Context, req MessagingMessagesRequest) (wire.MessagingMessagePage, error) {
	return wire.MessagingMessagePage{Messages: p.messages[req.ConversationID], HasOlder: false}, nil
}

type fullMessagingProvider struct {
	minimalMessagingProvider
	sent     []wire.MessagingOutgoing
	readPos  string
	accounts []wire.MessagingAccount

	memberReqs  []MessagingMembersRequest
	profileReqs []messagingProfileCall
	chatOpens   []messagingChatCall
	nilMembers  bool
}

func (p *fullMessagingProvider) Me(_ context.Context, account string) (wire.MessagingMe, error) {
	return wire.MessagingMe{Account: account, UserID: "u_self", Name: "Self"}, nil
}

func (p *fullMessagingProvider) Send(_ context.Context, _, _ string, out wire.MessagingOutgoing) (wire.MessagingSendReceipt, error) {
	p.sent = append(p.sent, out)
	return wire.MessagingSendReceipt{MessageID: "msg_101"}, nil
}

func (p *fullMessagingProvider) MarkRead(_ context.Context, _, _ string, report wire.MessagingReadReport) error {
	p.readPos = report.Position
	return nil
}

func (p *fullMessagingProvider) Pinned(context.Context, string) (wire.MessagingConversationPage, error) {
	return wire.MessagingConversationPage{Conversations: p.conversations[:1]}, nil
}

func (p *fullMessagingProvider) Accounts(context.Context) (wire.MessagingAccounts, error) {
	return wire.MessagingAccounts{Accounts: p.accounts, Default: "primary"}, nil
}

func (p *fullMessagingProvider) ServeMedia(w http.ResponseWriter, _ *http.Request, _, key string) {
	w.Header().Set("Content-Type", "text/plain")
	_, _ = w.Write([]byte("media:" + key))
}

type messagingProfileCall struct {
	account      string
	userID       string
	conversation string
}

type messagingChatCall struct {
	account string
	userID  string
}

func (p *fullMessagingProvider) Members(_ context.Context, req MessagingMembersRequest) (wire.MessagingMembers, error) {
	p.memberReqs = append(p.memberReqs, req)
	if p.nilMembers {
		return wire.MessagingMembers{}, nil
	}
	return wire.MessagingMembers{Members: []wire.MessagingPerson{
		{ID: "u_1", Name: "Alex", Kind: "user"},
		{ID: "u_2", Name: "Helper", Kind: "bot"},
	}}, nil
}

func (p *fullMessagingProvider) Profile(_ context.Context, account, userID, conversation string) (wire.MessagingProfile, error) {
	p.profileReqs = append(p.profileReqs, messagingProfileCall{account: account, userID: userID, conversation: conversation})
	return wire.MessagingProfile{
		ID:      userID,
		Name:    "Alex",
		Kind:    "user",
		CanChat: true,
		Fields:  []wire.MessagingProfileField{{Label: "Team", Value: "Core"}},
	}, nil
}

func (p *fullMessagingProvider) OpenChat(_ context.Context, account, userID string) (wire.MessagingChatOpened, error) {
	p.chatOpens = append(p.chatOpens, messagingChatCall{account: account, userID: userID})
	return wire.MessagingChatOpened{ConversationID: "dm_" + userID}, nil
}

func TestMessagingMinimalReadOnlyProvider(t *testing.T) {
	p := &minimalMessagingProvider{
		conversations: []wire.MessagingConversation{
			{ID: "dm_1", Name: "Alex", Kind: wire.MessagingConversationKindDirect, Unread: 2, Preview: "Hello there"},
		},
		messages: map[string][]wire.MessagingMessage{
			"dm_1": {
				{
					ID:       "m1",
					Position: "1",
					Sender:   wire.MessagingPerson{Name: "Alex"},
					Mine:     false,
					Parts:    []wire.MessagingPart{{Kind: "text", Text: "Hello there"}},
					Text:     "Hello there",
				},
			},
		},
	}

	caps := MessagingCapabilities(p)
	if !slices.Equal(caps, []string{wire.MessagingCapabilityReadOnly}) {
		t.Fatalf("capabilities = %v, want [read_only]", caps)
	}

	mux := http.NewServeMux()
	MountMessaging(mux, "community_dm", p)

	// Required minimal routes validate against messaging.schema.json.
	for _, tc := range []struct {
		path   string
		schema string
	}{
		{"/api/v1/messaging/community_dm/status", "MessagingStatus"},
		{"/api/v1/messaging/community_dm/conversations", "MessagingConversationPage"},
		{"/api/v1/messaging/community_dm/conversations/dm_1/messages", "MessagingMessagePage"},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", tc.path, rec.Code, rec.Body.String())
		}
		if err := wire.ValidateJSON(tc.schema, rec.Body.Bytes()); err != nil {
			t.Fatalf("GET %s failed %s validation: %v", tc.path, tc.schema, err)
		}
	}

	// Optional unimplemented routes return 501 unsupported.
	for _, tc := range []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodPost, "/api/v1/messaging/community_dm/conversations/dm_1/messages", `{"client_id":"12345678-1234-1234-1234-1234567890ab","text":"hi"}`},
		{http.MethodPost, "/api/v1/messaging/community_dm/conversations/dm_1/read", `{"position":"1"}`},
		{http.MethodGet, "/api/v1/messaging/community_dm/conversations/dm_1/members", ""},
		{http.MethodGet, "/api/v1/messaging/community_dm/users/u_1", ""},
		{http.MethodPost, "/api/v1/messaging/community_dm/users/u_1/chat", `{}`},
		{http.MethodGet, "/api/v1/messaging/community_dm/pinned", ""},
		{http.MethodGet, "/api/v1/messaging/community_dm/accounts", ""},
		{http.MethodGet, "/api/v1/messaging/community_dm/me", ""},
	} {
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body)))
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("%s %s = %d, want 501", tc.method, tc.path, rec.Code)
		}
		var errBody map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["code"] != "unsupported" {
			t.Fatalf("%s %s body = %s, want code=unsupported", tc.method, tc.path, rec.Body.String())
		}
	}
}

func TestMessagingFullProvider(t *testing.T) {
	p := &fullMessagingProvider{
		minimalMessagingProvider: minimalMessagingProvider{
			conversations: []wire.MessagingConversation{
				{ID: "room_1", Name: "Design", Kind: wire.MessagingConversationKindGroup, Unread: 0, Preview: "Shipped"},
			},
		},
		accounts: []wire.MessagingAccount{
			{ID: "primary", Name: "Work", SignedIn: true},
		},
	}

	caps := MessagingCapabilities(p)
	wantCaps := []string{
		wire.MessagingCapabilitySend,
		wire.MessagingCapabilityRead,
		wire.MessagingCapabilityAccounts,
		wire.MessagingCapabilityPinned,
		wire.MessagingCapabilityMentions,
		wire.MessagingCapabilityProfiles,
	}
	if !slices.Equal(caps, wantCaps) {
		t.Fatalf("capabilities = %v, want %v", caps, wantCaps)
	}

	h := MessagingHandler("work_chat", p)

	// POST send
	sendBody := `{"client_id":"12345678-1234-1234-1234-1234567890ab","text":"hello"}`
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/messaging/work_chat/conversations/room_1/messages?account=primary", bytes.NewBufferString(sendBody)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST send = %d: %s", rec.Code, rec.Body.String())
	}
	if err := wire.ValidateJSON("MessagingSendReceipt", rec.Body.Bytes()); err != nil {
		t.Fatalf("send receipt invalid: %v", err)
	}
	if len(p.sent) != 1 || p.sent[0].Text != "hello" {
		t.Fatalf("sent = %+v", p.sent)
	}

	// POST read
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/messaging/work_chat/conversations/room_1/read", bytes.NewBufferString(`{"position":"42"}`)))
	if rec.Code != http.StatusOK || p.readPos != "42" {
		t.Fatalf("POST read = %d, pos=%q", rec.Code, p.readPos)
	}

	// GET pinned, accounts, me, media
	for _, tc := range []struct {
		path   string
		schema string
	}{
		{"/api/v1/messaging/work_chat/pinned", "MessagingConversationPage"},
		{"/api/v1/messaging/work_chat/accounts", "MessagingAccounts"},
		{"/api/v1/messaging/work_chat/me?account=primary", "MessagingMe"},
	} {
		rec = httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("GET %s = %d: %s", tc.path, rec.Code, rec.Body.String())
		}
		if err := wire.ValidateJSON(tc.schema, rec.Body.Bytes()); err != nil {
			t.Fatalf("GET %s failed %s validation: %v", tc.path, tc.schema, err)
		}
	}

	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/messaging/work_chat/media/avatar.png", nil))
	if rec.Code != http.StatusOK || rec.Body.String() != "media:avatar.png" {
		t.Fatalf("GET media = %d %q", rec.Code, rec.Body.String())
	}
}

func newFullMessagingHandler() (*fullMessagingProvider, http.Handler) {
	p := &fullMessagingProvider{
		minimalMessagingProvider: minimalMessagingProvider{
			conversations: []wire.MessagingConversation{
				{ID: "room_1", Name: "Design", Kind: wire.MessagingConversationKindGroup},
			},
		},
	}
	return p, MessagingHandler("work_chat", p)
}

// The three new optional routes dispatch on the full provider: escaped ids and query params reach the provider,
// answers hold to their wire schemas, nil member lists normalize to an empty array, and the chat body must be {}.
func TestMessagingMembersProfileAndChatRoutes(t *testing.T) {
	p, h := newFullMessagingHandler()

	// GET members: the escaped conversation id stays one segment; q, limit and account are forwarded.
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/api/v1/messaging/work_chat/conversations/room%2F1/members?q=al&limit=10&account=primary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET members = %d: %s", rec.Code, rec.Body.String())
	}
	if err := wire.ValidateJSON("MessagingMembers", rec.Body.Bytes()); err != nil {
		t.Fatalf("members answer failed MessagingMembers validation: %v", err)
	}
	if len(p.memberReqs) != 1 {
		t.Fatalf("Members called %d times, want 1", len(p.memberReqs))
	}
	if req := p.memberReqs[0]; req.Account != "primary" || req.ConversationID != "room/1" || req.Query != "al" || req.Limit != 10 {
		t.Fatalf("member request = %+v", req)
	}

	// limit: absent or invalid falls back to 30 (the clients' mention-picker page), anything above 200 clamps to 200
	// (the schema's member maxItems).
	for _, tc := range []struct {
		raw  string
		want int
	}{
		{"", 30}, {"0", 30}, {"-3", 30}, {"garbage", 30}, {"200", 200}, {"201", 200}, {"5000", 200},
	} {
		p.memberReqs = nil
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
			"/api/v1/messaging/work_chat/conversations/room_1/members?limit="+url.QueryEscape(tc.raw), nil))
		if rec.Code != http.StatusOK {
			t.Fatalf("limit=%q: status %d: %s", tc.raw, rec.Code, rec.Body.String())
		}
		if len(p.memberReqs) != 1 || p.memberReqs[0].Limit != tc.want {
			t.Fatalf("limit=%q parsed = %+v, want %d", tc.raw, p.memberReqs, tc.want)
		}
	}

	// A provider returning no members still answers a schema-valid empty array, never null.
	p.nilMembers = true
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/api/v1/messaging/work_chat/conversations/room_1/members", nil))
	p.nilMembers = false
	if rec.Code != http.StatusOK {
		t.Fatalf("nil members = %d: %s", rec.Code, rec.Body.String())
	}
	if strings.TrimSpace(rec.Body.String()) != `{"members":[]}` {
		t.Fatalf("nil members body = %s, want {\"members\":[]}", rec.Body.String())
	}
	if err := wire.ValidateJSON("MessagingMembers", rec.Body.Bytes()); err != nil {
		t.Fatalf("normalized members answer failed validation: %v", err)
	}

	// GET users/{id}: an escaped id, account and the optional conversation query reach the provider.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/api/v1/messaging/work_chat/users/u%2F1?account=primary&conversation=room%2F1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET profile = %d: %s", rec.Code, rec.Body.String())
	}
	if err := wire.ValidateJSON("MessagingProfile", rec.Body.Bytes()); err != nil {
		t.Fatalf("profile answer failed MessagingProfile validation: %v", err)
	}
	if len(p.profileReqs) != 1 {
		t.Fatalf("Profile called %d times, want 1", len(p.profileReqs))
	}
	if got := p.profileReqs[0]; got.account != "primary" || got.userID != "u/1" || got.conversation != "room/1" {
		t.Fatalf("profile call = %+v", got)
	}

	// A unicode id round-trips, and an absent conversation query arrives as the empty string.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet,
		"/api/v1/messaging/work_chat/users/u%20%E6%97%A5%E6%9C%AC?account=primary", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("GET unicode profile = %d: %s", rec.Code, rec.Body.String())
	}
	if got := p.profileReqs[1]; got.userID != "u 日本" || got.conversation != "" {
		t.Fatalf("unicode profile call = %+v", got)
	}

	// POST users/{id}/chat: the protocol body is an empty object; account and id are forwarded.
	rec = httptest.NewRecorder()
	h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost,
		"/api/v1/messaging/work_chat/users/u_1/chat?account=primary", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusOK {
		t.Fatalf("POST chat = %d: %s", rec.Code, rec.Body.String())
	}
	if err := wire.ValidateJSON("MessagingChatOpened", rec.Body.Bytes()); err != nil {
		t.Fatalf("chat answer failed MessagingChatOpened validation: %v", err)
	}
	if len(p.chatOpens) != 1 || p.chatOpens[0] != (messagingChatCall{account: "primary", userID: "u_1"}) {
		t.Fatalf("chat opens = %+v", p.chatOpens)
	}

	// A missing or malformed body is a 400 before the provider sees the request.
	for _, body := range []string{"", "not json"} {
		before := len(p.chatOpens)
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(http.MethodPost,
			"/api/v1/messaging/work_chat/users/u_1/chat", bytes.NewBufferString(body)))
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("POST chat body=%q = %d, want 400", body, rec.Code)
		}
		if len(p.chatOpens) != before {
			t.Fatalf("OpenChat ran for rejected body %q", body)
		}
	}
}

type membersOnlyProvider struct {
	minimalMessagingProvider
	seen []MessagingMembersRequest
}

func (p *membersOnlyProvider) Members(_ context.Context, req MessagingMembersRequest) (wire.MessagingMembers, error) {
	p.seen = append(p.seen, req)
	return wire.MessagingMembers{Members: []wire.MessagingPerson{{Name: "Alex"}}}, nil
}

type profileOnlyProvider struct {
	minimalMessagingProvider
}

func (p *profileOnlyProvider) Profile(context.Context, string, string, string) (wire.MessagingProfile, error) {
	return wire.MessagingProfile{ID: "u_1", Name: "Alex"}, nil
}

// The optional interfaces are independent: implementing one family must not turn the others on.
func TestMessagingOptionalInterfacesAreIndependent(t *testing.T) {
	members := &membersOnlyProvider{}
	hm := MessagingHandler("src", members)

	rec := httptest.NewRecorder()
	hm.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/messaging/src/conversations/c_1/members", nil))
	if rec.Code != http.StatusOK || len(members.seen) != 1 || members.seen[0].ConversationID != "c_1" {
		t.Fatalf("members-only members = %d: %s", rec.Code, rec.Body.String())
	}
	for _, tc := range []struct {
		method, path, body string
	}{
		{http.MethodGet, "/api/v1/messaging/src/users/u_1", ""},
		{http.MethodPost, "/api/v1/messaging/src/users/u_1/chat", `{}`},
	} {
		rec := httptest.NewRecorder()
		hm.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body)))
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("%s %s = %d, want 501", tc.method, tc.path, rec.Code)
		}
		var errBody map[string]string
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil || errBody["code"] != "unsupported" {
			t.Fatalf("%s %s body = %s, want code=unsupported", tc.method, tc.path, rec.Body.String())
		}
	}

	profiles := &profileOnlyProvider{}
	hp := MessagingHandler("src", profiles)
	rec = httptest.NewRecorder()
	hp.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/v1/messaging/src/users/u_1", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("profile-only profile = %d: %s", rec.Code, rec.Body.String())
	}
	rec = httptest.NewRecorder()
	hp.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/api/v1/messaging/src/users/u_1/chat", bytes.NewBufferString(`{}`)))
	if rec.Code != http.StatusNotImplemented {
		t.Fatalf("profile-only chat = %d, want 501", rec.Code)
	}
}

type chatOpenerOnlyProvider struct {
	minimalMessagingProvider
}

func (p *chatOpenerOnlyProvider) OpenChat(context.Context, string, string) (wire.MessagingChatOpened, error) {
	return wire.MessagingChatOpened{ConversationID: "dm_1"}, nil
}

type profileAndChatOpenerProvider struct {
	minimalMessagingProvider
}

func (p *profileAndChatOpenerProvider) Profile(context.Context, string, string, string) (wire.MessagingProfile, error) {
	return wire.MessagingProfile{ID: "u_1", Name: "Alex"}, nil
}

func (p *profileAndChatOpenerProvider) OpenChat(context.Context, string, string) (wire.MessagingChatOpened, error) {
	return wire.MessagingChatOpened{ConversationID: "dm_1"}, nil
}

// MessagingCapabilities advertises "mentions" for MessagingMembersProvider and "profiles" for
// MessagingProfileProvider or MessagingChatOpener; implementing both profile interfaces still lists
// "profiles" exactly once, and each optional interface stays independent of the others.
func TestMessagingCapabilitiesOptionalInterfaces(t *testing.T) {
	for _, tc := range []struct {
		name     string
		provider MessagingProvider
		want     []string
	}{
		{
			name:     "members only gets mentions without profiles",
			provider: &membersOnlyProvider{},
			want:     []string{wire.MessagingCapabilityReadOnly, wire.MessagingCapabilityMentions},
		},
		{
			name:     "profile only gets profiles without mentions",
			provider: &profileOnlyProvider{},
			want:     []string{wire.MessagingCapabilityReadOnly, wire.MessagingCapabilityProfiles},
		},
		{
			name:     "chat opener only gets profiles without mentions",
			provider: &chatOpenerOnlyProvider{},
			want:     []string{wire.MessagingCapabilityReadOnly, wire.MessagingCapabilityProfiles},
		},
		{
			name:     "profile and chat opener list profiles once",
			provider: &profileAndChatOpenerProvider{},
			want:     []string{wire.MessagingCapabilityReadOnly, wire.MessagingCapabilityProfiles},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := MessagingCapabilities(tc.provider)
			if !slices.Equal(got, tc.want) {
				t.Fatalf("capabilities = %v, want %v", got, tc.want)
			}
		})
	}
}

type errorMessagingProvider struct {
	minimalMessagingProvider
}

func (*errorMessagingProvider) Members(context.Context, MessagingMembersRequest) (wire.MessagingMembers, error) {
	return wire.MessagingMembers{}, &MessagingError{Status: http.StatusConflict, Code: "account_changed", Message: "switch the account"}
}

func (*errorMessagingProvider) Profile(context.Context, string, string, string) (wire.MessagingProfile, error) {
	return wire.MessagingProfile{}, errors.New("vendor exploded")
}

func (*errorMessagingProvider) OpenChat(context.Context, string, string) (wire.MessagingChatOpened, error) {
	return wire.MessagingChatOpened{}, &MessagingError{Status: http.StatusForbidden, Code: "not_signed_in", Message: "sign in first"}
}

// Structured MessagingError values keep their status and code on the new routes; a plain error becomes a 502 with
// no code, exactly as on the existing routes.
func TestMessagingOptionalRoutesMapErrors(t *testing.T) {
	h := MessagingHandler("src", &errorMessagingProvider{})
	for _, tc := range []struct {
		method, path, body, code string
		status                   int
	}{
		{http.MethodGet, "/api/v1/messaging/src/conversations/c_1/members", "", "account_changed", http.StatusConflict},
		{http.MethodGet, "/api/v1/messaging/src/users/u_1", "", "", http.StatusBadGateway},
		{http.MethodPost, "/api/v1/messaging/src/users/u_1/chat", `{}`, "not_signed_in", http.StatusForbidden},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(tc.body)))
		if rec.Code != tc.status {
			t.Fatalf("%s = %d, want %d: %s", tc.path, rec.Code, tc.status, rec.Body.String())
		}
		var errBody struct {
			Error string `json:"error"`
			Code  string `json:"code"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &errBody); err != nil {
			t.Fatalf("%s body is not json: %s", tc.path, rec.Body.String())
		}
		if errBody.Code != tc.code {
			t.Fatalf("%s code = %q, want %q", tc.path, errBody.Code, tc.code)
		}
	}
}

// Malformed user and conversation route shapes stay on the 501 fallback instead of reaching a provider.
func TestMessagingUserRouteShapes(t *testing.T) {
	_, h := newFullMessagingHandler()
	for _, tc := range []struct {
		method, path string
	}{
		{http.MethodGet, "/api/v1/messaging/work_chat/users"},
		{http.MethodGet, "/api/v1/messaging/work_chat/users/"},
		{http.MethodGet, "/api/v1/messaging/work_chat/users/u_1/chat"},
		{http.MethodPost, "/api/v1/messaging/work_chat/users/u_1"},
		{http.MethodGet, "/api/v1/messaging/work_chat/users/u_1/other"},
		{http.MethodGet, "/api/v1/messaging/work_chat/conversations//members"},
	} {
		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, httptest.NewRequest(tc.method, tc.path, bytes.NewBufferString(`{}`)))
		if rec.Code != http.StatusNotImplemented {
			t.Fatalf("%s %s = %d, want 501: %s", tc.method, tc.path, rec.Code, rec.Body.String())
		}
	}
}
