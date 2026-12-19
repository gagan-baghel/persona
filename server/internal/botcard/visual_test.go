package botcard

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDetectImageMIME(t *testing.T) {
	cases := []struct {
		name     string
		data     []byte
		wantMIME string
		wantExt  string
		wantOK   bool
	}{
		{"png", []byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n', 0, 0}, "image/png", ".png", true},
		{"jpeg", []byte{0xff, 0xd8, 0xff, 0xe0, 0, 0}, "image/jpeg", ".jpg", true},
		{"gif87", []byte("GIF87a\x01\x00"), "image/gif", ".gif", true},
		{"gif89", []byte("GIF89a\x01\x00"), "image/gif", ".gif", true},
		{"webp", []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), "image/webp", ".webp", true},
		{"bmp", []byte("BM\x36\x00\x00\x00\x00\x00\x00\x00\x36\x00\x00\x00"), "image/bmp", ".bmp", true},
		{"bmp too short", []byte("B"), "", "", false},
		{"svg rejected", []byte(`<svg xmlns="http://www.w3.org/2000/svg"></svg>`), "", "", false},
		{"html rejected", []byte(`<html><body>hi</body></html>`), "", "", false},
		{"pdf rejected", []byte(`%PDF-1.7`), "", "", false},
		{"text rejected", []byte(`hello world`), "", "", false},
		{"empty rejected", nil, "", "", false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			mime, ext, ok := DetectImageMIME(tc.data)
			if ok != tc.wantOK || mime != tc.wantMIME || ext != tc.wantExt {
				t.Fatalf("DetectImageMIME = (%q, %q, %v), want (%q, %q, %v)", mime, ext, ok, tc.wantMIME, tc.wantExt, tc.wantOK)
			}
		})
	}
}

func TestValidImageKeyAndNormalizeVisualURL(t *testing.T) {
	validKeys := []string{"img_v2_abc123", "img_v3_0293_abcd-ef01"}
	for _, k := range validKeys {
		if !ValidImageKey(k) {
			t.Errorf("ValidImageKey(%q) = false, want true", k)
		}
	}
	badKeys := []string{"", "img_", "img_123", "file_v2_abc123", "img_v3_bad key", "img_v3_bad\nkey", "img_v3_bad](https://evil.test)", "img_" + strings.Repeat("a", 130)}
	for _, k := range badKeys {
		if ValidImageKey(k) {
			t.Errorf("ValidImageKey(%q) = true, want false", k)
		}
	}

	goodURLs := []struct {
		in   string
		want string
	}{
		{"https://preview.example.com/run/42?tab=ui", "https://preview.example.com/run/42?tab=ui"},
		{"http://localhost:3000/report", "http://localhost:3000/report"},
		{"https://preview.example.com/chart(v2)?q=1", "https://preview.example.com/chart%28v2%29?q=1"},
	}
	for _, tc := range goodURLs {
		got, ok := NormalizeVisualURL(tc.in)
		if !ok || got != tc.want {
			t.Errorf("NormalizeVisualURL(%q) = (%q, %v), want (%q, true)", tc.in, got, ok, tc.want)
		}
	}
	badURLs := []string{
		"",
		"javascript:alert(1)",
		"JAVASCRIPT:alert(1)",
		"data:image/png;base64,iVBORw0KGgo=",
		"file:///etc/passwd",
		"ftp://example.com/file.png",
		"https://example.com/a\r\nb",
		"https://example.com/a b",
		"https:///no-host",
		"https://example.com/" + strings.Repeat("a", maxOpenURLLen+10),
	}
	for _, u := range badURLs {
		if got, ok := NormalizeVisualURL(u); ok {
			t.Errorf("NormalizeVisualURL(%q) = (%q, true), want rejected", u, got)
		}
	}
}

func TestPanelElementsImageMetricRowsAndStripImages(t *testing.T) {
	c := NewCard("Decide: UI update", Orange, "UI update").Tag("To decide", Orange)
	c.Markdown("Approve new layout?")
	c.Buttons(
		Btn("Approve", Primary, map[string]any{"a": "accept"}),
		Overflow(map[string]any{"a": "accept"}, MenuItem{Label: "You decide", Value: map[string]any{"resp": "decide_yourself"}}),
	)
	hdrRow := MetricColumnsRow([]string{"Metric", "Before", "After"}, []int{2, 1, 1}, true)
	dataRow := MetricColumnsRow([]string{"LCP | [spoof](https://evil.test)\n`code`", "3.2s", "1.4s"}, []int{2, 1, 1}, false)
	img := ImageBlock("img_v3_0123456789", "Checkout screenshot (mobile)")
	if img == nil || hdrRow == nil || dataRow == nil {
		t.Fatalf("expected non-nil img and metric column rows")
	}
	// Attempting to nest a table or form inside PanelElements must be filtered out automatically.
	forbiddenTbl := TableBlock(
		[]TableColumn{NewTableColumn("metric", "Metric"), NewTableColumn("after", "After")},
		[]map[string]any{{"metric": "LCP", "after": "1.4s"}},
	)
	c.PanelElements("Visual evidence & details", false, forbiddenTbl, hdrRow, dataRow, img, ImageBlock("bad_key", "ignored"))

	raw := c.JSON()
	if err := ValidateOverflowActions(raw); err != nil {
		t.Fatalf("ValidateOverflowActions: %v", err)
	}
	if err := ValidateCardNesting(raw); err != nil {
		t.Fatalf("ValidateCardNesting: %v\n%s", err, raw)
	}
	if strings.Contains(raw, `"tag":"table"`) {
		t.Fatalf("PanelElements failed to filter forbidden nested table:\n%s", raw)
	}
	if strings.Contains(raw, "[spoof](https://evil.test)") {
		t.Fatalf("metric cell markdown link was not escaped:\n%s", raw)
	}
	if !strings.Contains(raw, "&#124;") || !strings.Contains(raw, "&#91;") || !strings.Contains(raw, "&#40;") || !strings.Contains(raw, "&#96;") {
		t.Fatalf("expected escaped markdown delimiters in metric cell:\n%s", raw)
	}

	// CountComponents must agree between in-memory Card and JSON round-trip.
	memCount := CountComponents(c.Body.Elements)
	var decoded struct {
		Body struct {
			Elements []any `json:"elements"`
		} `json:"body"`
	}
	if err := json.Unmarshal([]byte(raw), &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	jsonCount := CountComponents(decoded.Body.Elements)
	if memCount != jsonCount {
		t.Fatalf("CountComponents mismatch: in-memory=%d json=%d", memCount, jsonCount)
	}
	if jsonCount > MaxFeishuCardComponents {
		t.Fatalf("component count = %d, exceeds %d", jsonCount, MaxFeishuCardComponents)
	}

	// StripImages replaces img with safe notation markdown while preserving buttons and metric rows.
	stripped, changed := StripImages(raw)
	if !changed {
		t.Fatalf("expected StripImages changed=true")
	}
	if err := ValidateCardNesting(stripped); err != nil {
		t.Fatalf("StripImages produced invalid nesting: %v\n%s", err, stripped)
	}
	if strings.Contains(stripped, `"tag":"img"`) || strings.Contains(stripped, "img_v3_0123456789") {
		t.Fatalf("StripImages left img element behind:\n%s", stripped)
	}
	if !strings.Contains(stripped, "Checkout screenshot") || !strings.Contains(stripped, `"tag":"column_set"`) || !strings.Contains(stripped, `"tag":"button"`) {
		t.Fatalf("StripImages lost expected fallback alt, metric rows, or button:\n%s", stripped)
	}
	if _, changedAgain := StripImages(stripped); changedAgain {
		t.Fatalf("second StripImages should report changed=false")
	}
}

func TestValidateCardNestingAndStripImagesEmptyContainers(t *testing.T) {
	// Nested table inside collapsible_panel must fail ValidateCardNesting.
	badNestedTable := `{"schema":"2.0","body":{"elements":[{"tag":"collapsible_panel","expanded":false,"elements":[{"tag":"table","columns":[],"rows":[]}]}]}}`
	if err := ValidateCardNesting(badNestedTable); err == nil {
		t.Fatalf("expected ValidateCardNesting to reject table inside collapsible_panel")
	}

	// Nested form inside column_set must fail ValidateCardNesting.
	badNestedForm := `{"schema":"2.0","body":{"elements":[{"tag":"column_set","columns":[{"tag":"column","elements":[{"tag":"form","elements":[{"tag":"markdown","content":"x"}]}]}]}]}}`
	if err := ValidateCardNesting(badNestedForm); err == nil {
		t.Fatalf("expected ValidateCardNesting to reject form inside column_set")
	}

	// Top-level table (outside containers) is valid.
	topTableCard := NewCard("Top table", Blue, "Top table")
	topTableCard.Body.Elements = append(topTableCard.Body.Elements, TableBlock(
		[]TableColumn{NewTableColumn("metric", "Metric"), NewTableColumn("after", "After")},
		[]map[string]any{{"metric": "LCP", "after": "1.1s"}},
	))
	if err := ValidateCardNesting(topTableCard.JSON()); err != nil {
		t.Fatalf("top-level table should be valid: %v", err)
	}

	// StripImages on a collapsible_panel containing ONLY an alt-less img prunes the empty panel.
	panelOnlyAltless := `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"Headline"},{"tag":"collapsible_panel","expanded":false,"elements":[{"tag":"img","img_key":"img_v3_altless_001"}]}]}}`
	stripped, changed := StripImages(panelOnlyAltless)
	if !changed {
		t.Fatalf("expected changed=true for panelOnlyAltless")
	}
	if strings.Contains(stripped, `"collapsible_panel"`) || strings.Contains(stripped, `"tag":"img"`) {
		t.Fatalf("empty collapsible_panel was not pruned:\n%s", stripped)
	}
	if err := ValidateCardNesting(stripped); err != nil {
		t.Fatalf("stripped panelOnlyAltless failed ValidateCardNesting: %v\n%s", err, stripped)
	}

	// StripImages on a column_set with one alt-less img column and one button column prunes only the empty column.
	mixedColSet := `{"schema":"2.0","body":{"elements":[{"tag":"column_set","columns":[{"tag":"column","elements":[{"tag":"img","img_key":"img_v3_altless_002"}]},{"tag":"column","elements":[{"tag":"button","text":{"tag":"plain_text","content":"Approve"}}]}]}]}}`
	strippedCol, changed := StripImages(mixedColSet)
	if !changed {
		t.Fatalf("expected changed=true for mixedColSet")
	}
	if strings.Contains(strippedCol, `"tag":"img"`) || !strings.Contains(strippedCol, `"Approve"`) {
		t.Fatalf("unexpected mixedColSet strip result:\n%s", strippedCol)
	}
	if err := ValidateCardNesting(strippedCol); err != nil {
		t.Fatalf("stripped mixedColSet failed ValidateCardNesting: %v\n%s", err, strippedCol)
	}

	// StripImages on a column_set containing ONLY an alt-less img prunes the entire column_set.
	onlyImgColSet := `{"schema":"2.0","body":{"elements":[{"tag":"markdown","content":"Headline"},{"tag":"column_set","columns":[{"tag":"column","elements":[{"tag":"img","img_key":"img_v3_altless_003"}]}]}]}}`
	strippedOnlyCol, changed := StripImages(onlyImgColSet)
	if !changed {
		t.Fatalf("expected changed=true for onlyImgColSet")
	}
	if strings.Contains(strippedOnlyCol, `"column_set"`) {
		t.Fatalf("empty column_set was not pruned:\n%s", strippedOnlyCol)
	}
	if err := ValidateCardNesting(strippedOnlyCol); err != nil {
		t.Fatalf("stripped onlyImgColSet failed ValidateCardNesting: %v\n%s", err, strippedOnlyCol)
	}

	// Card whose body contains ONLY an alt-less img returns changed=false so caller falls back cleanly.
	bodyOnlyImg := `{"schema":"2.0","body":{"elements":[{"tag":"img","img_key":"img_v3_altless_004"}]}}`
	if _, ok := StripImages(bodyOnlyImg); ok {
		t.Fatalf("expected StripImages to return changed=false when body would become empty")
	}
}
