package relayfold

import (
	"testing"
	"time"
)

func identityForTest() Identity {
	return NewIdentity("", "conv2", "conversation_send", "",
		time.Date(2026, 11, 21, 2, 3, 4, 5, time.UTC), "first", false, "")
}

// The hash is the durable once_id contract: its value must stay byte-stable.
func TestMessageIDGolden(t *testing.T) {
	got := MessageID("conv1", identityForTest())
	if want := "relay-92b24eb1db213541351a033d"; got != want {
		t.Fatalf("MessageID = %q, want golden %q", got, want)
	}
}

func TestMessageIDDistinguishesEveryIdentityPart(t *testing.T) {
	base := identityForTest()
	if MessageID("conv1", base) == MessageID("conv2", base) {
		t.Fatal("the destination conversation must be part of the identity")
	}
	otherFrom := base
	otherFrom = NewIdentity(base.onceID, "conv9", base.tool, base.state, base.at, base.text, base.continuation, base.digest)
	if MessageID("conv1", base) == MessageID("conv1", otherFrom) {
		t.Fatal("the sender must be part of the identity")
	}
	otherTool := NewIdentity(base.onceID, base.from, "notice", base.state, base.at, base.text, base.continuation, base.digest)
	if MessageID("conv1", base) == MessageID("conv1", otherTool) {
		t.Fatal("the tool must be part of the identity")
	}
	otherText := NewIdentity(base.onceID, base.from, base.tool, base.state, base.at, "second", base.continuation, base.digest)
	if MessageID("conv1", base) == MessageID("conv1", otherText) {
		t.Fatal("the text must be part of the identity")
	}
	otherAt := NewIdentity(base.onceID, base.from, base.tool, base.state, base.at.Add(time.Second), base.text, base.continuation, base.digest)
	if MessageID("conv1", base) == MessageID("conv1", otherAt) {
		t.Fatal("the timestamp must be part of the identity")
	}
	otherState := NewIdentity(base.onceID, base.from, base.tool, "needs", base.at, base.text, base.continuation, base.digest)
	if MessageID("conv1", base) == MessageID("conv1", otherState) {
		t.Fatal("the state must be part of the identity")
	}
}

func TestPinnedOnceIDWins(t *testing.T) {
	m := NewIdentity("relay-pinned", "conv2", "conversation_send", "",
		time.Date(2026, 11, 21, 2, 3, 4, 5, time.UTC), "first", false, "")
	if got := MessageID("conv1", m); got != "relay-pinned" {
		t.Fatalf("pinned OnceID must win, got %q", got)
	}
}

func TestContinuationIdentityUsesDigestNotMutableText(t *testing.T) {
	at := time.Date(2026, 11, 21, 2, 3, 4, 5, time.UTC)
	first := NewIdentity("", "appr-1", "ask_answer", "", at, "Retry the same tool now", true, "digest-1")
	rewritten := NewIdentity("", "appr-1", "ask_answer", "", at, "consumed: the retry notice", true, "digest-1")
	if MessageID("s1", first) != MessageID("s1", rewritten) {
		t.Fatal("a continuation text rewrite must not change the delivery identity")
	}
	otherDigest := NewIdentity("", "appr-1", "ask_answer", "", at, "Retry the same tool now", true, "digest-2")
	if MessageID("s1", first) == MessageID("s1", otherDigest) {
		t.Fatal("different continuation digests must identify different deliveries")
	}
}

func TestLegacyMessageIDUsesOriginalText(t *testing.T) {
	m := identityForTest()
	if got := LegacyMessageID("conv1", m); got != "relay-92b24eb1db213541351a033d" {
		t.Fatalf("LegacyMessageID = %q, want the original text hash", got)
	}
	cont := NewIdentity("", "appr-1", "ask_answer", "", m.at, "Retry the same tool now", true, "")
	if got, want := LegacyMessageID("s1", cont), MessageIDText("s1", cont.from, cont.tool, cont.state, cont.at, cont.text); got != want {
		t.Fatalf("legacy id %q must be the plain-text hash %q", got, want)
	}
}

func TestSameLegacyContinuation(t *testing.T) {
	at := time.Date(2026, 11, 21, 2, 3, 4, 5, time.UTC)
	mk := func(from, tool, state string, at time.Time) Identity {
		return NewIdentity("", from, tool, state, at, "Retry", true, "")
	}
	a := mk("appr-1", "ask_answer", "", at)
	if !SameLegacyContinuation(a, mk("appr-1", "ask_answer", "", at)) {
		t.Fatal("identical empty-digest continuations must match")
	}
	if SameLegacyContinuation(a, mk("appr-2", "ask_answer", "", at)) {
		t.Fatal("different senders must not match")
	}
	if SameLegacyContinuation(a, mk("appr-1", "notice", "", at)) {
		t.Fatal("different tools must not match")
	}
	if SameLegacyContinuation(a, mk("appr-1", "ask_answer", "needs", at)) {
		t.Fatal("different states must not match")
	}
	if SameLegacyContinuation(a, mk("appr-1", "ask_answer", "", at.Add(time.Minute))) {
		t.Fatal("different timestamps must not match")
	}
	digested := NewIdentity("", "appr-1", "ask_answer", "", at, "Retry", true, "digest-1")
	if SameLegacyContinuation(a, digested) {
		t.Fatal("an upgraded continuation with a digest is not a legacy occurrence")
	}
	plain := NewIdentity("", "appr-1", "ask_answer", "", at, "Retry", false, "")
	if SameLegacyContinuation(a, plain) {
		t.Fatal("a non-continuation message must not match")
	}
}
