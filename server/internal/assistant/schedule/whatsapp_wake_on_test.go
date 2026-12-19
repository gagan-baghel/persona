package schedule

import (
	"context"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
)

// The WhatsApp connector keys a chat by its JID: its Inbox things carry it as Thread and inbox.thread_page reads it.
const (
	waUserServer  = "s.whatsapp.net"
	waGroupServer = "g.us"
)

var (
	waDM    = jid("15551234567", waUserServer)
	waGroup = jid("120363000000000000", waGroupServer)
)

// jid spells a WhatsApp JID from its parts.
func jid(user, server string) string { return user + "@" + server }

func TestWakeOnWhatsAppNormalizesJIDsAndRejectsOthers(t *testing.T) {
	for in, want := range map[string]string{
		jid("15551234567", waUserServer):             waDM,
		" whatsapp:" + waDM + " ":                    waDM,
		jid("chat:15551234567", waUserServer):        waDM,
		jid("+15551234567", "S.WhatsApp.Net"):        waDM,
		jid("whatsapp:+15551234567", waUserServer):   waDM,
		jid("120363000000000000", waGroupServer):     waGroup,
		jid("chat:120363000000000000", "G.US"):       waGroup,
		"123456789012345@lid":                        "123456789012345@lid",
		jid("15550000000-1600000000", waGroupServer): jid("15550000000-1600000000", waGroupServer),
		"a_b.c@broadcast":                            "a_b.c@broadcast",
	} {
		w, err := NormalizeWakeOn(&TaskWakeOn{Source: " whatsapp ", Chat: in})
		if err != nil {
			t.Errorf("NormalizeWakeOn(whatsapp, %q): %v", in, err)
			continue
		}
		if w.Source != wakeOnWhatsApp || w.Chat != want {
			t.Errorf("NormalizeWakeOn(whatsapp, %q) = %+v, want chat %q", in, w, want)
			continue
		}
		// The chat is read and deduplicated by the JID alone, whatever form the caller passed.
		if w.chatID() != want || w.thread() != want || w.key() != "whatsapp\x00"+want {
			t.Errorf("%q: chatID %q thread %q key %q, want the bare JID %q", in, w.chatID(), w.thread(), w.key(), want)
		}
	}

	for name, bad := range map[string]*TaskWakeOn{
		"empty":                {Source: "whatsapp", Chat: ""},
		"blank":                {Source: "whatsapp", Chat: "   "},
		"bare prefix":          {Source: "whatsapp", Chat: "whatsapp:"},
		"bare chat prefix":     {Source: "whatsapp", Chat: "chat:"},
		"number without JID":   {Source: "whatsapp", Chat: "15551234567"},
		"no user":              {Source: "whatsapp", Chat: jid("", waUserServer)},
		"no server":            {Source: "whatsapp", Chat: "15551234567@"},
		"two ats":              {Source: "whatsapp", Chat: jid("a@b", waGroupServer)},
		"inner space":          {Source: "whatsapp", Chat: jid("1555 1234567", waUserServer)},
		"newline":              {Source: "whatsapp", Chat: jid("15551234567", waUserServer+"\nx@"+waGroupServer)},
		"tab":                  {Source: "whatsapp", Chat: jid("15551234567\t", waUserServer)},
		"device colon":         {Source: "whatsapp", Chat: jid("15551234567:12", waUserServer)},
		"two prefixes":         {Source: "whatsapp", Chat: jid("whatsapp:chat:120363000000000000", waGroupServer)},
		"other prefix":         {Source: "whatsapp", Chat: jid("doc:120363000000000000", waGroupServer)},
		"bad character":        {Source: "whatsapp", Chat: jid("1555#1234567", waUserServer)},
		"non-ascii":            {Source: "whatsapp", Chat: jid("１５５５", waUserServer)},
		"thread":               {Source: "whatsapp", Chat: waGroup, Thread: "t1"},
		"blank from":           {Source: "whatsapp", Chat: waDM, From: []string{" "}},
		"too many from":        {Source: "whatsapp", Chat: waGroup, From: make([]string, wakeOnFromMost+1)},
		"larkx keeps its rule": {Source: "larkx", Chat: "whatsapp:" + waDM},
	} {
		t.Run(name, func(t *testing.T) {
			if w, err := NormalizeWakeOn(bad); err == nil {
				t.Fatalf("NormalizeWakeOn(%+v) = %+v, want an error", bad, w)
			}
		})
	}

	_, err := NormalizeWakeOn(&TaskWakeOn{Source: "mail", Chat: "c1"})
	if err == nil || !strings.Contains(err.Error(), "lark, larkx, larkcli or whatsapp") {
		t.Fatalf("unknown source error = %v, want it to list lark, larkx, larkcli or whatsapp", err)
	}
	if _, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: waGroup, Thread: "t1"}); err == nil || !strings.Contains(err.Error(), "leave thread out") {
		t.Fatalf("whatsapp thread error = %v, want leave thread out", err)
	}
	// Only larkcli still takes a thread.
	if _, err := NormalizeWakeOn(&TaskWakeOn{Source: "larkcli", Chat: "oc_1", Thread: "omt_1"}); err != nil {
		t.Fatalf("larkcli thread: %v", err)
	}
}

func TestWakeOnWhatsAppFromMatchesJIDNumberAndName(t *testing.T) {
	sam := connector.ThreadPerson{ID: waDM, Name: "Sam Lee"}
	samDevice := connector.ThreadPerson{ID: jid("15551234567:12", waUserServer), Name: "Sam Lee"}
	lid := connector.ThreadPerson{ID: "123456789012345@lid", Name: "Kim"}
	noID := connector.ThreadPerson{Name: "Sam Lee"}
	for _, tc := range []struct {
		from string
		p    connector.ThreadPerson
		want bool
	}{
		{waDM, sam, true},
		{jid("15551234567", "S.WHATSAPP.NET"), sam, true},
		{jid("+15551234567", waUserServer), sam, true},
		{"15551234567", sam, true},
		{"+15551234567", sam, true},
		{"sam lee", sam, true},
		{"SAM LEE", noID, true},
		{waDM, samDevice, true},
		{"+15551234567", samDevice, true},
		{"123456789012345@lid", lid, true},
		{"123456789012345", lid, true},
		{"kim", lid, true},
		{"1555123456", sam, false},
		{"155512345678", sam, false},
		{jid("15551234567", waGroupServer), sam, false},
		{"15551234567@lid", lid, false},
		{"Sam", sam, false},
		{"15551234567", noID, false},
		{jid("123456789012345", waUserServer), lid, false},
	} {
		w := &TaskWakeOn{Source: wakeOnWhatsApp, Chat: waGroup, From: []string{tc.from}}
		if got := w.counts(tc.p); got != tc.want {
			t.Errorf("whatsapp from %q counts %+v = %v, want %v", tc.from, tc.p, got, tc.want)
		}
	}
	// Other sources keep whole matching: a number does not match a JID there.
	for _, src := range []string{connector.Lark, "larkx", "larkcli"} {
		w := &TaskWakeOn{Source: src, Chat: "c1", From: []string{"+15551234567"}}
		if w.counts(sam) {
			t.Errorf("%s: a number matched a WhatsApp JID sender", src)
		}
		if !(&TaskWakeOn{Source: src, Chat: "c1", From: []string{waDM}}).counts(sam) {
			t.Errorf("%s: whole id match broke", src)
		}
	}
	// An empty from counts anyone in a direct chat and no one in a group.
	if !(&TaskWakeOn{Source: wakeOnWhatsApp, Chat: waDM, Direct: true}).counts(sam) {
		t.Error("whatsapp DM with empty from should count the other side")
	}
	if (&TaskWakeOn{Source: wakeOnWhatsApp, Chat: waGroup}).counts(sam) {
		t.Error("whatsapp group with empty from should count no one")
	}
}

func TestWakeOnWhatsAppThreadMatching(t *testing.T) {
	for _, tc := range []struct {
		thing string
		want  bool
	}{
		{waGroup, true},
		{jid("120363000000000000", "G.US"), true},
		{waGroup + ":x", true},
		{jid("120363000000000000", "g.usx"), false},
		{jid("1120363000000000000", waGroupServer), false},
		{jid("120363000000000001", waGroupServer), false},
		{"chat:" + waGroup, false},
		{"", false},
	} {
		if got := wakeOnThreadMatches(wakeOnWhatsApp, waGroup, tc.thing); got != tc.want {
			t.Errorf("wakeOnThreadMatches(whatsapp, %q, %q) = %v, want %v", waGroup, tc.thing, got, tc.want)
		}
	}
}

func TestWakeOnWhatsAppFollowupParkKickSweepAndSeen(t *testing.T) {
	host := newWakeOnFakeHost()
	host.loc = mustZone(t, "Asia/Shanghai")
	c := New(host)
	c.sched.Loaded = true
	now := time.Date(2026, 12, 10, 2, 0, 0, 0, time.UTC) // 10:00 Asia/Shanghai

	// 1. A DM may leave from empty; a group needs it. Both are read by their JID.
	host.setPage(wakeOnWhatsApp, waDM, connector.ThreadPage{Chat: connector.ThreadChat{ID: waDM, Name: "Sam Lee", Kind: "dm"}})
	host.setPage(wakeOnWhatsApp, waGroup, connector.ThreadPage{Chat: connector.ThreadChat{ID: waGroup, Name: "Trip planning", Kind: "group"}})

	dmPark, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: "whatsapp:+" + waDM})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PrepareParkWakeOn(t.Context(), dmPark, time.Time{}, now); err != nil {
		t.Fatalf("whatsapp DM without from: %v", err)
	}
	if !dmPark.Direct || dmPark.Name != "Sam Lee" || !dmPark.Since.Equal(now) {
		t.Fatalf("unexpected whatsapp DM wake_on: %+v", dmPark)
	}
	grpNoFrom, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: waGroup})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PrepareParkWakeOn(t.Context(), grpNoFrom, time.Time{}, now); err == nil || !strings.Contains(err.Error(), "from is required") {
		t.Fatalf("whatsapp group without from: %v, want from is required", err)
	}
	if err := c.prepareWakeOn(t.Context(), grpNoFrom, now); err == nil || !strings.Contains(err.Error(), "from is required") {
		t.Fatalf("whatsapp group follow-up without from: %v, want from is required", err)
	}
	unreadable, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: jid("15550000000", waUserServer)})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.prepareWakeOn(t.Context(), unreadable, now); err == nil || !strings.Contains(err.Error(), "can't be read on whatsapp") {
		t.Fatalf("unreadable whatsapp chat: %v", err)
	}

	// A schedule_followup (from by number) and a parked task (chat: prefix, from by name) wait on the same group.
	fuWake, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: waGroup, From: []string{"+15551234567"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.prepareWakeOn(t.Context(), fuWake, now); err != nil {
		t.Fatalf("whatsapp group follow-up: %v", err)
	}
	parkGrp, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: "chat:" + waGroup, From: []string{"sam lee"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := c.PrepareParkWakeOn(t.Context(), parkGrp, time.Time{}, now); err != nil {
		t.Fatalf("whatsapp group park: %v", err)
	}
	if fuWake.key() != parkGrp.key() {
		t.Fatalf("follow-up key %q != park key %q", fuWake.key(), parkGrp.key())
	}
	c.sched.Tasks = []Task{{ID: "fu_wa_1", Prompt: "follow up on the trip", Repeat: RepeatOnce, At: now.Add(2 * time.Hour), Enabled: true, WakeOn: fuWake}}

	var mu sync.Mutex
	parks := []*struct {
		todo string
		w    *TaskWakeOn
	}{{todo: "todo_wa_dm", w: dmPark}, {todo: "todo_wa_grp", w: parkGrp}}
	details := map[string]string{}
	wakes := map[string]int{}
	dmWoke := make(chan string, 1)
	c.SetParkWake(
		func(_ context.Context, emit func(string, time.Time, *TaskWakeOn)) {
			mu.Lock()
			defer mu.Unlock()
			for _, p := range parks {
				if p.w.Woke == nil {
					emit(p.todo, now, p.w)
				}
			}
		},
		func(_ context.Context, todo string, _ time.Time, read *TaskWakeOn, woke *TaskWakeReplies, _ time.Time) {
			mu.Lock()
			defer mu.Unlock()
			for _, p := range parks {
				if p.todo == todo && p.w.SameWait(read) {
					p.w.RecordWoke(woke)
					details[todo] = ParkWakeDetail(p.w)
					wakes[todo]++
					if todo == "todo_wa_dm" {
						select {
						case dmWoke <- details[todo]:
						default:
						}
					}
				}
			}
		},
	)

	// 2. One sweep reads each chat once: the follow-up and the parked task on the group share a read.
	before := host.readCount()
	c.CheckWakeOns(t.Context(), now.Add(time.Second))
	reads := host.readParams()[before:]
	if len(reads) != 2 {
		t.Fatalf("reads = %+v, want one for the DM and one for the group", reads)
	}
	var threads []string
	for _, r := range reads {
		if r.Source != wakeOnWhatsApp {
			t.Fatalf("read on %q, want whatsapp: %+v", r.Source, r)
		}
		threads = append(threads, r.Thread)
	}
	slices.Sort(threads)
	if !slices.Equal(threads, []string{waGroup, waDM}) {
		t.Fatalf("read threads = %v, want the two JIDs", threads)
	}

	// 3. An Inbox round with a new message in a watched JID kicks at once; the same round again does not, nor does
	// another chat or another source.
	kicks := c.WakeOnState().Kicks()
	drain := func() {
		for {
			select {
			case <-kicks:
			default:
				return
			}
		}
	}
	kicked := func() bool {
		select {
		case <-kicks:
			return true
		default:
			return false
		}
	}
	drain()
	round := assistantwire.InboxSource{ID: wakeOnWhatsApp, Things: []connector.InboxThing{{Thread: waGroup, Last: "wa_m1"}}}
	c.NoteWakeOnThings(round)
	if !kicked() {
		t.Fatal("a new message in a watched WhatsApp group did not kick")
	}
	c.NoteWakeOnThings(round)
	if kicked() {
		t.Fatal("the same WhatsApp round kicked again")
	}
	c.NoteWakeOnThings(assistantwire.InboxSource{ID: wakeOnWhatsApp, Things: []connector.InboxThing{{Thread: jid("120363000000000001", waGroupServer), Last: "x"}}})
	c.NoteWakeOnThings(assistantwire.InboxSource{ID: "larkx", Things: []connector.InboxThing{{Thread: waGroup, Last: "wa_m2"}}})
	if kicked() {
		t.Fatal("another chat or source kicked a WhatsApp wait")
	}

	// 4. The running loop wakes the parked DM task promptly on an Inbox kick.
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		c.WakeOnLoop(ctx)
	}()
	host.setPage(wakeOnWhatsApp, waDM, connector.ThreadPage{
		Chat: connector.ThreadChat{ID: waDM, Name: "Sam Lee", Kind: "dm"},
		Messages: []connector.ThreadMessage{
			{ID: "wa_dm_0", At: now.Add(-time.Minute), Mine: true, Text: "are you in?", Sender: connector.ThreadPerson{ID: jid("15550009999", waUserServer)}},
			chatMsg("wa_dm_1", waDM, "Sam Lee", "count me in", now.Add(5*time.Second)),
		},
	})
	c.NoteWakeOnThings(assistantwire.InboxSource{ID: wakeOnWhatsApp, Things: []connector.InboxThing{{Thread: waDM, Last: "wa_dm_1"}}})
	select {
	case d := <-dmWoke:
		if !strings.Contains(d, "10:00 Sam Lee: count me in") || !strings.Contains(d, "(whatsapp)") || strings.Contains(d, "are you in") {
			t.Fatalf("whatsapp DM wake detail = %q", d)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WakeOnLoop did not wake the WhatsApp DM promptly on an Inbox kick")
	}
	cancel()
	select {
	case <-done:
	case <-time.After(3 * time.Second):
		t.Fatal("WakeOnLoop did not stop")
	}

	// 5. With no Inbox kick (a muted group), the 45s sweep wakes both the follow-up and the parked task; others'
	// chatter and the user's own messages do not count.
	host.setPage(wakeOnWhatsApp, waGroup, connector.ThreadPage{
		Chat: connector.ThreadChat{ID: waGroup, Name: "Trip planning", Kind: "group"},
		Messages: []connector.ThreadMessage{
			chatMsg("wa_g_0", jid("15557654321", waUserServer), "Lee", "chatter", now.Add(10*time.Second)),
			chatMsg("wa_g_1", jid("15551234567:3", waUserServer), "Sam Lee", "booked the train", now.Add(20*time.Second)),
			{ID: "wa_g_2", At: now.Add(25 * time.Second), Mine: true, Text: "thanks"},
		},
	})
	before = host.readCount()
	c.CheckWakeOns(t.Context(), now.Add(wakeOnSweep))
	if got := host.readCount() - before; got != 1 {
		t.Fatalf("sweep read %d chats, want only the group (the DM park already woke)", got)
	}
	fu := c.sched.Tasks[0]
	if fu.WakeOn.Woke == nil || !strings.Contains(fu.WakeOn.Woke.Text, "Sam Lee: booked the train") ||
		strings.Contains(fu.WakeOn.Woke.Text, "chatter") || !slices.Equal(fu.WakeOn.Woke.IDs, []string{"wa_g_1"}) {
		t.Fatalf("whatsapp group follow-up after the sweep: %+v", fu.WakeOn)
	}
	if !fu.At.Equal(now.Add(wakeOnSweep).UTC()) {
		t.Fatalf("woken follow-up runs at %v, want now", fu.At)
	}
	mu.Lock()
	grp := details["todo_wa_grp"]
	mu.Unlock()
	if !strings.Contains(grp, "Sam Lee: booked the train") || strings.Contains(grp, "chatter") || strings.Contains(grp, "thanks") {
		t.Fatalf("whatsapp group park detail = %q", grp)
	}

	// 6. Another sweep wakes nothing twice.
	c.CheckWakeOns(t.Context(), now.Add(2*wakeOnSweep))
	mu.Lock()
	dmWakes, grpWakes := wakes["todo_wa_dm"], wakes["todo_wa_grp"]
	mu.Unlock()
	if dmWakes != 1 || grpWakes != 1 {
		t.Fatalf("park wakes: DM %d, group %d, want one each", dmWakes, grpWakes)
	}

	// 7. Waiting again on the same chat, in another spelling, carries Seen: the replies that woke it never count again.
	again, err := NormalizeWakeOn(&TaskWakeOn{Source: "whatsapp", Chat: "whatsapp:" + strings.ToUpper(waGroup), From: []string{"Sam Lee"}})
	if err != nil {
		t.Fatal(err)
	}
	again.Since = now
	again = again.After(fu.WakeOn)
	if !slices.Contains(again.Seen, "wa_g_1") {
		t.Fatalf("After did not carry Seen: %v", again.Seen)
	}
	host.mu.Lock()
	page := host.pages[wakeOnWhatsApp+"\x00"+waGroup]
	host.mu.Unlock()
	if r := again.Replies(page); len(r) != 0 {
		t.Fatalf("a seen WhatsApp reply counted again: %+v", r)
	}
	if other := (&TaskWakeOn{Source: wakeOnWhatsApp, Chat: jid("120363000000000001", waGroupServer)}).After(fu.WakeOn); len(other.Seen) != 0 {
		t.Fatalf("After carried Seen to another chat: %v", other.Seen)
	}
	if other := (&TaskWakeOn{Source: "larkx", Chat: waGroup}).After(fu.WakeOn); len(other.Seen) != 0 {
		t.Fatalf("After carried Seen to another source: %v", other.Seen)
	}
}
