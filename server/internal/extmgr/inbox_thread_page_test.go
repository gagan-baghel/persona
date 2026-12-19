package extmgr

import (
	"context"
	"encoding/json"
	"strconv"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// threadStubConnector is a connector with conversations whose newest page is page; asked keeps what it was asked.
type threadStubConnector struct {
	id    string
	page  connector.ThreadPage
	asked []string
}

func (c *threadStubConnector) ID() string   { return c.id }
func (c *threadStubConnector) Name() string { return "Stub " + c.id }
func (c *threadStubConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: []connector.Capability{connector.CapThreads}}
}
func (c *threadStubConnector) Thread(_ context.Context, thread, before string, limit int) (connector.ThreadPage, error) {
	c.asked = append(c.asked, thread+"|"+before+"|"+strconv.Itoa(limit))
	return c.page, nil
}
func (c *threadStubConnector) Media(context.Context, string) (connector.Media, error) {
	return connector.Media{}, nil
}

// The manager reads a chat a follow-up waits on (inbox.thread_page): only an enabled connector with conversations
// answers, the newest page whole, with no media or avatars (the manager reads the text).
func TestInboxThreadPageAppCall(t *testing.T) {
	at := time.Date(2026, 12, 2, 8, 0, 0, 0, time.UTC)
	chat := &threadStubConnector{id: "larkx", page: connector.ThreadPage{
		Chat: connector.ThreadChat{ID: "c1", Name: "Sam", Kind: "dm", Avatar: "avatar:c1"},
		Messages: []connector.ThreadMessage{{ID: "m1", At: at, Sender: connector.ThreadPerson{ID: "u1", Name: "Sam", Avatar: "avatar:u1"},
			Text: "done", Media: []connector.ThreadMedia{{Ref: "media:1"}}}},
	}}
	off := &threadStubConnector{id: "off"}
	reg := connector.NewRegistry(nil)
	for _, c := range []connector.Connector{chat, off, &chatTitleStubConnector{id: "plain"}} {
		if err := reg.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetEnabled("off", false); err != nil {
		t.Fatal(err)
	}
	m := &Manager{connectors: reg}
	call := func(p assistantwire.InboxThreadPageParams) (connector.ThreadPage, error) {
		t.Helper()
		params, _ := json.Marshal(p)
		raw, ok, err := m.inboxAppCall(context.Background(), assistantwire.AppCall{
			AppID: assistantwire.AppInbox, Method: assistantwire.InboxThreadPage, Params: params,
		})
		if !ok {
			t.Fatalf("inbox.thread_page is not the inbox's")
		}
		var page connector.ThreadPage
		if err == nil {
			if err := json.Unmarshal(raw, &page); err != nil {
				t.Fatal(err)
			}
		}
		return page, err
	}

	page, err := call(assistantwire.InboxThreadPageParams{Source: "larkx", Thread: "c1"})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Messages) != 1 || page.Messages[0].Text != "done" || page.Messages[0].Sender.ID != "u1" || page.Chat.Kind != "dm" {
		t.Fatalf("the page as the connector gave it: %+v", page)
	}
	if page.Chat.Avatar != "" || page.Messages[0].Sender.Avatar != "" || page.Messages[0].Media != nil {
		t.Fatalf("no pictures go to the manager: %+v", page)
	}
	if got := chat.asked; len(got) != 1 || got[0] != "c1||"+strconv.Itoa(connector.ThreadMost) {
		t.Fatalf("asked the newest page of at most ThreadMost: %q", got)
	}
	for _, p := range []assistantwire.InboxThreadPageParams{
		{Source: "off", Thread: "c1"},     // switched off
		{Source: "plain", Thread: "c1"},   // no conversations
		{Source: "missing", Thread: "c1"}, // not here
		{Source: "larkx"},                 // no thread
	} {
		if _, err := call(p); err == nil {
			t.Errorf("%+v: read, want refused", p)
		}
	}
	if len(off.asked) != 0 {
		t.Fatalf("a switched-off connector is not asked: %q", off.asked)
	}
}
