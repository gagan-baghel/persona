package trackapi

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/conversationhistory"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// trackMessageHost is the root's conversation lookup and machine transport. It is optional so the component's
// lightweight test Hosts need no machine calls; the production Host always implements it.
type trackMessageHost interface {
	TrackConversation(r *http.Request) (proto.Session, bool)
	TrackMessageItems(ctx context.Context, c proto.Session, limit int) ([]proto.Item, error)
	SendTrackMessage(ctx context.Context, c proto.Session, text, op string) error
}

// messageAPI serves a space conversation's words through the space's own route: the conversation must be one the
// list route shows to the same caller (an open conversation of that space, never one hidden from an extension or by
// its information policy), else 404. Reading returns only the user's and assistant's words; sending is the owner's
// message, once per client_msg_id.
type messageAPI struct{ host trackMessageHost }

func (c *Component) messageRoutes() {
	host, ok := c.host.(trackMessageHost)
	if !ok {
		return
	}
	m := &messageAPI{host: host}
	c.host.Handle("GET /api/v1/assistant/tracks/{slug}/conversations/{id}/messages", m.messages)
	c.host.Handle("POST /api/v1/assistant/tracks/{slug}/conversations/{id}/messages", m.send)
}

var errTrackConversation = errors.New("no such open conversation in this space")

func (m *messageAPI) messages(w http.ResponseWriter, r *http.Request) {
	limit := assistantwire.TrackMessagesLimit
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || raw != strconv.Itoa(n) || n < 1 || n > assistantwire.TrackMessagesMaxLimit {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("limit %q must be 1 to %d", raw, assistantwire.TrackMessagesMaxLimit))
			return
		}
		limit = n
	}
	c, ok := m.host.TrackConversation(r)
	if !ok {
		apierr.Write(w, http.StatusNotFound, errTrackConversation)
		return
	}
	items, err := m.host.TrackMessageItems(r.Context(), c, limit)
	if err != nil {
		apierr.Call(w, err)
		return
	}
	msgs := []assistantwire.AssistantMessage{}
	for _, it := range items {
		msg, ok := conversationhistory.Message(it)
		if !ok {
			continue
		}
		if utf8.RuneCountInString(msg.Text) > assistantwire.TrackMessageTextMax {
			msg.Text, msg.Truncated = textfmt.ClipRunes(msg.Text, assistantwire.TrackMessageTextMax), true
		}
		msgs = append(msgs, msg)
	}
	if len(msgs) > limit {
		msgs = msgs[len(msgs)-limit:]
	}
	apierr.WriteJSON(w, assistantwire.TrackMessages{Conversation: messageConversationRow(c), Messages: msgs})
}

func (m *messageAPI) send(w http.ResponseWriter, r *http.Request) {
	var in assistantwire.TrackSend
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<16)).Decode(&in); err != nil {
		apierr.Write(w, http.StatusBadRequest, err)
		return
	}
	text := strings.TrimSpace(in.Text)
	if text == "" || utf8.RuneCountInString(text) > assistantwire.TrackSendTextMax {
		apierr.Write(w, http.StatusBadRequest, fmt.Errorf("text must be 1 to %d characters", assistantwire.TrackSendTextMax))
		return
	}
	op := strings.TrimSpace(string(in.ClientMsgID))
	if len(op) > assistantwire.TrackSendIDMax || strings.ContainsFunc(op, func(r rune) bool { return r < 0x21 || r > 0x7e }) {
		apierr.Write(w, http.StatusBadRequest, fmt.Errorf("client_msg_id must be at most %d printable ASCII bytes", assistantwire.TrackSendIDMax))
		return
	}
	if op == "" {
		op = "space-" + rand.Text()
	}
	c, ok := m.host.TrackConversation(r)
	if !ok {
		apierr.Write(w, http.StatusNotFound, errTrackConversation)
		return
	}
	if err := m.host.SendTrackMessage(r.Context(), c, text, op); err != nil {
		apierr.Call(w, err)
		return
	}
	apierr.WriteJSON(w, assistantwire.TrackSent{OK: true, ClientMsgID: wireids.ClientMsgID(op), At: time.Now().UTC()})
}

// messageConversationRow is c as the track conversations list shows it.
func messageConversationRow(c proto.Session) assistantwire.TrackConversation {
	return assistantwire.TrackConversation{SessionID: assistantwire.SpaceSessionID(c.SessionID),
		MachineID: assistantwire.SpaceMachineID(c.MachineID), Title: c.Title,
		LastText: textfmt.ClipRunes(c.LastText, assistantwire.TrackConversationTextMax), UpdatedAt: c.UpdatedAt, Space: c.Space}
}
