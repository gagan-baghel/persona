package visiblewrite

import (
	"encoding/json"
	"errors"
	"math"
	"testing"

	"github.com/nwverse/persona/server/internal/entityref"
)

func TestCanonicalPayloadHashDeterminismAndTamperSensitivity(t *testing.T) {
	pol := ResolvePolicy("message_send", nil, true)

	envA := NewEnvelope(
		pol,
		"Line 1\r\nLine 2\rLine 3",
		WithActionID("act-1"),
		WithRevision(1),
		WithChannel(ChannelIM),
		WithTarget(NewPayloadTarget(
			ChannelIM,
			"chat_room_1",
			WithTargetReplyTo("msg_100"),
			WithTargetReplyInThread(true),
			WithTargetSubject("Sync"),
			WithTargetSender("extim:user:acct1"),
			WithTargetAccountScope("acct-a"),
		)),
		WithLinks([]string{"https://docs.example.com/b", "https://docs.example.com/a"}),
		WithMentions([]MentionRef{
			NewMentionRef("u_2", "Bob", "@Bob"),
			NewMentionRef("u_1", "Alice", "@Alice"),
		}),
		WithAttachments([]AttachmentRef{
			NewAttachmentRef("att_2", "b.pdf", "bbbb", "application/pdf", "https://files.example.com/b.pdf"),
			NewAttachmentRef("att_1", "a.pdf", "aaaa", "application/pdf", "https://files.example.com/a.pdf"),
		}),
		WithChanges([]string{"field_a=1\r\n", "field_b=2"}),
	)

	// Same logical payload with LF line endings, different unordered set orders (links/mentions/attachments),
	// same exact-order changes, and different volatile metadata.
	envB := NewEnvelope(
		pol,
		"Line 1\nLine 2\nLine 3",
		WithActionID("act-999"),
		WithRevision(42),
		WithChannel(ChannelIM),
		WithTarget(NewPayloadTarget(
			ChannelIM,
			"chat_room_1",
			WithTargetReplyTo("msg_100"),
			WithTargetReplyInThread(true),
			WithTargetSubject("Sync"),
			WithTargetSender("extim:user:acct1"),
			WithTargetAccountScope("acct-a"),
		)),
		WithLinks([]string{"https://docs.example.com/a", "https://docs.example.com/b", "https://docs.example.com/a"}),
		WithMentions([]MentionRef{
			NewMentionRef("u_1", "Alice", "@Alice"),
			NewMentionRef("u_2", "Bob", "@Bob"),
		}),
		WithAttachments([]AttachmentRef{
			NewAttachmentRef("att_1", "a.pdf", "AAAA", "application/pdf", "https://files.example.com/a.pdf"),
			NewAttachmentRef("att_2", "b.pdf", "bbbb", "application/pdf", "https://files.example.com/b.pdf"),
		}),
		WithChanges([]string{"field_a=1\n", "field_b=2"}),
	)

	hashA := CanonicalPayloadHash(envA)
	hashB := CanonicalPayloadHash(envB)
	if len(hashA) != 64 {
		t.Fatalf("CanonicalPayloadHash len = %d, want 64 hex chars", len(hashA))
	}
	if hashA != hashB {
		t.Fatalf("equivalent payloads produced different hashes: %s vs %s", hashA, hashB)
	}
	if err := VerifyPayloadHash(hashA, hashB); err != nil {
		t.Fatalf("VerifyPayloadHash on identical hashes failed: %v", err)
	}

	// Tampering with ANY payload component must change the hash and fail VerifyPayloadHash.
	tamperedCases := []struct {
		name string
		env  Envelope
	}{
		{
			name: "body_changed",
			env:  NewEnvelope(pol, "Line 1\nLine 2\nLine 4", WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "destination_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(NewPayloadTarget(ChannelIM, "chat_room_2", WithTargetReplyTo("msg_100"), WithTargetReplyInThread(true), WithTargetSubject("Sync"), WithTargetSender("extim:user:acct1"), WithTargetAccountScope("acct-a"))), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "sender_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(NewPayloadTarget(ChannelIM, "chat_room_1", WithTargetReplyTo("msg_100"), WithTargetReplyInThread(true), WithTargetSubject("Sync"), WithTargetSender("extim:bot:acct1"), WithTargetAccountScope("acct-a"))), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "reply_in_thread_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(NewPayloadTarget(ChannelIM, "chat_room_1", WithTargetReplyTo("msg_100"), WithTargetReplyInThread(false), WithTargetSubject("Sync"), WithTargetSender("extim:user:acct1"), WithTargetAccountScope("acct-a"))), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "mention_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions([]MentionRef{NewMentionRef("u_1", "Alice", "@Alice")}), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "link_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks([]string{"https://docs.example.com/a"}), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "attachment_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments([]AttachmentRef{NewAttachmentRef("att_1", "a.pdf", "cccc", "application/pdf", "https://files.example.com/a.pdf")}), WithChanges(envA.Changes())),
		},
		{
			name: "change_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges([]string{"field_a=9"})),
		},
		{
			name: "change_order_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges([]string{"field_b=2", "field_a=1\n"})),
		},
		{
			name: "change_whitespace_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges([]string{"field_a=1", "field_b=2"})),
		},
		{
			name: "change_duplicate_added",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges([]string{"field_a=1\n", "field_b=2", "field_b=2"})),
		},
		{
			name: "scope_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithPrivacyScope(PrivacyPublic), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
		{
			name: "renderer_version_changed",
			env:  NewEnvelope(pol, envA.Draft(), WithChannel(ChannelIM), WithRendererVersion("v2"), WithTarget(envA.Target()), WithLinks(envA.Links()), WithMentions(envA.Mentions()), WithAttachments(envA.Attachments()), WithChanges(envA.Changes())),
		},
	}
	for _, tc := range tamperedCases {
		got := CanonicalPayloadHash(tc.env)
		if got == hashA {
			t.Errorf("%s: tampered payload produced identical hash %s", tc.name, got)
		}
		if err := VerifyPayloadHash(hashA, got); !errors.Is(err, ErrPayloadHashMismatch) {
			t.Errorf("%s: VerifyPayloadHash err = %v, want ErrPayloadHashMismatch", tc.name, err)
		}
	}
}

func TestCanonicalToolPayloadHashKeyOrderAndFailClosedVerify(t *testing.T) {
	target := NewPayloadTarget(ChannelGeneric, "sample")
	h1 := CanonicalToolPayloadHash("sample_post", map[string]any{
		"b": "hello\r\nworld",
		"a": map[string]any{"y": 2, "x": 1},
	}, target)
	h2 := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{ "a": { "x": 1.0, "y": 2 }, "b": "hello\nworld" }`), target)
	if h1 != h2 {
		t.Fatalf("CanonicalToolPayloadHash (%s) != CanonicalToolRawJSONPayloadHash (%s)", h1, h2)
	}
	h3 := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{"a":{"x":1,"y":3},"b":"hello\nworld"}`), target)
	if h1 == h3 {
		t.Fatal("mutated nested argument must change tool payload hash")
	}

	// Empty or invalid hashes must always fail closed.
	for _, pair := range [][2]string{
		{"", h1},
		{h1, ""},
		{"", ""},
		{"not-a-sha256", h1},
		{h1, "not-a-sha256"},
		{h1, h3},
	} {
		if err := VerifyPayloadHash(pair[0], pair[1]); !errors.Is(err, ErrPayloadHashMismatch) {
			t.Errorf("VerifyPayloadHash(%q, %q) = %v, want ErrPayloadHashMismatch", pair[0], pair[1], err)
		}
	}

	// Ensure json.Number integral and decimal normalization agrees with int64/float64.
	hInt := CanonicalToolPayloadHash("ws_apply", map[string]any{"base_revision": int64(7)}, target)
	hNum := CanonicalToolPayloadHash("ws_apply", map[string]any{"base_revision": json.Number("7e0")}, target)
	if hInt != hNum {
		t.Fatalf("integral json.Number normalization mismatch: %s vs %s", hInt, hNum)
	}
	hFloat := CanonicalToolPayloadHash("ws_apply", map[string]any{"ratio": 1.5}, target)
	hDec1 := CanonicalToolPayloadHash("ws_apply", map[string]any{"ratio": json.Number("1.50")}, target)
	hDec2 := CanonicalToolPayloadHash("ws_apply", map[string]any{"ratio": json.Number("15e-1")}, target)
	if hFloat == "" || hFloat != hDec1 || hFloat != hDec2 {
		t.Fatalf("decimal normalization mismatch: float=%s dec1=%s dec2=%s", hFloat, hDec1, hDec2)
	}

	// Trailing garbage, concatenated objects, and duplicate keys MUST NOT collide with clean JSON.
	hClean := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{"text":"ok"}`), target)
	hTrailGarbage := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{"text":"ok"} GARBAGE`), target)
	hTrailObj := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{"text":"ok"}{"text":"evil"}`), target)
	if hClean == hTrailGarbage || hClean == hTrailObj || hTrailGarbage == hTrailObj {
		t.Fatalf("trailing JSON garbage collided: clean=%s garbage=%s obj=%s", hClean, hTrailGarbage, hTrailObj)
	}
	hDupA := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{"a":1,"a":2}`), target)
	hDupB := CanonicalToolRawJSONPayloadHash("sample_post", []byte(`{"a":2}`), target)
	if hDupA == hDupB {
		t.Fatalf("duplicate JSON keys collided with deduplicated object: %s", hDupA)
	}

	// Huge exponents, non-JSON number syntax, NaN, Inf, and unserializable types fail closed ("").
	for _, bad := range []any{
		json.Number("1e1000000"),
		json.Number("10/2"),
		json.Number("0x10"),
		math.NaN(),
		math.Inf(1),
		func() {},
		json.RawMessage(`{invalid`),
	} {
		if h := CanonicalToolPayloadHash("sample_post", map[string]any{"bad": bad}, target); h != "" {
			t.Errorf("unserializable/invalid value %T(%v) produced non-empty hash %s", bad, bad, h)
		}
	}

	// Nested nil vs empty slice/map preserve JSON null vs []/{} and match raw JSON marshal output.
	nilArgs := map[string]any{"items": ([]any)(nil), "meta": (map[string]any)(nil)}
	emptyArgs := map[string]any{"items": []any{}, "meta": map[string]any{}}
	hNil := CanonicalToolPayloadHash("sample_post", nilArgs, target)
	hEmpty := CanonicalToolPayloadHash("sample_post", emptyArgs, target)
	if hNil == "" || hEmpty == "" || hNil == hEmpty {
		t.Fatalf("nested nil vs empty must be distinct non-empty hashes: nil=%s empty=%s", hNil, hEmpty)
	}
	rawNil, err := json.Marshal(nilArgs)
	if err != nil {
		t.Fatal(err)
	}
	if hRawNil := CanonicalToolRawJSONPayloadHash("sample_post", rawNil, target); hRawNil != hNil {
		t.Fatalf("nested nil CanonicalToolPayloadHash (%s) != CanonicalToolRawJSONPayloadHash (%s)", hNil, hRawNil)
	}

	// Map keys containing \r\n vs \n must remain distinct (no key normalization overwrite).
	hKeyCRLF := CanonicalToolPayloadHash("sample_post", map[string]any{"k\r\n1": "v"}, target)
	hKeyLF := CanonicalToolPayloadHash("sample_post", map[string]any{"k\n1": "v"}, target)
	if hKeyCRLF == "" || hKeyLF == "" || hKeyCRLF == hKeyLF {
		t.Fatalf("distinct map keys collided: crlf=%s lf=%s", hKeyCRLF, hKeyLF)
	}
}

func TestEntityRefCrossAccountAndCrossScopeIsolation(t *testing.T) {
	pol := ResolvePolicy("message_send", nil, true)

	acctARef, err := entityref.NewHumanReference(
		"doc_a",
		entityref.KindDoc(),
		"DOC-100",
		entityref.WithDisplayName("Account A Spec"),
		entityref.WithDisplayURL("https://docs.example.com/a/100"),
		entityref.WithProvenance(entityref.SourceConnector(), "acct-a"),
	)
	if err != nil {
		t.Fatal(err)
	}
	acctBRef, err := entityref.NewHumanReference(
		"doc_b",
		entityref.KindDoc(),
		"DOC-200",
		entityref.WithDisplayName("Account B Secret"),
		entityref.WithDisplayURL("https://docs.example.com/b/200"),
		entityref.WithProvenance(entityref.SourceConnector(), "acct-b"),
	)
	if err != nil {
		t.Fatal(err)
	}
	privateRef, err := entityref.NewInternalKey(
		"note_private",
		entityref.KindDoc(),
		"priv_key_999",
		entityref.WithDisplayName("Owner Private Journal"),
		entityref.WithDisplayURL("https://docs.example.com/private/999"),
		entityref.WithProvenance(entityref.SourceKB(), "owner_private"),
	)
	if err != nil {
		t.Fatal(err)
	}
	unresolvedRef, err := entityref.NewInternalKey(
		"chat_unknown",
		entityref.KindChat(),
		"ch_opaque_777",
		entityref.WithProvenance(entityref.SourceConnector(), "acct-a"),
	)
	if err != nil {
		t.Fatal(err)
	}

	env := NewEnvelope(
		pol,
		"Sharing "+FormatSlotPlaceholder("r1"),
		WithAsk("Share Account A spec"),
		WithPrivacyScope(PrivacyExternalShared),
		WithTarget(NewPayloadTarget(ChannelIM, "chat_ext_1", WithTargetAccountScope("acct-a"))),
		WithEnvelopeEntityRefs([]entityref.Ref{acctARef, acctBRef, privateRef, unresolvedRef}),
	)
	prep := PrepareEnvelope(env)

	if !prep.HasDiagnostic(DiagUnauthorizedEntityScope) {
		t.Fatal("expected unauthorized_entity_scope diagnostic for cross-account and owner_private refs")
	}
	if prep.UnresolvedEntityCount() != 1 || len(prep.UnresolvedRefs()) != 1 {
		t.Fatalf("UnresolvedEntityCount=%d refs=%d, want 1", prep.UnresolvedEntityCount(), len(prep.UnresolvedRefs()))
	}

	// Only acctARef should be authorized into SlotTable.
	table := prep.SlotTable()
	if table.Len() != 1 {
		t.Fatalf("SlotTable.Len() = %d, want 1 (only acctARef authorized): %+v", table.Len(), table.Slots())
	}
	slot, ok := table.Lookup("r1")
	if !ok || slot.EntityRef().Ref() != "doc_a" {
		t.Fatalf("r1 = %+v (ok=%v), want doc_a", slot, ok)
	}
	// Attempting to include acctBRef's URL in rendered output must be rejected as unauthorized free-text URL.
	res := ValidateSlotOutput(table, "See https://docs.example.com/b/200", FormatPlain)
	if res.Valid() || len(res.UnauthorizedURLs()) != 1 {
		t.Fatalf("cross-account URL must be rejected: valid=%v urls=%v", res.Valid(), res.UnauthorizedURLs())
	}

	// Fail-closed: account-scoped ref (acct-a) with EMPTY targetAccountScope MUST be rejected.
	emptyTargetEnv := NewEnvelope(
		pol,
		"Sharing "+FormatSlotPlaceholder("r1"),
		WithAsk("Share doc"),
		WithPrivacyScope(PrivacyExternalShared),
		WithTarget(NewPayloadTarget(ChannelIM, "chat_ext_1")),
		WithEnvelopeEntityRefs([]entityref.Ref{acctARef}),
	)
	emptyTargetPrep := PrepareEnvelope(emptyTargetEnv)
	if !emptyTargetPrep.HasDiagnostic(DiagUnauthorizedEntityScope) || emptyTargetPrep.SlotTable().Len() != 0 {
		t.Fatalf("account-scoped ref with empty targetAccountScope must fail closed: len=%d diags=%+v", emptyTargetPrep.SlotTable().Len(), emptyTargetPrep.Diagnostics())
	}

	// Fail-closed: zero PrivacyScope{} must always reject scoped refs.
	if entityRefScopeAllowed(acctARef, PrivacyScope{}, "acct-a") {
		t.Fatal("zero PrivacyScope{} must fail closed in entityRefScopeAllowed")
	}
	if entityRefScopeAllowed(privateRef, PrivacyInternalWorkspace, "acct-a") {
		t.Fatal("owner_private ref must be rejected on internal_workspace")
	}
}
