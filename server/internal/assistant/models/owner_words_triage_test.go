package models

import (
	"context"
	"net/http"
	"slices"
	"testing"

	"github.com/nwverse/persona/server/internal/assistantwire"
)

// The owner-words triage keeps a record of its own under Sorting (#28773): it follows Sorting until it is given a
// model, a save sets it apart without moving Sorting or Sorting's other uses, and a reset follows Sorting again.
// Names and models are placeholders.
func TestOwnerWordsTriageCanBeSetApartFromSorting(t *testing.T) {
	s, _, _ := modelService(t)
	ctx := context.Background()
	putLaunchers(t, s, apiProviderL1(t, s, "fast", "messages"), apiProviderL1(t, s, "deep", "messages"))
	if w := modelRequest(s, http.MethodPatch, "inbox.triage", `{"revision":0,"provider":"launcher.fast"}`); w.Code != http.StatusOK {
		t.Fatalf("Sorting's provider: %d %s", w.Code, w.Body.String())
	}
	triage := assistantwire.PurposeOwnerWordsTriage
	provider := func(id string) string {
		t.Helper()
		b, err := s.ResolveModel(ctx, id)
		if err != nil {
			t.Fatalf("%s: %v", id, err)
		}
		return b.Provider
	}
	if got := provider(triage); got != "launcher.fast" {
		t.Fatalf("with nothing saved the triage runs on %q, want Sorting's launcher.fast", got)
	}
	if p := purposeOf(t, s, triage); !slices.Contains(p.Fields, "provider") || !slices.Contains(p.Fields, "model") || p.CategoryID != "inbox.triage" {
		t.Fatalf("the triage is not offered as a use of its own under Sorting: %+v", p)
	}
	if w := modelRequest(s, http.MethodPatch, triage, `{"revision":0,"provider":"launcher.deep","model":"deep-large"}`); w.Code != http.StatusOK {
		t.Fatalf("the triage's own model: %d %s", w.Code, w.Body.String())
	}
	if b, _ := s.ResolveModel(ctx, triage); b.Provider != "launcher.deep" || b.Model != "deep-large" {
		t.Fatalf("the triage runs on %+v, want its own launcher.deep / deep-large", b)
	}
	for _, id := range []string{"inbox.triage", PurposeInfoTag, PurposeCaptureSort} {
		if got := provider(id); got != "launcher.fast" {
			t.Fatalf("%s moved with the triage: %q", id, got)
		}
	}
	if r, err := s.ModelRecord(ctx, "inbox.triage"); err != nil || r.Binding.Provider != "launcher.fast" {
		t.Fatalf("Sorting's record changed: %+v %v", r, err)
	}
	if w := modelRequest(s, http.MethodPatch, triage, `{"revision":1,"provider":null}`); w.Code != http.StatusOK {
		t.Fatalf("following Sorting again: %d %s", w.Code, w.Body.String())
	}
	if got := provider(triage); got != "launcher.fast" {
		t.Fatalf("reset, the triage runs on %q, want Sorting's launcher.fast", got)
	}
}
