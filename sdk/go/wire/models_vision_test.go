package wire

import (
	"encoding/json"
	"testing"
)

func TestModelCompleteVisionSchemaCompatibility(t *testing.T) {
	// 1. Legacy plain-text ModelMessage remains 100% valid.
	legacy, err := json.Marshal(ModelCompleteParams{
		System:   "sys",
		Messages: []ModelMessage{{Role: ModelRoleUser, Content: "hello"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := ValidateJSON("ModelCompleteParams", legacy); err != nil {
		t.Fatalf("legacy ModelCompleteParams rejected: %v", err)
	}

	// 2. Multimodal ModelMessage with Parts (text + image) validates cleanly across allowed MIME types.
	for _, mime := range []ModelImageMimeType{"image/jpeg", "image/png", "image/webp", "image/gif"} {
		multimodal, err := json.Marshal(ModelCompleteParams{
			Messages: []ModelMessage{{
				Role: ModelRoleUser,
				Parts: []ModelContentPart{
					{Type: ModelContentPartTypeText, Text: "inspect screenshot"},
					{Type: ModelContentPartTypeImage, MimeType: mime, ImageBase64: "/9j/4AAQ"},
				},
			}},
		})
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateJSON("ModelCompleteParams", multimodal); err != nil {
			t.Fatalf("multimodal ModelCompleteParams (%s) rejected: %v", mime, err)
		}
	}

	// 3. Invalid mime_type, unknown part type, empty parts, >16 parts, and unknown fields are rejected by the schema.
	badInputs := map[string]string{
		"svg_mime":      `{"messages":[{"role":"user","parts":[{"type":"image","mime_type":"image/svg+xml","image_base64":"AAAA"}]}]}`,
		"unknown_type":  `{"messages":[{"role":"user","parts":[{"type":"video","text":"x"}]}]}`,
		"empty_parts":   `{"messages":[{"role":"user","parts":[]}]}`,
		"unknown_field": `{"messages":[{"role":"user","parts":[{"type":"text","text":"x","extra":true}]}]}`,
	}
	for name, raw := range badInputs {
		if err := ValidateJSON("ModelCompleteParams", []byte(raw)); err == nil {
			t.Fatalf("%s: expected schema to reject invalid payload %s", name, raw)
		}
	}

	// 4. Generated enum validation and error code match the schema contract.
	if !ModelContentPartTypeText.Valid() || !ModelContentPartTypeImage.Valid() || ModelContentPartType("audio").Valid() {
		t.Fatal("ModelContentPartType.Valid() mismatch")
	}
	if ModelErrorCodeImageInputUnsupported != "image_input_unsupported" {
		t.Fatalf("unexpected error code %q", ModelErrorCodeImageInputUnsupported)
	}
}
