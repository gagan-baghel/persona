package kb

import "testing"

// The user's own parent takes over an extension's hold, so the extension cannot change it back (user > extension).
func TestTopicOrganizeUserParentTakesOverExtensionHold(t *testing.T) {
	e := organizeFixture(t)
	ext := ExtensionWriter("curator")
	organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
	if _, held := parentHeld(t, e, "compost"); held != ext {
		t.Fatalf("the extension's parent is held by %q", held)
	}
	if _, err := e.ApplyUser(KindTopic, "compost", UserUpdate{Parent: strPtr("beds")}); err != nil {
		t.Fatal(err)
	}
	if p, held := parentHeld(t, e, "compost"); p != "beds" || held != UserWriter {
		t.Fatalf("after the user's parent: %q held by %q", p, held)
	}
	r := organize(t, e, "compost", TopicOrganize{TopicEdits: TopicEdits{Parent: strPtr("garden")}}, ext, true)
	if o := outcomeOf(t, r, TopicOpParent, 0); o.Outcome != TopicOpDropped || o.Reason != TopicOpHeld || o.Detail != UserWriter {
		t.Fatalf("the extension over the user's parent: %s %q %q", o.Outcome, o.Reason, o.Detail)
	}
	if p, _ := parentHeld(t, e, "compost"); p != "beds" {
		t.Fatalf("the user's parent changed to %q", p)
	}
}
