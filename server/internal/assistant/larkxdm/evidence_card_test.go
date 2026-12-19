package larkxdm

import (
	"strings"
	"testing"
)

// A workspace draft with failed reads must surface the no-live-evidence warning on the owner decision card.
func TestDecisionCardWarnsWhenWorkspaceReadFailed(t *testing.T) {
	s, h, rec := newTestService("all_confirm")
	rec.WorkspaceRevision = "rev-1"
	rec.WorkspaceFailures = 1
	if err := s.larkxDMBook().save(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	res := call(s, rec, "the project data stopped on 12.10")
	if res.IsError {
		t.Fatalf("hold failed: %+v", res)
	}
	if h.decisions != 1 || len(h.backgrounds) != 1 {
		t.Fatalf("decisions=%d backgrounds=%d", h.decisions, len(h.backgrounds))
	}
	if !strings.Contains(h.backgrounds[0], "没有取得任何实时工作区证据") {
		t.Fatalf("card background missing evidence warning: %q", h.backgrounds[0])
	}
}

// A healthy workspace draft (failures reset to zero) must not carry the warning.
func TestDecisionCardNoWarningWhenEvidenceOK(t *testing.T) {
	s, h, rec := newTestService("all_confirm")
	rec.WorkspaceRevision = "rev-1"
	rec.WorkspaceFailures = 0
	if err := s.larkxDMBook().save(t.Context(), h); err != nil {
		t.Fatal(err)
	}
	if res := call(s, rec, "fresh evidence answer"); res.IsError {
		t.Fatalf("hold failed: %+v", res)
	}
	if len(h.backgrounds) != 1 || strings.Contains(h.backgrounds[0], "没有取得任何实时工作区证据") {
		t.Fatalf("healthy draft carried the evidence warning: %q", h.backgrounds)
	}
}
