package writers

import (
	"strings"
	"testing"
	"time"

	"github.com/nwverse/persona/server/internal/recordingwire"
)

func TestMinutesReferencedMaterialLocalizedHeadings(t *testing.T) {
	start := time.Date(2026, 11, 10, 14, 0, 0, 0, goldenZone)
	for lang, wantHeading := range map[string]string{
		"en":      "## Referenced material",
		"zh-Hans": "## 引用材料",
		"ja":      "## 参照資料",
	} {
		m := &Minutes{
			Title:    "Sync",
			When:     "2026-11-10 14:00–14:10",
			Language: lang,
			Points:   []MinutesPoint{{Text: "Reviewed spec", At: 10, Artifact: 1}},
			References: []MinutesReference{
				{N: 1, Kind: recordingwire.ArtifactDoc, Title: "Spec", URL: "https://docs.example.com/docx/spec", Sharer: "Alice", Cited: true},
			},
		}
		md := renderMinutes(m, start, goldenZone)
		if !strings.Contains(md, wantHeading) {
			t.Errorf("lang %s: markdown lacks %q:\n%s", lang, wantHeading, md)
		}
		if !strings.Contains(md, "[Spec](https://docs.example.com/docx/spec)") {
			t.Errorf("lang %s: markdown lacks doc link:\n%s", lang, md)
		}
	}
}
