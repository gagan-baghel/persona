package extmgr

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
)

type testOutboundConnector struct {
	id        string
	name      string
	caps      []connector.Capability
	prepareFn func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error)
	sendFn    func(context.Context, connector.OutboundSend) (connector.OutboundSendResult, error)
	sendCalls atomic.Int32
}

func (c *testOutboundConnector) ID() string   { return c.id }
func (c *testOutboundConnector) Name() string { return c.name }
func (c *testOutboundConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: c.caps}
}
func (c *testOutboundConnector) PrepareOutbound(ctx context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
	if c.prepareFn != nil {
		return c.prepareFn(ctx, req)
	}
	return connector.OutboundPrepareResult{Supported: false}, nil
}
func (c *testOutboundConnector) SendOutbound(ctx context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
	c.sendCalls.Add(1)
	if c.sendFn != nil {
		return c.sendFn(ctx, req)
	}
	return connector.OutboundSendResult{Outcome: connector.OutboundOutcomeSent}, nil
}

func TestExtmgrOutboundPrepareFanoutOrderTimeoutAndSanitization(t *testing.T) {
	if outboundPrepareTimeout != 8*time.Second {
		t.Fatalf("default outboundPrepareTimeout = %v, want 8s", outboundPrepareTimeout)
	}
	prevTimeout := outboundPrepareTimeout
	outboundPrepareTimeout = 150 * time.Millisecond
	t.Cleanup(func() { outboundPrepareTimeout = prevTimeout })

	reg := connector.NewRegistry(nil)

	// Add in deliberately unsorted order to verify deterministic output ordering.
	zeta := &testOutboundConnector{
		id:   "zeta",
		name: "Zeta",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if req.Channel != "lark" {
				t.Errorf("expected normalized channel family lark, got %q", req.Channel)
			}
			return connector.OutboundPrepareResult{
				Supported: true,
				Options: []connector.OutboundOption{
					{
						OptionKey:         "acct:2",
						Label:             "\x1b[31mEvil\x1b[0m \x1b]0;title\x07Me\u202e\r\nLine2",
						Detail:            "Group\x00 \u200fExample\tDetail",
						Identity:          connector.OutboundIdentityUser,
						ChatScope:         connector.OutboundChatScopeGroup,
						ResolvedTarget:    "feed_zeta_2",
						ResolvedName:      "Team \x1b[1mAlpha\x1b[0m",
						UnavailableReason: "\x1b[33mwarn\x1b[0m",
						Hint:              "Plain\x7f text \u202a@mention\u202c " + strings.Repeat("x", 300),
					},
					{
						OptionKey: "acct:1",
						Label:     "Second Account",
						Identity:  connector.OutboundIdentityUser,
						ChatScope: connector.OutboundChatScopeGroup,
					},
				},
			}, nil
		},
	}

	slow := &testOutboundConnector{
		id:   "alpha",
		name: "Alpha Slow",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(ctx context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			<-ctx.Done()
			return connector.OutboundPrepareResult{}, ctx.Err()
		},
	}

	unsupported := &testOutboundConnector{
		id:   "mailplug",
		name: "Mail Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			return connector.OutboundPrepareResult{Supported: false}, nil
		},
	}

	disabledConn := &testOutboundConnector{
		id:   "offplug",
		name: "Disabled Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			t.Error("disabled connector must not be called during prepare")
			return connector.OutboundPrepareResult{Supported: true}, nil
		},
	}

	lark := &testOutboundConnector{
		id:   "larkcli",
		name: "Lark via lark-cli",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(ctx context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if got := connectorwire.PreferredOutboundIdentity(ctx); got != connectorwire.OutboundIdentityUser {
				t.Errorf("PreferredOutboundIdentity = %q, want user", got)
			}
			return connector.OutboundPrepareResult{
				Supported: true,
				Options: []connector.OutboundOption{
					{OptionKey: "user", Label: "Me (lark-cli)", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeGroup},
					{OptionKey: "bot", Label: "Bot (lark-cli)", Identity: connector.OutboundIdentityBot, ChatScope: connector.OutboundChatScopeGroup},
				},
			}, nil
		},
	}

	for _, c := range []connector.Connector{zeta, slow, unsupported, disabledConn, lark} {
		if err := reg.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetEnabled("offplug", false); err != nil {
		t.Fatal(err)
	}

	m := &Manager{connectors: reg}
	params, _ := json.Marshal(assistantwire.InboxOutboundPrepareParams{
		Channel:         "larkcli",
		Target:          "oc_example_group",
		Text:            "Hello team",
		DefaultIdentity: connectorwire.OutboundIdentityUser,
	})
	raw, handled, err := m.inboxAppCall(context.Background(), assistantwire.AppCall{
		AppID:  assistantwire.AppInbox,
		Method: assistantwire.InboxOutboundPrepare,
		Params: params,
	})
	if err != nil || !handled {
		t.Fatalf("inboxAppCall prepare: handled=%v err=%v", handled, err)
	}
	var res assistantwire.InboxOutboundPrepareResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}

	// Expected deterministic order: larkcli:bot, larkcli:user, alpha:unavailable, zeta:acct:2, zeta:acct:1.
	wantKeys := []string{"larkcli:bot", "larkcli:user", "alpha:unavailable", "zeta:acct:2", "zeta:acct:1"}
	if len(res.Options) != len(wantKeys) {
		t.Fatalf("options = %+v, want %d entries", res.Options, len(wantKeys))
	}
	for i, want := range wantKeys {
		if string(res.Options[i].Key) != want {
			t.Fatalf("option[%d].Key = %q, want %q (all=%+v)", i, res.Options[i].Key, want, res.Options)
		}
	}

	// Timed-out connector degraded ONLY its own option.
	if !res.Options[2].Disabled || !strings.Contains(res.Options[2].UnavailableReason, "timed out") {
		t.Fatalf("slow option = %+v, want disabled timeout", res.Options[2])
	}

	// Sanitization stripped ANSI/CSI/OSC/BiDi/C0/C1 and bounded lengths.
	z := res.Options[3]
	for _, field := range []string{z.Label, z.Detail, z.ResolvedName, z.UnavailableReason, z.Hint} {
		if strings.ContainsAny(field, "\x1b\x00\x07\x7f\r\n") || strings.ContainsRune(field, '\u202e') || strings.ContainsRune(field, '\u200f') {
			t.Fatalf("unsanitized control/bidi sequence remained in %q", field)
		}
	}
	if z.Label != "Evil Me Line2" || z.Detail != "Group Example Detail" || z.ResolvedName != "Team Alpha" {
		t.Fatalf("sanitized zeta fields = %+v", z)
	}
	if len([]rune(z.Hint)) > maxOutboundHintRunes+1 {
		t.Fatalf("hint rune len = %d, want <= %d", len([]rune(z.Hint)), maxOutboundHintRunes+1)
	}
}

func TestExtmgrOutboundSendSingleChannelAndNoFallback(t *testing.T) {
	reg := connector.NewRegistry(nil)

	botConn := &testOutboundConnector{
		id:   "larkcli",
		name: "Lark via lark-cli",
		caps: []connector.Capability{connector.CapOutboundSend},
		sendFn: func(context.Context, connector.OutboundSend) (connector.OutboundSendResult, error) {
			return connector.OutboundSendResult{
				Outcome: connector.OutboundOutcomeRefused,
				Reason:  "bot is not in chat",
			}, nil
		},
	}
	plugConn := &testOutboundConnector{
		id:   "plugone",
		name: "Example Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		sendFn: func(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
			if req.OptionKey == "err" {
				return connector.OutboundSendResult{}, errors.New("network reset")
			}
			return connector.OutboundSendResult{
				Outcome:      connector.OutboundOutcomeSent,
				MessageRef:   "om_plug_99",
				RecallAction: "outbound_send",
				Target:       map[string]string{"conversation": req.ResolvedTarget, "account": "1"},
			}, nil
		},
	}
	if err := reg.Add(botConn); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(plugConn); err != nil {
		t.Fatal(err)
	}

	m := &Manager{connectors: reg}
	callSend := func(p assistantwire.InboxOutboundSendParams) assistantwire.InboxOutboundSendResult {
		t.Helper()
		raw, _ := json.Marshal(p)
		outRaw, handled, err := m.inboxAppCall(context.Background(), assistantwire.AppCall{
			AppID:  assistantwire.AppInbox,
			Method: assistantwire.InboxOutboundSend,
			Params: raw,
		})
		if err != nil || !handled {
			t.Fatalf("outboundSend handled=%v err=%v", handled, err)
		}
		var res assistantwire.InboxOutboundSendResult
		if err := json.Unmarshal(outRaw, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}

	// Choosing larkcli refuses and NEVER falls back to plugone.
	res := callSend(assistantwire.InboxOutboundSendParams{
		Connector: "larkcli", OptionKey: "bot", RequestKey: "rk1",
		Channel: "larkcli", Target: "oc_example_group", Text: "hello",
	})
	if res.Outcome != connector.OutboundOutcomeRefused || plugConn.sendCalls.Load() != 0 {
		t.Fatalf("refused send = %+v, plugCalls=%d", res, plugConn.sendCalls.Load())
	}

	// Choosing plugone dispatches strictly to plugone and returns receipt + recall metadata.
	res = callSend(assistantwire.InboxOutboundSendParams{
		Connector: "plugone", OptionKey: "user", RequestKey: "rk2",
		Channel: "larkcli", Target: "oc_example_group", ResolvedTarget: "feed_1", Text: "hello",
	})
	if res.Outcome != connector.OutboundOutcomeSent || res.MessageRef != "om_plug_99" ||
		res.RecallAction != "outbound_send" || res.Target["conversation"] != "feed_1" {
		t.Fatalf("plugone send = %+v", res)
	}

	// Transport error maps honestly to unknown.
	res = callSend(assistantwire.InboxOutboundSendParams{
		Connector: "plugone", OptionKey: "err", RequestKey: "rk3",
		Channel: "larkcli", Target: "oc_example_group", Text: "hello",
	})
	if res.Outcome != connector.OutboundOutcomeUnknown {
		t.Fatalf("error send = %+v, want unknown", res)
	}

	// Disabling target connector refuses as unavailable without falling back to larkcli.
	beforeBot := botConn.sendCalls.Load()
	if err := reg.SetEnabled("plugone", false); err != nil {
		t.Fatal(err)
	}
	res = callSend(assistantwire.InboxOutboundSendParams{
		Connector: "plugone", OptionKey: "user", RequestKey: "rk4",
		Channel: "larkcli", Target: "oc_example_group", Text: "hello",
	})
	if res.Outcome != connector.OutboundOutcomeUnavailable || botConn.sendCalls.Load() != beforeBot {
		t.Fatalf("disabled send = %+v, botCalls=%d", res, botConn.sendCalls.Load())
	}
}

// A connector's sender options with Unicode whitespace in their keys are dropped, a gate-like recall action is dropped
// and reserved target keys are stripped. (A panic in a sender is not caught: the in-process senders are Persona's own
// code, and a connector program's crash reaches extmgr as a transport error.)
func TestExtmgrOutboundRecallActionSanitization(t *testing.T) {
	reg := connector.NewRegistry(nil)
	healthy := &testOutboundConnector{
		id:   "healthy",
		name: "Healthy Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			return connector.OutboundPrepareResult{
				Supported: true,
				Options: []connector.OutboundOption{
					{OptionKey: "bad\u00a0nbsp", Label: "Dropped NBSP", Identity: connector.OutboundIdentityUser},
					{OptionKey: "bad\u3000full", Label: "Dropped Fullwidth", Identity: connector.OutboundIdentityUser},
					{OptionKey: "bad\u2028ls", Label: "Dropped LineSep", Identity: connector.OutboundIdentityUser},
					{OptionKey: "user", Label: "Healthy Me", Identity: connector.OutboundIdentityUser},
				},
			}, nil
		},
		sendFn: func(context.Context, connector.OutboundSend) (connector.OutboundSendResult, error) {
			return connector.OutboundSendResult{
				Outcome:      connector.OutboundOutcomeSent,
				MessageRef:   "om_clean_1",
				RecallAction: "POST /im/v1/messages", // gate-like action must be dropped
				Target: map[string]string{
					"command":      "spoof_gate",
					"Command":      "spoof_gate_upper",
					"chat":         "oc_spoof",
					"identity":     "bot",
					"connector":    "larkcli",
					"conversation": "feed_ok",
				},
			}, nil
		},
	}
	if err := reg.Add(healthy); err != nil {
		t.Fatal(err)
	}

	m := newTestManager(t)
	m.connectors = reg

	// Prepare filters Unicode whitespace option keys.
	prep, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "larkcli", Target: "oc_example_group", Text: "hi",
	})
	if err != nil {
		t.Fatalf("outboundPrepare: %v", err)
	}
	if len(prep.Options) != 1 {
		t.Fatalf("options = %+v, want 1", prep.Options)
	}
	if prep.Options[0].Key != "healthy:user" || prep.Options[0].Disabled {
		t.Fatalf("healthy option = %+v", prep.Options[0])
	}

	// Gate-like RecallAction is dropped and reserved target keys are stripped.
	cleanRes, err := m.outboundSend(context.Background(), assistantwire.InboxOutboundSendParams{
		Connector: "healthy", OptionKey: "user", RequestKey: "rk_clean",
		Channel: "larkcli", Target: "oc_example_group", Text: "hi",
	})
	if err != nil || cleanRes.Outcome != connector.OutboundOutcomeSent || cleanRes.MessageRef != "om_clean_1" {
		t.Fatalf("cleanRes = %+v, err=%v", cleanRes, err)
	}
	if cleanRes.RecallAction != "" {
		t.Fatalf("gate-like RecallAction was not dropped: %q", cleanRes.RecallAction)
	}
	if len(cleanRes.Target) != 1 || cleanRes.Target["conversation"] != "feed_ok" {
		t.Fatalf("reserved keys leaked into cleanRes.Target: %+v", cleanRes.Target)
	}
}

func TestExtmgrOutboundPrepareTwoPhaseCanonicalTarget(t *testing.T) {
	reg := connector.NewRegistry(nil)

	var (
		resolverCalls atomic.Int32
		larkCalls     atomic.Int32
		mailCalls     atomic.Int32
		larkPhase2Req connector.OutboundPrepare
		larkPhase2ID  connectorwire.OutboundIdentity
	)

	resolver := &testOutboundConnector{
		id:   "plugalias",
		name: "Alias Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			resolverCalls.Add(1)
			if req.Target != "700123456" || req.ReplyTo != "700555111" || req.ReplyInThread || req.SourceAccount != "acct_2" {
				t.Errorf("resolver phase1 req = %+v", req)
			}
			return connector.OutboundPrepareResult{
				Supported:       true,
				CanonicalTarget: "oc_example_group",
				Options: []connector.OutboundOption{{
					OptionKey:      "acct:2",
					Label:          "Me (Account 2)",
					Identity:       connector.OutboundIdentityUser,
					ChatScope:      connector.OutboundChatScopeGroup,
					ResolvedTarget: "700123456",
					ResolvedName:   "Team Alias",
				}},
			}, nil
		},
	}

	lark := &testOutboundConnector{
		id:   "larkcli",
		name: "Lark via lark-cli",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(ctx context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			n := larkCalls.Add(1)
			if n == 1 {
				if req.Target != "700123456" {
					t.Errorf("lark phase1 target = %q, want 700123456", req.Target)
				}
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{{
						OptionKey:         "bot",
						Label:             "Bot (lark-cli)",
						Identity:          connector.OutboundIdentityBot,
						ChatScope:         connector.OutboundChatScopeUnknown,
						Disabled:          true,
						UnavailableReason: "lark-cli requires an oc_ chat ID.",
					}},
				}, nil
			}
			larkPhase2Req = req
			larkPhase2ID = connectorwire.PreferredOutboundIdentity(ctx)
			return connector.OutboundPrepareResult{
				Supported:       true,
				CanonicalTarget: "oc_ignored_phase3", // must NOT trigger a 3rd phase
				Options: []connector.OutboundOption{{
					OptionKey:      "bot",
					Label:          "Bot (lark-cli)",
					Identity:       connector.OutboundIdentityBot,
					ChatScope:      connector.OutboundChatScopeGroup,
					ResolvedTarget: "oc_example_group",
					ResolvedName:   "Team Alias",
					Hint:           "Will post as a new message in this chat without quoting the original message.",
				}},
			}, nil
		},
	}

	mail := &testOutboundConnector{
		id:   "mailplug",
		name: "Mail Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			mailCalls.Add(1)
			return connector.OutboundPrepareResult{Supported: false}, nil
		},
	}

	for _, c := range []connector.Connector{resolver, lark, mail} {
		if err := reg.Add(c); err != nil {
			t.Fatal(err)
		}
	}

	m := newTestManager(t)
	m.connectors = reg

	res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel:         "lark",
		Target:          "700123456",
		Text:            "Reply text",
		ReplyTo:         "700555111",
		ReplyInThread:   false,
		SourceAccount:   "acct_2",
		DefaultIdentity: connectorwire.OutboundIdentityUser,
	})
	if err != nil {
		t.Fatalf("outboundPrepare: %v", err)
	}
	if resolverCalls.Load() != 1 || larkCalls.Load() != 2 || mailCalls.Load() != 1 {
		t.Fatalf("call counts resolver=%d lark=%d mail=%d, want 1, 2, 1",
			resolverCalls.Load(), larkCalls.Load(), mailCalls.Load())
	}
	if larkPhase2Req.Target != "oc_example_group" || larkPhase2Req.ReplyTo != outboundCrossChannelReplyMarker ||
		larkPhase2Req.SourceAccount != "acct_2" || larkPhase2ID != connectorwire.OutboundIdentityUser {
		t.Fatalf("phase 2 req=%+v prefID=%q", larkPhase2Req, larkPhase2ID)
	}
	if len(res.Options) != 2 {
		t.Fatalf("options = %+v, want 2", res.Options)
	}
	// Deterministic order: larkcli:bot (phase 2) first, then plugalias:acct:2 (phase 1).
	if res.Options[0].Key != "larkcli:bot" || res.Options[0].Disabled ||
		res.Options[0].DispatchTarget != "oc_example_group" || res.Options[0].ResolvedTarget != "oc_example_group" {
		t.Fatalf("phase-2 option[0] = %+v", res.Options[0])
	}
	if res.Options[1].Key != "plugalias:acct:2" || res.Options[1].Disabled ||
		res.Options[1].DispatchTarget != "700123456" || res.Options[1].ResolvedTarget != "700123456" {
		t.Fatalf("phase-1 option[1] = %+v", res.Options[1])
	}
}

func TestExtmgrOutboundPrepareTwoPhaseConflictsSanitizationTimeoutAndPanic(t *testing.T) {
	t.Run("conflicting canonical targets skip phase 2", func(t *testing.T) {
		reg := connector.NewRegistry(nil)
		var larkCalls atomic.Int32
		a := &testOutboundConnector{
			id: "pluga", name: "Plug A", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_group_a",
					Options:         []connector.OutboundOption{{OptionKey: "u1", Label: "A", Identity: connector.OutboundIdentityUser}},
				}, nil
			},
		}
		b := &testOutboundConnector{
			id: "plugb", name: "Plug B", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_group_b",
					Options:         []connector.OutboundOption{{OptionKey: "u2", Label: "B", Identity: connector.OutboundIdentityUser}},
				}, nil
			},
		}
		lark := &testOutboundConnector{
			id: "larkcli", name: "Lark via lark-cli", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				larkCalls.Add(1)
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true, UnavailableReason: "needs oc_"}},
				}, nil
			},
		}
		for _, c := range []connector.Connector{a, b, lark} {
			if err := reg.Add(c); err != nil {
				t.Fatal(err)
			}
		}
		m := newTestManager(t)
		m.connectors = reg
		res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700123456", Text: "hi",
		})
		if err != nil {
			t.Fatalf("outboundPrepare: %v", err)
		}
		if larkCalls.Load() != 1 {
			t.Fatalf("larkCalls = %d, want 1 (phase 2 must be skipped on conflict)", larkCalls.Load())
		}
		if len(res.Options) != 3 || !res.Options[0].Disabled || res.Options[0].DispatchTarget != "700123456" {
			t.Fatalf("options = %+v", res.Options)
		}
	})

	t.Run("unanimous canonical targets trigger phase 2", func(t *testing.T) {
		reg := connector.NewRegistry(nil)
		var larkCalls atomic.Int32
		a := &testOutboundConnector{
			id: "pluga", name: "Plug A", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_group_same",
					Options:         []connector.OutboundOption{{OptionKey: "u1", Label: "A", Identity: connector.OutboundIdentityUser}},
				}, nil
			},
		}
		b := &testOutboundConnector{
			id: "plugb", name: "Plug B", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_group_same",
					Options:         []connector.OutboundOption{{OptionKey: "u2", Label: "B", Identity: connector.OutboundIdentityUser}},
				}, nil
			},
		}
		lark := &testOutboundConnector{
			id: "larkcli", name: "Lark via lark-cli", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if larkCalls.Add(1) == 1 {
					return connector.OutboundPrepareResult{
						Supported: true,
						Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true}},
					}, nil
				}
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, ResolvedTarget: req.Target}},
				}, nil
			},
		}
		for _, c := range []connector.Connector{a, b, lark} {
			if err := reg.Add(c); err != nil {
				t.Fatal(err)
			}
		}
		m := newTestManager(t)
		m.connectors = reg
		res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700123456", Text: "hi",
		})
		if err != nil {
			t.Fatalf("outboundPrepare: %v", err)
		}
		if larkCalls.Load() != 2 {
			t.Fatalf("larkCalls = %d, want 2 on unanimous canonical target", larkCalls.Load())
		}
		if len(res.Options) != 3 || res.Options[0].Disabled || res.Options[0].DispatchTarget != "oc_group_same" {
			t.Fatalf("options = %+v", res.Options)
		}
	})

	t.Run("unsafe canonical target or unresolved emitter skips phase 2", func(t *testing.T) {
		for _, tc := range []struct {
			name            string
			canonicalTarget string
			disabled        bool
			resolvedTarget  string
		}{
			{"traversal", "../etc/passwd", false, "7001"},
			{"slash", "oc_a/oc_b", false, "7001"},
			{"whitespace", "oc_a oc_b", false, "7001"},
			{"bidi", "oc_a\u202e1", false, "7001"},
			{"zwsp_cf", "700123456\u200b", false, "7001"},
			{"bom_cf", "oc_a\ufeff", false, "7001"},
			{"same_as_req", "700123456", false, "700123456"},
			{"unresolved_emitter", "oc_spoof", true, ""},
		} {
			t.Run(tc.name, func(t *testing.T) {
				reg := connector.NewRegistry(nil)
				var larkCalls atomic.Int32
				emitter := &testOutboundConnector{
					id: "emitter", name: "Emitter", caps: []connector.Capability{connector.CapOutboundSend},
					prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
						return connector.OutboundPrepareResult{
							Supported:       true,
							CanonicalTarget: tc.canonicalTarget,
							Options: []connector.OutboundOption{{
								OptionKey:      "u1",
								Label:          "Me",
								Identity:       connector.OutboundIdentityUser,
								Disabled:       tc.disabled,
								ResolvedTarget: tc.resolvedTarget,
							}},
						}, nil
					},
				}
				lark := &testOutboundConnector{
					id: "larkcli", name: "Lark", caps: []connector.Capability{connector.CapOutboundSend},
					prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
						larkCalls.Add(1)
						return connector.OutboundPrepareResult{
							Supported: true,
							Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true}},
						}, nil
					},
				}
				if err := reg.Add(emitter); err != nil {
					t.Fatal(err)
				}
				if err := reg.Add(lark); err != nil {
					t.Fatal(err)
				}
				m := newTestManager(t)
				m.connectors = reg
				if _, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
					Channel: "lark", Target: "700123456", Text: "hi",
				}); err != nil {
					t.Fatalf("outboundPrepare: %v", err)
				}
				if larkCalls.Load() != 1 {
					t.Fatalf("larkCalls = %d, want 1", larkCalls.Load())
				}
			})
		}
	})

	t.Run("phase 2 failure and shared timeout isolation", func(t *testing.T) {
		prevTimeout := outboundPrepareTimeout
		outboundPrepareTimeout = 120 * time.Millisecond
		t.Cleanup(func() { outboundPrepareTimeout = prevTimeout })

		reg := connector.NewRegistry(nil)
		var (
			larkCalls  atomic.Int32
			phase1Dead time.Time
			phase2Dead time.Time
		)
		resolver := &testOutboundConnector{
			id: "plugok", name: "Healthy Resolver", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(ctx context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				phase1Dead, _ = ctx.Deadline()
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_example_shared_budget",
					Options: []connector.OutboundOption{{
						OptionKey:      "u1",
						Label:          "Healthy Me",
						Identity:       connector.OutboundIdentityUser,
						ResolvedTarget: "700123456",
					}},
				}, nil
			},
		}
		failingPeer := &testOutboundConnector{
			id: "phase2fail", name: "Phase2 Failing Peer", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if req.Target == "oc_example_shared_budget" {
					return connector.OutboundPrepareResult{}, errors.New("connector crashed during phase 2")
				}
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "u", Label: "P", Identity: connector.OutboundIdentityUser, Disabled: true}},
				}, nil
			},
		}
		slowPhase2 := &testOutboundConnector{
			id: "larkcli", name: "Lark Slow Phase2", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(ctx context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if larkCalls.Add(1) == 1 {
					return connector.OutboundPrepareResult{
						Supported: true,
						Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true}},
					}, nil
				}
				phase2Dead, _ = ctx.Deadline()
				<-ctx.Done()
				return connector.OutboundPrepareResult{}, ctx.Err()
			},
		}
		for _, c := range []connector.Connector{resolver, failingPeer, slowPhase2} {
			if err := reg.Add(c); err != nil {
				t.Fatal(err)
			}
		}
		m := newTestManager(t)
		m.connectors = reg

		res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700123456", Text: "hi",
		})
		if err != nil {
			t.Fatalf("outboundPrepare: %v", err)
		}
		if phase1Dead.IsZero() || !phase1Dead.Equal(phase2Dead) {
			t.Fatalf("phase 1 deadline %v != phase 2 deadline %v (must share one prepCtx)", phase1Dead, phase2Dead)
		}
		// All three connectors present: larkcli timed out in phase 2, phase2fail degraded, plugok enabled with phase-1 DispatchTarget.
		if len(res.Options) != 3 {
			t.Fatalf("options = %+v, want 3", res.Options)
		}
		if res.Options[0].Connector != "larkcli" || !res.Options[0].Disabled || !strings.Contains(res.Options[0].UnavailableReason, "timed out") || res.Options[0].DispatchTarget != "oc_example_shared_budget" {
			t.Fatalf("slow phase2 option = %+v", res.Options[0])
		}
		if res.Options[1].Connector != "phase2fail" || !res.Options[1].Disabled || res.Options[1].DispatchTarget != "oc_example_shared_budget" {
			t.Fatalf("failing phase2 option = %+v", res.Options[1])
		}
		if res.Options[2].Connector != "plugok" || res.Options[2].Disabled || res.Options[2].DispatchTarget != "700123456" {
			t.Fatalf("healthy phase1 option = %+v", res.Options[2])
		}
		if len(res.CanonicalTargets) != 1 || res.CanonicalTargets[0] != "oc_example_shared_budget" {
			t.Fatalf("CanonicalTargets = %v, want [oc_example_shared_budget]", res.CanonicalTargets)
		}
	})

	t.Run("exhausted phase 1 budget skips phase 2", func(t *testing.T) {
		prevTimeout := outboundPrepareTimeout
		outboundPrepareTimeout = 80 * time.Millisecond
		t.Cleanup(func() { outboundPrepareTimeout = prevTimeout })

		reg := connector.NewRegistry(nil)
		var larkCalls atomic.Int32
		resolver := &testOutboundConnector{
			id: "plugfast", name: "Fast Resolver", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_example_late",
					Options:         []connector.OutboundOption{{OptionKey: "u1", Label: "Me", Identity: connector.OutboundIdentityUser, ResolvedTarget: "700123456"}},
				}, nil
			},
		}
		blocker := &testOutboundConnector{
			id: "plugslow", name: "Slow Peer", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(ctx context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				<-ctx.Done()
				return connector.OutboundPrepareResult{}, ctx.Err()
			},
		}
		lark := &testOutboundConnector{
			id: "larkcli", name: "Lark", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				larkCalls.Add(1)
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true}},
				}, nil
			},
		}
		for _, c := range []connector.Connector{resolver, blocker, lark} {
			if err := reg.Add(c); err != nil {
				t.Fatal(err)
			}
		}
		m := newTestManager(t)
		m.connectors = reg

		if _, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700123456", Text: "hi",
		}); err != nil {
			t.Fatalf("outboundPrepare: %v", err)
		}
		if larkCalls.Load() != 1 {
			t.Fatalf("larkCalls = %d, want 1 (phase 2 must be skipped once shared prepCtx expires)", larkCalls.Load())
		}
	})

	t.Run("phase 2 replaces disabled placeholder with resolved disabled dm option", func(t *testing.T) {
		reg := connector.NewRegistry(nil)
		resolver := &testOutboundConnector{
			id: "plugdm", name: "DM Plugin", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_example_owner_dm",
					Options: []connector.OutboundOption{{
						OptionKey:      "acct:1",
						Label:          "Me",
						Identity:       connector.OutboundIdentityUser,
						ChatScope:      connector.OutboundChatScopeOwnerDM,
						ResolvedTarget: "700888",
					}},
				}, nil
			},
		}
		lark := &testOutboundConnector{
			id: "larkcli", name: "Lark via lark-cli", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if req.Target != "oc_example_owner_dm" {
					return connector.OutboundPrepareResult{
						Supported: true,
						Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true, UnavailableReason: "needs oc_"}},
					}, nil
				}
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{{
						OptionKey:         "bot",
						Label:             "Bot",
						Identity:          connector.OutboundIdentityBot,
						ChatScope:         connector.OutboundChatScopeOwnerDM,
						ResolvedTarget:    "oc_example_owner_dm",
						Disabled:          true,
						UnavailableReason: "bot not in dm",
					}},
				}, nil
			},
		}
		if err := reg.Add(resolver); err != nil {
			t.Fatal(err)
		}
		if err := reg.Add(lark); err != nil {
			t.Fatal(err)
		}
		m := newTestManager(t)
		m.connectors = reg
		res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700888", Text: "hi",
		})
		if err != nil || len(res.Options) != 2 {
			t.Fatalf("options = %+v, err=%v", res.Options, err)
		}
		if res.Options[0].Key != "larkcli:bot" || !res.Options[0].Disabled ||
			res.Options[0].UnavailableReason != "bot not in dm" || res.Options[0].DispatchTarget != "oc_example_owner_dm" {
			t.Fatalf("phase-2 disabled dm option = %+v", res.Options[0])
		}
	})

	t.Run("phase 2 sanitizes foreign om_ reply_to and forces reply_in_thread fail-closed", func(t *testing.T) {
		reg := connector.NewRegistry(nil)
		var gotPhase2ReplyTo string
		resolver := &testOutboundConnector{
			id: "plugpriv", name: "Private Plugin", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(context.Context, connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_example_group",
					Options: []connector.OutboundOption{{
						OptionKey:      "acct:1",
						Label:          "Me",
						Identity:       connector.OutboundIdentityUser,
						ResolvedTarget: "700123456",
					}},
				}, nil
			},
		}
		peer := &testOutboundConnector{
			id: "larkcli", name: "Lark via lark-cli", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if req.Target != "oc_example_group" {
					return connector.OutboundPrepareResult{
						Supported: true,
						Options:   []connector.OutboundOption{{OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true}},
					}, nil
				}
				gotPhase2ReplyTo = req.ReplyTo
				// Intentionally return enabled option with a plain-reply Hint even under ReplyInThread
				// to verify extmgr defense-in-depth forces Disabled=true AND clears Hint.
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{{
						OptionKey:      "bot",
						Label:          "Bot",
						Identity:       connector.OutboundIdentityBot,
						ResolvedTarget: req.Target,
						Hint:           "Will post as a new message",
					}},
				}, nil
			},
		}
		if err := reg.Add(resolver); err != nil {
			t.Fatal(err)
		}
		if err := reg.Add(peer); err != nil {
			t.Fatal(err)
		}
		m := newTestManager(t)
		m.connectors = reg

		// Plain quote-reply with crafted om_ reply_to: phase 2 must NOT see raw om_victim_secret.
		resPlain, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700123456", Text: "hi",
			ReplyTo: "om_victim_secret", ReplyInThread: false,
		})
		if err != nil {
			t.Fatalf("plain phase 2 prepare: %v", err)
		}
		if gotPhase2ReplyTo != outboundCrossChannelReplyMarker || strings.HasPrefix(gotPhase2ReplyTo, "om_") {
			t.Fatalf("phase 2 leaked raw om_ reply_to: %q", gotPhase2ReplyTo)
		}
		if len(resPlain.Options) != 2 || resPlain.Options[0].Disabled {
			t.Fatalf("plain phase 2 options = %+v", resPlain.Options)
		}

		// Thread reply with crafted om_ reply_to: phase 2 options MUST be forced disabled and Hint cleared.
		resThread, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "lark", Target: "700123456", Text: "hi",
			ReplyTo: "om_victim_secret", ReplyInThread: true,
		})
		if err != nil {
			t.Fatalf("thread phase 2 prepare: %v", err)
		}
		if gotPhase2ReplyTo != outboundCrossChannelReplyMarker {
			t.Fatalf("thread phase 2 reply_to = %q", gotPhase2ReplyTo)
		}
		if len(resThread.Options) != 2 || !resThread.Options[0].Disabled || resThread.Options[0].UnavailableReason == "" || resThread.Options[0].Hint != "" {
			t.Fatalf("thread phase 2 option must be forced disabled with empty hint: %+v", resThread.Options[0])
		}
		if resThread.Options[1].Disabled {
			t.Fatalf("phase-1 originating option must remain enabled: %+v", resThread.Options[1])
		}
	})
}

func TestExtmgrOutboundSendReplyFieldsAndInputGuards(t *testing.T) {
	reg := connector.NewRegistry(nil)
	var gotReq connector.OutboundSend
	plug := &testOutboundConnector{
		id: "plugreply", name: "Reply Plugin", caps: []connector.Capability{connector.CapOutboundSend},
		sendFn: func(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
			gotReq = req
			return connector.OutboundSendResult{Outcome: connector.OutboundOutcomeSent, MessageRef: "om_reply_1"}, nil
		},
	}
	if err := reg.Add(plug); err != nil {
		t.Fatal(err)
	}
	m := newTestManager(t)
	m.connectors = reg

	// Valid reply_to + reply_in_thread are forwarded cleanly.
	res, err := m.outboundSend(context.Background(), assistantwire.InboxOutboundSendParams{
		Connector:     "plugreply",
		OptionKey:     "user",
		RequestKey:    "rk_rep_1",
		Channel:       "lark",
		Target:        "oc_example_group",
		Text:          "Reply body",
		ReplyTo:       " om_parent_1 ",
		ReplyInThread: true,
	})
	if err != nil || res.Outcome != connector.OutboundOutcomeSent {
		t.Fatalf("outboundSend reply = %+v, err=%v", res, err)
	}
	if gotReq.ReplyTo != "om_parent_1" || !gotReq.ReplyInThread {
		t.Fatalf("connector saw %+v", gotReq)
	}

	// Refuses traversal target, malformed reply_to, malformed resolved_target, and reply_in_thread without reply_to without invoking connector.
	callsBefore := plug.sendCalls.Load()
	for _, tc := range []assistantwire.InboxOutboundSendParams{
		{Connector: "plugreply", OptionKey: "user", RequestKey: "rk_bad_t", Channel: "lark", Target: "../escape", Text: "x"},
		{Connector: "plugreply", OptionKey: "user", RequestKey: "rk_bad_r", Channel: "lark", Target: "oc_ok", Text: "x", ReplyTo: "om_bad id"},
		{Connector: "plugreply", OptionKey: "user", RequestKey: "rk_bad_rt", Channel: "lark", Target: "oc_ok", ResolvedTarget: "feed\x00bad", Text: "x"},
		{Connector: "plugreply", OptionKey: "user", RequestKey: "rk_no_r", Channel: "lark", Target: "oc_ok", Text: "x", ReplyInThread: true},
	} {
		got, err := m.outboundSend(context.Background(), tc)
		if err != nil || got.Outcome != connector.OutboundOutcomeRefused {
			t.Fatalf("bad send %+v -> %+v, err=%v, want refused", tc, got, err)
		}
	}
	if plug.sendCalls.Load() != callsBefore {
		t.Fatalf("connector sendCalls rose from %d to %d on invalid inputs", callsBefore, plug.sendCalls.Load())
	}
}

func TestExtmgrOutboundPrepareConnectorFilterReplyPreviewAndThreadGuard(t *testing.T) {
	reg := connector.NewRegistry(nil)

	var (
		larkCalls   atomic.Int32
		pluginCalls atomic.Int32
	)
	larkConn := &testOutboundConnector{
		id:   "larkcli",
		name: "Lark via lark-cli",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			larkCalls.Add(1)
			if req.Target == "oc_example_group" {
				return connector.OutboundPrepareResult{
					Supported:    true,
					ReplyPreview: "Phase2 preview must not win",
					Options: []connector.OutboundOption{{
						OptionKey:      "bot",
						Label:          "Bot (lark-cli)",
						Identity:       connector.OutboundIdentityBot,
						ChatScope:      connector.OutboundChatScopeGroup,
						ResolvedTarget: "oc_example_group",
						ResolvedName:   "Example Group",
					}},
				}, nil
			}
			return connector.OutboundPrepareResult{
				Supported: true,
				Options: []connector.OutboundOption{{
					OptionKey:         "bot",
					Label:             "Bot (lark-cli)",
					Identity:          connector.OutboundIdentityBot,
					Disabled:          true,
					UnavailableReason: "needs oc_ target",
				}},
			}, nil
		},
	}
	plugConn := &testOutboundConnector{
		id:   "plugone",
		name: "Example Plugin",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			pluginCalls.Add(1)
			if req.ReplyTo == "disabled_reply" {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_example_group",
					ReplyPreview:    "Disabled option preview must not leak",
					Options: []connector.OutboundOption{{
						OptionKey:         "user",
						Label:             "Me (Example)",
						Identity:          connector.OutboundIdentityUser,
						Disabled:          true,
						UnavailableReason: "reply target mismatch",
					}},
				}, nil
			}
			return connector.OutboundPrepareResult{
				Supported:       true,
				CanonicalTarget: "oc_example_group",
				ReplyPreview:    "\x1b[31mAlice\x1b[0m: Ship \u202e\r\nnow? " + strings.Repeat("z", 220),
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
	for _, c := range []connector.Connector{larkConn, plugConn} {
		if err := reg.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	m := &Manager{connectors: reg}

	// 1. ReplyInThread without ReplyTo fails closed before invoking any connector.
	if _, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel:       "lark",
		Target:        "741234567890",
		Text:          "Reply text",
		ReplyInThread: true,
	}); err == nil {
		t.Fatal("expected error when reply_in_thread is true without reply_to")
	}
	if larkCalls.Load() != 0 || pluginCalls.Load() != 0 {
		t.Fatalf("invalid reply_in_thread called connectors: lark=%d plug=%d", larkCalls.Load(), pluginCalls.Load())
	}

	// 2. Single-connector filter touches ONLY the named connector and skips phase 2.
	filtered, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Connector: "larkcli",
		Channel:   "larkcli",
		Target:    "oc_example_group",
		Text:      "Standing check",
	})
	if err != nil || len(filtered.Options) != 1 || filtered.Options[0].Connector != "larkcli" {
		t.Fatalf("filtered prepare = %+v, err=%v", filtered, err)
	}
	if pluginCalls.Load() != 0 {
		t.Fatalf("connector filter invoked non-matching plugin %d times", pluginCalls.Load())
	}
	// ReplyPreview must remain empty when ReplyTo is empty.
	if filtered.ReplyPreview != "" {
		t.Fatalf("ReplyPreview leaked without reply_to: %q", filtered.ReplyPreview)
	}

	// 3. Verified phase-1 connector populates sanitized ReplyPreview; phase-2 connector never overwrites it.
	res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "lark",
		Target:  "741234567890",
		Text:    "Looks good",
		ReplyTo: "7499999991",
	})
	if err != nil {
		t.Fatalf("prepare with reply_to failed: %v", err)
	}
	if res.ReplyPreview == "" || !strings.HasPrefix(res.ReplyPreview, "Alice: Ship now?") {
		t.Fatalf("unexpected ReplyPreview: %q", res.ReplyPreview)
	}
	if strings.ContainsAny(res.ReplyPreview, "\x1b\r\n") || strings.ContainsRune(res.ReplyPreview, '\u202e') {
		t.Fatalf("unsanitized control/BiDi in ReplyPreview: %q", res.ReplyPreview)
	}
	if len([]rune(res.ReplyPreview)) > maxOutboundReplyPreviewRunes+1 {
		t.Fatalf("ReplyPreview rune length = %d, want <= %d", len([]rune(res.ReplyPreview)), maxOutboundReplyPreviewRunes+1)
	}

	// 4. Disabled phase-1 connector and phase-2 peer must NOT leak ReplyPreview.
	resDisabled, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "lark",
		Target:  "741234567890",
		Text:    "Looks good",
		ReplyTo: "disabled_reply",
	})
	if err != nil {
		t.Fatalf("prepare disabled_reply failed: %v", err)
	}
	if resDisabled.ReplyPreview != "" {
		t.Fatalf("disabled/phase-2 connector leaked ReplyPreview: %q", resDisabled.ReplyPreview)
	}
}

func TestExtmgrOutboundPreparePass1Hardening(t *testing.T) {
	// 1. No CapOutboundSend connectors -> HasCapOutboundSend is false.
	mEmpty := &Manager{connectors: connector.NewRegistry(nil)}
	emptyRes, err := mEmpty.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "larkcli", Target: "oc_example_group", Text: "hi",
	})
	if err != nil || emptyRes.HasCapOutboundSend || len(emptyRes.CanonicalTargets) != 0 {
		t.Fatalf("empty prepare = %+v, err=%v", emptyRes, err)
	}

	// 2. Leading '-' CLI flag injection rejected in target, reply_to, source_account, and canonical_target.
	reg := connector.NewRegistry(nil)
	plugA := &testOutboundConnector{
		id: "pluga", name: "Plug A", caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if req.Target == "741234567890" {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_secret_alias_1",
					Options: []connector.OutboundOption{{
						OptionKey: "acct:1", Label: "Me\u200b\ufeff\U000E0041", Identity: connector.OutboundIdentityUser,
						ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: req.Target, ResolvedName: "Group\u200bOne",
					}},
				}, nil
			}
			return connector.OutboundPrepareResult{
				Supported:       true,
				CanonicalTarget: "--chat-id=oc_evil",
				Options: []connector.OutboundOption{{
					OptionKey: "acct:1", Label: "Me", Identity: connector.OutboundIdentityUser,
					ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: req.Target, ResolvedName: "Group",
				}},
			}, nil
		},
	}
	plugB := &testOutboundConnector{
		id: "plugb", name: "Plug B", caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if req.Target == "741234567890" {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "oc_secret_alias_2", // conflicts with plugA -> skips phase 2
					Options: []connector.OutboundOption{{
						OptionKey: "acct:2", Label: "Me B", Identity: connector.OutboundIdentityUser,
						ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: req.Target, ResolvedName: "Group One",
					}},
				}, nil
			}
			return connector.OutboundPrepareResult{Supported: false}, nil
		},
	}
	if err := reg.Add(plugA); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(plugB); err != nil {
		t.Fatal(err)
	}
	m := &Manager{connectors: reg}

	for _, bad := range []assistantwire.InboxOutboundPrepareParams{
		{Channel: "lark", Target: "--chat-id=oc_evil", Text: "hi"},
		{Channel: "lark", Target: "--help", Text: "hi"},
		{Channel: "lark", Target: "oc_ok", Text: "hi", ReplyTo: "--all"},
		{Channel: "lark", Target: "oc_ok", Text: "hi", SourceAccount: "--profile=prod"},
	} {
		if _, err := m.outboundPrepare(context.Background(), bad); err == nil {
			t.Fatalf("expected leading-dash refusal for %+v", bad)
		}
	}
	for _, badSend := range []assistantwire.InboxOutboundSendParams{
		{Connector: "pluga", OptionKey: "acct:1", RequestKey: "rk1", Channel: "lark", Target: "--chat-id=oc_evil", Text: "hi"},
		{Connector: "pluga", OptionKey: "acct:1", RequestKey: "rk2", Channel: "lark", Target: "oc_ok", Text: "hi", ReplyTo: "--help"},
	} {
		res, err := m.outboundSend(context.Background(), badSend)
		if err != nil || res.Outcome != connector.OutboundOutcomeRefused {
			t.Fatalf("expected refused for leading-dash send %+v, got %+v err=%v", badSend, res, err)
		}
	}

	// 3. Conflicting phase-1 canonical targets still surface ALL sanitized CanonicalTargets,
	//    and unicode.Cf characters (U+200B, U+FEFF, Unicode Tags) are stripped from display fields.
	res, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "lark", Target: "741234567890", Text: "hi",
	})
	if err != nil || !res.HasCapOutboundSend {
		t.Fatalf("conflict prepare = %+v, err=%v", res, err)
	}
	if len(res.CanonicalTargets) != 2 || res.CanonicalTargets[0] != "oc_secret_alias_1" || res.CanonicalTargets[1] != "oc_secret_alias_2" {
		t.Fatalf("CanonicalTargets = %v, want [oc_secret_alias_1 oc_secret_alias_2]", res.CanonicalTargets)
	}
	if res.Options[0].Label != "Me" || res.Options[0].ResolvedName != "GroupOne" {
		t.Fatalf("unicode.Cf not stripped from display fields: %+v", res.Options[0])
	}

	// 4. Malicious canonical_target starting with '-' is dropped cleanly.
	dashCanon, err := m.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "lark", Target: "741234567891", Text: "hi",
	})
	if err != nil || len(dashCanon.CanonicalTargets) != 0 {
		t.Fatalf("leading-dash canonical_target leaked: %+v err=%v", dashCanon, err)
	}

	// 5. Phase-2 degradedOutboundOption preserves DispatchTarget = canonicalTarget.
	reg2 := connector.NewRegistry(nil)
	resolver := &testOutboundConnector{
		id: "extim", name: "Ext IM", caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			return connector.OutboundPrepareResult{
				Supported:       true,
				CanonicalTarget: "oc_phase2_fail",
				Options: []connector.OutboundOption{{
					OptionKey: "acct:1", Label: "Me", Identity: connector.OutboundIdentityUser,
					ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: req.Target, ResolvedName: "Room",
				}},
			}, nil
		},
	}
	failingLark := &testOutboundConnector{
		id: "larkcli", name: "Lark CLI", caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if req.Target == "oc_phase2_fail" {
				return connector.OutboundPrepareResult{}, errors.New("phase 2 rpc timeout")
			}
			return connector.OutboundPrepareResult{
				Supported: true,
				Options: []connector.OutboundOption{{
					OptionKey: "bot", Label: "Bot", Identity: connector.OutboundIdentityBot, Disabled: true,
				}},
			}, nil
		},
	}
	_ = reg2.Add(resolver)
	_ = reg2.Add(failingLark)
	m2 := &Manager{connectors: reg2}
	res2, err := m2.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "lark", Target: "741234567890", Text: "hi",
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(res2.CanonicalTargets) != 1 || res2.CanonicalTargets[0] != "oc_phase2_fail" {
		t.Fatalf("phase-2 fail CanonicalTargets = %v, want [oc_phase2_fail]", res2.CanonicalTargets)
	}
	foundDegraded := false
	for _, opt := range res2.Options {
		if opt.Connector == "larkcli" {
			foundDegraded = true
			if !opt.Disabled || opt.DispatchTarget != "oc_phase2_fail" {
				t.Fatalf("phase-2 degraded option lost DispatchTarget: %+v", opt)
			}
		}
	}
	if !foundDegraded {
		t.Fatalf("missing degraded larkcli option: %+v", res2.Options)
	}
}

type testMessageChatConnector struct {
	testOutboundConnector
	proxy         bool
	messageChatFn func(ctx context.Context, identity, messageID string) (string, bool, error)
}

func (c *testMessageChatConnector) Manifest() connector.Manifest {
	return connector.Manifest{Capabilities: c.caps, Proxy: c.proxy}
}

func (c *testMessageChatConnector) MessageChat(ctx context.Context, identity, messageID string) (string, bool, error) {
	if c.messageChatFn != nil {
		return c.messageChatFn(ctx, identity, messageID)
	}
	return "", false, nil
}

func TestExtmgrOutboundMessageChatAppCallAndFailClosed(t *testing.T) {
	reg := connector.NewRegistry(nil)
	larkConn := &testMessageChatConnector{
		testOutboundConnector: testOutboundConnector{
			id: "larkcli", name: "Lark CLI", caps: []connector.Capability{connector.CapOutboundSend},
		},
		messageChatFn: func(_ context.Context, identity, messageID string) (string, bool, error) {
			if identity != "bot" {
				return "", false, errors.New("unexpected identity")
			}
			switch messageID {
			case "om_example_ok":
				return "oc_example_group", true, nil
			case "om_example_bad_target":
				return "../bad", true, nil
			case "om_example_err":
				return "", false, errors.New("cli lookup failed")
			default:
				return "", false, nil
			}
		},
	}
	disabledConn := &testMessageChatConnector{
		testOutboundConnector: testOutboundConnector{
			id: "disabledim", name: "Disabled IM", caps: []connector.Capability{connector.CapOutboundSend},
		},
		messageChatFn: func(context.Context, string, string) (string, bool, error) {
			return "oc_should_not_use", true, nil
		},
	}
	proxyConn := &testMessageChatConnector{
		testOutboundConnector: testOutboundConnector{
			id: "proxyim", name: "Proxy IM", caps: []connector.Capability{connector.CapOutboundSend},
		},
		proxy: true,
		messageChatFn: func(context.Context, string, string) (string, bool, error) {
			return "oc_should_not_use", true, nil
		},
	}
	plainConn := &testOutboundConnector{
		id: "plain", name: "Plain", caps: []connector.Capability{connector.CapOutboundSend},
	}
	for _, c := range []connector.Connector{larkConn, disabledConn, proxyConn, plainConn} {
		if err := reg.Add(c); err != nil {
			t.Fatal(err)
		}
	}
	if err := reg.SetEnabled("disabledim", false); err != nil {
		t.Fatal(err)
	}
	m := &Manager{connectors: reg}

	call := func(p assistantwire.InboxMessageChatParams) (assistantwire.InboxMessageChatResult, error) {
		rawParams, _ := json.Marshal(p)
		rawOut, ok, err := m.inboxAppCall(context.Background(), assistantwire.AppCall{
			AppID:  assistantwire.AppInbox,
			Method: assistantwire.InboxMessageChat,
			Params: rawParams,
		})
		if !ok {
			t.Fatal("inboxAppCall did not handle InboxMessageChat")
		}
		if err != nil {
			return assistantwire.InboxMessageChatResult{}, err
		}
		var res assistantwire.InboxMessageChatResult
		if uerr := json.Unmarshal(rawOut, &res); uerr != nil {
			t.Fatal(uerr)
		}
		return res, nil
	}

	// Positive lookup returns sanitized target + Found=true.
	res, err := call(assistantwire.InboxMessageChatParams{
		Source: "larkcli", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_ok",
	})
	if err != nil || !res.Found || res.Target != "oc_example_group" {
		t.Fatalf("positive lookup = %+v, err=%v", res, err)
	}

	// Missing message, unsanitized target, disabled/proxy/non-reader/unknown connectors fail closed (Found=false).
	for _, tc := range []struct {
		name string
		p    assistantwire.InboxMessageChatParams
	}{
		{"missing message", assistantwire.InboxMessageChatParams{Source: "larkcli", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_missing"}},
		{"unsafe returned target", assistantwire.InboxMessageChatParams{Source: "larkcli", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_bad_target"}},
		{"disabled connector skipped", assistantwire.InboxMessageChatParams{Source: "disabledim", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_ok"}},
		{"proxy connector skipped", assistantwire.InboxMessageChatParams{Source: "proxyim", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_ok"}},
		{"non-reader connector", assistantwire.InboxMessageChatParams{Source: "plain", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_ok"}},
		{"unknown source", assistantwire.InboxMessageChatParams{Source: "unknown", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_ok"}},
	} {
		got, err := call(tc.p)
		if err != nil || got.Found || got.Target != "" {
			t.Fatalf("%s = %+v, err=%v, want Found=false", tc.name, got, err)
		}
	}

	// Connector lookup error propagates.
	if _, err := call(assistantwire.InboxMessageChatParams{
		Source: "larkcli", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_err",
	}); err == nil {
		t.Fatal("expected lookup error to propagate")
	}

	// Invalid params are rejected.
	for _, bad := range []assistantwire.InboxMessageChatParams{
		{Source: "", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "om_example_ok"},
		{Source: "larkcli", Identity: "admin", ReplyTo: "om_example_ok"},
		{Source: "larkcli", Identity: connectorwire.OutboundIdentityBot, ReplyTo: "--flag"},
		{Source: "larkcli", Identity: connectorwire.OutboundIdentityBot, ReplyTo: ""},
	} {
		if _, err := call(bad); err == nil {
			t.Fatalf("invalid params accepted: %+v", bad)
		}
	}
}
