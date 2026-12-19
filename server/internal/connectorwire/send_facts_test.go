package connectorwire

import "testing"

func TestSendFactEnumsAndConversions(t *testing.T) {
	for _, k := range TargetKinds {
		if !k.Valid() || k.String() == "" {
			t.Fatalf("TargetKind %q not valid", k)
		}
	}
	for _, bad := range []TargetKind{"", "unknown", "dm", "chat"} {
		if bad.Valid() {
			t.Fatalf("TargetKind %q unexpectedly valid", bad)
		}
	}
	scopeCases := []struct {
		scope OutboundChatScope
		want  TargetKind
		ok    bool
	}{
		{OutboundChatScopeGroup, TargetKindGroup, true},
		{OutboundChatScopeOwnerDM, TargetKindUserP2P, true},
		{OutboundChatScopeBotDM, TargetKindBotP2P, true},
		{OutboundChatScopeUnknown, "", false},
		{"", "", false},
		{"other", "", false},
	}
	for _, tc := range scopeCases {
		got, ok := TargetKindFromChatScope(tc.scope)
		if got != tc.want || ok != tc.ok {
			t.Fatalf("TargetKindFromChatScope(%q) = (%q, %v), want (%q, %v)", tc.scope, got, ok, tc.want, tc.ok)
		}
	}

	for _, o := range SendFactOutcomes {
		if !o.Valid() || o.String() == "" {
			t.Fatalf("SendFactOutcome %q not valid", o)
		}
		wantDelivered := o == SendFactOutcomeSent || o == SendFactOutcomeAlreadyDelivered
		if o.Delivered() != wantDelivered {
			t.Fatalf("SendFactOutcome(%q).Delivered() = %v, want %v", o, o.Delivered(), wantDelivered)
		}
		wantTerminal := o != SendFactOutcomePending
		if o.Terminal() != wantTerminal {
			t.Fatalf("SendFactOutcome(%q).Terminal() = %v, want %v", o, o.Terminal(), wantTerminal)
		}
	}
	if SendFactOutcome("failed_or_unknown").Valid() || SendFactOutcome("").Valid() {
		t.Fatal("invalid SendFactOutcome reported Valid")
	}

	for _, src := range AliasEvidenceSources {
		if !src.Valid() || src.String() == "" {
			t.Fatalf("AliasEvidenceSource %q not valid", src)
		}
	}
	if AliasEvidenceSource("crosswalk").Valid() || AliasEvidenceSource("").Valid() {
		t.Fatal("invalid AliasEvidenceSource reported Valid")
	}

	for _, st := range AliasStatuses {
		if !st.Valid() || st.String() == "" {
			t.Fatalf("AliasStatus %q not valid", st)
		}
	}
	if AliasStatus("stale").Valid() || AliasStatus("").Valid() {
		t.Fatal("invalid AliasStatus reported Valid")
	}

	if got := OutboundEventID(" OBE_0123456789ABCDEF0123456789ABCDEF ").Normalize(); got != "" {
		t.Fatalf("uppercase prefix should not normalize, got %q", got)
	}
	if got := OutboundEventID(" obe_0123456789ABCDEF0123456789ABCDEF ").Normalize(); got != "obe_0123456789abcdef0123456789abcdef" || !got.Valid() {
		t.Fatalf("valid mixed-case hex failed normalize: %q", got)
	}
	if OutboundEventID("obe_short").Valid() {
		t.Fatal("short OutboundEventID reported Valid")
	}
}
