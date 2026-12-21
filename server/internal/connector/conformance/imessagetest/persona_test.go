package imessagetest

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	standard "github.com/nwverse/persona/server/extensions/imessage"
)

// scripted is a Mac's node answering each method with fixed JSON, recording the params it was asked with.
type scripted struct {
	mu      sync.Mutex
	answers map[string]string
	calls   []string
}

func (s *scripted) call(_ context.Context, method string, params, out any) error {
	raw, _ := json.Marshal(params)
	s.mu.Lock()
	s.calls = append(s.calls, method+" "+string(raw))
	answer := s.answers[method]
	s.mu.Unlock()
	if method == "connector.list" {
		answer = `{"connectors":[{"id":"imessage","status":"ok"}]}`
	}
	return json.Unmarshal([]byte(answer), out)
}

func (s *scripted) sent(method string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for _, c := range s.calls {
		if strings.HasPrefix(c, method+" ") {
			out = append(out, strings.TrimPrefix(c, method+" "))
		}
	}
	return out
}

func personaRemote(t *testing.T, answers map[string]string) (*Remote, *scripted) {
	t.Helper()
	n := &scripted{answers: answers}
	c := newRemote("m1", "示例 Mac", n.call)
	c.SetZone(func() *time.Location { return time.UTC })
	c.Check(context.Background())
	return c, n
}

const zhangJSON = Contact

func TestChangesGoToTheKnowledgeBase(t *testing.T) {
	ctx := context.Background()
	c, n := personaRemote(t, map[string]string{"connector.changes": `{"next":"42","more":true,"batches":[
 {"chat":{"id":"imessage-0123456789ab","name":"张三","members":[` + zhangJSON + `],"services":["SMS"],"last":"2026-10-30T08:00:00Z"},
  "messages":[
   {"id":"7","at":"2026-10-30T07:00:00Z","kind":"message","sender":` + zhangJSON + `,"text":"示例：周五见","service":"SMS"},
   {"id":"8","at":"2026-10-30T07:10:00Z","kind":"message","from_me":true,"text":"好","reply_to":"示例：周五见"},
   {"id":"9","at":"2026-10-30T07:20:00Z","kind":"message","sender":` + zhangJSON + `,"attachments":[{"kind":"image","name":"IMG_0001.HEIC"},{"kind":"file","name":"路线.pdf"}]},
   {"id":"10","at":"2026-10-30T07:30:00Z","kind":"message","sender":` + zhangJSON + `,"unsent":true},
   {"id":"11","at":"2026-10-30T07:40:00Z","kind":"message","sender":` + zhangJSON + `,"undecoded":true}]},
 {"chat":{"id":"imessage-ba9876543210","name":"周末徒步","group":true,"members":[],"services":["iMessage"],"last":"2026-10-30T08:00:00Z"},
  "messages":[{"id":"12","at":"2026-10-30T07:50:00Z","kind":"event","from_me":true,"text":"你把群名改成「周末徒步」"}]}]}`})

	batches, next, more, err := c.Changes(ctx, "30", 20)
	if err != nil || next != "42" || !more || len(batches) != 2 {
		t.Fatalf("%d batches, next %q, more %v, %v", len(batches), next, more, err)
	}
	if got := n.sent("connector.changes"); len(got) != 1 || got[0] != `{"cursor":"30","days":30,"id":"imessage","keep":"contacts","limit":300}` {
		t.Errorf("asked %v", got)
	}
	dm := batches[0]
	if dm.Chat.ID != "0123456789ab" || dm.Chat.Kind != "dm" || dm.Chat.Name != "张三" || batches[1].Chat.Kind != "group" {
		t.Errorf("chat %+v", dm.Chat)
	}
	var lines []string
	for _, m := range dm.Messages {
		lines = append(lines, m.SenderName+"|"+m.Text)
		if !m.Mine && (m.SenderID != standard.PersonKey("+15550100") || strings.Contains(m.SenderID, "555")) {
			t.Errorf("sender id %q", m.SenderID)
		}
	}
	want := "张三|示例：周五见\n|回复「示例：周五见」：好\n张三|[图片] [文件 路线.pdf]\n张三|（撤回了一条消息）\n张三|[无法显示的消息]"
	if strings.Join(lines, "\n") != want {
		t.Errorf("lines:\n%s", strings.Join(lines, "\n"))
	}
	if ev := batches[1].Messages[0]; ev.Type != "SYSTEM" || !ev.Mine {
		t.Errorf("event %+v", ev)
	}

	// Off: nothing is asked, the cursor stays.
	c.SetAI(false)
	batches, next, more, err = c.Changes(ctx, "42", 20)
	if err != nil || len(batches) != 0 || next != "42" || more || len(n.sent("connector.changes")) != 1 {
		t.Errorf("off: %d batches, next %q, %v", len(batches), next, err)
	}
}

func chatsPage(now time.Time) string { return ChatsPage(now) }

const olderPage = OlderPage

func TestTheInboxSeesUnreadConversations(t *testing.T) {
	ctx := context.Background()
	c, n := personaRemote(t, map[string]string{"connector.chats": chatsPage(time.Now()), "connector.older": olderPage})
	var scopes []string
	changed := func(s string) { scopes = append(scopes, string(s)) }
	c.Look(ctx, changed)
	things, _ := c.Collect(ctx)
	if len(things) != 4 || strings.Join(scopes, ",") != "chats,inbox" {
		t.Fatalf("%d things, scopes %v", len(things), scopes)
	}
	zhang, group, alice, li := things[0], things[1], things[2], things[3]
	// A direct chat's tier is left to the model: Extra.RuleTier only stands in as the fallback once it fails
	// (fillConnectorItem, ruleTier), so a notification sent from a number is not forced into Needs you (#8298).
	if zhang.Kind != "dm" || zhang.Tier != "" || zhang.Extra == nil || zhang.Extra.RuleTier != "action" ||
		zhang.OpenURL != "sms:+15550100" || zhang.CanReply || zhang.Read || zhang.Done != "" ||
		zhang.Preview != "示例：验证码 •••• 别告诉别人" || zhang.Context != "我（10-30 07:58）：在吗\n张三（10-30 07:59）：示例：验证码 •••• 别告诉别人" {
		t.Errorf("张三 = %+v", zhang)
	}
	if group.Kind != "group" || group.Label != "群聊" || group.Tier != "fyi" || group.Extra != nil || group.OpenURL != "" || group.Sender != "张三" {
		t.Errorf("group = %+v", group)
	}
	if alice.Done != wire.ConnectorDoneReplied || alice.Context != "" || !li.Read || li.Context != "" {
		t.Errorf("answered / read = %+v / %+v", alice, li)
	}
	// Each unread conversation's last messages are read once for its newest message.
	if got := n.sent("connector.older"); len(got) != 2 || !strings.Contains(got[0], `"keep":"contacts"`) {
		t.Errorf("older %v", got)
	}
	scopes = nil
	c.Look(ctx, changed)
	if len(scopes) != 0 || len(n.sent("connector.older")) != 2 {
		t.Errorf("nothing new: scopes %v, %d reads", scopes, len(n.sent("connector.older")))
	}

	c.SetAI(false)
	if things, _ := c.Collect(ctx); len(things) != 0 {
		t.Errorf("off: %d things", len(things))
	}

}

// When the Mac's history read fails (or has not caught up yet), an unread direct chat has no text for the model to
// sort by; the rule applies directly instead of leaving the item stranded with no tier until the next message
// (triageInbox only asks the model, or falls back, for an item with a non-empty Context).
func TestTheInboxAppliesTheRuleWhenHistoryIsUnavailable(t *testing.T) {
	ctx := context.Background()
	c, _ := personaRemote(t, map[string]string{"connector.chats": chatsPage(time.Now())}) // no "connector.older" answer: the read fails
	c.Look(ctx, func(string) {})
	things, _ := c.Collect(ctx)
	if len(things) != 4 {
		t.Fatalf("%d things", len(things))
	}
	zhang, group := things[0], things[1]
	if zhang.Kind != "dm" || zhang.Tier != wire.ConnectorTierAction || zhang.Context != "" {
		t.Errorf("张三 = %+v", zhang)
	}
	// A group's own fixed FYI tier and a read/replied chat never read history at all; unaffected either way.
	if group.Kind != "group" || group.Tier != "fyi" {
		t.Errorf("group = %+v", group)
	}
}

func TestToolsReadTheMac(t *testing.T) {
	ctx := context.Background()
	c, n := personaRemote(t, map[string]string{"connector.chats": chatsPage(time.Date(2026, 10, 30, 9, 0, 0, 0, time.UTC)),
		"connector.older": olderPage,
		"connector.search": `{"hits":[{"chat":{"id":"imessage-000000000001","name":"张三","members":[],"services":[],"last":"2026-10-30T08:00:00Z"},
		  "message":{"id":"21","at":"2026-10-30T07:59:00Z","kind":"message","sender":` + zhangJSON + `,"text":"示例：周五见"}}]}`})
	var names []string
	for _, tool := range c.Tools() {
		names = append(names, tool.Name)
	}
	if strings.Join(names, ",") != "imessage_chats,imessage_read,imessage_search" {
		t.Fatalf("tools %v", names)
	}

	out, err := c.Call(ctx, "imessage_chats", nil)
	if err != nil || !strings.Contains(out, "- 张三 [imessage-000000000001] · 私聊 +15550100 · 2026-10-30 08:59 · 未读 2：示例：验证码 •••• 别告诉别人") ||
		!strings.Contains(out, "周末徒步 [imessage-000000000002] · 群聊（张三）") || !strings.Contains(out, "：我：好的") {
		t.Errorf("chats:\n%s\n%v", out, err)
	}
	out, err = c.Call(ctx, "imessage_read", json.RawMessage(`{"chat":"imessage-000000000001","limit":5}`))
	if err != nil || !strings.Contains(out, "[2026-10-30 07:59] 张三：示例：验证码 •••• 别告诉别人") || !strings.Contains(out, "[2026-10-30 07:58] 我：在吗") {
		t.Errorf("read:\n%s\n%v", out, err)
	}
	if got := n.sent("connector.older"); len(got) != 1 || !strings.Contains(got[0], `"limit":5`) || !strings.Contains(got[0], `"keep":"contacts"`) {
		t.Errorf("older %v", got)
	}
	out, err = c.Call(ctx, "imessage_search", json.RawMessage(`{"query":"周五"}`))
	if err != nil || !strings.Contains(out, "- [2026-10-30 07:59] 「张三」[imessage-000000000001] 张三：示例：周五见") {
		t.Errorf("search:\n%s\n%v", out, err)
	}
	if got := n.sent("connector.search"); len(got) != 1 || got[0] != `{"days":365,"id":"imessage","keep":"contacts","limit":20,"query":"周五"}` {
		t.Errorf("search params %v", got)
	}
	for _, bad := range []string{`{}`, `{"chat":"+15550100"}`} {
		if _, err := c.Call(ctx, "imessage_read", json.RawMessage(bad)); err == nil {
			t.Errorf("read %s", bad)
		}
	}
	if _, err := c.Call(ctx, "imessage_search", json.RawMessage(`{"query":" "}`)); err == nil {
		t.Error("empty search")
	}

	c.SetAI(false)
	if c.Tools() != nil {
		t.Error("tools while off")
	}
	if _, err := c.Call(ctx, "imessage_chats", nil); err == nil {
		t.Error("a tool ran while off")
	}
}

func TestHitsTextDoesNotAttributeNilSenderToMe(t *testing.T) {
	ctx := context.Background()
	c, _ := personaRemote(t, map[string]string{
		"connector.search": `{"hits":[
			{"chat":{"id":"imessage-000000000001","name":"张三","members":[],"services":[],"last":"2026-10-30T08:00:00Z"},
			 "message":{"id":"30","at":"2026-10-30T08:01:00Z","kind":"message","from_me":false,"text":"示例：收到"}},
			{"chat":{"id":"imessage-000000000002","name":"周末徒步","group":true,"members":[],"services":[],"last":"2026-10-30T08:00:00Z"},
			 "message":{"id":"31","at":"2026-10-30T08:02:00Z","kind":"event","from_me":false,"text":"有人把群名改成「示例群」"}}
		]}`,
	})
	out, err := c.Call(ctx, "imessage_search", json.RawMessage(`{"query":"示例"}`))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "我：示例：收到") || !strings.Contains(out, "对方：示例：收到") || !strings.Contains(out, "（群）：有人把群名改成「示例群」") {
		t.Fatalf("unexpected search output:\n%s", out)
	}
}

func TestSetAIFalseDuringInFlightLookDoesNotCacheOrSkipFutureSync(t *testing.T) {
	ctx := context.Background()
	now := time.Now()
	chatsJSON := chatsPage(now)

	inOlder := make(chan struct{})
	releaseOlder := make(chan struct{})
	var once sync.Once
	var historyReads int
	call := func(_ context.Context, method string, _, out any) error {
		switch method {
		case "connector.list":
			return json.Unmarshal([]byte(`{"connectors":[{"id":"imessage","status":"ok"}]}`), out)
		case "connector.chats":
			return json.Unmarshal([]byte(chatsJSON), out)
		case "connector.older":
			historyReads++
			once.Do(func() {
				close(inOlder)
				<-releaseOlder
			})
			return json.Unmarshal([]byte(olderPage), out)
		default:
			t.Fatalf("unexpected method %s", method)
			return nil
		}
	}

	c := newRemote("m1", "Example Mac", call)
	c.SetZone(func() *time.Location { return time.UTC })
	c.Check(ctx)

	var scopesMu sync.Mutex
	var scopes []string
	changed := func(s string) {
		scopesMu.Lock()
		scopes = append(scopes, string(s))
		scopesMu.Unlock()
	}

	done := make(chan struct{})
	go func() {
		defer close(done)
		c.Look(ctx, changed)
	}()

	<-inOlder
	c.SetAI(false)
	close(releaseOlder)
	<-done

	scopesMu.Lock()
	gotOff := append([]string(nil), scopes...)
	scopes = nil
	scopesMu.Unlock()
	if len(gotOff) != 0 {
		t.Errorf("in-flight look emitted scopes after SetAI(false): %v", gotOff)
	}
	if things, _ := c.Collect(ctx); len(things) != 0 {
		t.Errorf("Collect after SetAI(false) = %d, want 0", len(things))
	}

	// Re-enabling AI must still emit ScopeChats and ScopeInbox for the messages that arrived.
	c.SetAI(true)
	c.Look(ctx, changed)
	if historyReads != 3 {
		t.Fatalf("expected a fresh read of both unread conversations after reauthorization, got %d total reads", historyReads)
	}
	scopesMu.Lock()
	gotOn := append([]string(nil), scopes...)
	scopesMu.Unlock()
	if strings.Join(gotOn, ",") != "chats,inbox" {
		t.Fatalf("scopes after re-enabling AI = %v, want [chats inbox]", gotOn)
	}
}
