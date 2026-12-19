package channelroute

import (
	"encoding/json"
	"fmt"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
)

func TestSharedChannelRepliesKeepOriginalAnchors(t *testing.T) {
	requests := []assistantwire.ChannelAnchor{
		{Contribution: "chat", ChatID: "group-b", ReplyTo: "second", Sequence: 2},
		{Contribution: "chat", ChatID: "group-a", ReplyTo: "first", Sequence: 1},
		{Contribution: "chat", ChatID: "direct", ReplyTo: "third", Sequence: 3},
		{Contribution: "other", ChatID: "group-c", ReplyTo: "first", Sequence: 4},
	}
	var anchors Anchors
	for _, request := range requests {
		anchors = anchors.With("machine", "shared", request)
	}
	for _, request := range requests {
		t.Run(string(request.ChatID), func(t *testing.T) {
			t.Parallel()
			id := AnchorID(request.Contribution, request.ReplyTo)
			args := fmt.Appendf(nil, `{"anchor":%q,"text":%q,"ref":"final"}`, id, request.ChatID)
			var calls int
			send := func(anchor assistantwire.ChannelAnchor, resolved string, reply channel.SendParams) error {
				calls++
				if anchor != request || resolved != id || reply.ReplyTo != request.ReplyTo || reply.Text != string(request.ChatID) || reply.Ref != replyRef(request, "final") {
					t.Errorf("misrouted reply for %+v: %+v", request, reply)
				}
				return nil
			}
			for range 2 {
				if _, err := anchors.SendReply("machine", "shared", args, send); err != nil {
					t.Fatal(err)
				}
			}
			if calls != 2 {
				t.Fatalf("got %d sends", calls)
			}
		})
	}
}

func TestChannelReplyRejectsAmbiguousOrUnavailableAnchors(t *testing.T) {
	first := assistantwire.ChannelAnchor{Contribution: "chat", ChatID: "group-a", ReplyTo: "first", TopicID: "same", Sequence: 1}
	second := assistantwire.ChannelAnchor{Contribution: "chat", ChatID: "group-b", ReplyTo: "second", TopicID: "same", Sequence: 2}
	anchors := Anchors(nil).With("machine", "shared", first).With("machine", "shared", second)
	anchors = anchors.With("other", "shared", second).With("machine", "other", second)
	reject := func(saved Anchors, machine, session, args string) {
		t.Helper()
		_, err := saved.SendReply(machine, session, []byte(args), func(assistantwire.ChannelAnchor, string, channel.SendParams) error {
			t.Fatal("unavailable or ambiguous anchor reached the channel")
			return nil
		})
		if err == nil {
			t.Fatalf("accepted %s", args)
		}
	}
	args := fmt.Sprintf(`{"text":"Done","anchor":%q}`, AnchorID("chat", first.ReplyTo))
	reject(anchors, "machine", "shared", `{"text":"Done"}`)
	reject(anchors, "machine", "shared", `{"text":"Done","anchor":"unknown"}`)
	reject(anchors, "other", "shared", args)
	reject(anchors, "machine", "other", args)
	reject(anchors.Without("chat"), "machine", "shared", args)
	if got, ok := anchors.Resolve("machine", "shared", AnchorID("chat", first.ReplyTo)); !ok || got != first {
		t.Fatal("unbinding mutated an in-flight snapshot")
	}
}

func TestChannelAnchorLegacyStateAndEviction(t *testing.T) {
	var anchors Anchors
	if err := json.Unmarshal([]byte(`{"machine/shared":{"contribution":"chat","reply_to":"first","sequence":1}}`), &anchors); err != nil {
		t.Fatal(err)
	}
	first, ok := anchors.Resolve("machine", "shared", "")
	if !ok || first.ReplyTo != "first" {
		t.Fatal("legacy single anchor no longer works")
	}
	for sequence := int64(2); sequence <= anchorsPerConversation+1; sequence++ {
		anchors = anchors.With("machine", "shared", assistantwire.ChannelAnchor{
			Contribution: "chat", ChatID: "group", ReplyTo: fmt.Sprint(sequence), TopicID: "topic", Sequence: sequence,
		})
	}
	anchors = anchors.With("machine", "shared", first)
	for _, id := range []string{"", AnchorID("chat", "first")} {
		if _, ok := anchors.Resolve("machine", "shared", id); ok {
			t.Fatalf("evicted or ambiguous anchor %q fell back to latest", id)
		}
	}
	if got, ok := anchors.Resolve("machine", "shared", AnchorID("chat", "2")); !ok || got.Sequence != 2 {
		t.Fatalf("oldest retained anchor lost: %+v", got)
	}
}

func TestChannelReplyPhysicalTopicsAfterUnbind(t *testing.T) {
	root := assistantwire.ChannelAnchor{Contribution: "one", ChatID: "group", ReplyTo: "root", Sequence: 1}
	child := assistantwire.ChannelAnchor{Contribution: "one", ChatID: "group", TopicID: "root", ReplyTo: "child", Sequence: 3}
	other := assistantwire.ChannelAnchor{Contribution: "two", ChatID: "group", TopicID: "root", ReplyTo: "other", Sequence: 2}
	for _, sequence := range []int64{2, 4} {
		other.Sequence = sequence
		saved := Anchors(nil).With("m", "s", root).With("m", "s", child).With("m", "s", other)
		clean := saved.Without("two")
		if latest, ok := clean.Resolve("m", "s", ""); !ok || latest != child {
			t.Fatalf("sole topic after unbind: %+v", clean)
		}
		if _, ok := saved.Resolve("m", "s", ""); ok {
			t.Fatal("unbinding changed the original shared snapshot")
		}
		if _, ok := clean.Resolve("m", "s", AnchorID("two", "other")); ok {
			t.Fatal("unbound request survived")
		}
		different := child
		different.TopicID, different.ReplyTo, different.Sequence = "another", "new", 5
		if _, ok := saved.With("m", "s", different).Without("two").Resolve("m", "s", ""); ok {
			t.Fatal("two remaining topics accepted an implicit reply")
		}
	}
}

func TestChannelReplyLegacyRoutingKeyIsNotATopic(t *testing.T) {
	var saved Anchors
	if err := json.Unmarshal([]byte(`{"m/s":{"contribution":"chat","chat_id":"group","reply_to":"second","thread":"cmd:shared","sequence":2,
		"previous":[{"contribution":"chat","chat_id":"group","reply_to":"first","thread":"cmd:shared","sequence":1}]}}`), &saved); err != nil {
		t.Fatal(err)
	}
	if _, ok := saved.Resolve("m", "s", ""); ok {
		t.Fatal("legacy command key allowed an ambiguous reply")
	}
}
