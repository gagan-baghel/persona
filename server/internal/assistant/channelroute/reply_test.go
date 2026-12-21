package channelroute

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/proto"
)

func TestChannelAnchorKeepsNewerAdmissionAcrossRoutes(t *testing.T) {
	first := assistantwire.ChannelAnchor{Contribution: "example", ReplyTo: "first", TopicID: "topic-1", Sequence: 1}
	latest := assistantwire.ChannelAnchor{Contribution: "another", ReplyTo: "latest", TopicID: "topic-2", Sequence: 2}
	var anchors Anchors
	anchors = anchors.With("machine", "session", latest)
	anchors = anchors.With("machine", "session", first)
	if got, ok := anchors.Lookup("machine", "session"); !ok || got != latest {
		t.Fatalf("late delivery replaced the newest anchor: %+v", got)
	}
	if _, ok := anchors.Lookup("other-machine", "session"); ok {
		t.Fatal("a same-named session on a different machine received an anchor")
	}
	unbound := anchors.Without(first.Contribution)
	if got, ok := unbound.Lookup("machine", "session"); !ok || got != latest {
		t.Fatalf("unbinding a different contribution erased the latest anchor: %+v", got)
	}
	if _, ok := unbound.Without(latest.Contribution).Lookup("machine", "session"); ok {
		t.Fatal("an unbound channel kept its anchor")
	}
}

func TestChannelReplyRejectsAdditionalAndMalformedArguments(t *testing.T) {
	for _, args := range []string{
		`{"text":"ok","chat":"other"}`, `{"text":"ok","reply_to":"other"}`, `{"text":"ok","contribution":"other"}`,
		`{"text":"ok","thread":"other"}`, `{"text":"ok","ref":null}`, `{"text":"ok","ref":3}`, `{"text":"ok","ref":" "}`,
		`{"ref":"only-a-ref"}`, `{"text":" "}`, `{"text":"first","text":"second"}`, `{"Text":"ok"}`, `{} {}`,
		`{"text":"ok","anchor":null}`, `{"text":"ok","anchor":" "}`, `{"text":"ok","anchor":3}`,
	} {
		if _, _, _, err := parseReply([]byte(args)); err == nil {
			t.Errorf("accepted invalid arguments %s", args)
		}
	}
}

func TestChannelReplyScopesExplicitRefsToTheirAnchor(t *testing.T) {
	anchor := assistantwire.ChannelAnchor{Contribution: "example", ReplyTo: "message"}
	ref := replyRef(anchor, "result")
	if ref != replyRef(anchor, "result") || ref == replyRef(anchor, "another-reply") {
		t.Fatal("a ref must identify exactly one reply under an anchor")
	}
	if ref == replyRef(assistantwire.ChannelAnchor{Contribution: "another", ReplyTo: anchor.ReplyTo}, "result") ||
		ref == replyRef(assistantwire.ChannelAnchor{Contribution: anchor.Contribution, ReplyTo: "another-message"}, "result") {
		t.Fatal("a ref must be scoped to the contribution and incoming message")
	}
}

func TestChannelReplySendsUniqueAndRepeatableRefs(t *testing.T) {
	var anchors Anchors
	anchors = anchors.With("machine", "session", assistantwire.ChannelAnchor{Contribution: "example", ReplyTo: "latest", Sequence: 2})
	var refs []string
	send := func(anchor assistantwire.ChannelAnchor, id string, reply channel.SendParams) error {
		if anchor.Contribution != "example" || id != "" || reply.ReplyTo != "latest" || reply.Text != "Result" || reply.Kind != channel.OutAnswer || reply.Ref == "" {
			t.Fatalf("unexpected reply: %+v %+v", anchor, reply)
		}
		refs = append(refs, reply.Ref)
		return nil
	}
	for _, args := range []string{
		`{"text":"Result"}`, `{"text":"Result"}`, `{"text":"Result","ref":"final"}`, `{"text":"Result","ref":"final"}`,
	} {
		if _, err := anchors.SendReply("machine", "session", []byte(args), send); err != nil {
			t.Fatal(err)
		}
	}
	if len(refs) != 4 || refs[0] == refs[1] || refs[0] == refs[2] || refs[1] == refs[2] || refs[2] != refs[3] {
		t.Fatalf("wanted two independent refs and a repeatable explicit ref: %q", refs)
	}
}

func captureChannelObserveLogs(t *testing.T) *[]string {
	t.Helper()
	var mu sync.Mutex
	var logs []string
	channelObserveMu.Lock()
	prev := channelObserveLogf
	channelObserveLogf = func(format string, args ...any) {
		mu.Lock()
		logs = append(logs, fmt.Sprintf(format, args...))
		mu.Unlock()
	}
	channelObserveMu.Unlock()
	t.Cleanup(func() {
		channelObserveMu.Lock()
		channelObserveLogf = prev
		channelObserveMu.Unlock()
	})
	return &logs
}

func TestChannelReplyObserveFullUnsplitText(t *testing.T) {
	// ObserveReplyText evaluates full text with optional connector prefixes and autolinks.
	res := ObserveReplyText("Check ch_9f8e7d6c and #120853344 for task 305132802.", []string{"ch_"}, []string{"#"})
	if !res.Checked() || !res.HasFindings() {
		t.Fatalf("expected findings, got checked=%v obs=%+v", res.Checked(), res.Observations())
	}
	obs := res.Observations()
	if len(obs) != 2 ||
		obs[0].Code != proto.VoiceLintObservationCodeBARELABELEDENTITYID ||
		obs[1].Code != proto.VoiceLintObservationCodeRAWINTERNALHANDLE {
		t.Fatalf("unexpected observations: %+v", obs)
	}
	if clean := ObserveReplyText("All clear!", []string{"ch_"}, []string{"#"}); !clean.Checked() || clean.HasFindings() {
		t.Fatalf("clean reply must have no findings: %+v", clean.Observations())
	}
}

func TestSendPiecesObservesFullUnsplitTextBeforeSplit(t *testing.T) {
	t.Run("cross-piece split entity ID is caught once on full text before splitting", func(t *testing.T) {
		logs := captureChannelObserveLogs(t)
		// MaxText=28 splits right through the boundary separating the label and numeric ID across pieces.
		fullText := "Prefix padding ok.\nCheck task 305132802 now."
		view := channel.View{ID: "im_chat", Kind: channel.KindIM, Capabilities: channel.Capabilities{MaxText: 28}}
		reply := channel.SendParams{Ref: "r1", Text: fullText, Kind: channel.OutAnswer, ReplyTo: "m1"}
		var pieces []string
		if err := SendPieces(view, reply, proto.ToneCardRef{}, nil, func(params map[string]any) error {
			pieces = append(pieces, params["text"].(string))
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(pieces) < 2 {
			t.Fatalf("expected reply to split into >= 2 pieces, got %d: %q", len(pieces), pieces)
		}
		if strings.Join(pieces, "") == "" {
			t.Fatal("pieces must not be empty")
		}
		if len(*logs) != 1 {
			t.Fatalf("expected exactly 1 observation log for multi-piece send, got %d: %v", len(*logs), *logs)
		}
		if !strings.Contains((*logs)[0], "surface=channel_reply") ||
			!strings.Contains((*logs)[0], "BARE_LABELED_ENTITY_ID:1") {
			t.Fatalf("unexpected cross-piece observation log: %s", (*logs)[0])
		}
		for _, forbidden := range []string{"305132802", "Prefix padding"} {
			if strings.Contains((*logs)[0], forbidden) {
				t.Fatalf("channel_reply log leaked raw prose/ID %q: %s", forbidden, (*logs)[0])
			}
		}
	})

	t.Run("cross-piece fenced code block stays exempt on full text", func(t *testing.T) {
		logs := captureChannelObserveLogs(t)
		fullText := "Example command:\n```bash\ncheck --cluster 501410382 --task 305132802\n```"
		view := channel.View{ID: "im_chat", Kind: channel.KindIM, Capabilities: channel.Capabilities{MaxText: 35}}
		reply := channel.SendParams{Ref: "r2", Text: fullText, Kind: channel.OutAnswer, ReplyTo: "m1"}
		var count int
		if err := SendPieces(view, reply, proto.ToneCardRef{}, nil, func(map[string]any) error {
			count++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if count < 2 {
			t.Fatalf("expected >= 2 pieces, got %d", count)
		}
		if len(*logs) != 0 {
			t.Fatalf("IDs inside fenced code split across pieces must emit 0 logs, got %v", *logs)
		}
	})

	t.Run("cross-piece URL and redundant ID are detected together on full text", func(t *testing.T) {
		logs := captureChannelObserveLogs(t)
		fullText := "Details in https://tracker.example/tasks/305132802\n\nStill checking task 305132802 today."
		view := channel.View{ID: "im_chat", Kind: channel.KindIM, Capabilities: channel.Capabilities{MaxText: 55}}
		reply := channel.SendParams{Ref: "r3", Text: fullText, Kind: channel.OutAnswer, ReplyTo: "m1"}
		var count int
		if err := SendPieces(view, reply, proto.ToneCardRef{}, nil, func(map[string]any) error {
			count++
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if count < 2 {
			t.Fatalf("expected >= 2 pieces, got %d", count)
		}
		if len(*logs) != 1 || !strings.Contains((*logs)[0], "REDUNDANT_URL_ID:1") {
			t.Fatalf("expected REDUNDANT_URL_ID across piece boundary, got %v", *logs)
		}
	})

	t.Run("failed send and KindMention skip SendPieces observation logging", func(t *testing.T) {
		logs := captureChannelObserveLogs(t)
		viewIM := channel.View{ID: "im_chat", Kind: channel.KindIM, Capabilities: channel.Capabilities{MaxText: 500}}
		errBoom := errors.New("transport failed")
		if err := SendPieces(viewIM, channel.SendParams{Ref: "r4", Text: "Cluster 501410382 failed.", Kind: channel.OutAnswer}, proto.ToneCardRef{}, nil, func(map[string]any) error {
			return errBoom
		}); !errors.Is(err, errBoom) {
			t.Fatalf("expected transport error, got %v", err)
		}
		if len(*logs) != 0 {
			t.Fatalf("failed send must emit 0 observation logs, got %v", *logs)
		}

		viewMention := channel.View{ID: "mention_chat", Kind: channel.KindMention, Capabilities: channel.Capabilities{MaxText: 500}}
		if err := SendPieces(viewMention, channel.SendParams{Ref: "r5", Text: "Cluster 501410382 ok.", Kind: channel.OutAnswer}, proto.ToneCardRef{}, nil, func(map[string]any) error {
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(*logs) != 0 {
			t.Fatalf("KindMention must skip SendPieces log (handled by extmgr.recordMentionSent), got %v", *logs)
		}
	})
}
