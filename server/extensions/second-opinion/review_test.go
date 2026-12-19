package secondopinion

import (
	"encoding/json"
	"testing"
)

func TestParseModelReviewPrioritizesBlockingAndFiltersEmpty(t *testing.T) {
	t.Run("6th blocking finding is preserved over lower-severity items", func(t *testing.T) {
		payload := map[string]any{
			"outcome": "no_blocking_found",
			"summary": "Review summary",
			"findings": []map[string]string{
				{"severity": "note", "title": "Note 1", "detail": "d1"},
				{"severity": "concern", "title": "Concern 1", "detail": "d2"},
				{"severity": "note", "title": "Note 2", "detail": "d3"},
				{"severity": "concern", "title": "Concern 2", "detail": "d4"},
				{"severity": "note", "title": "Note 3", "detail": "d5"},
				{"severity": "blocking", "title": "Blocker 6", "detail": "Critical data loss"},
			},
			"uncovered_scope": []string{"runtime"},
		}
		raw, _ := json.Marshal(payload)
		outcome, _, findings, _, err := parseModelReview(string(raw), "en")
		if err != nil {
			t.Fatalf("parseModelReview: %v", err)
		}
		if outcome != SecondOpinionBlockingFound {
			t.Fatalf("outcome = %q, want blocking_found", outcome)
		}
		if len(findings) != 5 {
			t.Fatalf("len(findings) = %d, want 5", len(findings))
		}
		if findings[0].Severity != FindingSeverityBlocking || findings[0].Title != "Blocker 6" {
			t.Fatalf("findings[0] = %+v, want Blocker 6 first", findings[0])
		}
		// Stable ordering within same severity: Concern 1 before Concern 2, Note 1 before Note 2.
		if findings[1].Title != "Concern 1" || findings[2].Title != "Concern 2" || findings[3].Title != "Note 1" || findings[4].Title != "Note 2" {
			t.Fatalf("unexpected stable ordering: %+v", findings)
		}
	})

	t.Run("empty blocking item does not emit blocking_found with empty findings", func(t *testing.T) {
		raw := `{"outcome":"blocking_found","summary":"ok","findings":[{"severity":"blocking","title":"  ","detail":""}],"uncovered_scope":[]}`
		outcome, _, findings, uncovered, err := parseModelReview(raw, "en")
		if err != nil {
			t.Fatalf("parseModelReview: %v", err)
		}
		if len(findings) != 0 {
			t.Fatalf("expected 0 findings, got %+v", findings)
		}
		if outcome != SecondOpinionNoBlockingFound {
			t.Fatalf("outcome = %q, want no_blocking_found", outcome)
		}
		if len(uncovered) == 0 {
			t.Fatal("expected non-empty uncovered_scope fallback when no_blocking_found")
		}
	})
}
