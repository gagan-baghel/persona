package integration_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/externalbinding/externalbindingadapt"
	"github.com/nwverse/persona/server/internal/assistant/inboxview"
	"github.com/nwverse/persona/server/internal/connector"
)

// #26194: a `larkx` topic-group / threaded reply carries thing.Thread as "<chat_id>:<root_msg_id>" plus the parent
// chat tag. BuildExternalPath must route larkx through LarkRef so the canonical chat/thread hierarchy (and the
// chat-container path that matches chat-level external watches) is produced instead of the generic source/item ref
// that drops the enclosing chat node.
func TestLarkxRefHierarchy(t *testing.T) {
	const chat = "7600000000000000001"
	const topic = "7710000000000000002"

	t.Run("topic group reply with chat tag", func(t *testing.T) {
		thing := connector.InboxThing{
			Thread: chat + ":" + topic,
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat, Name: "Release Team"}},
		}
		ref := inboxview.LarkRef("", 1, thing)
		if ref.Provider != "lark" {
			t.Fatalf("provider = %q, want canonical lark", ref.Provider)
		}
		if ref.Container.Kind != "chat" || ref.Container.ID != chat {
			t.Fatalf("container = %+v, want chat/%s", ref.Container, chat)
		}
		if ref.Item.Kind != "thread" || ref.Item.ID != topic {
			t.Fatalf("item = %+v, want thread/%s", ref.Item, topic)
		}
		path, err := externalbindingadapt.Path(ref)
		if err != nil {
			t.Fatal(err)
		}
		if len(path) < 2 {
			t.Fatalf("path = %+v, want chat+thread expansion", path)
		}
		// The second expansion is the chat-container ref that a chat-level watch stores.
		chatLevel := path[1]
		if chatLevel.Provider != "lark" || chatLevel.Container.Kind != "chat" || chatLevel.Container.ID != chat || chatLevel.Item.ID != "" {
			t.Fatalf("chat-level path ref = %+v, want lark chat/%s with no item", chatLevel, chat)
		}
	})

	t.Run("top-level DM/unthreaded uses the chat as container with no thread", func(t *testing.T) {
		thing := connector.InboxThing{
			Thread: chat,
			Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat}},
		}
		ref := inboxview.LarkRef("", 1, thing)
		if ref.Container.Kind != "chat" || ref.Container.ID != chat {
			t.Fatalf("container = %+v, want chat/%s", ref.Container, chat)
		}
		if ref.Item.ID != "" {
			t.Fatalf("DM must not invent a thread item: %+v", ref.Item)
		}
	})

	t.Run("tag-less legacy item falls back to splitting thread on colon", func(t *testing.T) {
		ref := inboxview.LarkRef("", 1, connector.InboxThing{Thread: chat + ":" + topic})
		if ref.Container.ID != chat || ref.Item.ID != topic {
			t.Fatalf("legacy fallback ref = %+v container / %+v item", ref.Container, ref.Item)
		}
	})

	t.Run("larkcli control suffixes are not treated as a larkx topic", func(t *testing.T) {
		// The existing larkcli:chat: parsing owns these shapes; the larkx colon-suffix extraction must not
		// misread :release: / :handoff: control segments.
		ref := inboxview.LarkRef("", 1, connector.InboxThing{Thread: "larkcli:chat:oc_example:release:abc"})
		if ref.Container.ID != "oc_example" || ref.Item.ID != "" {
			t.Fatalf("larkcli release ref = %+v / %+v", ref.Container, ref.Item)
		}
	})
}

// BuildExternalPath routes a raw larkx source through the Lark branch and returns the chat-matching path.
func TestBuildExternalPathLarkx(t *testing.T) {
	const chat = "7600000000000000001"
	const topic = "7710000000000000002"
	thing := connector.InboxThing{
		Thread: chat + ":" + topic,
		Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat}},
	}
	path := inboxview.BuildExternalPath("larkx", "", "", false, "", "", "", false, "", 1, thing)
	if len(path) == 0 {
		t.Fatal("empty external path for larkx topic item")
	}
	first := path[0]
	if first.Provider != "lark" || first.Container.Kind != "chat" || first.Container.ID != chat ||
		first.Item.Kind != "thread" || first.Item.ID != topic {
		t.Fatalf("BuildExternalPath[0] = %+v, want lark chat/%s thread/%s", first, chat, topic)
	}
	// A chat-level watch ref (provider lark, container chat/<chat>) must be present in the expansion.
	foundChatWatch := false
	for _, ref := range path {
		if ref.Provider == "lark" && ref.Container.Kind == "chat" && ref.Container.ID == chat && ref.Item.ID == "" {
			foundChatWatch = true
		}
	}
	if !foundChatWatch {
		t.Fatalf("path %+v lacks the chat-container ref that matches a chat-level watch", path)
	}
}

// End-to-end entity projection (#26194 third concern): once the larkx arrival builds the canonical lark chat/thread
// path, Project must surface both bindable entities (thread + chat) through the existing provider=="lark" switch in
// entities() — no larkx-specific entity/label branch is needed because the path is canonicalized at the source.
func TestLarkxPathProjectsChatAndThreadEntities(t *testing.T) {
	const chat = "7600000000000000001"
	const topic = "7710000000000000002"
	thing := connector.InboxThing{
		Thread: chat + ":" + topic,
		Tags:   []connector.Tag{{Key: connector.TagChat, Value: chat, Name: "Release Team"}},
	}
	path := inboxview.BuildExternalPath("larkx", "", "", false, "", "", "", false, "", 1, thing)
	item := inboxview.NewItem(path, "Release planning", "Release Team")
	options := projectEntities(t, item)
	if len(options) != 2 {
		t.Fatalf("larkx topic entities = %d options %+v, want thread + chat", len(options), options)
	}
	if options[0].Kind != "thread" || options[0].Ref.Item.ID != topic {
		t.Fatalf("first entity = %+v, want thread/%s", options[0], topic)
	}
	if options[1].Kind != "chat" || options[1].Ref.Container.ID != chat {
		t.Fatalf("second entity = %+v, want chat/%s", options[1], chat)
	}
	if options[0].Label == "" || options[1].Label == "" {
		t.Fatalf("entity labels must be localized: %+v %+v", options[0], options[1])
	}
}
