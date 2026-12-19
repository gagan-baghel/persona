package integration_test

import (
	"encoding/json"
	"strconv"
	"testing"
	"time"
)

// newTok is a token for one test message, so the model's calls say which messages they showed.
func newTok() string { return "#k" + strconv.FormatInt(token.Add(1), 10) }

// sayLark adds a message to Lark chat c as the plugin writes it in an ungrouped chat's context (no notes):
// "[MM-DD hh:mm] sender：text token". quotesOwner says the plugin found that it quotes one of the owner's own messages,
// so its item's lark block names it (reply_to_me_position, set as the block's JSON says it).
func sayLark(t *testing.T, c *convo, at time.Time, sender, text string, quotesOwner bool) string {
	t.Helper()
	tok := newTok()
	sayAsIs(c, at, sender, text+" "+tok, "["+at.Format("01-02 15:04")+"] "+sender+"："+text+" "+tok, false) // i18n-ignore: the plugin's own words
	if quotesOwner {
		quoted(t, c, strconv.Itoa(c.last))
	}
	return tok
}

// quoted sets the reply_to_me_position of Lark chat c's item to pos ("" none), as the block's JSON says it.
func quoted(t *testing.T, c *convo, pos string) {
	t.Helper()
	if err := json.Unmarshal([]byte(`{"reply_to_me_position":"`+pos+`"}`), c.lark); err != nil {
		t.Fatal(err)
	}
}

// Through the Inbox and its Postgres store, a Lark group's message the plugin names as quoting one of the owner's own
// messages is sorted at once inside the cooldown, though the group's chatter keeps its grade by rule, whatever the
// sender's name holds (a ": " included). Once sorted, the chatter after it keeps its grade by rule again; a newer reply
// is sorted at once again; an older one named again (a newer reply was recalled) is not. Names that read like a note
// are chatter. An @ of the owner and a direct message are sorted
// at once as before, and the item's history shows each sender's own name.
func TestALarkGroupsReplyToTheOwnersMessageIsSortedAtOnce(t *testing.T) {
	t.Run("named by the plugin", func(t *testing.T) {
		e := newEnv(t, nil)
		replied := e.larkChat("reply_named", "group", true)
		chatter := e.larkChat("reply_chatter", "group", true)
		for _, c := range []*convo{replied, chatter} {
			sayLark(t, c, e.clock.Now(), "李四", "大家好", false)
		}
		e.round()
		if n, _ := e.model.counts(); n != 2 {
			t.Fatalf("first sort: %d call(s), want 2", n)
		}

		e.clock.Advance(time.Minute) // inside the cooldown
		replyTok := sayLark(t, replied, e.clock.Now(), "Team: Alice", "好的，我下午看", true)
		chatterTok := sayLark(t, chatter, e.clock.Now(), "Team: Alice", "好的，我下午看", false)
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if after != before+1 {
			t.Errorf("a reply to the owner's message and chatter, inside the cooldown: %d call(s), want 1", after-before)
		}
		if _, ok := e.model.seenAt(replyTok); !ok {
			t.Errorf("the reply to the owner's message was not shown to the model: kept by rule")
		}
		if _, ok := e.model.seenAt(chatterTok); ok {
			t.Errorf("chatter was shown to the model: want its grade kept by rule")
		}
		for _, c := range []*convo{replied, chatter} {
			if row := e.item(c); row.TriagedAt != row.Last || row.Tier != "fyi" {
				t.Errorf("%s: tier %q triaged_at %q last %q (want sorted at its newest message)", c.thread, row.Tier, row.TriagedAt, row.Last)
			}
		}
		var senders []string
		for _, entry := range e.item(replied).Chain {
			for _, m := range entry.Messages {
				senders = append(senders, m.Sender)
			}
		}
		if len(senders) == 0 || senders[len(senders)-1] != "Team: Alice" {
			t.Errorf("history senders %q: want the newest one shown as Team: Alice", senders)
		}

		e.clock.Advance(time.Minute) // the item keeps the reply's position while it is open
		laterTok := sayLark(t, replied, e.clock.Now(), "Bob", "午饭吃什么", false)
		before, _ = e.model.counts()
		e.round()
		if after, _ := e.model.counts(); after != before {
			t.Errorf("chatter after the sorted reply, inside the cooldown: %d call(s), want 0", after-before)
		}
		if _, ok := e.model.seenAt(laterTok); ok {
			t.Errorf("chatter after the sorted reply was shown to the model: want its grade kept by rule")
		}

		e.clock.Advance(time.Minute)
		againTok := sayLark(t, replied, e.clock.Now(), "Carol", "那另一个呢", true)
		before, _ = e.model.counts()
		e.round()
		if after, _ := e.model.counts(); after != before+1 {
			t.Errorf("a newer reply to the owner's message, inside the cooldown: %d call(s), want 1", after-before)
		}
		if _, ok := e.model.seenAt(againTok); !ok {
			t.Errorf("the newer reply to the owner's message was not shown to the model: kept by rule")
		}
	})

	t.Run("a newer reply recalled", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("reply_recalled", "group", true)
		sayLark(t, g, e.clock.Now(), "李四", "大家好", false)
		e.round()
		var first string // the older reply's position
		for i, sender := range []string{"甲", "乙"} {
			e.clock.Advance(time.Minute) // inside the cooldown
			tok := sayLark(t, g, e.clock.Now(), sender, "收到", true)
			if i == 0 {
				first = strconv.Itoa(g.last)
			}
			before, _ := e.model.counts()
			e.round()
			if after, _ := e.model.counts(); after != before+1 {
				t.Fatalf("reply %d to the owner's message, inside the cooldown: %d call(s), want 1", i, after-before)
			}
			if _, ok := e.model.seenAt(tok); !ok {
				t.Fatalf("reply %d to the owner's message was not shown to the model", i)
			}
		}

		// The newer reply is recalled: the plugin names the older one again, then (restarted with nothing) none.
		for _, older := range []string{first, first, ""} {
			e.clock.Advance(time.Minute)
			tok := sayLark(t, g, e.clock.Now(), "丙", "午饭吃什么", false)
			quoted(t, g, older)
			before, _ := e.model.counts()
			e.round()
			if after, _ := e.model.counts(); after != before {
				t.Errorf("chatter with the reply's position back at %q, inside the cooldown: %d call(s), want 0", older, after-before)
			}
			if _, ok := e.model.seenAt(tok); ok {
				t.Errorf("chatter with the reply's position back at %q was shown to the model", older)
			}
		}

		e.clock.Advance(time.Minute)
		tok := sayLark(t, g, e.clock.Now(), "丁", "那这个呢", true)
		before, _ := e.model.counts()
		e.round()
		if after, _ := e.model.counts(); after != before+1 {
			t.Errorf("a newer reply to the owner's message, inside the cooldown: %d call(s), want 1", after-before)
		}
		if _, ok := e.model.seenAt(tok); !ok {
			t.Errorf("the newer reply to the owner's message was not shown to the model")
		}
	})

	t.Run("names that read like a note", func(t *testing.T) {
		e := newEnv(t, nil)
		g := e.larkChat("reply_names", "group", true)
		sayLark(t, g, e.clock.Now(), "李四", "大家好", false)
		e.round()
		for _, name := range []string{"小王（回复了我）备忘号", "乙（回复了我）"} { // i18n-ignore: senders' names
			e.clock.Advance(time.Minute)
			tok := sayLark(t, g, e.clock.Now(), name, "午饭吃什么", false)
			before, _ := e.model.counts()
			e.round()
			if after, _ := e.model.counts(); after != before {
				t.Errorf("%s's chatter, inside the cooldown: %d call(s), want 0", name, after-before)
			}
			if _, ok := e.model.seenAt(tok); ok {
				t.Errorf("%s's chatter was shown to the model: want its grade kept by rule", name)
			}
		}
	})

	t.Run("the owner's other paths as before", func(t *testing.T) {
		e := newEnv(t, nil)
		chatter := e.larkChat("other_chatter", "group", true)
		atMe := e.larkChat("other_atme", "group", true)
		dm := e.larkChat("other_dm", "dm", false)
		for _, c := range []*convo{chatter, atMe, dm} {
			sayLark(t, c, e.clock.Now(), "李四", "初始消息", false)
		}
		e.round()
		if n, _ := e.model.counts(); n != 3 {
			t.Fatalf("first sort: %d call(s), want 3", n)
		}
		e.clock.Advance(time.Minute)
		chatterTok := sayLark(t, chatter, e.clock.Now(), "张三", "普通闲聊", false)
		atMeTok, _ := atMe.say(e.clock.Now(), "张三", "看下这个", msgOpt{atMe: true})
		dmTok, _ := dm.say(e.clock.Now(), "张三", "私聊跟进", msgOpt{})
		before, _ := e.model.counts()
		e.round()
		after, _ := e.model.counts()
		if _, ok := e.model.seenAt(chatterTok); ok {
			t.Errorf("group chatter was shown to the model: want its grade kept by rule")
		}
		for name, tok := range map[string]string{"an @ of the owner": atMeTok, "a direct message": dmTok} {
			if _, ok := e.model.seenAt(tok); !ok {
				t.Errorf("%s was not shown to the model", name)
			}
		}
		if after != before+2 {
			t.Errorf("inside the cooldown: %d call(s), want 2 (the @ and the direct message)", after-before)
		}
	})
}
