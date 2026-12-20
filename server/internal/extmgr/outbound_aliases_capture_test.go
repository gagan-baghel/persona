package extmgr

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connector"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/proto"
)

type aliasCaptureStore struct {
	*sentClaimStore
	mu    sync.Mutex
	edges []db.OutboundTargetAlias
}

func newAliasCaptureStore() *aliasCaptureStore {
	return &aliasCaptureStore{sentClaimStore: newSentClaimStore()}
}

func (s *aliasCaptureStore) UpsertOutboundTargetAlias(_ context.Context, edge db.OutboundTargetAlias) (connectorwire.AliasStatus, bool, error) {
	canon, err := db.CanonicalizeOutboundTargetAlias(edge)
	if err != nil {
		return "", false, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.edges = append(s.edges, canon)
	return connectorwire.AliasStatusActive, false, nil
}

func (s *aliasCaptureStore) captured() []db.OutboundTargetAlias {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]db.OutboundTargetAlias, len(s.edges))
	copy(out, s.edges)
	return out
}

func TestOutboundTargetAliasCapturePrepareCanonicalAndResolvedSymmetry(t *testing.T) {
	st := newAliasCaptureStore()
	reg := connector.NewRegistry(nil)

	connA := &testOutboundConnector{
		id:   "chata",
		name: "Chat A",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			switch req.Target {
			case "feed_100":
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "canon_grp_1",
					Options: []connector.OutboundOption{{
						OptionKey: "acct:1:user",
						Label:     "Account 1",
						Identity:  connector.OutboundIdentityUser,
						ChatScope: connector.OutboundChatScopeGroup,
					}},
				}, nil
			case "canon_grp_1":
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{{
						OptionKey:      "acct:1:user",
						Label:          "Account 1",
						Identity:       connector.OutboundIdentityUser,
						ChatScope:      connector.OutboundChatScopeGroup,
						ResolvedTarget: "feed_100",
					}},
				}, nil
			default:
				return connector.OutboundPrepareResult{Supported: true}, nil
			}
		},
	}
	connB := &testOutboundConnector{
		id:   "chatb",
		name: "Chat B",
		caps: []connector.Capability{connector.CapOutboundSend},
		prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
			if req.Target == "canon_grp_1" {
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{{
						OptionKey: "bot",
						Label:     "Bot",
						Identity:  connector.OutboundIdentityBot,
						ChatScope: connector.OutboundChatScopeGroup,
					}},
				}, nil
			}
			return connector.OutboundPrepareResult{Supported: true}, nil
		},
	}
	if err := reg.Add(connA); err != nil {
		t.Fatal(err)
	}
	if err := reg.Add(connB); err != nil {
		t.Fatal(err)
	}

	h := &Manager{connectors: reg, store: st}

	// Forward prepare (Phase 1 -> Phase 2 canonical_target): captures prepare_canonical with account_scope="1".
	if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel:       "chata",
		Target:        "feed_100",
		SourceAccount: "1",
		Text:          "hello",
	}); err != nil {
		t.Fatalf("forward prepare: %v", err)
	}
	edges := st.captured()
	if len(edges) != 1 {
		t.Fatalf("forward edges = %+v, want 1", edges)
	}
	e1 := edges[0]
	if e1.AccountScope != "1" || e1.Kind != connectorwire.TargetKindGroup || e1.EvidenceSource != connectorwire.AliasEvidencePrepareCanonical ||
		e1.Left.Connector != "chata" || e1.Left.Target != "feed_100" || e1.Right.Connector != "chatb" || e1.Right.Target != "canon_grp_1" {
		t.Fatalf("unexpected forward edge: %+v", e1)
	}

	// Reverse prepare (Phase 1 cross-connector resolved_target, empty SourceAccount):
	// single explicit account acct:1 yields the EXACT SAME canonical (account_scope, kind, left, right)!
	if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
		Channel: "chatb",
		Target:  "canon_grp_1",
		Text:    "hello back",
	}); err != nil {
		t.Fatalf("reverse prepare: %v", err)
	}
	edges = st.captured()
	if len(edges) != 2 {
		t.Fatalf("edges after reverse = %+v, want 2", edges)
	}
	e2 := edges[1]
	if e2.AccountScope != e1.AccountScope || e2.Kind != e1.Kind || e2.Left != e1.Left || e2.Right != e1.Right ||
		e2.EvidenceSource != connectorwire.AliasEvidencePrepareResolved {
		t.Fatalf("reverse edge did not canonicalize identically to forward edge:\nforward: %+v\nreverse: %+v", e1, e2)
	}
}

func TestOutboundTargetAliasCaptureFailClosedCases(t *testing.T) {
	t.Run("ambiguous multi-account without source_account is skipped", func(t *testing.T) {
		st := newAliasCaptureStore()
		reg := connector.NewRegistry(nil)
		if err := reg.Add(&testOutboundConnector{
			id: "chata", name: "A", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{
						{OptionKey: "acct:1:user", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: "feed_1"},
						{OptionKey: "acct:2:user", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: "feed_2"},
					},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		if err := reg.Add(&testOutboundConnector{
			id: "chatb", name: "B", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "bot", Identity: connector.OutboundIdentityBot, ChatScope: connector.OutboundChatScopeGroup}},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		h := &Manager{connectors: reg, store: st}
		if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "chatb", Target: "canon_shared", Text: "hi",
		}); err != nil {
			t.Fatal(err)
		}
		if got := st.captured(); len(got) != 0 {
			t.Fatalf("ambiguous multi-account captured alias: %+v", got)
		}
	})

	t.Run("user_p2p vs bot_p2p mismatch and unknown chat scope fail closed", func(t *testing.T) {
		for _, tc := range []struct {
			name   string
			scopeA connectorwire.OutboundChatScope
			scopeB connectorwire.OutboundChatScope
		}{
			{"user_dm vs bot_dm", connectorwire.OutboundChatScopeOwnerDM, connectorwire.OutboundChatScopeBotDM},
			{"unknown scope on A", connectorwire.OutboundChatScopeUnknown, connectorwire.OutboundChatScopeGroup},
			{"unknown scope on B", connectorwire.OutboundChatScopeGroup, connectorwire.OutboundChatScopeUnknown},
		} {
			t.Run(tc.name, func(t *testing.T) {
				st := newAliasCaptureStore()
				reg := connector.NewRegistry(nil)
				if err := reg.Add(&testOutboundConnector{
					id: "chata", name: "A", caps: []connector.Capability{connector.CapOutboundSend},
					prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
						return connector.OutboundPrepareResult{
							Supported:       true,
							CanonicalTarget: "canon_1",
							Options:         []connector.OutboundOption{{OptionKey: "user", Identity: connector.OutboundIdentityUser, ChatScope: tc.scopeA}},
						}, nil
					},
				}); err != nil {
					t.Fatal(err)
				}
				if err := reg.Add(&testOutboundConnector{
					id: "chatb", name: "B", caps: []connector.Capability{connector.CapOutboundSend},
					prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
						if req.Target != "canon_1" {
							return connector.OutboundPrepareResult{Supported: true}, nil
						}
						return connector.OutboundPrepareResult{
							Supported: true,
							Options:   []connector.OutboundOption{{OptionKey: "bot", Identity: connector.OutboundIdentityBot, ChatScope: tc.scopeB}},
						}, nil
					},
				}); err != nil {
					t.Fatal(err)
				}
				h := &Manager{connectors: reg, store: st}
				if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
					Channel: "chata", Target: "feed_x", Text: "hi",
				}); err != nil {
					t.Fatal(err)
				}
				if got := st.captured(); len(got) != 0 {
					t.Fatalf("%s captured alias: %+v", tc.name, got)
				}
			})
		}
	})

	t.Run("send_receipt captures conversation alias and rejects unknown scope or conflicting accounts", func(t *testing.T) {
		st := newAliasCaptureStore()
		reg := connector.NewRegistry(nil)
		if err := reg.Add(&testOutboundConnector{
			id: "chatc", name: "C", caps: []connector.Capability{connector.CapOutboundSend},
			sendFn: func(_ context.Context, req connector.OutboundSend) (connector.OutboundSendResult, error) {
				return connector.OutboundSendResult{
					Outcome:    connector.OutboundOutcomeSent,
					MessageRef: "msg_1",
					Target: map[string]string{
						"conversation": "conv_canonical_9",
					},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		h := &Manager{connectors: reg, store: st}

		// Valid ChatScope + acct:7 option key -> records send_receipt alias under account_scope="7".
		res, err := h.outboundSend(context.Background(), assistantwire.InboxOutboundSendParams{
			Connector:  "chatc",
			OptionKey:  "acct:7:user",
			RequestKey: "req-1",
			Channel:    "chatc",
			Target:     "recipient_alice",
			Text:       "hello",
			ChatScope:  connectorwire.OutboundChatScopeOwnerDM,
		})
		if err != nil || res.Outcome != connectorwire.OutboundOutcomeSent {
			t.Fatalf("send = %+v err=%v", res, err)
		}
		edges := st.captured()
		if len(edges) != 1 || edges[0].AccountScope != "7" || edges[0].Kind != connectorwire.TargetKindUserP2P ||
			edges[0].EvidenceSource != connectorwire.AliasEvidenceSendReceipt {
			t.Fatalf("unexpected send_receipt edge: %+v", edges)
		}

		// Unknown ChatScope -> fails closed (no alias recorded).
		if _, err := h.outboundSend(context.Background(), assistantwire.InboxOutboundSendParams{
			Connector:  "chatc",
			OptionKey:  "acct:7:user",
			RequestKey: "req-2",
			Channel:    "chatc",
			Target:     "recipient_bob",
			Text:       "hello",
			ChatScope:  connectorwire.OutboundChatScopeUnknown,
		}); err != nil {
			t.Fatal(err)
		}
		if len(st.captured()) != 1 {
			t.Fatalf("unknown ChatScope should not capture alias: %+v", st.captured())
		}

		// Conflicting AccountScope ("8") vs OptionKey ("acct:7:user") -> fails closed.
		if _, err := h.outboundSend(context.Background(), assistantwire.InboxOutboundSendParams{
			Connector:    "chatc",
			OptionKey:    "acct:7:user",
			RequestKey:   "req-3",
			Channel:      "chatc",
			Target:       "recipient_carol",
			Text:         "hello",
			AccountScope: "8",
			ChatScope:    connectorwire.OutboundChatScopeOwnerDM,
		}); err != nil {
			t.Fatal(err)
		}
		if len(st.captured()) != 1 {
			t.Fatalf("conflicting account scopes should not capture alias: %+v", st.captured())
		}

		// Forged peer_connector, mismatched target_kind, and spoofed account_scope from untrusted plugin
		// receipt MUST ALL be rejected fail-closed (never trust plugin receipt over server-verified scope)!
		for _, tc := range []struct {
			name   string
			target map[string]string
			optKey string
			acct   string
		}{
			{
				name:   "forged peer_connector",
				optKey: "acct:7:user",
				target: map[string]string{"conversation": "conv_forged_peer", "peer_connector": "other_conn"},
			},
			{
				name:   "mismatched target_kind",
				optKey: "acct:7:user",
				target: map[string]string{"conversation": "conv_bad_kind", "target_kind": "group"},
			},
			{
				name:   "spoofed account_scope when server scope is default",
				optKey: "user",
				target: map[string]string{"conversation": "conv_spoof_acct", "account_scope": "victim_acct"},
			},
		} {
			t.Run(tc.name, func(t *testing.T) {
				stCase := newAliasCaptureStore()
				regCase := connector.NewRegistry(nil)
				if err := regCase.Add(&testOutboundConnector{
					id: "chatc", name: "C", caps: []connector.Capability{connector.CapOutboundSend},
					sendFn: func(_ context.Context, _ connector.OutboundSend) (connector.OutboundSendResult, error) {
						return connector.OutboundSendResult{
							Outcome:    connector.OutboundOutcomeSent,
							MessageRef: "msg_forged",
							Target:     tc.target,
						}, nil
					},
				}); err != nil {
					t.Fatal(err)
				}
				hCase := &Manager{connectors: regCase, store: stCase}
				if _, err := hCase.outboundSend(context.Background(), assistantwire.InboxOutboundSendParams{
					Connector:    "chatc",
					OptionKey:    tc.optKey,
					RequestKey:   "req-forged-" + tc.name,
					Channel:      "chatc",
					Target:       "recipient_target",
					Text:         "hello",
					AccountScope: tc.acct,
					ChatScope:    connectorwire.OutboundChatScopeOwnerDM,
				}); err != nil {
					t.Fatal(err)
				}
				if got := stCase.captured(); len(got) != 0 {
					t.Fatalf("%s captured alias: %+v", tc.name, got)
				}
			})
		}
	})

	t.Run("plain multi-account option keys without acct prefix fail closed when source_account empty and resolve when set", func(t *testing.T) {
		st := newAliasCaptureStore()
		reg := connector.NewRegistry(nil)
		if err := reg.Add(&testOutboundConnector{
			id: "chata", name: "A", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported: true,
					Options: []connector.OutboundOption{
						{OptionKey: "work", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: "feed_work"},
						{OptionKey: "personal", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeGroup, ResolvedTarget: "feed_personal"},
					},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		if err := reg.Add(&testOutboundConnector{
			id: "chatb", name: "B", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "bot", Identity: connector.OutboundIdentityBot, ChatScope: connector.OutboundChatScopeGroup}},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		h := &Manager{connectors: reg, store: st}

		// Empty SourceAccount with multiple plain user options ("work", "personal") -> MUST fail closed (NOT "default")!
		if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "chatb", Target: "canon_plain", Text: "hi",
		}); err != nil {
			t.Fatal(err)
		}
		if got := st.captured(); len(got) != 0 {
			t.Fatalf("multi-account plain keys collapsed to default: %+v", got)
		}

		// Explicit SourceAccount="work" selects ONLY the "work" option and records account_scope="work"!
		if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "chatb", Target: "canon_plain", SourceAccount: "work", Text: "hi",
		}); err != nil {
			t.Fatal(err)
		}
		got := st.captured()
		if len(got) != 1 || got[0].AccountScope != "work" || got[0].Left.Target != "feed_work" || got[0].Right.Target != "canon_plain" {
			t.Fatalf("explicit plain account edge = %+v", got)
		}
	})

	t.Run("capture point 1 uses resolved chat target when input target is a non-chat recipient", func(t *testing.T) {
		st := newAliasCaptureStore()
		reg := connector.NewRegistry(nil)
		if err := reg.Add(&testOutboundConnector{
			id: "chata", name: "A", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, _ connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				return connector.OutboundPrepareResult{
					Supported:       true,
					CanonicalTarget: "canon_dm_9",
					Options: []connector.OutboundOption{{
						OptionKey:      "acct:1:user",
						Identity:       connector.OutboundIdentityUser,
						ChatScope:      connector.OutboundChatScopeOwnerDM,
						ResolvedTarget: "feed_dm_999",
					}},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		if err := reg.Add(&testOutboundConnector{
			id: "chatb", name: "B", caps: []connector.Capability{connector.CapOutboundSend},
			prepareFn: func(_ context.Context, req connector.OutboundPrepare) (connector.OutboundPrepareResult, error) {
				if req.Target != "canon_dm_9" {
					return connector.OutboundPrepareResult{Supported: true}, nil
				}
				return connector.OutboundPrepareResult{
					Supported: true,
					Options:   []connector.OutboundOption{{OptionKey: "user", Identity: connector.OutboundIdentityUser, ChatScope: connector.OutboundChatScopeOwnerDM}},
				}, nil
			},
		}); err != nil {
			t.Fatal(err)
		}
		h := &Manager{connectors: reg, store: st}
		if _, err := h.outboundPrepare(context.Background(), assistantwire.InboxOutboundPrepareParams{
			Channel: "chata", Target: "recipient_user_42", SourceAccount: "1", Text: "hi",
		}); err != nil {
			t.Fatal(err)
		}
		got := st.captured()
		if len(got) != 1 || got[0].Left.Target != "feed_dm_999" || got[0].Right.Target != "canon_dm_9" {
			t.Fatalf("capture point 1 should alias resolved chat feed_dm_999 (not recipient_user_42): %+v", got)
		}
	})
}

func TestDirectConnectorThreadReplyRecordedAsOwner(t *testing.T) {
	h := newTestManager(t)
	st := newSentClaimStore()
	h.store = st
	h.connectors = connector.NewRegistry(nil)
	conn := newThreadsConnector()
	if err := h.addConnector(conn); err != nil {
		t.Fatal(err)
	}

	mux := http.NewServeMux()
	h.connectorThreadRoutes(mux)

	body, _ := json.Marshal(map[string]string{
		"thread":   "u1",
		"action":   "example_send",
		"text":     "Manual direct reply",
		"reply_to": "msg_7",
	})
	req := httptest.NewRequest(http.MethodPost, "/api/v1/connectors/example/thread/reply", bytes.NewReader(body))
	req = req.WithContext(withPrincipal(req.Context(), principal{ID: "dev-mac-1", Role: roleFull}))
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK || len(conn.sent) != 1 {
		t.Fatalf("status=%d sent=%v body=%s", rec.Code, conn.sent, rec.Body.String())
	}
	rows := st.all()
	if len(rows) != 1 {
		t.Fatalf("expected 1 direct reply row, got %d", len(rows))
	}
	row := rows[0]
	if row.Connector != "example" || row.Action != "example_send" || row.Authored != proto.SentAuthoredOwner ||
		row.OriginKind != connectorwire.SentOriginDesktop || !row.OutboundEventID.Valid() || row.SettledSeq <= 0 {
		t.Fatalf("unexpected direct thread reply row: %+v", row)
	}
	if tgt := objectOf(t, row.Target); tgt["chat"] != "u1" || tgt["thread"] != "u1" || tgt["reply_to"] != "msg_7" {
		t.Errorf("target = %s", row.Target)
	}
	if lt := objectOf(t, row.LetThrough); lt["kind"] != "user_direct" || lt["surface"] != "composer" || lt["outcome"] != "sent" {
		t.Errorf("let_through = %s", row.LetThrough)
	}
}
