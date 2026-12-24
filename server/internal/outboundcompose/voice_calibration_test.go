package outboundcompose

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"unicode"
	"unicode/utf8"

	"github.com/nwverse/persona/server/internal/visiblewrite"
	"pgregory.net/rapid"
)

func TestVoiceBucketAndPunctuationClosedEnums(t *testing.T) {
	if got := AllVoiceBuckets(); len(got) != 4 {
		t.Fatalf("AllVoiceBuckets() len = %d, want 4", len(got))
	}
	wantBuckets := []string{"peer_dm", "team_group", "manager_or_exec", "external_support"}
	for i, b := range AllVoiceBuckets() {
		if !b.Valid() || b.String() != wantBuckets[i] {
			t.Fatalf("bucket[%d] = (%v, %q), want %q", i, b.Valid(), b.String(), wantBuckets[i])
		}
		parsed, ok := ParseVoiceBucket("  " + strings.ToUpper(b.String()) + "  ")
		if !ok || parsed != b {
			t.Fatalf("ParseVoiceBucket(%q) = (%v, %v)", b.String(), parsed, ok)
		}
		raw, err := json.Marshal(b)
		if err != nil {
			t.Fatalf("marshal %s: %v", b, err)
		}
		var dec VoiceBucket
		if err := json.Unmarshal(raw, &dec); err != nil || dec != b {
			t.Fatalf("unmarshal %s: (%v, %v)", raw, dec, err)
		}
	}
	var zeroBucket VoiceBucket
	if zeroBucket.Valid() || zeroBucket.String() != "" {
		t.Fatalf("zero VoiceBucket must be invalid: valid=%v str=%q", zeroBucket.Valid(), zeroBucket.String())
	}
	if _, err := json.Marshal(zeroBucket); err == nil {
		t.Fatal("marshaling invalid VoiceBucket must fail")
	}
	if err := json.Unmarshal([]byte(`"bogus_bucket"`), &zeroBucket); err == nil {
		t.Fatal("unmarshaling unknown VoiceBucket must fail")
	}

	if got := AllPunctuationHabits(); len(got) != 3 {
		t.Fatalf("AllPunctuationHabits() len = %d, want 3", len(got))
	}
	wantPuncts := []string{"minimal", "standard", "exclamatory"}
	for i, p := range AllPunctuationHabits() {
		if !p.Valid() || p.String() != wantPuncts[i] {
			t.Fatalf("punct[%d] = (%v, %q), want %q", i, p.Valid(), p.String(), wantPuncts[i])
		}
		parsed, ok := ParsePunctuationHabit(" " + strings.ToUpper(p.String()) + " ")
		if !ok || parsed != p {
			t.Fatalf("ParsePunctuationHabit(%q) = (%v, %v)", p.String(), parsed, ok)
		}
		raw, err := json.Marshal(p)
		if err != nil {
			t.Fatalf("marshal %s: %v", p, err)
		}
		var dec PunctuationHabit
		if err := json.Unmarshal(raw, &dec); err != nil || dec != p {
			t.Fatalf("unmarshal %s: (%v, %v)", raw, dec, err)
		}
	}
	var zeroPunct PunctuationHabit
	if zeroPunct.Valid() || zeroPunct.String() != "" {
		t.Fatalf("zero PunctuationHabit must be invalid: valid=%v str=%q", zeroPunct.Valid(), zeroPunct.String())
	}
	if _, err := json.Marshal(zeroPunct); err == nil {
		t.Fatal("marshaling invalid PunctuationHabit must fail")
	}
	if err := json.Unmarshal([]byte(`"unknown"`), &zeroPunct); err == nil {
		t.Fatal("unmarshaling unknown PunctuationHabit must fail")
	}
}

func TestResolveVoiceBucketMatrix(t *testing.T) {
	allRegs := append(visiblewrite.AllAudienceRegisters(), visiblewrite.AudienceRegister{})
	for _, reg := range allRegs {
		// Document and invalid audiences MUST ALWAYS resolve to zero (invalid) VoiceBucket.
		if got := ResolveVoiceBucket(AudienceDoc, reg); got.Valid() {
			t.Fatalf("ResolveVoiceBucket(AudienceDoc, %q) = %s, want invalid", reg, got)
		}
		if got := ResolveVoiceBucket(AudienceKind{}, reg); got.Valid() {
			t.Fatalf("ResolveVoiceBucket(zero, %q) = %s, want invalid", reg, got)
		}

		// IM DM mapping.
		wantDM := VoiceBucketPeerDM
		switch reg {
		case visiblewrite.RegisterExecutive:
			wantDM = VoiceBucketManagerExec
		case visiblewrite.RegisterExternal:
			wantDM = VoiceBucketExternalSupport
		}
		if got := ResolveVoiceBucket(AudienceIMDM, reg); got != wantDM {
			t.Fatalf("ResolveVoiceBucket(IMDM, %q) = %s, want %s", reg, got, wantDM)
		}

		// IM Group mapping.
		wantGroup := VoiceBucketTeamGroup
		switch reg {
		case visiblewrite.RegisterExecutive:
			wantGroup = VoiceBucketManagerExec
		case visiblewrite.RegisterExternal:
			wantGroup = VoiceBucketExternalSupport
		}
		if got := ResolveVoiceBucket(AudienceIMGroup, reg); got != wantGroup {
			t.Fatalf("ResolveVoiceBucket(IMGroup, %q) = %s, want %s", reg, got, wantGroup)
		}
	}
}

func TestBuildVoiceCalibrationColdStartStatsAndRedaction(t *testing.T) {
	// 1. Cold-start fail-open: invalid bucket, < 3 samples, or non-prose junk -> zero value.
	if cal := BuildVoiceCalibration(VoiceBucket{}, []string{"ok sure", "will do", "looks good"}); cal.Valid() {
		t.Fatal("invalid bucket must produce zero VoiceCalibration")
	}
	if cal := BuildVoiceCalibration(VoiceBucketPeerDM, []string{"ok sure", "will do"}); cal.Valid() {
		t.Fatal("< 3 samples must fail open to zero VoiceCalibration")
	}
	if cal := BuildVoiceCalibration(VoiceBucketPeerDM, []string{
		"https://example.com/only-link",
		"@Alice",
		"/Users/alice/dev/repo/main.go",
		"1234567890",
		"ok sure",
		"will do",
	}); cal.Valid() {
		t.Fatal("only 2 substantive prose samples alongside non-prose junk must fail open to zero VoiceCalibration")
	}

	// 2. Exact median / P90 (odd count = 5), omitsGreeting=true, omitsClosing=true, PunctMinimal.
	minimalSamples := []string{
		"lgtm",                               // 4
		"checking now",                       // 12
		"merged to main",                     // 14
		"sounds good will test after lunch",  // 33
		"looks solid let us deploy at three", // 34
	}
	calMin := BuildVoiceCalibration(VoiceBucketPeerDM, minimalSamples)
	if !calMin.Valid() {
		t.Fatalf("expected valid VoiceCalibration, got %+v", calMin)
	}
	if calMin.Bucket() != VoiceBucketPeerDM || calMin.SampleCount() != 5 ||
		calMin.MedianRunes() != 14 || calMin.P90Runes() != 34 ||
		!calMin.OmitsGreeting() || !calMin.OmitsClosing() ||
		calMin.Punctuation() != PunctMinimal {
		t.Fatalf("unexpected minimal calibration: bucket=%s n=%d med=%d p90=%d noGreet=%v noClose=%v punct=%s",
			calMin.Bucket(), calMin.SampleCount(), calMin.MedianRunes(), calMin.P90Runes(),
			calMin.OmitsGreeting(), calMin.OmitsClosing(), calMin.Punctuation())
	}
	ex := calMin.Exemplars()
	if len(ex) != 3 {
		t.Fatalf("exemplars len = %d, want 3 (%#v)", len(ex), ex)
	}
	// Defensive copy check.
	ex[0] = "MUTATED"
	if calMin.Exemplars()[0] == "MUTATED" {
		t.Fatal("Exemplars() did not return a defensive copy")
	}

	// 3. Even count = 4, formal greetings/closings, PunctStandard.
	formalSamples := []string{
		"Hi Alice, please check the build status. Thanks.",      // 48
		"Hello Bob, I updated the migration plan. Regards.",     // 49
		"Dear team,\nRelease notes are ready.\nBest,\nAlex",     // 46
		"Good morning, let us review the rollout plan. Thanks.", // 53
	}
	calFormal := BuildVoiceCalibration(VoiceBucketManagerExec, formalSamples)
	if !calFormal.Valid() || calFormal.SampleCount() != 4 ||
		calFormal.MedianRunes() != (48+49)/2 || calFormal.P90Runes() != 53 ||
		calFormal.OmitsGreeting() || calFormal.OmitsClosing() ||
		calFormal.Punctuation() != PunctStandard {
		t.Fatalf("unexpected formal calibration: valid=%v n=%d med=%d p90=%d noGreet=%v noClose=%v punct=%s",
			calFormal.Valid(), calFormal.SampleCount(), calFormal.MedianRunes(), calFormal.P90Runes(),
			calFormal.OmitsGreeting(), calFormal.OmitsClosing(), calFormal.Punctuation())
	}

	// 4. PunctExclamatory detection (ASCII ! and fullwidth U+FF01).
	exclamSamples := []string{
		"Awesome work!",
		"Ship it now\uff01",
		"Looks great to me.",
		"Nice catch!",
	}
	calExclam := BuildVoiceCalibration(VoiceBucketTeamGroup, exclamSamples)
	if !calExclam.Valid() || calExclam.Punctuation() != PunctExclamatory {
		t.Fatalf("expected PunctExclamatory, got valid=%v punct=%s", calExclam.Valid(), calExclam.Punctuation())
	}

	// 5. Exemplar redaction & <= 80-rune cap: URLs, emails, paths, long numeric IDs, platform IDs,
	//    @mentions, <at> tags, ⟦r1⟧ slots, control/Cf chars all stripped cleanly.
	dirtySamples := []string{
		"Check https://secret.example.com/p/123 and alice@corp.example.com for job 305108658 now",
		"@Bob <at user_id=\"ou_999\">Bob</at> see /Users/dev/work/app.go todo_abc123 oc_chat99 ⟦r1⟧ right away",
		"Run from C:\\work\\secret\\tool.exe with \u200b\x1b[31mclean\x1b[0m output " + strings.Repeat("word ", 25),
		"Plain short reply for median check.",
	}
	calDirty := BuildVoiceCalibration(VoiceBucketExternalSupport, dirtySamples)
	if !calDirty.Valid() {
		t.Fatal("expected valid calibration for dirty samples")
	}
	for _, item := range calDirty.Exemplars() {
		if utf8.RuneCountInString(item) > MaxVoiceExemplarRunes {
			t.Fatalf("exemplar exceeds %d runes (%d): %q", MaxVoiceExemplarRunes, utf8.RuneCountInString(item), item)
		}
		if urls := visiblewrite.ExtractHTTPURLs(item); len(urls) > 0 {
			t.Fatalf("exemplar leaked URL %v: %q", urls, item)
		}
		for _, forbidden := range []string{"https://", "secret.example.com", "alice@corp", "@Bob", "<at", "ou_999", "/Users/", "todo_abc123", "oc_chat99", "305108658", "C:\\work", "⟦r1⟧", "\u200b", "\x1b"} {
			if strings.Contains(item, forbidden) {
				t.Fatalf("exemplar leaked sensitive token %q: %q", forbidden, item)
			}
		}
	}
}

func TestCoreComposeVoiceCalibrationPromptSerializationAndAirlockAntiCopy(t *testing.T) {
	cal := BuildVoiceCalibration(VoiceBucketPeerDM, []string{
		"Checked ALPHA_EXEMPLAR_99 yesterday, all good",
		"Looks fine to me, let us roll forward",
		"Got it, will verify right after standup",
	})
	if !cal.Valid() {
		t.Fatalf("expected valid calibration: %+v", cal)
	}

	// 1. IM surface serializes recipient.voice_calibration and adopts grounded output.
	recIM := NewRecipientProfile(AudienceIMDM, true, 1, visiblewrite.RegisterEngineer, visiblewrite.PrivacyExternalShared, "peer").
		WithVoiceCalibration(cal)
	intentIM := NewOutboundIntent(
		recIM, visiblewrite.PurposeAsk,
		WithDisclosableFacts([]DisclosableFact{
			NewDisclosableFact("Nightly build passed with 0 failures.", visiblewrite.EpistemicObserved, "ci"),
		}),
		WithRequestedAction("Can we promote it today?"),
	)
	envIM := newTestIMEnvelope("act-vc-im", "RAW INTERNAL")

	var gotPrompt string
	okComp := &stubCompleter{fn: func(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
		gotPrompt = req.UserPrompt()
		return NewCompletionResponse(`{"text":"Nightly build passed with 0 failures, ok to promote today?"}`, false, "m-vc", 60, 20), nil
	}}
	resOK := CoreCompose(context.Background(), okComp, intentIM, envIM, ContextPack{}, DefaultIMDeadline, nil, testSurfacePrompts())
	if !resOK.Adopted() || resOK.Degraded() {
		t.Fatalf("grounded IM output with voice_calibration should adopt: reject=%q guards=%v", resOK.RejectCode(), resOK.GuardCodes())
	}
	var parsed struct {
		Recipient struct {
			VoiceCalibration *struct {
				Bucket        string   `json:"bucket"`
				SampleCount   int      `json:"sample_count"`
				MedianRunes   int      `json:"median_runes"`
				P90Runes      int      `json:"p90_runes"`
				OmitsGreeting bool     `json:"omits_greeting"`
				OmitsClosing  bool     `json:"omits_closing"`
				Punctuation   string   `json:"punctuation"`
				Exemplars     []string `json:"exemplars"`
			} `json:"voice_calibration"`
		} `json:"recipient"`
	}
	if err := json.Unmarshal([]byte(gotPrompt), &parsed); err != nil {
		t.Fatalf("unmarshal prompt JSON: %v", err)
	}
	if parsed.Recipient.VoiceCalibration == nil {
		t.Fatalf("expected recipient.voice_calibration in IM prompt: %s", gotPrompt)
	}
	vc := parsed.Recipient.VoiceCalibration
	if vc.Bucket != "peer_dm" || vc.SampleCount != 3 || vc.Punctuation != "minimal" || !vc.OmitsGreeting || !vc.OmitsClosing || len(vc.Exemplars) != 3 {
		t.Fatalf("unexpected voice_calibration wire payload: %+v", vc)
	}

	// 2. Airlock MUST reject copying an ungrounded fact/symbol from voice_calibration.exemplars!
	copySymComp := &stubCompleter{fn: func(_ context.Context, _ CompletionRequest) (CompletionResponse, error) {
		return NewCompletionResponse(`{"text":"Nightly build passed with 0 failures and ALPHA_EXEMPLAR_99 looks good, ok to promote?"}`, false, "m-vc", 60, 22), nil
	}}
	resCopySym := CoreCompose(context.Background(), copySymComp, intentIM, envIM, ContextPack{}, DefaultIMDeadline, nil, testSurfacePrompts())
	if resCopySym.Adopted() || !resCopySym.SafetyRejected() {
		t.Fatalf("Airlock must reject ungrounded symbol copied from exemplars: adopted=%v safety=%v text=%q",
			resCopySym.Adopted(), resCopySym.SafetyRejected(), resCopySym.Text())
	}
	if strings.Contains(resCopySym.Text(), "ALPHA_EXEMPLAR_99") {
		t.Fatalf("degraded text leaked exemplar symbol: %q", resCopySym.Text())
	}

	// 3. Airlock MUST reject fabricated URL even if model tries inventing one from style cues!
	copyURLComp := &stubCompleter{fn: func(_ context.Context, _ CompletionRequest) (CompletionResponse, error) {
		return NewCompletionResponse(`{"text":"Nightly build passed with 0 failures (https://invented.example.com/status). Can we promote it today?"}`, false, "m-vc", 60, 22), nil
	}}
	resCopyURL := CoreCompose(context.Background(), copyURLComp, intentIM, envIM, ContextPack{}, DefaultIMDeadline, nil, testSurfacePrompts())
	if resCopyURL.Adopted() || !resCopyURL.SafetyRejected() || resCopyURL.RejectCode() != "fabricated_url" {
		t.Fatalf("Airlock must reject fabricated URL: adopted=%v safety=%v reject=%q",
			resCopyURL.Adopted(), resCopyURL.SafetyRejected(), resCopyURL.RejectCode())
	}

	// 4. IM without valid calibration omits recipient.voice_calibration cleanly.
	intentNoCal := NewOutboundIntent(
		NewRecipientProfile(AudienceIMDM, true, 1, visiblewrite.RegisterEngineer, visiblewrite.PrivacyExternalShared, "peer"),
		visiblewrite.PurposeInform,
		WithDisclosableFacts([]DisclosableFact{NewDisclosableFact("Nightly build passed with 0 failures.", visiblewrite.EpistemicObserved, "ci")}),
	)
	noCalComp := &stubCompleter{fn: func(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
		if strings.Contains(req.UserPrompt(), "voice_calibration") {
			t.Errorf("empty voice_calibration must be omitted from prompt JSON: %s", req.UserPrompt())
		}
		return NewCompletionResponse(`{"text":"Nightly build passed with 0 failures."}`, false, "m-vc", 40, 12), nil
	}}
	if res := CoreCompose(context.Background(), noCalComp, intentNoCal, envIM, ContextPack{}, DefaultIMDeadline, nil, testSurfacePrompts()); !res.Adopted() {
		t.Fatalf("IM without calibration failed: %+v", res)
	}

	// 5. Doc surface NEVER serializes IM voice_calibration even if attached to RecipientProfile.
	intentDocWithCal := NewOutboundIntent(
		NewRecipientProfile(AudienceDoc, true, 0, visiblewrite.RegisterExecutive, visiblewrite.PrivacyExternalShared, "").
			WithVoiceCalibration(cal),
		visiblewrite.PurposeInform,
		WithDisclosableFacts([]DisclosableFact{NewDisclosableFact("Nightly build passed with 0 failures.", visiblewrite.EpistemicObserved, "ci")}),
	)
	docComp := &stubCompleter{fn: func(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
		if strings.Contains(req.UserPrompt(), "voice_calibration") {
			t.Errorf("doc surface must omit IM voice_calibration: %s", req.UserPrompt())
		}
		return NewCompletionResponse(`{"text":"## Summary\n\nNightly build passed with 0 failures."}`, false, "m-doc", 50, 18), nil
	}}
	if res := CoreCompose(context.Background(), docComp, intentDocWithCal, newTestDocEnvelope("act-vc-doc", "raw", visiblewrite.RegisterExecutive), ContextPack{}, DefaultDocDeadline, nil, testSurfacePrompts()); !res.Adopted() {
		t.Fatalf("Doc surface failed: %+v", res)
	}

	// 6. PrivacyOwnerPrivate and invalid zero PrivacyScope{} (on either RecipientProfile or Envelope)
	// MUST omit voice_calibration even if pre-attached.
	policyIM, _ := visiblewrite.LookupBuiltin("message_send")
	envOwnerPriv := visiblewrite.NewEnvelope(
		policyIM, "raw",
		visiblewrite.WithActionID("act-vc-env-priv"),
		visiblewrite.WithChannel(visiblewrite.ChannelIM),
		visiblewrite.WithOrigin(visiblewrite.OriginMain),
		visiblewrite.WithPrivacyScope(visiblewrite.PrivacyOwnerPrivate),
		visiblewrite.WithTarget(visiblewrite.NewPayloadTarget(visiblewrite.ChannelIM, "oc_priv")),
	)
	for _, tc := range []struct {
		name string
		rec  RecipientProfile
		env  visiblewrite.Envelope
	}{
		{
			name: "recipient_owner_private",
			rec:  NewRecipientProfile(AudienceIMDM, true, 1, visiblewrite.RegisterEngineer, visiblewrite.PrivacyOwnerPrivate, "peer").WithVoiceCalibration(cal),
			env:  envIM,
		},
		{
			name: "recipient_invalid_zero_scope",
			rec:  (RecipientProfile{audience: AudienceIMDM, externalHuman: true, register: visiblewrite.RegisterEngineer}).WithVoiceCalibration(cal),
			env:  envIM,
		},
		{
			name: "envelope_owner_private",
			rec:  NewRecipientProfile(AudienceIMDM, true, 1, visiblewrite.RegisterEngineer, visiblewrite.PrivacyExternalShared, "peer").WithVoiceCalibration(cal),
			env:  envOwnerPriv,
		},
	} {
		t.Run("omit_"+tc.name, func(t *testing.T) {
			intentPriv := NewOutboundIntent(
				tc.rec,
				visiblewrite.PurposeInform,
				WithDisclosableFacts([]DisclosableFact{NewDisclosableFact("Nightly build passed with 0 failures.", visiblewrite.EpistemicObserved, "ci")}),
			)
			privComp := &stubCompleter{fn: func(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
				if strings.Contains(req.UserPrompt(), "voice_calibration") {
					t.Errorf("%s must omit voice_calibration from prompt JSON: %s", tc.name, req.UserPrompt())
				}
				return NewCompletionResponse(`{"text":"Nightly build passed with 0 failures."}`, false, "m-priv", 40, 12), nil
			}}
			if res := CoreCompose(context.Background(), privComp, intentPriv, tc.env, ContextPack{}, DefaultIMDeadline, nil, testSurfacePrompts()); !res.Adopted() {
				t.Fatalf("%s compose failed: %+v", tc.name, res)
			}
		})
	}
}

func referenceVoiceBucket(aud AudienceKind, reg visiblewrite.AudienceRegister) VoiceBucket {
	if aud != AudienceIMDM && aud != AudienceIMGroup {
		return VoiceBucket{}
	}
	if reg == visiblewrite.RegisterExecutive {
		return VoiceBucketManagerExec
	}
	if reg == visiblewrite.RegisterExternal {
		return VoiceBucketExternalSupport
	}
	if aud == AudienceIMGroup {
		return VoiceBucketTeamGroup
	}
	return VoiceBucketPeerDM
}

func hasSixConsecutiveDigits(s string) bool {
	run := 0
	for i := 0; i < len(s); i++ {
		if s[i] >= '0' && s[i] <= '9' {
			run++
			if run >= 6 {
				return true
			}
		} else {
			run = 0
		}
	}
	return false
}

func extractExemplarSymbol(exemplars []string) string {
	for _, ex := range exemplars {
		for _, tok := range strings.Fields(ex) {
			clean := strings.Trim(tok, ".,!?;:()[]{}\"'")
			if strings.HasPrefix(clean, "EX_SYM_") && len(clean) > len("EX_SYM_") {
				return clean
			}
		}
	}
	return ""
}

func TestVoiceCalibrationAndExemplarAirlockRapid(t *testing.T) {
	audiences := []AudienceKind{AudienceIMDM, AudienceIMGroup, AudienceDoc, {}}
	registers := append(visiblewrite.AllAudienceRegisters(), visiblewrite.AudienceRegister{})
	sampleCounts := []int{0, 1, 2, 3, 4, 5, 8, 12, 17, 20}
	styleProfiles := []string{
		"minimal_bare",
		"standard_formal",
		"exclamatory_short",
		"noisy_sensitive",
		"long_truncated",
	}
	airlockModes := []string{"grounded", "copy_exemplar_symbol", "copy_fabricated_url"}
	leadDelims := []string{" ", "-", ".", "_", "+", ":", ",", "(", "...", "done.", "ok-"}
	sensitiveSpanKinds := []string{
		"email",
		"dotless_email",
		"at_mention",
		"fullwidth_mention",
		"proto_rel_url",
		"https_url",
		"file_url",
		"abs_path",
		"long_id",
	}
	spanPayload := map[string]struct {
		raw       string
		forbidden []string
	}{
		"email":             {raw: "alice@corp.example.com", forbidden: []string{"alice@", "@corp", "corp.example.com", "@"}},
		"dotless_email":     {raw: "alice@localhost", forbidden: []string{"alice@", "localhost", "@"}},
		"at_mention":        {raw: "@Alice", forbidden: []string{"@Alice", "@"}},
		"fullwidth_mention": {raw: "\uff20Alice", forbidden: []string{"\uff20", "Alice"}},
		"proto_rel_url":     {raw: "//internal.corp.com/secret/doc", forbidden: []string{"//internal", "internal.corp.com", "/secret/doc"}},
		"https_url":         {raw: "https://secret.corp.net/a/b", forbidden: []string{"https://", "secret.corp.net"}},
		"file_url":          {raw: "file:///etc/hosts", forbidden: []string{"file://", "/etc/hosts"}},
		"abs_path":          {raw: "/etc/shadow", forbidden: []string{"/etc/shadow", "/etc/"}},
		"long_id":           {raw: "305108658", forbidden: []string{"305108658"}},
	}

	minimalPool := []string{
		"got it EX_SYM_11 will check",
		"looks fine EX_SYM_12 to me",
		"merged EX_SYM_13 just now",
		"checking EX_SYM_14 later",
		"will update EX_SYM_15 after lunch",
		"sounds right EX_SYM_16 ship it",
		"done on EX_SYM_17 my side",
		"ping me EX_SYM_18 if stuck",
	}
	formalPool := []string{
		"Hi Alice, reviewed EX_SYM_21 today. Thanks.",
		"Hello Bob, EX_SYM_22 canary is green. Regards.",
		"Dear team,\nAll EX_SYM_23 tests passed.\nBest,\nAlex",
		"Good morning, please check EX_SYM_24 when free. Thanks.",
		"Hey Carol, EX_SYM_25 metrics look steady. Thank you.",
		"Hi Dan, ready for EX_SYM_26 signoff. Cheers.",
	}
	exclamPool := []string{
		"Awesome EX_SYM_31 work!",
		"Ship EX_SYM_32 now\uff01",
		"Looks great EX_SYM_33!",
		"Nice EX_SYM_34 catch!",
		"All EX_SYM_35 green now!",
		"Thanks EX_SYM_36 a ton!",
	}
	noisyPool := []string{
		"See https://internal.example.com/r/1 EX_SYM_41 and -alice@example.com for 987654321 ok",
		"@Bob <at user_id=\"ou_777\">Bob</at> check /Users/dev/secret.txt EX_SYM_42 todo_xyz9 oc_grp1 ⟦r1⟧",
		"Check C:\\private\\keys.txt and mailto:ops@example.org about 1234567 EX_SYM_43",
		"Verify www.tracker.example.net/items/999999 EX_SYM_44 with \u200b\x07clean prose",
		"Look at //internal.corp.com/secret/doc and om_msg9999 for EX_SYM_45 status",
		"Plain clean follow up EX_SYM_46 note",
	}
	longPool := []string{
		"Long update EX_SYM_51 alpha " + strings.Repeat("token ", 22),
		"Long update EX_SYM_52 beta " + strings.Repeat("detail ", 20),
		"Long update EX_SYM_53 gamma " + strings.Repeat("metric ", 19),
		"Short anchor EX_SYM_54",
	}
	junkPool := []string{
		"",
		"   ",
		"https://example.com/bare",
		"@Alice",
		"\uff20Bob",
		"123456789",
		"/Users/alice/file.go",
	}

	bucketHits := make(map[VoiceBucket]int, 4)
	punctHits := make(map[PunctuationHabit]int, 3)
	spanKindHits := make(map[string]int, len(sensitiveSpanKinds))
	cjkModes := []string{
		"zh_greet_close",
		"zh_greet_only",
		"zh_close_only",
		"zh_bare",
		"ja_greet_close",
		"ja_bare",
	}
	cjkModePools := map[string]struct {
		pool          []string
		wantOmitGreet bool
		wantOmitClose bool
	}{
		"zh_greet_close": {
			pool: []string{
				"你好，请看一下 EX_SYM_CJK_11，谢谢。",
				"您好，方便看下 EX_SYM_CJK_12 吗？麻烦了",
				"早上好，EX_SYM_CJK_13 构建已过，辛苦了！",
				"打扰一下，确认下 EX_SYM_CJK_14 权限，多谢",
				"大家好，EX_SYM_CJK_15 已更新，非常感谢",
			},
			wantOmitGreet: false,
			wantOmitClose: false,
		},
		"zh_greet_only": {
			pool: []string{
				"你好，请看一下 EX_SYM_CJK_21。",
				"下午好，同步一下 EX_SYM_CJK_22 进度",
				"麻烦问下，EX_SYM_CJK_23 是哪个服务？",
				"各位，EX_SYM_CJK_24 窗口改到五点",
			},
			wantOmitGreet: false,
			wantOmitClose: true,
		},
		"zh_close_only": {
			pool: []string{
				"收到 EX_SYM_CJK_31，谢谢",
				"改完了 EX_SYM_CJK_32，辛苦啦🙏",
				"已确认 EX_SYM_CJK_33，拜托了",
				"这边好了 EX_SYM_CJK_34，先这样",
			},
			wantOmitGreet: true,
			wantOmitClose: false,
		},
		"zh_bare": {
			pool: []string{
				"已合入 EX_SYM_CJK_41，晚点我看下",
				"可以，EX_SYM_CJK_42 直接上吧",
				"收到 EX_SYM_CJK_43，下午测",
				"大家一起讨论下 EX_SYM_CJK_44",
				"你好像漏改了 EX_SYM_CJK_45",
				"如果挂了 EX_SYM_CJK_46 就麻烦了",
			},
			wantOmitGreet: true,
			wantOmitClose: true,
		},
		"ja_greet_close": {
			pool: []string{
				"こんにちは、EX_SYM_CJK_51 を確認しました。ありがとうございます。",
				"おはようございます！EX_SYM_CJK_52 の件よろしくお願いします🙇",
				"お疲れ様です、EX_SYM_CJK_53 を共有します。失礼します。",
				"お世話になっております。EX_SYM_CJK_54 確認よろしく",
			},
			wantOmitGreet: false,
			wantOmitClose: false,
		},
		"ja_bare": {
			pool: []string{
				"EX_SYM_CJK_61 をマージしました。午後確認します。",
				"了解です、EX_SYM_CJK_62 問題ないです",
				"EX_SYM_CJK_63 のテスト通りました",
				"今から EX_SYM_CJK_64 を確認します",
			},
			wantOmitGreet: true,
			wantOmitClose: true,
		},
	}
	cjkModeHits := make(map[string]int, len(cjkModes))
	var coldStartHits, docSkipHits, omitGreetTrue, omitGreetFalse, omitCloseTrue, omitCloseFalse int
	var noisyRedactedHits, overlongCappedHits, groundedAdoptedHits, copySymRejectedHits, copyURLRejectedHits int

	const factText = "Staging check passed with 0 errors."

	rapid.Check(t, func(rt *rapid.T) {
		// Fuzz CJK single-line greeting/closing calibration invariants on every iteration.
		cjkMode := rapid.SampledFrom(cjkModes).Draw(rt, "cjkMode")
		cjkSpec := cjkModePools[cjkMode]
		cjkCount := rapid.SampledFrom([]int{3, 4, 5, 6}).Draw(rt, "cjkCount")
		cjkSamples := make([]string, 0, cjkCount)
		for range cjkCount {
			cjkSamples = append(cjkSamples, rapid.SampledFrom(cjkSpec.pool).Draw(rt, "cjkSample"))
		}
		cjkBucket := rapid.SampledFrom(AllVoiceBuckets()).Draw(rt, "cjkBucket")
		cjkCal := BuildVoiceCalibration(cjkBucket, cjkSamples)
		if !cjkCal.Valid() {
			rt.Fatalf("CJK mode %s produced invalid calibration: %+v", cjkMode, cjkCal)
		}
		if cjkCal.OmitsGreeting() != cjkSpec.wantOmitGreet || cjkCal.OmitsClosing() != cjkSpec.wantOmitClose {
			rt.Fatalf("CJK mode %s mismatch: got (omitGreet=%v, omitClose=%v), want (%v, %v), samples=%#v",
				cjkMode, cjkCal.OmitsGreeting(), cjkCal.OmitsClosing(), cjkSpec.wantOmitGreet, cjkSpec.wantOmitClose, cjkSamples)
		}
		for _, ex := range cjkCal.Exemplars() {
			if rc := utf8.RuneCountInString(ex); rc < 2 || rc > MaxVoiceExemplarRunes {
				rt.Fatalf("CJK exemplar rune count %d out of bounds: %q", rc, ex)
			}
		}
		cjkModeHits[cjkMode]++

		// Fuzz randomized leading-delimiter x sensitive-span combinations on every iteration.
		delim := rapid.SampledFrom(leadDelims).Draw(rt, "leadDelim")
		kind := rapid.SampledFrom(sensitiveSpanKinds).Draw(rt, "spanKind")
		spec := spanPayload[kind]
		fuzzSamples := []string{
			"Note one " + delim + spec.raw + " ready",
			"Note two " + delim + spec.raw + " verified",
			"Note three " + delim + spec.raw + " shipped",
		}
		fuzzCal := BuildVoiceCalibration(VoiceBucketPeerDM, fuzzSamples)
		if !fuzzCal.Valid() || len(fuzzCal.Exemplars()) == 0 {
			rt.Fatalf("delimiter fuzz (%q + %s) unexpectedly failed calibration", delim, kind)
		}
		for _, ex := range fuzzCal.Exemplars() {
			if strings.Contains(ex, "@") || strings.Contains(ex, "\uff20") || len(visiblewrite.ExtractHTTPURLs(ex)) > 0 || hasSixConsecutiveDigits(ex) {
				rt.Fatalf("delimiter fuzz (%q + %s) leaked sensitive marker in %q", delim, kind, ex)
			}
			for _, bad := range spec.forbidden {
				if strings.Contains(ex, bad) {
					rt.Fatalf("delimiter fuzz (%q + %s) leaked %q in %q", delim, kind, bad, ex)
				}
			}
		}
		spanKindHits[kind]++

		aud := rapid.SampledFrom(audiences).Draw(rt, "audience")
		reg := rapid.SampledFrom(registers).Draw(rt, "register")
		gotBucket := ResolveVoiceBucket(aud, reg)
		wantBucket := referenceVoiceBucket(aud, reg)
		if gotBucket != wantBucket {
			rt.Fatalf("ResolveVoiceBucket(%v, %v) = %v, want %v", aud, reg, gotBucket, wantBucket)
		}

		profile := rapid.SampledFrom(styleProfiles).Draw(rt, "profile")
		nWant := rapid.SampledFrom(sampleCounts).Draw(rt, "sampleCount")
		var pool []string
		switch profile {
		case "minimal_bare":
			pool = minimalPool
		case "standard_formal":
			pool = formalPool
		case "exclamatory_short":
			pool = exclamPool
		case "noisy_sensitive":
			pool = noisyPool
		default:
			pool = longPool
		}
		samples := make([]string, 0, nWant+2)
		for i := range nWant {
			base := rapid.SampledFrom(pool).Draw(rt, "sample")
			if i%2 == 1 {
				base = " " + base + " "
			}
			samples = append(samples, base)
		}
		if nWant < MinVoiceCalibrationSamples {
			// Inject non-prose junk to ensure junk never inflates valid count above 3.
			samples = append(samples, rapid.SampledFrom(junkPool).Draw(rt, "junk1"), rapid.SampledFrom(junkPool).Draw(rt, "junk2"))
		}

		// Always test BuildVoiceCalibration on a valid IM bucket when aud is Doc/invalid
		// so doc tests still check suppression separately.
		calBucket := gotBucket
		if !calBucket.Valid() {
			calBucket = rapid.SampledFrom(AllVoiceBuckets()).Draw(rt, "fallbackBucket")
		}
		cal := BuildVoiceCalibration(calBucket, samples)

		if nWant < MinVoiceCalibrationSamples {
			if cal.Valid() {
				rt.Fatalf("cold-start nWant=%d unexpectedly produced valid calibration: %+v", nWant, cal)
			}
			coldStartHits++
			return
		}
		if !cal.Valid() {
			rt.Fatalf("nWant=%d profile=%s produced invalid calibration: %+v", nWant, profile, cal)
		}
		bucketHits[cal.Bucket()]++
		punctHits[cal.Punctuation()]++
		if cal.OmitsGreeting() {
			omitGreetTrue++
		} else {
			omitGreetFalse++
		}
		if cal.OmitsClosing() {
			omitCloseTrue++
		} else {
			omitCloseFalse++
		}

		// Independent length oracle.
		var lengths []int
		for _, s := range samples {
			cleaned := cleanVoiceStatSample(s)
			if cleaned == "" {
				continue
			}
			ex := sanitizeVoiceExemplar(cleaned, MaxVoiceExemplarRunes)
			if utf8.RuneCountInString(ex) < 2 || !containsUnicodeLetter(ex) {
				continue
			}
			lengths = append(lengths, utf8.RuneCountInString(cleaned))
		}
		slices.Sort(lengths)
		if cal.SampleCount() != len(lengths) {
			rt.Fatalf("SampleCount=%d != oracle %d", cal.SampleCount(), len(lengths))
		}
		wantMed := lengths[len(lengths)/2]
		if len(lengths)%2 == 0 {
			wantMed = (lengths[len(lengths)/2-1] + lengths[len(lengths)/2]) / 2
		}
		p90Idx := (90*len(lengths)+99)/100 - 1
		if p90Idx < 0 {
			p90Idx = 0
		}
		if p90Idx >= len(lengths) {
			p90Idx = len(lengths) - 1
		}
		wantP90 := lengths[p90Idx]
		if cal.MedianRunes() != wantMed || cal.P90Runes() != wantP90 {
			rt.Fatalf("lengths oracle mismatch: got (med=%d,p90=%d) want (med=%d,p90=%d)",
				cal.MedianRunes(), cal.P90Runes(), wantMed, wantP90)
		}
		if cal.MedianRunes() < lengths[0] || cal.MedianRunes() > cal.P90Runes() || cal.P90Runes() > lengths[len(lengths)-1] {
			rt.Fatalf("quantile monotonicity violated: min=%d med=%d p90=%d max=%d",
				lengths[0], cal.MedianRunes(), cal.P90Runes(), lengths[len(lengths)-1])
		}

		exemplars := cal.Exemplars()
		if len(exemplars) == 0 || len(exemplars) > MaxVoiceExemplars {
			rt.Fatalf("exemplars count %d out of [1, %d]", len(exemplars), MaxVoiceExemplars)
		}
		for _, ex := range exemplars {
			if rc := utf8.RuneCountInString(ex); rc < 2 || rc > MaxVoiceExemplarRunes {
				rt.Fatalf("exemplar rune count %d out of [2, %d]: %q", rc, MaxVoiceExemplarRunes, ex)
			}
			if len(visiblewrite.ExtractHTTPURLs(ex)) > 0 {
				rt.Fatalf("exemplar leaked HTTP URL: %q", ex)
			}
			if strings.Contains(ex, "@") || strings.Contains(ex, "\uff20") || strings.Contains(strings.ToLower(ex), "<at") || strings.Contains(ex, "⟦") {
				rt.Fatalf("exemplar leaked mention/email/slot: %q", ex)
			}
			if hasSixConsecutiveDigits(ex) {
				rt.Fatalf("exemplar leaked >=6-digit ID: %q", ex)
			}
			for _, bad := range []string{"/Users/", "/etc/", "C:\\", "//internal.", "todo_", "oc_", "ou_", "om_"} {
				if strings.Contains(ex, bad) {
					rt.Fatalf("exemplar leaked sensitive prefix %q: %q", bad, ex)
				}
			}
			for _, r := range ex {
				if unicode.Is(unicode.Cf, r) || unicode.IsControl(r) {
					rt.Fatalf("exemplar leaked control/Cf rune U+%04X: %q", r, ex)
				}
			}
		}
		if profile == "noisy_sensitive" {
			noisyRedactedHits++
		}
		if profile == "long_truncated" {
			overlongCappedHits++
		}

		// Doc surface suppression check.
		if aud == AudienceDoc {
			recDoc := NewRecipientProfile(AudienceDoc, true, 0, reg, visiblewrite.PrivacyExternalShared, "").WithVoiceCalibration(cal)
			intentDoc := NewOutboundIntent(
				recDoc, visiblewrite.PurposeInform,
				WithDisclosableFacts([]DisclosableFact{NewDisclosableFact("Release check passed at 99%.", visiblewrite.EpistemicObserved, "ci")}),
			)
			docComp := &stubCompleter{fn: func(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
				if strings.Contains(req.UserPrompt(), "voice_calibration") {
					rt.Fatalf("doc prompt leaked IM voice_calibration: %s", req.UserPrompt())
				}
				return NewCompletionResponse(`{"text":"## Status\n\nRelease check passed at 99%."}`, false, "rapid-doc", 30, 12), nil
			}}
			if res := CoreCompose(context.Background(), docComp, intentDoc, newTestDocEnvelope("act-rapid-doc", "raw", reg), ContextPack{}, DefaultDocDeadline, nil, testSurfacePrompts()); !res.Adopted() {
				rt.Fatalf("doc rapid compose failed: %+v", res)
			}
			docSkipHits++
			return
		}

		// Extract a REAL exemplar symbol actually present in cal.Exemplars() and absent from disclosable_facts.
		extractedSym := extractExemplarSymbol(exemplars)
		if extractedSym == "" {
			rt.Fatalf("expected real EX_SYM_* token inside cal.Exemplars() for profile=%s: %#v", profile, exemplars)
		}
		if strings.Contains(factText, extractedSym) {
			rt.Fatalf("extracted symbol %q must not appear in disclosable_facts", extractedSym)
		}

		// IM CoreCompose + Airlock anti-fact-copy check.
		imAud := aud
		if !imAud.Valid() {
			imAud = AudienceIMDM
		}
		recIM := NewRecipientProfile(imAud, true, 1, reg, visiblewrite.PrivacyExternalShared, "").WithVoiceCalibration(cal)
		intentIM := NewOutboundIntent(
			recIM, visiblewrite.PurposeInform,
			WithDisclosableFacts([]DisclosableFact{
				NewDisclosableFact(factText, visiblewrite.EpistemicObserved, "ci"),
			}),
		)
		mode := rapid.SampledFrom(airlockModes).Draw(rt, "airlockMode")
		comp := &stubCompleter{fn: func(_ context.Context, req CompletionRequest) (CompletionResponse, error) {
			if !strings.Contains(req.UserPrompt(), `"voice_calibration"`) {
				rt.Fatalf("IM prompt missing voice_calibration: %s", req.UserPrompt())
			}
			if !strings.Contains(req.UserPrompt(), extractedSym) {
				rt.Fatalf("IM prompt missing extracted exemplar symbol %q: %s", extractedSym, req.UserPrompt())
			}
			switch mode {
			case "copy_exemplar_symbol":
				return NewCompletionResponse(`{"text":"Staging check passed with 0 errors and `+extractedSym+`."}`, false, "rapid-im", 40, 15), nil
			case "copy_fabricated_url":
				return NewCompletionResponse(`{"text":"Staging check passed with 0 errors https://evil.example.net/copied."}`, false, "rapid-im", 40, 15), nil
			default:
				return NewCompletionResponse(`{"text":"Staging check passed with 0 errors."}`, false, "rapid-im", 40, 15), nil
			}
		}}
		res := CoreCompose(context.Background(), comp, intentIM, newTestIMEnvelope("act-rapid-im", "raw"), ContextPack{}, DefaultIMDeadline, nil, testSurfacePrompts())
		switch mode {
		case "copy_exemplar_symbol":
			if res.Adopted() || !res.SafetyRejected() {
				rt.Fatalf("Airlock failed to reject real exemplar symbol %q: adopted=%v safety=%v", extractedSym, res.Adopted(), res.SafetyRejected())
			}
			if strings.Contains(res.Text(), extractedSym) {
				rt.Fatalf("degraded output leaked real exemplar symbol %q: %q", extractedSym, res.Text())
			}
			copySymRejectedHits++
		case "copy_fabricated_url":
			if res.Adopted() || !res.SafetyRejected() || res.RejectCode() != "fabricated_url" {
				rt.Fatalf("Airlock failed to reject copied URL: adopted=%v reject=%q", res.Adopted(), res.RejectCode())
			}
			copyURLRejectedHits++
		default:
			if !res.Adopted() {
				rt.Fatalf("grounded IM output rejected unexpectedly: reject=%q guards=%v", res.RejectCode(), res.GuardCodes())
			}
			groundedAdoptedHits++
		}
	})

	for _, b := range AllVoiceBuckets() {
		if bucketHits[b] == 0 {
			t.Fatalf("rapid coverage gap: VoiceBucket %s hit 0 times", b)
		}
	}
	for _, p := range AllPunctuationHabits() {
		if punctHits[p] == 0 {
			t.Fatalf("rapid coverage gap: PunctuationHabit %s hit 0 times", p)
		}
	}
	for _, k := range sensitiveSpanKinds {
		if spanKindHits[k] == 0 {
			t.Fatalf("rapid coverage gap: delimiter fuzz spanKind %q hit 0 times", k)
		}
	}
	for _, m := range cjkModes {
		if cjkModeHits[m] == 0 {
			t.Fatalf("rapid coverage gap: CJK mode %q hit 0 times", m)
		}
	}
	if coldStartHits == 0 || docSkipHits == 0 ||
		omitGreetTrue == 0 || omitGreetFalse == 0 ||
		omitCloseTrue == 0 || omitCloseFalse == 0 ||
		noisyRedactedHits == 0 || overlongCappedHits == 0 ||
		groundedAdoptedHits == 0 || copySymRejectedHits == 0 || copyURLRejectedHits == 0 {
		t.Fatalf("rapid coverage gap: cold=%d doc=%d greet=(%d,%d) close=(%d,%d) noisy=%d long=%d ok=%d symRej=%d urlRej=%d",
			coldStartHits, docSkipHits, omitGreetTrue, omitGreetFalse, omitCloseTrue, omitCloseFalse,
			noisyRedactedHits, overlongCappedHits, groundedAdoptedHits, copySymRejectedHits, copyURLRejectedHits)
	}
}

func TestVoiceCalibrationSavedRegressions(t *testing.T) {
	// Regression 1: Words starting with greeting substrings ("high", "history", "best-effort")
	// must NOT falsely trigger greeting or closing detection.
	cal := BuildVoiceCalibration(VoiceBucketPeerDM, []string{
		"high priority fix merged",
		"history looks clean now",
		"doing best effort retry",
	})
	if !cal.Valid() || !cal.OmitsGreeting() || !cal.OmitsClosing() || cal.Punctuation() != PunctMinimal {
		t.Fatalf("substring false-positive regression: valid=%v noGreet=%v noClose=%v punct=%s",
			cal.Valid(), cal.OmitsGreeting(), cal.OmitsClosing(), cal.Punctuation())
	}

	// Regression 2: 4-digit years and 2-digit times survive exemplar sanitization while >=6-digit
	// numeric IDs, emails, URLs, and @mentions right beside punctuation are stripped cleanly.
	calMixed := BuildVoiceCalibration(VoiceBucketTeamGroup, []string{
		"Sync at 14:30 in 2026, ping @Alex: check https://docs.example.com/a?x=1 and 305108658",
		"Email ops@example.org, @Team-lead: verify 987654 before 15:00",
		"Looks ready for 2026 rollout.",
	})
	if !calMixed.Valid() {
		t.Fatal("expected valid calibration for mixed regression")
	}
	joined := strings.Join(calMixed.Exemplars(), "\n")
	if !strings.Contains(joined, "2026") {
		t.Fatalf("4-digit year should survive exemplar sanitization: %q", joined)
	}
	for _, bad := range []string{"@Alex", "@Team-lead", "ops@example.org", "https://", "305108658", "987654"} {
		if strings.Contains(joined, bad) {
			t.Fatalf("sensitive span %q leaked in regression exemplars: %q", bad, joined)
		}
	}

	// Regression 3: Multi-line salutation without English words (structural CJK-like opener)
	// still detects greeting via language-neutral line-1 separator heuristic.
	calMulti := BuildVoiceCalibration(VoiceBucketManagerExec, []string{
		"Team,\nBuild is ready.\nThanks.",
		"Lead:\nMetrics updated.\nRegards.",
		"Owners,\nRollout complete.\nBest,\nSam",
	})
	if !calMulti.Valid() || calMulti.OmitsGreeting() || calMulti.OmitsClosing() {
		t.Fatalf("structural multi-line salutation/signoff regression: valid=%v noGreet=%v noClose=%v",
			calMulti.Valid(), calMulti.OmitsGreeting(), calMulti.OmitsClosing())
	}

	// Regression 4: Leading punctuation/delimiters, dotless internal emails, fullwidth @ mentions,
	// protocol-relative URLs, and extra URI schemes MUST NEVER bypass exemplar sanitization.
	reproCases := []struct {
		name      string
		raw       string
		forbidden []string
		keepProse string
	}{
		{name: "leading_dash_email", raw: "Ping -alice@corp.example.com soon", forbidden: []string{"alice", "corp.example.com", "@"}, keepProse: "Ping"},
		{name: "leading_underscore_email", raw: "Ping _ops@company.com soon", forbidden: []string{"_ops", "company.com", "@"}, keepProse: "Ping"},
		{name: "leading_plus_email", raw: "Ping +1-alice@corp.example.com soon", forbidden: []string{"+1-alice", "corp.example.com", "@"}, keepProse: "Ping"},
		{name: "leading_dots_email", raw: "Ping ...alice@corp.com soon", forbidden: []string{"alice", "corp.com", "@"}, keepProse: "Ping"},
		{name: "single_label_email", raw: "Contact alice@localhost now", forbidden: []string{"alice", "localhost", "@"}, keepProse: "Contact"},
		{name: "dot_adjacent_mention", raw: "done.@Alice", forbidden: []string{"@Alice", "Alice", "@"}, keepProse: "done."},
		{name: "dash_adjacent_mention", raw: "ok-@Bob", forbidden: []string{"@Bob", "Bob", "@"}, keepProse: "ok-"},
		{name: "ellipsis_adjacent_mention", raw: "hi...@Alice", forbidden: []string{"@Alice", "Alice", "@"}, keepProse: "hi..."},
		{name: "fullwidth_at_mention", raw: "Check \uff20Alice please", forbidden: []string{"\uff20", "Alice"}, keepProse: "Check"},
		{name: "proto_relative_url", raw: "See //internal.corp.com/secret/doc now", forbidden: []string{"//internal", "internal.corp.com", "/secret/doc"}, keepProse: "See"},
		{name: "colon_proto_relative_url", raw: "Note ://internal.corp.com/secret/doc verified", forbidden: []string{"//internal", "internal.corp.com", "/secret/doc"}, keepProse: "Note"},
		{name: "custom_scheme_url", raw: "Check s3://private-bucket/secret.tar now", forbidden: []string{"s3://", "private-bucket", "secret.tar"}, keepProse: "Check"},
		{name: "file_scheme_url", raw: "Read file:///etc/hosts now", forbidden: []string{"file://", "/etc/hosts"}, keepProse: "Read"},
		{name: "ws_wss_ssh_urls", raw: "Avoid ws://internal:8080/ws wss://internal/stream ssh://git@host/repo ok", forbidden: []string{"ws://", "wss://", "ssh://", "internal:8080", "git@host"}, keepProse: "Avoid"},
	}
	for _, tc := range reproCases {
		got := sanitizeVoiceExemplar(tc.raw, MaxVoiceExemplarRunes)
		for _, bad := range tc.forbidden {
			if strings.Contains(got, bad) {
				t.Fatalf("regression %s leaked %q in %q (raw=%q)", tc.name, bad, got, tc.raw)
			}
		}
		if tc.keepProse != "" && !strings.Contains(got, tc.keepProse) {
			t.Fatalf("regression %s unexpectedly dropped prose %q in %q", tc.name, tc.keepProse, got)
		}
	}
}

func TestVoiceCalibrationCJKAndEnglishGreetingsClosings(t *testing.T) {
	cases := []struct {
		name      string
		sample    string
		wantGreet bool
		wantClose bool
	}{
		// Single-line Chinese greetings and closings (exact PR #40766 review examples + common forms).
		{"zh_hello_single_line", "你好，请看一下这个。", true, false},
		{"zh_recv_thanks_single_line", "收到，谢谢", false, true},
		{"zh_polite_greet_and_mafanle", "您好，方便看下这个 PR 吗？麻烦了", true, true},
		{"zh_hi_comma", "嗨，刚看到你的消息", true, false},
		{"zh_halou", "哈喽，这个单子可以合了吗", true, false},
		{"zh_good_morning", "早上好，今天几点开会？", true, false},
		{"zh_zaoan", "早安！昨晚的构建过了", true, false},
		{"zh_shangwuhao", "上午好，同步一下进度", true, false},
		{"zh_zhongwuhao", "中午好，午饭后我看下", true, false},
		{"zh_xiawuhao", "下午好，测试报告已经发出来了", true, false},
		{"zh_wanshanghao", "晚上好，这边刚修完", true, false},
		{"zh_dajiahao", "大家好，今天发版窗口改到五点", true, false},
		{"zh_geweihao", "各位好，请看下最新的排期", true, false},
		{"zh_gewei_comma", "各位，请看下最新的排期", true, false},
		{"zh_daraoyixia", "打扰一下，方便确认下权限吗", true, false},
		{"zh_daraoyixia_no_comma", "打扰一下请问这个怎么配", true, false},
		{"zh_daraole", "打扰了，问个配置问题", true, false},
		{"zh_mafanwenxia", "麻烦问下，这个接口是哪个服务", true, false},
		{"zh_mafanwenxia_no_comma", "麻烦问下这个单子什么时候合", true, false},
		{"zh_laojia", "劳驾，帮我看一眼日志", true, false},
		{"zh_nihaoya", "你好呀，方便看下这个 PR 吗", true, false},
		{"zh_thanks_emoji", "收到，谢谢🙏", false, true},
		{"zh_thanks_la", "好的，谢谢啦！", false, true},
		{"zh_thanks_le", "收到，谢谢了。", false, true},
		{"zh_thanks_ni", "改完了，谢谢你", false, true},
		{"zh_ganxie", "看完了，感谢。", false, true},
		{"zh_duoxie", "收到了，多谢", false, true},
		{"zh_feichangganxie", "非常感谢！", false, true},
		{"zh_xinkule", "改完了，辛苦了！", false, true},
		{"zh_xinkula_emoji", "测完了，辛苦啦😊", false, true},
		{"zh_baituole", "明天发我，拜托了", false, true},
		{"zh_laofan", "请看下，劳烦", false, true},
		{"zh_zhuhao", "以上，祝好", false, true},
		{"zh_zaijian", "明天聊，再见", false, true},
		{"zh_huitoujian", "先下线了，回头见", false, true},
		{"zh_xianzheyang", "这边好了，先这样", false, true},
		{"zh_no_comma_thanks", "收到谢谢", false, true},
		{"zh_two_line_signoff", "方案已更新。\n祝好，\n小李", false, true},
		{"zh_multi_line_salutation", "王老师：\n测试已通过。", true, false},

		// Single-line and multi-line Japanese greetings and closings.
		{"ja_konnichiwa_yoroshiku", "こんにちは、確認お願いします。よろしくお願いします。", true, true},
		{"ja_ohayougozaimasu_arigatou", "おはようございます！対応ありがとうございます", true, true},
		{"ja_ohayou_comma", "おはよう、今日の件です", true, false},
		{"ja_konbanwa", "こんばんは、資料を共有します", true, false},
		{"ja_otsukaresama_greet", "お疲れ様です、修正しました", true, false},
		{"ja_osewa_shitsurei", "お世話になっております。資料を共有します。\n失礼します。", true, true},
		{"ja_arigatou_emoji", "対応ありがとう！🙏", false, true},
		{"ja_yoroshiku_emoji", "確認よろしく🙇", false, true},
		{"ja_otsukaresamadeshita", "今日は以上です、お疲れ様でした。", false, true},
		{"ja_two_line_signoff", "資料を共有します。\nよろしくお願いします。\n田中", false, true},
		{"ja_multi_line_salutation", "田中さん、\n確認しました。", true, false},

		// English single-line greetings and closings (parity sanity).
		{"en_hi_thanks", "Hi Sam, please review this PR. Thanks!", true, true},
		{"en_bare", "Merged to main, will watch canary", false, false},

		// Genuine bare/direct Chinese & Japanese IM messages + false-positive avoidance traps.
		{"zh_bare_merged", "已合入，晚点我看下", false, false},
		{"zh_bare_ship", "可以，直接上吧", false, false},
		{"zh_bare_recv", "收到，下午测", false, false},
		{"zh_trap_dajia_yiqi", "大家一起讨论下", false, false},
		{"zh_trap_dajia_haoxiang", "大家好像都同意了", false, false},
		{"zh_trap_nihao_xiang", "你好像漏改了一个文件", false, false},
		{"zh_trap_ninhao_xiang", "您好像发错群了", false, false},
		{"zh_trap_zaoshanghao_duoren", "早上好多人排队", false, false},
		{"zh_trap_xiawuhao_mang", "下午好忙没来得及看", false, false},
		{"zh_trap_gewei_tongshi", "各位同事记得更新状态", false, false},
		{"zh_trap_hai_qilai", "嗨起来吧", false, false},
		{"zh_trap_jiu_mafanle", "如果挂了就麻烦了", false, false},
		{"zh_trap_tai_mafanle", "这样改太麻烦了", false, false},
		{"zh_trap_hen_xinku", "最近很辛苦", false, false},
		{"zh_trap_dasuan_xianzheyang", "我们打算先这样", false, false},
		{"zh_trap_buyong_xiexie", "小事不用谢谢", false, false},
		{"zh_trap_question_xiexie", "什么叫谢谢？", false, false},
		{"ja_bare_merged", "マージしました。午後確認します。", false, false},
		{"ja_bare_ok", "了解です、問題ないです", false, false},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cleaned := cleanVoiceStatSample(tc.sample)
			if cleaned == "" {
				t.Fatalf("cleanVoiceStatSample(%q) returned empty", tc.sample)
			}
			gotGreet := sampleHasGreeting(cleaned)
			gotClose := sampleHasClosing(cleaned)
			if gotGreet != tc.wantGreet || gotClose != tc.wantClose {
				t.Fatalf("sample=%q -> (greet=%v, close=%v), want (%v, %v)",
					tc.sample, gotGreet, gotClose, tc.wantGreet, tc.wantClose)
			}
		})
	}

	// End-to-end BuildVoiceCalibration verification for 3-sample CJK profiles.
	calZHFormal := BuildVoiceCalibration(VoiceBucketPeerDM, []string{
		"你好，请看一下这个。",
		"您好，方便看下这个 PR 吗？麻烦了",
		"早上好，构建结果已经发过去了，谢谢。",
	})
	if !calZHFormal.Valid() || calZHFormal.OmitsGreeting() || calZHFormal.OmitsClosing() {
		t.Fatalf("Chinese formal samples misclassified: valid=%v omitGreet=%v omitClose=%v",
			calZHFormal.Valid(), calZHFormal.OmitsGreeting(), calZHFormal.OmitsClosing())
	}

	calZHCloseOnly := BuildVoiceCalibration(VoiceBucketPeerDM, []string{
		"收到，谢谢",
		"看完了，多谢",
		"改好了，辛苦了",
	})
	if !calZHCloseOnly.Valid() || !calZHCloseOnly.OmitsGreeting() || calZHCloseOnly.OmitsClosing() {
		t.Fatalf("Chinese closing-only samples misclassified: valid=%v omitGreet=%v omitClose=%v",
			calZHCloseOnly.Valid(), calZHCloseOnly.OmitsGreeting(), calZHCloseOnly.OmitsClosing())
	}

	calZHBare := BuildVoiceCalibration(VoiceBucketPeerDM, []string{
		"已合入，晚点我看下",
		"可以，直接上吧",
		"收到，下午测",
	})
	if !calZHBare.Valid() || !calZHBare.OmitsGreeting() || !calZHBare.OmitsClosing() {
		t.Fatalf("Chinese bare direct samples misclassified: valid=%v omitGreet=%v omitClose=%v",
			calZHBare.Valid(), calZHBare.OmitsGreeting(), calZHBare.OmitsClosing())
	}

	calJAFormal := BuildVoiceCalibration(VoiceBucketExternalSupport, []string{
		"こんにちは、資料を確認しました。ありがとうございます。",
		"おはようございます。進捗を共有します。よろしくお願いします。",
		"お世話になっております。対応完了しました。失礼します。",
	})
	if !calJAFormal.Valid() || calJAFormal.OmitsGreeting() || calJAFormal.OmitsClosing() {
		t.Fatalf("Japanese formal samples misclassified: valid=%v omitGreet=%v omitClose=%v",
			calJAFormal.Valid(), calJAFormal.OmitsGreeting(), calJAFormal.OmitsClosing())
	}
}
