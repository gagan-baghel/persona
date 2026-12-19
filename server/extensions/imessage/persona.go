package imessage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/extensions/imessage/reader"
)

// SetAI turns "Hand to Persona" on or off (the hub keeps the choice).
func (c *Remote) SetAI(on bool) {
	c.ai.Store(on)
	if !on {
		c.revocations.Add(1)
		c.inboxMu.Lock()
		c.things, c.contexts = nil, map[string]string{}
		c.inboxMu.Unlock()
	}
}

// AI says whether the messages go to Persona.
func (c *Remote) AI() bool { return c.ai.Load() }

func (c *Remote) handedSince(generation uint64) bool {
	return c.AI() && c.revocations.Load() == generation
}

// zone is the user's time zone (the host supplies it); never the machine's, which for a hub is UTC.
func (c *Remote) zone() *time.Location {
	if c.location != nil {
		if z := c.location(); z != nil {
			return z
		}
	}
	return time.UTC
}

// changesPage is how many messages one connector.changes call asks for.
const changesPage = 300

// Changes returns new messages of the conversations that go to Persona, as knowledge-base chats
// "imessage-<12 hex>" (the conversation's id) with people "imessage-<hash of their number>".
func (c *Remote) Changes(ctx context.Context, cursor string, _ int) ([]wire.ConnectorChatBatch, string, bool, error) {
	if !c.AI() {
		return nil, cursor, false, nil
	}
	var page reader.ChangesPage
	if err := c.readForPersona(ctx, "connector.changes", map[string]any{"cursor": cursor, "limit": changesPage, "days": 30}, &page); err != nil {
		return nil, cursor, false, err
	}
	if !reader.Follows(page, cursor) {
		return nil, cursor, false, errors.New("bad cursor")
	}
	out := make([]wire.ConnectorChatBatch, 0, len(page.Batches))
	for _, b := range page.Batches {
		out = append(out, kbBatch(b))
	}
	return out, page.Next, page.More, nil
}

func kbBatch(b reader.Batch) wire.ConnectorChatBatch {
	kind := "dm"
	if b.Chat.Group {
		kind = "group"
	}
	out := wire.ConnectorChatBatch{Chat: &wire.ConnectorArchiveChat{ID: strings.TrimPrefix(string(b.Chat.ID), ID+"-"), Name: b.Chat.Name, Kind: kind,
		UpdatedAt: b.Chat.Last}}
	for _, m := range b.Messages {
		sm := wire.ConnectorArchiveMessage{ID: string(m.ID), Position: string(m.ID), Mine: m.FromMe, Type: "TEXT", Text: lineText(m), At: m.At}
		if m.Kind == "event" {
			sm.Type = "SYSTEM"
		}
		if m.Sender != nil {
			sm.SenderID, sm.SenderName = PersonKey(m.Sender.Handle), reader.DisplayName(*m.Sender)
			sm.SenderHandles = []wire.KBHandle{handleOf(m.Sender.Handle)} // hashed by the knowledge base, never kept as it is
		}
		out.Messages = append(out.Messages, sm)
	}
	return out
}

// handleOf is a Messages handle as an identity hint: an Apple ID's address or a number.
func handleOf(h string) wire.KBHandle {
	if strings.Contains(h, "@") {
		return wire.KBHandle{Kind: "email", Value: h}
	}
	return wire.KBHandle{Kind: "phone", Value: h}
}

// PersonKey is a person's id in the knowledge base: a hash of their number or address, never the number itself.
func PersonKey(handle string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(strings.TrimSpace(handle))))
	return hex.EncodeToString(sum[:6])
}

// lineText is a message as one line of text: what it says, what it answers, what it carries.
func lineText(m reader.Message) string {
	switch {
	case m.Kind == "event":
		return m.Text
	case m.Unsent:
		return "（撤回了一条消息）"
	case m.Undecoded:
		return "[无法显示的消息]"
	}
	text := m.Text
	for _, a := range m.Attachments {
		text = strings.TrimSpace(text + " " + describe(a))
	}
	if m.ReplyTo != "" {
		text = "回复「" + m.ReplyTo + "」：" + text
	}
	return text
}

func describe(a reader.Attachment) string {
	switch a.Kind {
	case "image":
		return "[图片]"
	case "video":
		return "[视频]"
	case "audio":
		return "[语音]"
	}
	if a.Name != "" {
		return "[文件 " + a.Name + "]"
	}
	return "[文件]"
}

// Collect returns the conversations Watch last saw (unread ones open or add to an item; one read
// elsewhere or answered closes it).
func (c *Remote) Collect(context.Context) ([]wire.ConnectorInboxThing, error) {
	if !c.AI() {
		return nil, nil
	}
	c.inboxMu.Lock()
	defer c.inboxMu.Unlock()
	return slices.Clone(c.things), nil
}

// ErrNotHanded is returned when access was revoked, even if restored during the read.
var ErrNotHanded = errors.New("「信息」没有交给 Persona（设置 › 连接器 › 信息）")

const NoReply = "在「信息」里回复：Persona 不替你发信息"
const InboxThings = "inbox_things"

// How often Watch looks at the Mac for new messages, how many conversations it looks at, and how many of a
// conversation's last messages go to the inbox (triage, the AI twin).
const (
	watchPoll    = 2 * time.Minute
	watchChats   = 30
	contextLines = 15
)

// Let a reconnect wake the existing watcher, including while its previous
// read is returning. Repeated notifications need just one more poll.
func (c *Remote) wakeWatch() {
	select {
	case c.watchNow <- struct{}{}:
	default:
	}
}

// Watch lists the newest conversations every couple of minutes, keeps the inbox rows
// from them and kicks the knowledge base when anything came in. A Mac that does not answer is waited for (the
// status says why), so the hub does not restart and log this every few minutes.
func (c *Remote) Watch(ctx context.Context, changed func(string)) error {
	for {
		if c.AI() && c.Status(ctx).State == wire.ConnectorStateOk {
			c.Look(ctx, changed)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-c.watchNow:
		case <-time.After(watchPoll):
		}
	}
}

func (c *Remote) Look(ctx context.Context, changed func(string)) {
	generation := c.revocations.Load()
	things, newest, err := c.rows(ctx)
	if err != nil {
		return
	}
	c.inboxMu.Lock()
	if !c.handedSince(generation) {
		c.inboxMu.Unlock()
		return
	}
	moved := !newest.Equal(c.newest)
	same := slices.EqualFunc(things, c.things, func(a, b wire.ConnectorInboxThing) bool {
		return a.Thread == b.Thread && a.Last == b.Last && a.Read == b.Read && a.Done == b.Done
	})
	c.newest = newest
	c.things = things
	c.inboxMu.Unlock()
	if moved {
		changed(wire.ConnectorScopeChats)
	}
	if !same {
		changed(wire.ConnectorScopeInbox)
	}
}

// rows are the inbox's things of the newest conversations, those of the last week, and when the newest one moved:
// what the watch keeps for Collect, and what inbox_things answers a things subscription, one computation (#6317).
func (c *Remote) rows(ctx context.Context) ([]wire.ConnectorInboxThing, time.Time, error) {
	generation := c.revocations.Load()
	var page reader.ChatsPage
	if err := c.readForPersona(ctx, "connector.chats", map[string]any{"limit": watchChats}, &page); err != nil {
		return nil, time.Time{}, err
	}
	var newest time.Time
	var things []wire.ConnectorInboxThing
	for _, chat := range page.Chats {
		if chat.Last.After(newest) {
			newest = chat.Last
		}
		if time.Since(chat.Last) > 7*24*time.Hour {
			continue
		}
		things = append(things, c.thing(ctx, chat))
	}
	if !c.handedSince(generation) {
		return nil, time.Time{}, ErrNotHanded
	}
	return things, newest, nil
}

// thing is a conversation as the inbox sees it; an unread one carries its last messages for triage.
func (c *Remote) thing(ctx context.Context, chat reader.Chat) wire.ConnectorInboxThing {
	last := strconv.FormatInt(chat.Last.UnixNano(), 10)
	t := wire.ConnectorInboxThing{Thread: string(chat.ID), Kind: "dm", Title: chat.Name, Sender: chat.Name, Preview: reader.MaskCodes(chat.Preview),
		At: chat.Last, Last: last, ReplyTo: "在「信息」里回复（Persona 不替你发）",
		Tags: []wire.ConnectorTag{{Key: wire.ConnectorTagKeyChat, Value: string(chat.ID), Name: chat.Name}}}
	if chat.Group {
		t.Kind, t.Label, t.Tier = "group", "群聊", wire.ConnectorTierFyi
		if s, _, ok := strings.Cut(t.Preview, "："); ok {
			t.Sender = s
		}
	} else {
		// The model sorts a direct chat first (a sender's number may be a notification, not a person); action is
		// only the rule's fallback when the model fails or times out (ruleTier, inbox_connectors.go fillConnectorItem).
		t.Extra = &wire.ConnectorThingExtra{RuleTier: wire.ConnectorTierAction}
	}
	if !chat.Group && len(chat.Members) == 1 {
		t.OpenURL = "sms:" + chat.Members[0].Handle
	}
	switch {
	case chat.FromMe:
		t.Done = wire.ConnectorDoneReplied
	case chat.Unread == 0:
		t.Read = true
	default:
		t.Context = c.context(ctx, string(chat.ID), last)
		if t.Context == "" && !chat.Group {
			// The Mac's history read failed (or is still catching up): there is no text for the model to sort by
			// anyway, so apply the rule directly rather than leaving the item untriaged until the next message
			// (triageInbox only asks the model, or falls back, for an item with non-empty Context).
			t.Tier = wire.ConnectorTierAction
		}
	}
	return t
}

// context is a conversation's last messages as text, read once for each newest message.
func (c *Remote) context(ctx context.Context, chat, last string) string {
	generation := c.revocations.Load()
	if !c.AI() {
		return ""
	}
	key := chat + "\n" + last
	c.inboxMu.Lock()
	text, ok := c.contexts[key]
	c.inboxMu.Unlock()
	if ok {
		return text
	}
	var page reader.MessagesPage
	if err := c.readForPersona(ctx, "connector.older", map[string]any{"chat": chat, "limit": contextLines}, &page); err != nil {
		return ""
	}
	text = c.transcript(page.Messages)
	c.inboxMu.Lock()
	defer c.inboxMu.Unlock()
	if !c.handedSince(generation) {
		return ""
	}
	if len(c.contexts) > 200 {
		c.contexts = map[string]string{}
	}
	c.contexts[key] = text
	return text
}

// transcript is messages as the models read them: "Name (10-30 08:00): …" with full-width punctuation, codes masked.
func (c *Remote) transcript(msgs []reader.Message) string {
	var b strings.Builder
	for _, m := range msgs {
		who := "我"
		if !m.FromMe {
			who = "有人"
			if m.Sender != nil {
				who = reader.DisplayName(*m.Sender)
			}
		}
		if m.Kind == "event" {
			who = "（群）"
		}
		fmt.Fprintf(&b, "%s（%s）：%s\n", who, m.At.In(c.zone()).Format("01-02 15:04"), reader.MaskCodes(lineText(m)))
	}
	return strings.TrimSpace(b.String())
}

// Catalog also exposes Inbox rows to subscriptions. They are not an assistant tool.
func (c *Remote) Catalog(context.Context) ([]wire.ConnectorCatalogSource, error) {
	src := wire.ConnectorCatalogSource{ID: ID, Name: c.Name(), Tools: []wire.ConnectorCatalogTool{}}
	if c.AI() {
		for _, t := range append(slices.Clone(tools.Read), tools.Inbox) {
			src.Tools = append(src.Tools, wire.ConnectorCatalogTool{Name: strings.TrimPrefix(t.Name, ID+"_"), Description: t.Description, InputSchema: t.InputSchema, ReadOnly: true})
		}
	}
	return []wire.ConnectorCatalogSource{src}, nil
}

func (c *Remote) CatalogCall(ctx context.Context, q wire.ConnectorCatalogCallParams) (string, error) {
	if q.Source != "" && q.Source != ID {
		return "", errors.New("unknown catalog source")
	}
	if q.Tool == InboxThings {
		if !c.AI() {
			return "", ErrNotHanded
		}
		things, _, err := c.rows(ctx)
		if err != nil {
			return "", errors.New(c.Explain(err))
		}
		out, err := json.Marshal(map[string]any{"things": subscriptionRows(things)})
		return string(out), err
	}
	out, ok, err := c.CallJSON(ctx, ID+"_"+q.Tool, q.Args)
	if !ok {
		return "", fmt.Errorf("unknown tool %s", q.Tool)
	}
	return string(out), err
}

// Tools omits the subscription-only Inbox feed.
func (c *Remote) Tools() []wire.ConnectorTool {
	if !c.AI() {
		return nil
	}
	return tools.Read
}

// Call runs one of the read tools on the Mac's messages (the conversations that go to Persona, codes masked).
func (c *Remote) Call(ctx context.Context, name string, args json.RawMessage) (string, error) {
	v, err := c.answer(ctx, name, args)
	if err != nil {
		return "", err
	}
	switch v := v.(type) {
	case reader.ChatsPage:
		return c.chatsText(v), nil
	case reader.MessagesPage:
		return c.messagesText(v), nil
	case hits:
		return c.hitsText(v.query, v.list), nil
	}
	return "", fmt.Errorf("unknown tool %s", name)
}

// CallJSON returns the same answers for subscriptions, as JSON with an id on each item
// (persona_json.go).
func (c *Remote) CallJSON(ctx context.Context, name string, args json.RawMessage) (json.RawMessage, bool, error) {
	if !slices.ContainsFunc(tools.Read, func(t wire.ConnectorTool) bool { return t.Name == name }) {
		return nil, false, nil
	}
	v, err := c.answer(ctx, name, args)
	if err != nil {
		return nil, true, err
	}
	var data any
	switch v := v.(type) {
	case reader.ChatsPage:
		data = chatsData(v)
	case reader.MessagesPage:
		data = messagesData(v)
	case hits:
		data = hitsData(v.list)
	}
	out, err := json.Marshal(data)
	return out, true, err
}

var chatID = regexp.MustCompile(`^` + ID + `-[0-9a-f]{12}$`)

// hits is what imessage_search found.
type hits struct {
	query string
	list  []reader.Hit
}

// answer is what a read tool found: a reader.ChatsPage, a reader.MessagesPage or hits.
func (c *Remote) answer(ctx context.Context, name string, args json.RawMessage) (any, error) {
	if !c.AI() {
		return nil, ErrNotHanded
	}
	var a struct {
		Chat   string `json:"chat"`
		Before string `json:"before"`
		Query  string `json:"query"`
		Limit  int    `json:"limit"`
		Days   int    `json:"days"`
	}
	if len(args) > 0 {
		if err := json.Unmarshal(args, &a); err != nil {
			return nil, fmt.Errorf("arguments: %w", err)
		}
	}
	switch name {
	case "imessage_chats":
		var page reader.ChatsPage
		if err := c.readForPersona(ctx, "connector.chats", map[string]any{"limit": clamp(a.Limit, 30, 100), "before": a.Before}, &page); err != nil {
			return nil, errors.New(c.Explain(err))
		}
		return page, nil
	case "imessage_read":
		chat := strings.TrimSpace(a.Chat)
		if !chatID.MatchString(chat) {
			return nil, errors.New("chat must be a conversation id from imessage_chats or imessage_search (imessage-<12 hex>)")
		}
		var page reader.MessagesPage
		if err := c.readForPersona(ctx, "connector.older", map[string]any{"chat": chat, "limit": clamp(a.Limit, 40, 200), "before": a.Before}, &page); err != nil {
			return nil, errors.New(c.Explain(err))
		}
		return page, nil
	case "imessage_search":
		if strings.TrimSpace(a.Query) == "" {
			return nil, errors.New("query is empty")
		}
		var res struct {
			Hits []reader.Hit `json:"hits"`
		}
		if err := c.readForPersona(ctx, "connector.search", map[string]any{"query": a.Query, "limit": clamp(a.Limit, 20, 50),
			"days": clamp(a.Days, 365, 3650)}, &res); err != nil {
			return nil, errors.New(c.Explain(err))
		}
		return hits{query: a.Query, list: res.Hits}, nil
	}
	return nil, fmt.Errorf("unknown tool %s", name)
}

func clamp(n, def, most int) int {
	if n <= 0 {
		return def
	}
	return min(n, most)
}

func (c *Remote) when(t time.Time) string { return t.In(c.zone()).Format("2006-01-02 15:04") }

func (c *Remote) chatsText(page reader.ChatsPage) string {
	if len(page.Chats) == 0 {
		return "没有会话。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s 上「信息」的会话，最新的在前：\n", c.name())
	for _, ch := range page.Chats {
		kind := "私聊"
		if ch.Group {
			var who []string
			for _, p := range ch.Members {
				who = append(who, reader.DisplayName(p))
			}
			kind = "群聊（" + strings.Join(who, "、") + "）"
		} else if len(ch.Members) == 1 && ch.Members[0].Name != "" {
			kind = "私聊 " + ch.Members[0].Handle
		}
		fmt.Fprintf(&b, "- %s [%s] · %s · %s", ch.Name, ch.ID, kind, c.when(ch.Last))
		if ch.Unread > 0 {
			fmt.Fprintf(&b, " · 未读 %d", ch.Unread)
		}
		if ch.Preview != "" {
			prefix := ""
			if ch.FromMe {
				prefix = "我："
			}
			fmt.Fprintf(&b, "：%s%s", prefix, reader.MaskCodes(ch.Preview))
		}
		b.WriteString("\n")
	}
	if page.More {
		fmt.Fprintf(&b, "（还有更早的：before=%s）\n", page.Before)
	}
	return strings.TrimSpace(b.String())
}

func (c *Remote) messagesText(page reader.MessagesPage) string {
	var b strings.Builder
	fmt.Fprintf(&b, "会话「%s」[%s]，旧的在前：\n", page.Chat.Name, page.Chat.ID)
	if page.More {
		fmt.Fprintf(&b, "（还有更早的：before=%s）\n", page.Before)
	}
	for _, m := range page.Messages {
		fmt.Fprintf(&b, "[%s] %s：%s\n", c.when(m.At), messageWho(m), reader.MaskCodes(lineText(m)))
	}
	if len(page.Messages) == 0 {
		b.WriteString("（没有消息）\n")
	}
	return strings.TrimSpace(b.String())
}

func (c *Remote) hitsText(query string, hits []reader.Hit) string {
	if len(hits) == 0 {
		return "没有找到含「" + query + "」的消息。"
	}
	var b strings.Builder
	fmt.Fprintf(&b, "含「%s」的消息，最新的在前：\n", query)
	for _, h := range hits {
		fmt.Fprintf(&b, "- [%s] 「%s」[%s] %s：%s\n", c.when(h.Message.At), h.Chat.Name, h.Chat.ID, messageWho(h.Message), reader.MaskCodes(lineText(h.Message)))
	}
	return strings.TrimSpace(b.String())
}

// messageWho is who a listed or found message is from, as imessage_messages and imessage_search name them: the group
// for an event, me, its sender, or the other side when the chat does not say who sent it.
func messageWho(m reader.Message) string {
	switch {
	case m.Kind == "event":
		return "（群）"
	case m.FromMe:
		return "我"
	case m.Sender != nil:
		return reader.DisplayName(*m.Sender)
	}
	return "对方"
}
