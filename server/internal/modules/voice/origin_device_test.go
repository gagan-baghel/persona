package voice

import (
	"context"
	"testing"
)

func TestConversationOriginDevicePolicy(t *testing.T) {
	cases := []struct {
		name string
		c    *conversation
		want string
	}{
		{
			name: "paired full device normal call",
			c:    &conversation{role: roleFull, device: "dev_phone_a"},
			want: "dev_phone_a",
		},
		{
			name: "direct socket paired device",
			c:    &conversation{role: "", device: "dev_phone_b"},
			want: "dev_phone_b",
		},
		{
			name: "push-to-talk meeting call keeps owner device",
			c:    &conversation{role: roleFull, device: "dev_phone_a", meeting: &meetingCall{recording: "r1", continuous: false}},
			want: "dev_phone_a",
		},
		{
			name: "continuous meeting call never attributes owner device",
			c:    &conversation{role: roleFull, device: "dev_phone_a", meeting: &meetingCall{recording: "r1", continuous: true}},
			want: "",
		},
		{
			name: "extension caller never attributes device",
			c:    &conversation{role: roleExtension, device: "extension:notes"},
			want: "",
		},
		{
			name: "extension caller even with dev-like device header",
			c:    &conversation{role: roleExtension, device: "dev_phone_a"},
			want: "",
		},
		{
			name: "pairing code never attributes device",
			c:    &conversation{role: roleFull, device: "pair_deadbeef"},
			want: "",
		},
		{
			name: "extension-prefixed device id rejected",
			c:    &conversation{role: roleFull, device: "extension:bot"},
			want: "",
		},
		{
			name: "master token empty device",
			c:    &conversation{role: roleFull, device: ""},
			want: "",
		},
		{
			name: "dictation never attributes device",
			c:    &conversation{role: roleFull, device: "dev_phone_a", dictation: true},
			want: "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.c.originDevice(); got != tc.want {
				t.Fatalf("originDevice() = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestVoiceDelegationSendsOriginDeviceHeader(t *testing.T) {
	t.Run("protocol 2 bound send carries paired device header", func(t *testing.T) {
		hub := newFakeHub(t)
		srv := hub.server(t)
		pl := testPlugin(t, liveProvider(delegatingUpstream(t)), srv)
		c := &conversation{
			pl:     pl,
			ctx:    context.Background(),
			role:   roleFull,
			device: "dev_phone_p2",
			target: &boundTarget{MachineID: "m", SessionID: "main1", Kind: "assistant"},
		}
		tr := newTracker(c, pl.link.listen())
		r := c.newBoundRun("发消息给 Claude Duet", "del-1", 1)
		r.message = "发消息给 Claude Duet"
		if err := tr.sendLogged(context.Background(), r, sendOpts{}); err != nil {
			t.Fatalf("sendLogged: %v", err)
		}
		got := hub.messages()
		if len(got) != 1 || got[0].OriginDevice != "dev_phone_p2" {
			t.Fatalf("sentMsgs = %+v, want OriginDevice=dev_phone_p2", got)
		}
	})

	t.Run("protocol 2 continuous meeting send omits origin device header", func(t *testing.T) {
		hub := newFakeHub(t)
		srv := hub.server(t)
		pl := testPlugin(t, liveProvider(delegatingUpstream(t)), srv)
		c := &conversation{
			pl:      pl,
			ctx:     context.Background(),
			role:    roleFull,
			device:  "dev_phone_meeting",
			meeting: &meetingCall{recording: "rec-1", continuous: true},
			target:  &boundTarget{MachineID: "m", SessionID: "main1", Kind: "assistant"},
		}
		tr := newTracker(c, pl.link.listen())
		r := c.newBoundRun("会议室里的提问", "del-2", 1)
		r.message = "会议室里的提问"
		if err := tr.sendLogged(context.Background(), r, sendOpts{}); err != nil {
			t.Fatalf("sendLogged: %v", err)
		}
		got := hub.messages()
		if len(got) != 1 || got[0].OriginDevice != "" {
			t.Fatalf("sentMsgs = %+v, want empty OriginDevice for continuous meeting", got)
		}
	})

	t.Run("protocol 1 send to existing main carries paired device header", func(t *testing.T) {
		hub := newFakeHub(t)
		srv := hub.server(t)
		pl := testPlugin(t, liveProvider(delegatingUpstream(t)), srv)
		c := &conversation{
			pl:     pl,
			ctx:    context.Background(),
			role:   roleFull,
			device: "dev_phone_p1",
		}
		tr := newTracker(c, pl.link.listen())
		r := &voiceRun{}
		r.ID = "run-p1"
		if err := tr.send(context.Background(), r, "帮我给 Grok Bot 发消息"); err != nil {
			t.Fatalf("tracker.send: %v", err)
		}
		got := hub.messages()
		if len(got) != 1 || got[0].OriginDevice != "dev_phone_p1" {
			t.Fatalf("sentMsgs = %+v, want OriginDevice=dev_phone_p1", got)
		}
	})

	t.Run("protocol 1 startMain carries paired device header", func(t *testing.T) {
		hub := newFakeHub(t)
		hub.main = ""
		srv := hub.server(t)
		pl := testPlugin(t, liveProvider(delegatingUpstream(t)), srv)
		c := &conversation{
			pl:     pl,
			ctx:    context.Background(),
			role:   roleFull,
			device: "dev_phone_startmain",
		}
		tr := newTracker(c, pl.link.listen())
		r := &voiceRun{}
		r.ID = "run-startmain"
		if err := tr.send(context.Background(), r, "新开主对话并给 Gemini 发消息"); err != nil {
			t.Fatalf("tracker.send(startMain): %v", err)
		}
		got := hub.messages()
		if len(got) != 1 || got[0].OriginDevice != "dev_phone_startmain" {
			t.Fatalf("sentMsgs = %+v, want OriginDevice=dev_phone_startmain", got)
		}
	})
}
