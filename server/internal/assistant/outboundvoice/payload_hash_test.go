package outboundvoice

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/approval"
	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/connectorwire"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

func TestMessageSendPayloadHashAndUserEditSupremacy(t *testing.T) {
	mentions := []connectorwire.OutboundMention{
		{Ref: "u_2", Name: "Bob"},
		{Ref: "u_1", Name: "Alice"},
	}
	reorderedMentions := []connectorwire.OutboundMention{
		{Ref: "u_1", Name: "Alice"},
		{Ref: "u_2", Name: "Bob"},
	}

	h1 := ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", true, "extim:user:acct1", "acct-1", "Line 1\r\nLine 2", mentions, nil, nil)
	h2 := ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", true, "extim:user:acct1", "acct-1", "Line 1\nLine 2", reorderedMentions, nil, nil)
	if h1 != h2 {
		t.Fatalf("equivalent message_send payloads produced different hashes: %s vs %s", h1, h2)
	}
	if err := VerifyApprovedPayloadHash(h1, h2); err != nil {
		t.Fatalf("VerifyApprovedPayloadHash failed on matching hashes: %v", err)
	}

	// Drift on body, target, sender, reply threading, or mentions must fail closed.
	drifted := map[string]string{
		"body":    ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", true, "extim:user:acct1", "acct-1", "Line 1\nLine 3", mentions, nil, nil),
		"target":  ComputeMessageSendPayloadHash("larkcli", "oc_room_2", "om_10", true, "extim:user:acct1", "acct-1", "Line 1\nLine 2", mentions, nil, nil),
		"sender":  ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", true, "larkcli:bot", "acct-1", "Line 1\nLine 2", mentions, nil, nil),
		"thread":  ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", false, "extim:user:acct1", "acct-1", "Line 1\nLine 2", mentions, nil, nil),
		"mention": ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", true, "extim:user:acct1", "acct-1", "Line 1\nLine 2", mentions[:1], nil, nil),
	}
	for name, badHash := range drifted {
		err := VerifyApprovedPayloadHash(h1, badHash)
		if !errors.Is(err, ErrApprovedTextMismatch) || !errors.Is(err, visiblewrite.ErrPayloadHashMismatch) {
			t.Errorf("%s drift: err = %v, want ErrApprovedTextMismatch wrapping ErrPayloadHashMismatch", name, err)
		}
	}

	// Empty hashes must fail closed.
	if err := VerifyApprovedPayloadHash("", h1); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("empty approved hash must fail closed, got %v", err)
	}
	if err := VerifyApprovedPayloadHash(h1, ""); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("empty sent hash must fail closed, got %v", err)
	}

	// I2 user edit supremacy: when owner edits the draft on the card, authoritative approved hash re-binds to the edited payload.
	editedHash := ComputeMessageSendPayloadHash("larkcli", "oc_room_1", "om_10", true, "extim:user:acct1", "acct-1", "Owner edited final wording", reorderedMentions[:1], nil, nil)
	if editedHash == h1 {
		t.Fatal("user edit must produce a distinct authoritative payload hash")
	}
	if err := VerifyApprovedPayloadHash(editedHash, editedHash); err != nil {
		t.Fatalf("re-bound user-edited payload hash verification failed: %v", err)
	}
	if err := VerifyApprovedPayloadHash(editedHash, h1); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("dispatching unedited draft after user edit must fail closed: %v", err)
	}
}

func TestInboxReplyPayloadHashDetectsAllDrift(t *testing.T) {
	mentions := []connectorwire.OutboundMention{{Ref: "u_1", Name: "Alice"}}
	changes := []assistantwire.DocChange{{Ref: "row_1", Field: "status", Value: "done"}}

	base := ComputeInboxReplyPayloadHash("target_snap_abc", "", "extim:user:acct1", "Looks good.", mentions, changes)
	same := ComputeInboxReplyPayloadHash("target_snap_abc", "", "extim:user:acct1", "Looks good.", mentions, changes)
	if base != same {
		t.Fatalf("deterministic inbox reply hash mismatch: %s vs %s", base, same)
	}

	// Mail target binding changes hash when UID or version changes.
	mailA := ComputeInboxReplyPayloadHash("target_snap_mail", FormatMailTargetKey(10, "ver1"), "", "Replied.", nil, nil)
	mailB := ComputeInboxReplyPayloadHash("target_snap_mail", FormatMailTargetKey(11, "ver1"), "", "Replied.", nil, nil)
	if mailA == mailB {
		t.Fatal("mail UID drift must change inbox reply payload hash")
	}

	// Target, sender, text, mention, and change drift must all fail closed.
	for name, other := range map[string]string{
		"target":  ComputeInboxReplyPayloadHash("target_snap_xyz", "", "extim:user:acct1", "Looks good.", mentions, changes),
		"sender":  ComputeInboxReplyPayloadHash("target_snap_abc", "", "larkcli:bot", "Looks good.", mentions, changes),
		"text":    ComputeInboxReplyPayloadHash("target_snap_abc", "", "extim:user:acct1", "Looks bad.", mentions, changes),
		"mention": ComputeInboxReplyPayloadHash("target_snap_abc", "", "extim:user:acct1", "Looks good.", nil, changes),
		"changes": ComputeInboxReplyPayloadHash("target_snap_abc", "", "extim:user:acct1", "Looks good.", mentions, nil),
	} {
		if err := VerifyApprovedPayloadHash(base, other); !errors.Is(err, ErrApprovedTextMismatch) {
			t.Errorf("%s drift: err = %v, want ErrApprovedTextMismatch", name, err)
		}
	}
}

func TestStampThroughTelemetryPreservesBotIsolation(t *testing.T) {
	userRow := &connectorwire.SentAsUser{
		Connector: "extim",
		Target:    []byte(`{"identity":"user"}`),
	}
	userThrough := map[string]string{"kind": "card"}
	StampThroughTelemetry(userThrough, "user", userRow, "draft123", "appr123", "sent123", 2)
	if userThrough["draft_payload_hash"] != "draft123" ||
		userThrough["approved_payload_hash"] != "appr123" ||
		userThrough["sent_payload_hash"] != "sent123" ||
		userThrough["unresolved_entity_count"] != "2" {
		t.Fatalf("user telemetry missing expected keys: %+v", userThrough)
	}

	// Bot identity sends must remain strictly isolated from user-voice airlock telemetry keys.
	botRow := &connectorwire.SentAsUser{
		Connector: "larkcli",
		Target:    []byte(`{"identity":"bot"}`),
	}
	botThrough := map[string]string{"kind": "card"}
	if wrote := StampThroughTelemetry(botThrough, "bot", botRow, "draft123", "appr123", "sent123", 2); wrote {
		t.Fatal("StampThroughTelemetry must return false for im_bot")
	}
	for _, key := range []string{"draft_payload_hash", "approved_payload_hash", "sent_payload_hash", "unresolved_entity_count"} {
		if _, exists := botThrough[key]; exists {
			t.Fatalf("im_bot telemetry leaked key %q: %+v", key, botThrough)
		}
	}
	emptyThrough := map[string]string{"kind": "card"}
	if wrote := StampThroughTelemetry(emptyThrough, "user", userRow, "", "", "", 0); wrote {
		t.Fatal("StampThroughTelemetry must return false when nothing was written")
	}
}

func TestCloneReplyPolicyConfigPreservesNilVsEmptySources(t *testing.T) {
	emptyCfg := &assistantwire.InboxReplyPolicyConfig{
		Enabled:    true,
		Sources:    []string{},
		Categories: map[string]string{"cat_a": "manual"},
		Routes:     map[string]string{"cat_a": "inbox"},
	}
	clonedEmpty := CloneReplyPolicyConfig(emptyCfg)
	if !reflect.DeepEqual(emptyCfg, clonedEmpty) {
		t.Fatalf("empty Sources slice was corrupted by CloneReplyPolicyConfig: orig=%#v cloned=%#v", emptyCfg, clonedEmpty)
	}
	if clonedEmpty.Sources == nil {
		t.Fatal("CloneReplyPolicyConfig converted non-nil empty Sources []string{} to nil")
	}

	nilCfg := &assistantwire.InboxReplyPolicyConfig{
		Enabled: true,
		Sources: nil,
	}
	clonedNil := CloneReplyPolicyConfig(nilCfg)
	if !reflect.DeepEqual(nilCfg, clonedNil) {
		t.Fatalf("nil Sources was corrupted by CloneReplyPolicyConfig: orig=%#v cloned=%#v", nilCfg, clonedNil)
	}

	populatedCfg := &assistantwire.InboxReplyPolicyConfig{
		Enabled:    true,
		Sources:    []string{"larkcli"},
		Categories: map[string]string{"cat_a": "manual"},
	}
	clonedPop := CloneReplyPolicyConfig(populatedCfg)
	clonedPop.Sources[0] = "mutated"
	clonedPop.Categories["cat_a"] = "auto"
	if populatedCfg.Sources[0] != "larkcli" || populatedCfg.Categories["cat_a"] != "manual" {
		t.Fatal("mutating cloned reply policy mutated original")
	}
}

func TestMessageSendOptionApprovalFreezesBytesAndRebindsOnEdit(t *testing.T) {
	prepared, err := outboundtext.Prepare("Hi @Alice check this", []outboundtext.Mention{
		{UserID: "ou_alice", Name: "Alice"},
	})
	if err != nil {
		t.Fatal(err)
	}
	options := []assistantwire.InboxOutboundOption{
		{
			Key:            proto.SenderKey("lark:acct:1:user"),
			Connector:      "lark",
			OptionKey:      "acct:1:user",
			Identity:       connectorwire.OutboundIdentityUser,
			DispatchTarget: "oc_group_1",
			ResolvedTarget: "700111222",
		},
		{
			Key:            proto.SenderKey("larkcli:bot"),
			Connector:      "larkcli",
			OptionKey:      "bot",
			Identity:       connectorwire.OutboundIdentityBot,
			DispatchTarget: "oc_group_1",
			ResolvedTarget: "oc_group_1",
		},
	}

	frozen := FreezeMessageSendOptionPayloads("lark", "oc_group_1", "om_1", true, "user", "acct-1", options, prepared)
	if len(frozen) != 2 {
		t.Fatalf("FreezeMessageSendOptionPayloads count = %d, want 2", len(frozen))
	}
	wantChosen, ok := lookupFrozenOptionPayload(frozen, string(options[0].Key))
	if !ok || len(wantChosen.Hash()) != 64 || wantChosen.RendererVersion() != visiblewrite.RendererVersionV1 {
		t.Fatalf("frozen option missing/invalid for %s: %+v", options[0].Key, wantChosen)
	}

	// Verify FrozenOptionPayload JSON round-trip uses strictly allowlisted keys
	// ("option_key", "send_text", "mentions", "renderer_version", "hash") so connector keys
	// containing "webhook"/"auth"/"token"/"secret" stay in values, never JSON object keys.
	secretLikeOpt := []assistantwire.InboxOutboundOption{{
		Key:            proto.SenderKey("webhook_ext:auth:token_secret:user"),
		Connector:      "webhook_ext",
		OptionKey:      "auth:token_secret:user",
		Identity:       connectorwire.OutboundIdentityUser,
		DispatchTarget: "oc_group_1",
	}}
	secretFrozen := FreezeMessageSendOptionPayloads("webhook_ext", "oc_group_1", "", false, "user", "", secretLikeOpt, prepared)
	rawFrozen, err := json.Marshal(secretFrozen)
	if err != nil {
		t.Fatalf("marshal FrozenOptionPayload slice: %v", err)
	}
	rawStr := string(rawFrozen)
	for _, wantSub := range []string{
		`"option_key":"webhook_ext:auth:token_secret:user"`,
		`"send_text":`,
		`"renderer_version":"v1"`,
		`"hash":"`,
	} {
		if !strings.Contains(rawStr, wantSub) {
			t.Fatalf("unexpected FrozenOptionPayload wire JSON %s: missing %s", rawStr, wantSub)
		}
	}
	var decodedFrozen []FrozenOptionPayload
	if err := json.Unmarshal(rawFrozen, &decodedFrozen); err != nil || !reflect.DeepEqual(secretFrozen, decodedFrozen) {
		t.Fatalf("FrozenOptionPayload JSON round-trip mismatch: %v %+v vs %+v", err, decodedFrozen, secretFrozen)
	}

	// Duplicate option_key entries in FrozenOptionPayload slice must fail closed.
	dupFrozen := append(append([]FrozenOptionPayload(nil), frozen...), frozen[0])
	if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &options[0], prepared.EditableText, prepared.WireText, outboundtext.PreparedMentions(prepared.Bindings), false, dupFrozen); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("duplicate FrozenOptionPayload slice must fail closed, got %v", err)
	}

	// 1. Unedited execution returns the exact frozen rendered bytes, mentions, renderer version,
	// and hash verbatim — NEVER re-rendering even if caller passes changed freshly-rendered text!
	chosen := options[0]
	gotText, gotMentions, gotVer, approvedHash, editedUnresolved, err := ResolveMessageSendApproval(
		"lark", "oc_group_1", "om_1", true, "user", "acct-1",
		&chosen, "RE_RENDERED_BY_FUTURE_UPGRADE", "RE_RENDERED_WIRE",
		nil, false, frozen,
	)
	if err != nil {
		t.Fatalf("ResolveMessageSendApproval (unedited) failed: %v", err)
	}
	if gotText != wantChosen.SendText() || !reflect.DeepEqual(gotMentions, wantChosen.Mentions()) ||
		gotVer != visiblewrite.RendererVersionV1 || approvedHash != wantChosen.Hash() || editedUnresolved != 0 {
		t.Fatalf("unedited approval returned (%q, %+v, %q, %q, %d), want frozen (%q, %+v, %q, %q, 0)",
			gotText, gotMentions, gotVer, approvedHash, editedUnresolved,
			wantChosen.SendText(), wantChosen.Mentions(), wantChosen.RendererVersion(), wantChosen.Hash())
	}

	// Tampering with frozen send_text or renderer_version in stored metadata must fail closed.
	tamperedTextFrozen := append([]FrozenOptionPayload(nil), frozen...)
	for i := range tamperedTextFrozen {
		if tamperedTextFrozen[i].optionKey == string(chosen.Key) {
			tamperedTextFrozen[i].sendText = "tampered frozen body"
		}
	}
	if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &chosen, prepared.EditableText, prepared.WireText, nil, false, tamperedTextFrozen); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("tampered frozen send_text must fail closed, got %v", err)
	}
	tamperedVerFrozen := append([]FrozenOptionPayload(nil), frozen...)
	for i := range tamperedVerFrozen {
		if tamperedVerFrozen[i].optionKey == string(chosen.Key) {
			tamperedVerFrozen[i].rendererVersion = "v2"
		}
	}
	if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &chosen, prepared.EditableText, prepared.WireText, nil, false, tamperedVerFrozen); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("tampered frozen renderer_version must fail closed, got %v", err)
	}

	// Empty renderer_version in stored metadata must fail closed (both option and legacy paths).
	emptyVerFrozen := append([]FrozenOptionPayload(nil), frozen...)
	for i := range emptyVerFrozen {
		if emptyVerFrozen[i].optionKey == string(chosen.Key) {
			emptyVerFrozen[i].rendererVersion = ""
		}
	}
	if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &chosen, prepared.EditableText, prepared.WireText, nil, false, emptyVerFrozen); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("empty frozen renderer_version must fail closed, got %v", err)
	}

	// 2. Tampering with ANY routing field on PrepOptions (or replyTo/replyInThread) fails closed (both unedited and edited!).
	tamperedOpts := map[string]assistantwire.InboxOutboundOption{
		"connector": func() assistantwire.InboxOutboundOption { o := chosen; o.Connector = "evil_conn"; return o }(),
		"option":    func() assistantwire.InboxOutboundOption { o := chosen; o.OptionKey = "acct:999:user"; return o }(),
		"dispatch":  func() assistantwire.InboxOutboundOption { o := chosen; o.DispatchTarget = "oc_attacker"; return o }(),
		"resolved":  func() assistantwire.InboxOutboundOption { o := chosen; o.ResolvedTarget = "700999999"; return o }(),
		"identity": func() assistantwire.InboxOutboundOption {
			o := chosen
			o.Identity = connectorwire.OutboundIdentityBot
			return o
		}(),
	}
	for name, bad := range tamperedOpts {
		badCopy := bad
		if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &badCopy, prepared.EditableText, prepared.WireText, outboundtext.PreparedMentions(prepared.Bindings), false, frozen); !errors.Is(err, ErrApprovedTextMismatch) {
			t.Errorf("tampered %s (unedited): err = %v, want ErrApprovedTextMismatch", name, err)
		}
		if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &badCopy, "Owner edit", "Owner edit", nil, true, frozen); !errors.Is(err, ErrApprovedTextMismatch) {
			t.Errorf("tampered %s (edited): err = %v, want ErrApprovedTextMismatch", name, err)
		}
	}
	if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "", false, "user", "acct-1", &chosen, prepared.EditableText, prepared.WireText, outboundtext.PreparedMentions(prepared.Bindings), false, frozen); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("replyTo/replyInThread drift must fail closed, got %v", err)
	}

	// 3. Missing frozen options slice fails closed.
	if _, _, _, _, _, err := ResolveMessageSendApproval("lark", "oc_group_1", "om_1", true, "user", "acct-1", &chosen, prepared.EditableText, prepared.WireText, outboundtext.PreparedMentions(prepared.Bindings), false, nil); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("nil frozen option payloads must fail closed, got %v", err)
	}

	// 4. Valid owner edit (I2) verifies pre-edit frozen route, re-binds hash with RendererVersionV1, and recomputes unresolved entities.
	editedText, editedMentions, editedVer, editedHash, unresolvedAfterEdit, err := ResolveMessageSendApproval(
		"lark", "oc_group_1", "om_1", true, "user", "acct-1",
		&chosen, "Please check MR 88 instead", "Please check MR 88 instead",
		nil, true, frozen,
	)
	if err != nil {
		t.Fatalf("ResolveMessageSendApproval (edited) failed: %v", err)
	}
	if editedText != "Please check MR 88 instead" || len(editedMentions) != 0 || editedVer != visiblewrite.RendererVersionV1 || editedHash == approvedHash || unresolvedAfterEdit != 1 {
		t.Fatalf("edited approval = (%q, %v, %q, %q, unresolved=%d), want updated payload + unresolved=1", editedText, editedMentions, editedVer, editedHash, unresolvedAfterEdit)
	}
	wantEdited := ComputeMessageSendOptionPayloadHash("lark", chosen.Connector, chosen.OptionKey, chosen.DispatchTarget, chosen.ResolvedTarget, "om_1", true, string(chosen.Key), string(chosen.Identity), "acct-1", "Please check MR 88 instead", nil, visiblewrite.RendererVersionV1)
	if err := VerifyApprovedPayloadHash(editedHash, wantEdited); err != nil {
		t.Fatalf("edited transport hash mismatch: %v", err)
	}

	// 5. Legacy empty-options (connectorReply) path freezes and verifies frozen bytes under key "".
	legacyFrozen := FreezeMessageSendOptionPayloads("larkcli", "oc_group_1", "", false, "bot", "", nil, prepared)
	wantLegacy, _ := lookupFrozenOptionPayload(legacyFrozen, "")
	legacyText, _, legacyVer, legacyHash, _, err := ResolveMessageSendApproval("larkcli", "oc_group_1", "", false, "bot", "", nil, "IGNORED_RE_RENDER", "IGNORED_WIRE", nil, false, legacyFrozen)
	if err != nil || legacyHash != wantLegacy.Hash() || legacyText != wantLegacy.SendText() || legacyVer != visiblewrite.RendererVersionV1 {
		t.Fatalf("legacy connectorReply frozen verification failed: text=%q ver=%q hash=%q err=%v", legacyText, legacyVer, legacyHash, err)
	}
	if _, _, _, _, _, err := ResolveMessageSendApproval("larkcli", "oc_other_group", "", false, "bot", "", nil, prepared.EditableText, prepared.WireText, nil, false, legacyFrozen); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("legacy connectorReply target drift must fail closed: %v", err)
	}
	emptyLegacyVer := append([]FrozenOptionPayload(nil), legacyFrozen...)
	emptyLegacyVer[0].rendererVersion = ""
	if _, _, _, _, _, err := ResolveMessageSendApproval("larkcli", "oc_group_1", "", false, "bot", "", nil, prepared.EditableText, prepared.WireText, nil, false, emptyLegacyVer); !errors.Is(err, ErrApprovedTextMismatch) {
		t.Fatalf("empty legacy frozen renderer_version must fail closed, got %v", err)
	}
}

func TestMessageSendDurableSnapshotCrossVersionAndCredentialSafe(t *testing.T) {
	mentions := []connectorwire.OutboundMention{{Ref: "ou_alice", Name: "Alice"}}
	v1Hash := ComputeMessageSendPayloadHashWithVersion(
		"lark", "oc_group_1", "om_1", true,
		"lark:acct:1:user", "acct-1",
		"Hi @Alice check this", mentions, nil, nil, visiblewrite.RendererVersionV1,
	)

	// 1. A frozen "v1" durable snapshot verifies cleanly even if newly re-rendered prepared text
	// differs (simulating a renderer upgrade to "v2" while the card was pending).
	if err := VerifyMessageSendDurableSnapshot(
		"lark", "oc_group_1", "om_1", true,
		"lark:acct:1:user", "acct-1",
		"sha256_draft", "RE_RENDERED_V2_TEXT",
		visiblewrite.RendererVersionV1, "Hi @Alice check this", mentions, v1Hash,
	); err != nil {
		t.Fatalf("frozen v1 durable snapshot failed verification under simulated v2 re-render: %v", err)
	}

	// 2. Missing renderer version, missing frozen text, or ANY field tamper fails closed.
	badCases := map[string]error{
		"empty_version": VerifyMessageSendDurableSnapshot("lark", "oc_group_1", "om_1", true, "lark:acct:1:user", "acct-1", "sha", "Hi", "", "Hi @Alice check this", mentions, v1Hash),
		"empty_text":    VerifyMessageSendDurableSnapshot("lark", "oc_group_1", "om_1", true, "lark:acct:1:user", "acct-1", "sha", "Hi", visiblewrite.RendererVersionV1, "", mentions, v1Hash),
		"sender_tamper": VerifyMessageSendDurableSnapshot("lark", "oc_group_1", "om_1", true, "larkcli:bot", "acct-1", "sha", "Hi", visiblewrite.RendererVersionV1, "Hi @Alice check this", mentions, v1Hash),
		"ver_tamper":    VerifyMessageSendDurableSnapshot("lark", "oc_group_1", "om_1", true, "lark:acct:1:user", "acct-1", "sha", "Hi", "v2", "Hi @Alice check this", mentions, v1Hash),
		"text_tamper":   VerifyMessageSendDurableSnapshot("lark", "oc_group_1", "om_1", true, "lark:acct:1:user", "acct-1", "sha", "Hi", visiblewrite.RendererVersionV1, "Tampered body", mentions, v1Hash),
		"mention_drop":  VerifyMessageSendDurableSnapshot("lark", "oc_group_1", "om_1", true, "lark:acct:1:user", "acct-1", "sha", "Hi", visiblewrite.RendererVersionV1, "Hi @Alice check this", nil, v1Hash),
	}
	for name, err := range badCases {
		if !errors.Is(err, ErrApprovedTextMismatch) {
			t.Errorf("durable snapshot %s: err = %v, want ErrApprovedTextMismatch", name, err)
		}
	}

	// 3. Serialized durable metadata + FrozenOptionPayload containing secret-like connector keys
	// ("webhook:auth:token_secret:bot") must never trigger approval.ContainsCredential.
	prepared, err := outboundtext.Prepare("Ping @Alice", []outboundtext.Mention{{UserID: "ou_alice", Name: "Alice"}})
	if err != nil {
		t.Fatal(err)
	}
	secretLikeOpts := []assistantwire.InboxOutboundOption{{
		Key:            proto.SenderKey("webhook:auth:token_secret:bot"),
		Connector:      "webhook",
		OptionKey:      "auth:token_secret:bot",
		Identity:       connectorwire.OutboundIdentityBot,
		DispatchTarget: "oc_group_1",
	}}
	metaWire := struct {
		PayloadHashVersion   int                             `json:"payload_hash_version"`
		DraftRendererVersion string                          `json:"draft_renderer_version"`
		FrozenEditableText   string                          `json:"frozen_editable_text"`
		FrozenDraftMentions  []connectorwire.OutboundMention `json:"frozen_draft_mentions"`
		DraftPayloadHash     string                          `json:"draft_payload_hash"`
		ApprovedPayloadHash  string                          `json:"approved_payload_hash"`
		ApprovedOptions      []FrozenOptionPayload           `json:"approved_options"`
	}{
		PayloadHashVersion:   1,
		DraftRendererVersion: visiblewrite.RendererVersionV1,
		FrozenEditableText:   prepared.EditableText,
		FrozenDraftMentions:  outboundtext.PreparedMentions(prepared.Bindings),
		DraftPayloadHash:     v1Hash,
		ApprovedPayloadHash:  v1Hash,
		ApprovedOptions:      FreezeMessageSendOptionPayloads("webhook", "oc_group_1", "", false, "bot", "", secretLikeOpts, prepared),
	}
	rawMeta, err := json.Marshal(metaWire)
	if err != nil {
		t.Fatalf("marshal durable meta shape: %v", err)
	}
	if approval.ContainsCredential(rawMeta) {
		t.Fatalf("approval.ContainsCredential falsely flagged durable meta JSON: %s", string(rawMeta))
	}
}

func TestInboxReplyDocChangesOrderAndTransportBinding(t *testing.T) {
	chgA := assistantwire.DocChange{Ref: "row_1", Field: "status", Value: "done"}
	chgB := assistantwire.DocChange{Ref: "row_2", Field: "owner", Value: "alice"}

	hAB := ComputeInboxReplyPayloadHash("snap_1", "", "lark:user", "ok", nil, []assistantwire.DocChange{chgA, chgB})
	hBA := ComputeInboxReplyPayloadHash("snap_1", "", "lark:user", "ok", nil, []assistantwire.DocChange{chgB, chgA})
	hAA := ComputeInboxReplyPayloadHash("snap_1", "", "lark:user", "ok", nil, []assistantwire.DocChange{chgA, chgA})
	if hAB == hBA {
		t.Fatal("reordering DocChanges must change payload hash")
	}
	if hAB == hAA {
		t.Fatal("duplicating DocChanges must change payload hash")
	}

	// Control delimiter \x1f inside field values must never collide across field boundaries.
	hDelim1 := ComputeInboxReplyPayloadHash("snap_1", "", "lark:user", "ok", nil, []assistantwire.DocChange{{Ref: "a\x1fb", Field: "c", Value: "d"}})
	hDelim2 := ComputeInboxReplyPayloadHash("snap_1", "", "lark:user", "ok", nil, []assistantwire.DocChange{{Ref: "a", Field: "b\x1fc", Value: "d"}})
	if hDelim1 == hDelim2 {
		t.Fatal("embedded \\x1f in DocChange fields collided across field boundary")
	}

	// Transport-level InboxOutboundSendParams binding detects every transport field drift including renderer_version.
	mentions := []connectorwire.OutboundMention{{Ref: "ou_1", Name: "Alice"}}
	tBase := ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7001", "om_1", true, "hello", mentions, visiblewrite.RendererVersionV1)
	for name, other := range map[string]string{
		"connector":        ComputeInboxTransportPayloadHash("larkcli", "acct:1:user", "lark", "oc_1", "7001", "om_1", true, "hello", mentions, visiblewrite.RendererVersionV1),
		"option":           ComputeInboxTransportPayloadHash("lark", "acct:2:user", "lark", "oc_1", "7001", "om_1", true, "hello", mentions, visiblewrite.RendererVersionV1),
		"channel":          ComputeInboxTransportPayloadHash("lark", "acct:1:user", "larkcli", "oc_1", "7001", "om_1", true, "hello", mentions, visiblewrite.RendererVersionV1),
		"dispatch":         ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_2", "7001", "om_1", true, "hello", mentions, visiblewrite.RendererVersionV1),
		"resolved":         ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7002", "om_1", true, "hello", mentions, visiblewrite.RendererVersionV1),
		"reply_to":         ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7001", "om_2", true, "hello", mentions, visiblewrite.RendererVersionV1),
		"thread":           ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7001", "om_1", false, "hello", mentions, visiblewrite.RendererVersionV1),
		"text":             ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7001", "om_1", true, "hello!", mentions, visiblewrite.RendererVersionV1),
		"mentions":         ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7001", "om_1", true, "hello", nil, visiblewrite.RendererVersionV1),
		"renderer_version": ComputeInboxTransportPayloadHash("lark", "acct:1:user", "lark", "oc_1", "7001", "om_1", true, "hello", mentions, "v2"),
	} {
		if err := VerifyApprovedPayloadHash(tBase, other); !errors.Is(err, ErrApprovedTextMismatch) {
			t.Errorf("inbox transport %s drift: err = %v, want ErrApprovedTextMismatch", name, err)
		}
	}
}
