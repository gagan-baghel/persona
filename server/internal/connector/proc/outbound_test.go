package proc

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connector/serve"
	"github.com/nwverse/persona/server/internal/extension"
	"github.com/nwverse/persona/server/internal/rpc"
)

type fakeOutboundConnector struct {
	id        string
	caps      []connector.Capability
	prepareFn func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error)
	sendFn    func(context.Context, connector.OutboundSend) (connector.OutboundSendResult, error)
	sendCalls atomic.Int32
}

func (f *fakeOutboundConnector) ID() string   { return f.id }
func (f *fakeOutboundConnector) Name() string { return "Example Outbound" }
func (f *fakeOutboundConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: f.caps}
}
func (f *fakeOutboundConnector) PrepareOutbound(ctx context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
	if f.prepareFn != nil {
		return f.prepareFn(ctx, req)
	}
	return connector.OutboundPrepareResult{Supported: false}, nil
}
func (f *fakeOutboundConnector) SendOutbound(ctx context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
	f.sendCalls.Add(1)
	if f.sendFn != nil {
		return f.sendFn(ctx, req)
	}
	return connector.OutboundSendResult{Outcome: connector.OutboundOutcomeSent}, nil
}

func pipedConn(t *testing.T, backend connector.Connector, declared []connector.Capability) *Conn {
	t.Helper()
	toSrvR, toSrvW := io.Pipe()
	fromSrvR, fromSrvW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())

	srvDone := make(chan struct{})
	go func() {
		defer close(srvDone)
		_ = serve.Serve(ctx, toSrvR, fromSrvW, backend)
	}()

	peer := rpc.New("h", toSrvW)
	cliDone := make(chan struct{})
	go func() {
		defer close(cliDone)
		_ = peer.Serve(ctx, fromSrvR)
	}()

	t.Cleanup(func() {
		cancel()
		_ = toSrvW.Close()
		_ = fromSrvW.Close()
		_ = toSrvR.Close()
		_ = fromSrvR.Close()
		<-srvDone
		<-cliDone
	})

	c := New(Config{
		ID:       backend.ID(),
		Name:     backend.Name(),
		Manifest: connector.Manifest{Capabilities: declared, Proxy: true},
	})
	c.mu.Lock()
	c.peer = peer
	c.mu.Unlock()
	return c
}

func TestProcOutboundPrepareAndSendRoundTrip(t *testing.T) {
	backend := &fakeOutboundConnector{
		id:   "exampleout",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if req.Channel != "lark" {
				return connector.OutboundPrepareResult{Supported: false}, nil
			}
			return connector.OutboundPrepareResult{
				Supported: true,
				Options: []connector.OutboundOption{{
					OptionKey:      "user",
					Label:          "Me (Example)",
					Detail:         "Group Example",
					Identity:       connector.OutboundIdentityUser,
					ChatScope:      connector.OutboundChatScopeGroup,
					ResolvedTarget: "feed_example_1",
					ResolvedName:   "Example Group",
				}},
			}, nil
		},
		sendFn: func(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
			return connector.OutboundSendResult{
				Outcome:      connector.OutboundOutcomeSent,
				MessageRef:   "om_example_123",
				RecallAction: "outbound_send",
				Target:       map[string]string{"conversation": req.ResolvedTarget, "account": "1"},
			}, nil
		},
	}

	c := pipedConn(t, backend, []connector.Capability{connector.CapOutboundSend})
	if _, ok := connector.OutboundSenderOf(c); !ok {
		t.Fatal("OutboundSenderOf(c) = false, want true")
	}

	// Unsupported channel returns Supported: false cleanly.
	unsup, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
		Channel: "mail", Target: "example@example.com", Text: "hello",
	})
	if err != nil || unsup.Supported || len(unsup.Options) != 0 {
		t.Fatalf("unsupported PrepareOutbound = %+v, err=%v", unsup, err)
	}

	// Supported channel returns structured option.
	prep, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
		Channel:  "lark",
		Target:   "oc_example_group",
		Text:     "Hello @Alice",
		Mentions: []connector.OutboundMention{{Ref: "ou_example_alice", Name: "Alice"}},
	})
	if err != nil || !prep.Supported || len(prep.Options) != 1 || prep.Options[0].OptionKey != "user" {
		t.Fatalf("supported PrepareOutbound = %+v, err=%v", prep, err)
	}

	// Send succeeds and returns receipt + recall metadata; repeating same request_key replays as already_delivered without a second call.
	sendReq := connector.OutboundSend{
		RequestKey:     "req_example_1",
		OptionKey:      "user",
		Channel:        "lark",
		Target:         "oc_example_group",
		ResolvedTarget: "feed_example_1",
		Text:           "Hello @Alice",
		Mentions:       []connector.OutboundMention{{Ref: "ou_example_alice", Name: "Alice"}},
	}
	res1, err := c.SendOutbound(context.Background(), sendReq)
	if err != nil || res1.Outcome != connector.OutboundOutcomeSent || res1.MessageRef != "om_example_123" ||
		res1.RecallAction != "outbound_send" || res1.Target["conversation"] != "feed_example_1" {
		t.Fatalf("first SendOutbound = %+v, err=%v", res1, err)
	}
	res2, err := c.SendOutbound(context.Background(), sendReq)
	if err != nil || res2.Outcome != connector.OutboundOutcomeAlreadyDelivered || res2.MessageRef != "om_example_123" {
		t.Fatalf("replay SendOutbound = %+v, err=%v", res2, err)
	}
	if got := backend.sendCalls.Load(); got != 1 {
		t.Fatalf("backend sendCalls = %d, want 1", got)
	}
}

func TestProcOutboundOutcomeNormalizationAndUndeclaredCapability(t *testing.T) {
	// Undeclared proxy never invokes RPC and reports unsupported/unavailable.
	undeclared := New(Config{
		ID:       "legacy",
		Name:     "Legacy",
		Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapStatus}, Proxy: true},
	})
	if _, ok := connector.OutboundSenderOf(undeclared); ok {
		t.Fatal("OutboundSenderOf(undeclared) = true, want false")
	}
	prep, err := undeclared.PrepareOutbound(context.Background(), connector.OutboundPrepare{Channel: "lark", Target: "oc_example_1", Text: "hi"})
	if err != nil || prep.Supported {
		t.Fatalf("undeclared PrepareOutbound = %+v, err=%v", prep, err)
	}
	sent, err := undeclared.SendOutbound(context.Background(), connector.OutboundSend{RequestKey: "k1", OptionKey: "user", Channel: "lark", Target: "oc_example_1", Text: "hi"})
	if err != nil || sent.Outcome != connector.OutboundOutcomeUnavailable {
		t.Fatalf("undeclared SendOutbound = %+v, err=%v", sent, err)
	}

	// Not-running proxy declaring CapOutboundSend degrades honestly.
	stopped := New(Config{
		ID:       "stopped",
		Name:     "Stopped",
		Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapOutboundSend}, Proxy: true},
	})
	if _, err := stopped.PrepareOutbound(context.Background(), connector.OutboundPrepare{Channel: "lark", Target: "oc_example_1", Text: "hi"}); err == nil || !strings.Contains(err.Error(), "not running") {
		t.Fatalf("stopped PrepareOutbound err = %v, want not running", err)
	}
	sent, err = stopped.SendOutbound(context.Background(), connector.OutboundSend{RequestKey: "k2", OptionKey: "user", Channel: "lark", Target: "oc_example_1", Text: "hi"})
	if err != nil || sent.Outcome != connector.OutboundOutcomeUnavailable {
		t.Fatalf("stopped SendOutbound = %+v, err=%v", sent, err)
	}

	// Unrecognized outcome, RPC errors, and timeouts map honestly.
	backend := &fakeOutboundConnector{
		id:   "outcomes",
		caps: []connector.Capability{connector.CapOutboundSend},
		sendFn: func(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
			switch req.RequestKey {
			case "bogus":
				return connector.OutboundSendResult{Outcome: connector.OutboundOutcome("made_up")}, nil
			case "signed-out":
				return connector.OutboundSendResult{}, &rpc.Error{Code: serve.CodeNotSignedIn, Message: "sign in first"}
			case "no-contrib":
				return connector.OutboundSendResult{}, &rpc.Error{Code: extension.CodeNoContribution, Message: "missing contribution"}
			case "timeout":
				return connector.OutboundSendResult{}, &rpc.Error{Code: extension.CodeTimeout, Message: "timed out"}
			case "perm-denied":
				return connector.OutboundSendResult{}, &rpc.Error{Code: serve.CodeNotPermitted, Message: "not allowed\nsecond line"}
			case "structured-refused":
				return connector.OutboundSendResult{Outcome: connector.OutboundOutcomeRefused, Reason: "chat closed\nsecond line"}, nil
			case "go-err":
				return connector.OutboundSendResult{}, errors.New("post-send error\nsecond line")
			default:
				return connector.OutboundSendResult{Outcome: connector.OutboundOutcomeUnknown}, nil
			}
		},
	}
	c := pipedConn(t, backend, []connector.Capability{connector.CapOutboundSend})
	for _, tc := range []struct {
		key         string
		wantOutcome connector.OutboundOutcome
		wantSubstr  string
	}{
		{"bogus", connector.OutboundOutcomeUnknown, "known outbound send outcome"},
		{"signed-out", connector.OutboundOutcomeUnavailable, "sign in first"},
		{"no-contrib", connector.OutboundOutcomeUnavailable, "missing contribution"},
		{"timeout", connector.OutboundOutcomeUnknown, "timed out"},
		{"perm-denied", connector.OutboundOutcomeRefused, "not allowed"},
		{"structured-refused", connector.OutboundOutcomeRefused, "chat closed"},
		{"go-err", connector.OutboundOutcomeUnknown, "post-send error"},
	} {
		got, err := c.SendOutbound(context.Background(), connector.OutboundSend{
			RequestKey: tc.key, OptionKey: "user", Channel: "lark", Target: "oc_example_1", Text: "hi",
		})
		if err != nil || got.Outcome != tc.wantOutcome || (tc.wantSubstr != "" && !strings.Contains(got.Reason, tc.wantSubstr)) {
			t.Fatalf("%s: got %+v (err=%v), want outcome=%s substr=%q", tc.key, got, err, tc.wantOutcome, tc.wantSubstr)
		}
		if strings.Contains(got.Reason, "\n") {
			t.Fatalf("%s: multiline reason not truncated: %q", tc.key, got.Reason)
		}
	}

	// Post-send oversized RPC reply exceeding Peer.WriteLimit returns an uncoded
	// *rpc.Error from rpc.Peer.handle and must map to OutboundOutcomeUnknown, never refused.
	toSrvR, toSrvW := io.Pipe()
	fromSrvR, fromSrvW := io.Pipe()
	ctx, cancel := context.WithCancel(context.Background())
	srvPeer := rpc.New("p", fromSrvW)
	srvPeer.WriteLimit = 512
	srvPeer.OnRequest = func(_ context.Context, method string, _ json.RawMessage) (any, error) {
		if method == serve.MOutboundSend {
			return serve.OutboundSendResult{
				Outcome: connector.OutboundOutcomeSent,
				Target:  map[string]string{"blob": strings.Repeat("x", 1024)},
			}, nil
		}
		return nil, &rpc.Error{Code: serve.CodeUnknownMethod, Message: "unknown"}
	}
	cliPeer := rpc.New("h", toSrvW)
	srvDone := make(chan struct{})
	go func() { defer close(srvDone); _ = srvPeer.Serve(ctx, toSrvR) }()
	cliDone := make(chan struct{})
	go func() { defer close(cliDone); _ = cliPeer.Serve(ctx, fromSrvR) }()
	t.Cleanup(func() {
		cancel()
		_ = toSrvW.Close()
		_ = fromSrvW.Close()
		_ = toSrvR.Close()
		_ = fromSrvR.Close()
		<-srvDone
		<-cliDone
	})
	oversizeConn := New(Config{
		ID:       "oversize",
		Name:     "Oversize Plugin",
		Manifest: connector.Manifest{Capabilities: []connector.Capability{connector.CapOutboundSend}, Proxy: true},
	})
	oversizeConn.mu.Lock()
	oversizeConn.peer = cliPeer
	oversizeConn.mu.Unlock()
	got, err := oversizeConn.SendOutbound(context.Background(), connector.OutboundSend{
		RequestKey: "oversized-1", OptionKey: "user", Channel: "lark", Target: "oc_example_1", Text: "hi",
	})
	if err != nil || got.Outcome != connector.OutboundOutcomeUnknown || !strings.Contains(got.Reason, "limit 512") {
		t.Fatalf("oversized post-send reply = %+v (err=%v), want outcome=unknown with limit 512 reason", got, err)
	}
}

func TestProcOutboundReplyCanonicalTargetAndBoundarySanitization(t *testing.T) {
	var (
		gotPrep connector.OutboundPrepare
		gotSend connector.OutboundSend
	)
	backend := &fakeOutboundConnector{
		id:   "canonicalplug",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			gotPrep = req
			switch req.Target {
			case "700123456":
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "  oc_example_canonical  ",
					Options: []connector.OutboundOption{{
						OptionKey:      "acct:1",
						Label:          "Me (Example)",
						Identity:       connector.OutboundIdentityUser,
						ChatScope:      connector.OutboundChatScopeGroup,
						ResolvedTarget: "700123456",
					}},
				}, nil
			case "700_unsafe_traversal":
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "../etc/passwd",
					Options: []connector.OutboundOption{{
						OptionKey: "acct:1",
						Label:     "Me",
						Identity:  connector.OutboundIdentityUser,
					}},
				}, nil
			case "700_unsafe_bidi":
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_bad\u202e1",
					Options: []connector.OutboundOption{{
						OptionKey: "acct:1",
						Label:     "Me",
						Identity:  connector.OutboundIdentityUser,
					}},
				}, nil
			case "700_unsafe_zwsp":
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "700123456\u200b",
					Options: []connector.OutboundOption{{
						OptionKey: "acct:1",
						Label:     "Me",
						Identity:  connector.OutboundIdentityUser,
					}},
				}, nil
			case "700_unsupported":
				return connector.OutboundPrepareResult{
					Supported:       false,
					CanonicalTarget: "oc_should_be_dropped",
				}, nil
			default:
				// Legacy plugin omitting CanonicalTarget.
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{{
						OptionKey: "acct:1",
						Label:     "Legacy",
						Identity:  connector.OutboundIdentityUser,
					}},
				}, nil
			}
		},
		sendFn: func(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
			gotSend = req
			return connector.OutboundSendResult{
				Outcome:    connector.OutboundOutcomeSent,
				MessageRef: "700999888",
			}, nil
		},
	}

	c := pipedConn(t, backend, []connector.Capability{connector.CapOutboundSend})

	// Prepare forwards trimmed ReplyTo, ReplyInThread, SourceAccount and returns trimmed CanonicalTarget.
	prep, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
		Channel:       " lark ",
		Target:        " 700123456 ",
		Text:          "Hello reply",
		ReplyTo:       " 700555111 ",
		ReplyInThread: true,
		SourceAccount: " acct_1 ",
	})
	if err != nil || !prep.Supported || prep.CanonicalTarget != "oc_example_canonical" {
		t.Fatalf("PrepareOutbound canonical = %+v, err=%v", prep, err)
	}
	if gotPrep.Target != "700123456" || gotPrep.ReplyTo != "700555111" || !gotPrep.ReplyInThread || gotPrep.SourceAccount != "acct_1" {
		t.Fatalf("backend saw prepare = %+v", gotPrep)
	}

	// Unsafe CanonicalTarget values (traversal, BiDi, Unicode Cf ZWSP) are stripped on the serve/proc boundary.
	for _, tgt := range []string{"700_unsafe_traversal", "700_unsafe_bidi", "700_unsafe_zwsp"} {
		res, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
			Channel: "lark", Target: tgt, Text: "hi",
		})
		if err != nil || !res.Supported || res.CanonicalTarget != "" {
			t.Fatalf("unsafe canonical target (%s) = %+v, err=%v, want empty canonical_target", tgt, res, err)
		}
	}

	// Unsupported channel strips CanonicalTarget.
	unsup, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
		Channel: "lark", Target: "700_unsupported", Text: "hi",
	})
	if err != nil || unsup.Supported || unsup.CanonicalTarget != "" || len(unsup.Options) != 0 {
		t.Fatalf("unsupported canonical = %+v, err=%v", unsup, err)
	}

	// Legacy plugin omitting CanonicalTarget keeps backward compatibility.
	legacy, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
		Channel: "lark", Target: "oc_legacy", Text: "hi",
	})
	if err != nil || !legacy.Supported || legacy.CanonicalTarget != "" || len(legacy.Options) != 1 {
		t.Fatalf("legacy prepare = %+v, err=%v", legacy, err)
	}

	// Oversized / unsafe Target, Text, Mentions, ReplyTo, or SourceAccount is rejected before RPC.
	tooManyMentions := make([]connector.OutboundMention, 101)
	for i := range tooManyMentions {
		tooManyMentions[i] = connector.OutboundMention{Ref: "ou_example"}
	}
	for _, badPrep := range []connector.OutboundPrepare{
		{Channel: "lark", Target: "../escape", Text: "hi"},
		{Channel: "lark", Target: "oc_a/b?c=1", Text: "hi"},
		{Channel: "lark", Target: "700123456\u200b", Text: "hi"},
		{Channel: "lark", Target: "oc_legacy", Text: strings.Repeat("a", 16385)},
		{Channel: "lark", Target: "oc_legacy", Text: "hi", Mentions: tooManyMentions},
		{Channel: "lark", Target: "oc_legacy", Text: "hi", ReplyTo: "bad reply id"},
		{Channel: "lark", Target: "oc_legacy", Text: "hi", ReplyTo: "om_1\u200b"},
		{Channel: "lark", Target: "oc_legacy", Text: "hi", SourceAccount: strings.Repeat("a", 129)},
	} {
		if _, err := c.PrepareOutbound(context.Background(), badPrep); err == nil {
			t.Fatalf("expected PrepareOutbound error for %+v", badPrep)
		}
	}

	// SendOutbound forwards ReplyTo and ReplyInThread cleanly.
	sent, err := c.SendOutbound(context.Background(), connector.OutboundSend{
		RequestKey:     "rk_reply_1",
		OptionKey:      "acct:1",
		Channel:        "lark",
		Target:         "700123456",
		ResolvedTarget: "700123456",
		Text:           "In thread",
		ReplyTo:        " 700555111 ",
		ReplyInThread:  true,
	})
	if err != nil || sent.Outcome != connector.OutboundOutcomeSent || sent.MessageRef != "700999888" {
		t.Fatalf("SendOutbound reply = %+v, err=%v", sent, err)
	}
	if gotSend.ReplyTo != "700555111" || !gotSend.ReplyInThread {
		t.Fatalf("backend saw send = %+v", gotSend)
	}

	// SendOutbound refuses invalid targets, blank/oversized text, excess mentions, reply_in_thread without reply_to,
	// or malformed reply_to before calling backend.
	callsBefore := backend.sendCalls.Load()
	for _, badSend := range []connector.OutboundSend{
		{RequestKey: "rk_no_ref", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "Should refuse", ReplyInThread: true},
		{RequestKey: "rk_bad_ref", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "Should refuse", ReplyTo: "om_bad\nline"},
		{RequestKey: "rk_zwsp_ref", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "Should refuse", ReplyTo: "om_bad\u200b"},
		{RequestKey: "rk_trav_t", OptionKey: "acct:1", Channel: "lark", Target: "../escape", Text: "Should refuse"},
		{RequestKey: "rk_url_t", OptionKey: "acct:1", Channel: "lark", Target: "oc_a/b?c=1", Text: "Should refuse"},
		{RequestKey: "rk_blank_txt", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "   \t\n  "},
		{RequestKey: "rk_big_txt", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: strings.Repeat("a", 16385)},
		{RequestKey: "rk_many_m", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "hi", Mentions: tooManyMentions},
	} {
		got, err := c.SendOutbound(context.Background(), badSend)
		if err != nil || got.Outcome != connector.OutboundOutcomeRefused {
			t.Fatalf("bad SendOutbound (%s) = %+v, err=%v, want refused", badSend.RequestKey, got, err)
		}
	}
	if backend.sendCalls.Load() != callsBefore {
		t.Fatalf("backend sendCalls rose from %d to %d on refused boundary validation", callsBefore, backend.sendCalls.Load())
	}

	// Direct raw RPC call to serve.Serve bypassing client-side proc preflight MUST return
	// structured OutboundOutcomeRefused (NOT an uncoded RPC error that proc maps to Unknown)
	// and never invoke the backend.
	for _, rawParams := range []serve.OutboundSendParams{
		{RequestKey: "raw_trav", OptionKey: "acct:1", Channel: "lark", Target: "../escape", Text: "hi"},
		{RequestKey: "raw_blank", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "   "},
		{RequestKey: "raw_thread", OptionKey: "acct:1", Channel: "lark", Target: "700123456", Text: "hi", ReplyInThread: true},
	} {
		var rawRes serve.OutboundSendResult
		if err := c.call(context.Background(), serve.MOutboundSend, rawParams, &rawRes); err != nil {
			t.Fatalf("raw serve MOutboundSend (%s) returned RPC error %v, want structured OutboundOutcomeRefused", rawParams.RequestKey, err)
		}
		if rawRes.Outcome != connector.OutboundOutcomeRefused || rawRes.Reason == "" {
			t.Fatalf("raw serve MOutboundSend (%s) = %+v, want refused with reason", rawParams.RequestKey, rawRes)
		}
	}
	if backend.sendCalls.Load() != callsBefore {
		t.Fatalf("raw invalid serve calls invoked backend: calls=%d want %d", backend.sendCalls.Load(), callsBefore)
	}
}

func TestProcOutboundReplyPreviewRoundTripAndSanitization(t *testing.T) {
	backend := &fakeOutboundConnector{
		id:   "previewplug",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			return connector.OutboundPrepareResult{
				Supported:    true,
				ReplyPreview: "\x1b[32mBob\x1b[0m: \x1b]0;spoof\x07Check\u202e\nstatus " + strings.Repeat("a", 250),
				Options: []connector.OutboundOption{{
					OptionKey:      "user",
					Label:          "Me (Example)",
					Identity:       connector.OutboundIdentityUser,
					ChatScope:      connector.OutboundChatScopeGroup,
					ResolvedTarget: req.Target,
					ResolvedName:   "Example Group",
				}},
			}, nil
		},
	}
	c := pipedConn(t, backend, []connector.Capability{connector.CapOutboundSend})
	prep, err := c.PrepareOutbound(context.Background(), connector.OutboundPrepare{
		Channel: "lark",
		Target:  "741234567890",
		Text:    "Checking now",
		ReplyTo: "7499999991",
	})
	if err != nil || !prep.Supported {
		t.Fatalf("PrepareOutbound = %+v, err=%v", prep, err)
	}
	if !strings.HasPrefix(prep.ReplyPreview, "Bob: Check status ") {
		t.Fatalf("ReplyPreview = %q, want sanitized prefix", prep.ReplyPreview)
	}
	if strings.ContainsAny(prep.ReplyPreview, "\x1b\x07\r\n") || strings.ContainsRune(prep.ReplyPreview, '\u202e') {
		t.Fatalf("ReplyPreview retained unsafe chars: %q", prep.ReplyPreview)
	}
	if len([]rune(prep.ReplyPreview)) > 201 {
		t.Fatalf("ReplyPreview rune length = %d, want <= 201", len([]rune(prep.ReplyPreview)))
	}

	// Leading '-' flag injection tokens are refused on prepare and send boundaries.
	for _, badPrep := range []connector.OutboundPrepare{
		{Channel: "lark", Target: "--chat-id=oc_evil", Text: "hi"},
		{Channel: "lark", Target: "--help", Text: "hi"},
		{Channel: "lark", Target: "oc_ok", Text: "hi", ReplyTo: "--all"},
		{Channel: "lark", Target: "oc_ok", Text: "hi", SourceAccount: "--profile=prod"},
	} {
		if _, err := c.PrepareOutbound(context.Background(), badPrep); err == nil {
			t.Fatalf("expected leading-dash error for %+v", badPrep)
		}
	}
	for _, badSend := range []connector.OutboundSend{
		{RequestKey: "rk_dash_t", OptionKey: "user", Channel: "lark", Target: "--chat-id=oc_evil", Text: "hi"},
		{RequestKey: "rk_dash_r", OptionKey: "user", Channel: "lark", Target: "oc_ok", Text: "hi", ReplyTo: "--all"},
		{RequestKey: "--flag", OptionKey: "user", Channel: "lark", Target: "oc_ok", Text: "hi"},
	} {
		got, err := c.SendOutbound(context.Background(), badSend)
		if err != nil || got.Outcome != connector.OutboundOutcomeRefused {
			t.Fatalf("expected refused for leading-dash send %+v, got %+v err=%v", badSend, got, err)
		}
	}
}
