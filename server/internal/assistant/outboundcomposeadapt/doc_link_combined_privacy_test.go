package outboundcomposeadapt

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/outboundtext"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/outboundcompose"
	"github.com/nwverse/persona/server/internal/outboundhookwire"
	"github.com/nwverse/persona/server/internal/visiblewrite"
)

// shadowPrivacyBlockedVerdict mirrors assistant.Service.outboundShadowPrivacyBlocked:
// a privacy settings read or invalid-mode error, model-only screening, or a
// privacy signal in the text. The root send path ORs this with the owner
// review screen (needsPrivacyReview) and passes the combined result to every
// consumer, including CheckLocalDocLinks.
func shadowPrivacyBlockedVerdict(mode string, modeErr error, text string) bool {
	return modeErr != nil || mode == "model_only" || outboundtext.PrivacySignal(text)
}

// TestCheckLocalDocLinksCombinedPrivacyVerdictBlocksDocumentPrepare locks the
// residual manual-send defect: when neither the standing grant nor the auto-send
// screen ran the owner privacy review (needsPrivacyReview == false), the
// doc-link hook must still receive the SAME combined privacy verdict as shadow
// fan-out. For each shadow cause (PrivacySignal, model_only mode, settings read
// error) the document provider must see zero Prepare calls; an unblocked draft
// still reaches it as the control. The provider counter is mutex-backed so this
// is safe under -race.
func TestCheckLocalDocLinksCombinedPrivacyVerdictBlocksDocumentPrepare(t *testing.T) {
	const docURL = "https://example.com/docx/design-spec"

	// The phone number is a real PrivacySignal hit; assert it through the same
	// detector the root predicate uses so the "privacy signal" case is genuine.
	signalText := "Please review " + docURL + " and reach me at +1 (202) 555-0142."
	if !outboundtext.PrivacySignal(signalText) {
		t.Fatal("fixture must trigger outboundtext.PrivacySignal")
	}
	benignText := "Please review " + docURL + " before the standup."
	if outboundtext.PrivacySignal(benignText) {
		t.Fatal("control fixture must not trigger PrivacySignal")
	}

	cases := []struct {
		name        string
		text        string
		mode        string
		modeErr     error
		ownerReview bool // needsPrivacyReview in the manual send
		wantBlocked bool
		wantCalls   int
	}{
		{
			name:        "privacy_signal_without_owner_screen",
			text:        signalText,
			mode:        "rules_and_model",
			ownerReview: false,
			wantBlocked: true,
			wantCalls:   0,
		},
		{
			name:        "model_only_without_owner_screen",
			text:        benignText,
			mode:        "model_only",
			ownerReview: false,
			wantBlocked: true,
			wantCalls:   0,
		},
		{
			name:        "settings_read_error_without_owner_screen",
			text:        benignText,
			mode:        "",
			modeErr:     errors.New("privacy settings unavailable"),
			ownerReview: false,
			wantBlocked: true,
			wantCalls:   0,
		},
		{
			name:        "owner_review_blocks_even_without_shadow_hit",
			text:        benignText,
			mode:        "rules_and_model",
			ownerReview: true,
			wantBlocked: true,
			wantCalls:   0,
		},
		{
			name:        "unblocked_manual_draft_reaches_provider",
			text:        benignText,
			mode:        "rules_and_model",
			ownerReview: false,
			wantBlocked: false,
			wantCalls:   1,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			shadowBlocked := shadowPrivacyBlockedVerdict(tc.mode, tc.modeErr, tc.text)
			combinedBlocked := tc.ownerReview || shadowBlocked
			if combinedBlocked != tc.wantBlocked {
				t.Fatalf("combined privacy verdict=%t, want %t (shadow=%t ownerReview=%t)",
					combinedBlocked, tc.wantBlocked, shadowBlocked, tc.ownerReview)
			}

			src := &hookShadowSource{}
			prov := &hookShadowProvider{
				id: "document-brief",
				prepareRes: outboundhookwire.PrepareResult{Annotations: []outboundhookwire.Annotation{
					{Code: testHintReferencedDocStale, Severity: "info"},
				}},
			}
			src.set(prov)
			comp, _, _ := newHookCaptureComp(t, src)

			_, _ = comp.CheckLocalDocLinks(
				context.Background(), outboundcompose.ModeEnforce, tc.text, "acct-a",
				visiblewrite.PrivacyExternalShared, i18n.En, combinedBlocked,
			)

			prepareN, _ := prov.counts()
			if prepareN != tc.wantCalls {
				t.Fatalf("document provider Prepare calls=%d, want %d for combinedBlocked=%t",
					prepareN, tc.wantCalls, combinedBlocked)
			}
			if tc.wantCalls == 0 && prov.lastReq.Text != "" {
				// Zero calls means the provider never populated a request; a
				// non-empty lastReq would mean the blocked body crossed the gate.
				t.Fatalf("blocked draft reached the provider request: %q", prov.lastReq.Text)
			}
			if tc.wantCalls == 1 && !strings.Contains(prov.lastReq.Text, docURL) {
				t.Fatalf("control draft must reach the provider with its doc URL, got %q", prov.lastReq.Text)
			}
		})
	}
}

// TestCheckLocalDocLinksRechecksEnforceRewrittenText locks the residual P1 where
// the combined privacy verdict was computed on prepared.EditableText, but the
// enforce-adopted card can replace the draft with a different
// prepCard.EditableText before the doc-link fan-out. A rewrite that introduces
// a privacy signal must be re-judged on the ACTUAL fan-out text; otherwise the
// stale "clean" verdict lets the document-link provider run. The root fix
// evaluates ownerReview || shadowPrivacyBlocked(prepCard.EditableText) at the
// call site; this test drives that same two-stage verdict through the gate.
func TestCheckLocalDocLinksRechecksEnforceRewrittenText(t *testing.T) {
	const docURL = "https://example.com/docx/design-spec"
	original := "Please review " + docURL + " before the standup."
	// The enforce rewrite surfaces a contact detail the original did not contain.
	rewritten := "Please review " + docURL + " and call me back at +1 (202) 555-0142."

	if outboundtext.PrivacySignal(original) {
		t.Fatal("original draft must be clean")
	}
	if !outboundtext.PrivacySignal(rewritten) {
		t.Fatal("enforce-rewritten draft must carry a privacy signal")
	}

	const (
		ownerReview = false
		privMode    = "rules_and_model"
	)
	// The stale verdict the bug used: computed once on the original prepared text.
	staleBlocked := ownerReview || shadowPrivacyBlockedVerdict(privMode, nil, original)
	if staleBlocked {
		t.Fatal("stale verdict on the clean original must be unblocked")
	}
	// The corrected verdict: re-run the combined judgment on the rewritten text.
	recheckedBlocked := ownerReview || shadowPrivacyBlockedVerdict(privMode, nil, rewritten)
	if !recheckedBlocked {
		t.Fatal("rechecked verdict on the rewritten text must block")
	}

	newComp := func(t *testing.T) (*Component, *hookShadowProvider) {
		t.Helper()
		src := &hookShadowSource{}
		prov := &hookShadowProvider{
			id: "document-brief",
			prepareRes: outboundhookwire.PrepareResult{Annotations: []outboundhookwire.Annotation{
				{Code: testHintReferencedDocStale, Severity: "info"},
			}},
		}
		src.set(prov)
		comp, _, _ := newHookCaptureComp(t, src)
		return comp, prov
	}

	// The fix: pass the rechecked verdict for the rewritten text -> zero Prepare.
	compBlocked, provBlocked := newComp(t)
	_, _ = compBlocked.CheckLocalDocLinks(
		context.Background(), outboundcompose.ModeEnforce, rewritten, "acct-a",
		visiblewrite.PrivacyExternalShared, i18n.En, recheckedBlocked,
	)
	if n, _ := provBlocked.counts(); n != 0 {
		t.Fatalf("rewritten signal text with rechecked verdict must make zero Prepare calls, got %d", n)
	}
	if provBlocked.lastReq.Text != "" {
		t.Fatalf("blocked rewritten text must not reach the provider request: %q", provBlocked.lastReq.Text)
	}

	// Control: the stale verdict (what the bug passed) on the same rewritten text
	// would let Prepare run, proving the recheck is what closes the bypass.
	compStale, provStale := newComp(t)
	_, _ = compStale.CheckLocalDocLinks(
		context.Background(), outboundcompose.ModeEnforce, rewritten, "acct-a",
		visiblewrite.PrivacyExternalShared, i18n.En, staleBlocked,
	)
	if n, _ := provStale.counts(); n != 1 {
		t.Fatalf("stale verdict control should allow one Prepare, got %d", n)
	}
	if !strings.Contains(provStale.lastReq.Text, "555-0142") {
		t.Fatalf("stale-verdict control must fan the rewritten text (with signal) to the provider, got %q",
			provStale.lastReq.Text)
	}
}

// TestDocLinkTargetScopeClassifiesSelfAndBlocksProvider locks the third P1: the
// manual card path used to hardcode PrivacyExternalShared for CheckLocalDocLinks,
// so a self/Saved-Messages/self-DM target could fan the draft to the document
// provider even with no privacy signal. The root now passes
// Component.MessageSendCoreScope, the same target-derived classification the hook
// envelope uses. This test pins both the classification and the scope gate: an
// owner-private scope makes zero Prepare calls even with privacyBlocked=false
// and signal-free text; an external-shared control still reaches the provider.
func TestDocLinkTargetScopeClassifiesSelfAndBlocksProvider(t *testing.T) {
	const docURL = "https://example.com/docx/design-spec"
	clean := "Please review " + docURL + " before the standup."

	classifier := &Component{}
	selfScope := classifier.MessageSendCoreScope("larkcli", "self", "", "", nil, "")
	if selfScope != visiblewrite.PrivacyOwnerPrivate {
		t.Fatalf("target self must classify owner-private, got %s", selfScope)
	}
	savedScope := classifier.MessageSendCoreScope("larkcli", "oc_chat", "Saved Messages", "Owner", nil, "")
	if savedScope != visiblewrite.PrivacyOwnerPrivate {
		t.Fatalf("Saved Messages title must classify owner-private, got %s", savedScope)
	}
	externalScope := classifier.MessageSendCoreScope("larkcli", "oc_team", "Team channel", "Owner", nil, "")
	if externalScope != visiblewrite.PrivacyExternalShared {
		t.Fatalf("ordinary IM target must keep external-shared scope, got %s", externalScope)
	}

	newComp := func(t *testing.T) (*Component, *hookShadowProvider) {
		t.Helper()
		src := &hookShadowSource{}
		prov := &hookShadowProvider{
			id: "document-brief",
			prepareRes: outboundhookwire.PrepareResult{Annotations: []outboundhookwire.Annotation{
				{Code: testHintReferencedDocStale, Severity: "info"},
			}},
		}
		src.set(prov)
		comp, _, _ := newHookCaptureComp(t, src)
		return comp, prov
	}

	// Owner-private target with no privacy verdict: scope alone must block fan-out.
	compPrivate, provPrivate := newComp(t)
	_, _ = compPrivate.CheckLocalDocLinks(
		context.Background(), outboundcompose.ModeEnforce, clean, "acct-a",
		selfScope, i18n.En, false,
	)
	if n, _ := provPrivate.counts(); n != 0 {
		t.Fatalf("owner-private scope must make zero Prepare calls even when privacyBlocked=false, got %d", n)
	}
	if provPrivate.lastReq.Text != "" {
		t.Fatalf("owner-private draft must not reach the provider request: %q", provPrivate.lastReq.Text)
	}

	// External-shared control reaches the provider as before.
	compExternal, provExternal := newComp(t)
	_, _ = compExternal.CheckLocalDocLinks(
		context.Background(), outboundcompose.ModeEnforce, clean, "acct-a",
		externalScope, i18n.En, false,
	)
	if n, _ := provExternal.counts(); n != 1 {
		t.Fatalf("external-shared control should allow one Prepare, got %d", n)
	}
}
