package formats

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

func TestAppLinks(t *testing.T) {
	const path = "/client/thread/open?message_id=om_a%2Bb&open_chat_id=oc_a&open_thread_id=omt_a"
	for _, tc := range []struct{ brand, host string }{
		{"Feishu", "applink.feishu.cn"}, {"", "applink.feishu.cn"}, {"LaRk", "applink.larksuite.com"},
	} {
		if got := ThreadAppLink(tc.brand, "oc_a", "omt_a", "om_a+b"); got != "https://"+tc.host+path {
			t.Errorf("new link for %q = %q", tc.brand, got)
		}
	}
	const legacy = "https://applink.feishu.cn/client/chat/open?position=1&openChatId=oc_a&x=%2f&x=a%20b#part"
	if SourceAppLink(legacy) != legacy || ThreadMessageChatID("", legacy) != "" {
		t.Fatal("legacy display link changed or supplied a chat identity")
	}
	const topic = "https://applink.larksuite.com/client/thread/open?open_chat_id=%20oc_a%20&thread_position=3"
	for _, tc := range []struct{ id, want string }{{"", "oc_a"}, {" oc_a ", "oc_a"}, {"oc_other", ""}} {
		if got := ThreadMessageChatID(tc.id, topic); got != tc.want {
			t.Errorf("ID for %q with topic = %q", tc.id, got)
		}
	}
	for _, bad := range []string{
		"http://applink.feishu.cn/client/chat/open", "https://example.com/client/chat/open",
		"https://applink.feishu.cn:443/client/chat/open",
		"https://applink.feishu.cn/client/chat/open/extra", "https://applink.larksuite.com/client/chat/open/",
	} {
		link := bad + "?open_chat_id=oc_a"
		if SourceAppLink(link) != "" || ThreadMessageChatID("", link) != "" {
			t.Errorf("accepted %q", link)
		}
	}
}

func TestTimeProjections(t *testing.T) {
	zone := time.FixedZone("CLI", 5*3600+45*60)
	for _, tc := range []struct {
		value, thread, inbox string
		minute               bool
	}{
		{"2030-01-01 01:15", "2030-01-01T01:15:00+05:45", "2029-12-31T19:30:00Z", true},
		{"2030-01-01 01:15:59", "2030-01-01T01:15:59+05:45", "2029-12-31T19:30:59Z", false},
		{"2030-01-01T01:15:59.123-05:00", "2030-01-01T01:15:59.123-05:00", "2030-01-01T06:15:59.123Z", false},
		{"1893456000", "2030-01-01T00:00:00Z", "2030-01-01T00:00:00Z", false},
		{"1893456000123", "2030-01-01T00:00:00.123Z", "2030-01-01T00:00:00.123Z", false},
		// The Inbox uses digit count for epoch units. Thread pages use magnitude.
		{"0001893456000", "2030-01-01T00:00:00Z", "1970-01-22T21:57:36Z", false},
	} {
		thread := ConversationTime(tc.value, zone)
		inbox, minute := MessageTime(tc.value, zone)
		if thread.Format(time.RFC3339Nano) != tc.thread || inbox.Format(time.RFC3339Nano) != tc.inbox || minute != tc.minute {
			t.Errorf("%q gave thread %s, Inbox %s, minute %t", tc.value, thread, inbox, minute)
		}
	}
	for _, bad := range []string{"", "0", "-15", "2030-02-30 01:00"} {
		inbox, minute := MessageTime(bad, zone)
		if !inbox.IsZero() || minute || !ConversationTime(bad, zone).IsZero() {
			t.Errorf("invented a time for %q", bad)
		}
	}
}

func TestConversationKeysAndText(t *testing.T) {
	const chat = "larkcli:chat:oc_a"
	const topic = chat + ":thread:omt_a"
	if ConversationKey("oc_a", "") != chat || ConversationKey("oc_a", "omt_a") != topic {
		t.Fatal("chat or topic key changed")
	}
	for _, key := range []string{chat, topic, topic + ":handoff:om_a", topic + ":release:abc"} {
		if id, ok := ChatIDFromThread(key); !ok || id != "oc_a" {
			t.Errorf("chat lookup for %q = %q, %t", key, id, ok)
		}
	}
	if id, thread, err := ConversationIDs(topic + ":handoff:om_a"); err != nil || id != "oc_a" || thread != "omt_a" {
		t.Fatalf("handoff = %q, %q, %v", id, thread, err)
	}
	for _, bad := range []string{"oc_a", chat + ":thread:", chat + ":release:abc", topic + "\n"} {
		if _, _, err := ConversationIDs(bad); err == nil {
			t.Errorf("accepted page key %q", bad)
		}
	}
	if !ValidChatID("oc_x_1") || ValidChatID("oc_x-1") || ValidChatID("oc_"+strings.Repeat("x", 198)) {
		t.Fatal("strict target ID rules changed")
	}
	for _, tc := range []struct{ raw, want string }{
		{`"{\"text\":\"hello\"}"`, "hello"},
		{`{"text":"**ok**"}`, "**ok**"},
		{`{"card":42}`, `{"card":42}`},
	} {
		if got := ConversationText(json.RawMessage(tc.raw)); got != tc.want {
			t.Errorf("%s decoded to %q", tc.raw, got)
		}
	}
}

func TestOptionFormats(t *testing.T) {
	if got, err := InboxChats(json.RawMessage(`[" legacy ","oc_a"]`)); err != nil || len(got) != 2 {
		t.Fatalf("chat selection = %v, %v", got, err)
	}
	for _, tc := range []struct{ raw, want string }{
		{`"oc_a"`, "options.inbox_all_chats: must be an array of chat ids"},
		{`[" "]`, "options.inbox_all_chats contains an empty chat id"},
		{`["oc_a"," oc_a"]`, `options.inbox_all_chats contains duplicate chat id "oc_a"`},
	} {
		if _, err := InboxChats(json.RawMessage(tc.raw)); err == nil || err.Error() != tc.want {
			t.Errorf("%s gave %v", tc.raw, err)
		}
	}
	rules := strings.Repeat("é", 4000)
	if got, err := TriageRules(&rules); err != nil || got != rules {
		t.Fatalf("4000-character rules: %v", err)
	}
	rules += "!"
	if _, err := TriageRules(&rules); err == nil {
		t.Fatal("accepted overlong rules")
	}
	const current = `{"owner_promise_groups":["oc_a"],"owner_promise_model":true,"release_card_rules":[{}]}`
	const old = `{"owner_promise_model":false,"extra":1}`
	const want = `{"extra":1,"owner_promise_groups":["oc_a"],"owner_promise_model":false,"release_card_rules":[{}]}`
	if got := PreserveOptions([]byte(old), []byte(current), true, true, false); string(got) != want {
		t.Fatalf("restored options = %s", got)
	}
	const full = `{ "release_card_rules":[], "owner_promise_model":false, "owner_promise_groups":[] }`
	if got := PreserveOptions([]byte(full), []byte(current), false, false, false); string(got) != full {
		t.Fatalf("complete update changed: %s", got)
	}
}
