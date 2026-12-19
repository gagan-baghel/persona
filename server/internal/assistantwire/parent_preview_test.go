package assistantwire

import (
	"encoding/json"
	"testing"
)

func TestParentEvidenceKind(t *testing.T) {
	for _, tc := range []struct {
		kind ParentEvidenceKind
		wire string
	}{
		{ParentEvidenceSourceTask, "source_task"},
		{ParentEvidenceRepositoryLink, "repository_link"},
		{ParentEvidencePossibleDuplicate, "possible_duplicate"},
	} {
		if !tc.kind.Valid() {
			t.Errorf("%q should be valid", tc.kind)
		}
		got, err := json.Marshal(ParentEvidence{Kind: tc.kind})
		want := `{"kind":"` + tc.wire + `","detail":""}`
		if err != nil || string(got) != want {
			t.Errorf("marshal %q: got %s, %v, want %s", tc.kind, got, err, want)
		}
	}
	if ParentEvidenceKind("").Valid() || ParentEvidenceKind("unknown").Valid() {
		t.Error("empty and unknown evidence kinds should be invalid")
	}
}
