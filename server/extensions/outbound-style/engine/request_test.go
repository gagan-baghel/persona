package engine

import (
	"strings"
	"testing"
)

func TestParseSlotKindAcceptsCanonicalEntityRef(t *testing.T) {
	got := ParseSlotKind("entity_ref")
	if got != SlotKindEntity {
		t.Fatalf("ParseSlotKind(entity_ref) = %q, want SlotKindEntity", got.String())
	}
	if want := "entity_ref"; got.String() != want {
		t.Fatalf("SlotKindEntity.String() = %q, want canonical %q", got.String(), want)
	}
	// Legacy aliases keep resolving to the same canonical kind.
	for _, raw := range []string{"entity", "ref", "reference", "ENTITY_REF", " Entity "} {
		if k := ParseSlotKind(raw); k != SlotKindEntity {
			t.Errorf("ParseSlotKind(%q) = %q, want entity_ref", raw, k.String())
		}
	}
}

func TestSlotPresentInRequiresCanonicalPlaceholder(t *testing.T) {
	s := NewSlot("mention-1", SlotKindMention, "")
	if want := "⟦mention-1⟧"; s.Placeholder() != want {
		t.Fatalf("Placeholder() = %q, want %q", s.Placeholder(), want)
	}
	if !s.PresentIn("Hi ⟦mention-1⟧ please review") {
		t.Fatal("placeholder present in text must report true")
	}
	if s.PresentIn("Hi @Name please review") {
		t.Fatal("bare display label @Name must not count as the minted placeholder")
	}
}

// TestBuildPromptAuthorizesOnlySlotsPresentInDraft pins the placeholder
// filtering: slot metadata whose token never appears in the editable draft
// must not be listed as an output-authorized placeholder, while a real token
// is listed with its canonical kind.
func TestBuildPromptAuthorizesOnlySlotsPresentInDraft(t *testing.T) {
	draft := "Hi ⟦r1⟧ and @Name, please review."
	m := externalMessage(draft)
	m.slots = []Slot{
		NewSlot("r1", SlotKindEntity, "order service"),
		NewSlot("mention-1", SlotKindMention, "Name"),
	}
	prep := PrepareMessage(m)
	_, user := BuildPrompt(prep, m, ContextPack{})

	if !strings.Contains(user, "⟦r1⟧") || !strings.Contains(user, "entity_ref") {
		t.Fatalf("present entity slot with canonical kind must be authorized:\n%s", user)
	}
	if strings.Contains(user, "mention-1") || strings.Contains(user, "⟦mention-1⟧") {
		t.Fatalf("slot absent from draft must not be advertised as an authorized placeholder:\n%s", user)
	}
}

// TestValidateSlotRetentionRejectsPhantomPlaceholder pins the guard half of
// the same fix: a token absent from the draft but emitted by the model is an
// unauthorized slot even if it appears only once.
func TestValidateSlotRetentionRejectsPhantomPlaceholder(t *testing.T) {
	draft := "Hi @Name, please review."
	prep := PrepareMessage(externalMessage(draft))
	prep.slots = []Slot{NewSlot("mention-1", SlotKindMention, "Name")}

	// One phantom occurrence must be rejected (the old repetition bound let a
	// single emission through).
	diags := validateSlotAndLinkRetention(prep, "Hi ⟦mention-1⟧, please review.")
	if len(diags) != 1 || diags[0].Code() != DiagUnauthorizedSlot {
		t.Fatalf("diags = %+v, want one unauthorized-slot diagnostic", diags)
	}

	// No phantom token: the metadata-only slot imposes no retention failure.
	if diags := validateSlotAndLinkRetention(prep, "Hi @Name, please review."); len(diags) != 0 {
		t.Fatalf("draft without the token and candidate without it must pass, got %+v", diags)
	}
}
