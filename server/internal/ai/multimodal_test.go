package ai

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/modelhttp"
	"github.com/nwverse/persona/server/internal/proto"
)

func testMinimalJPEG() string {
	// Minimal JPEG SOI+APP0+EOI header bytes valid for magic checks.
	return base64.StdEncoding.EncodeToString([]byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10, 'J', 'F', 'I', 'F', 0x00, 0x01, 0x01, 0x00, 0xFF, 0xD9})
}

func testMinimalPNG() string {
	return base64.StdEncoding.EncodeToString([]byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A, 0x00, 0x00, 0x00, 0x00})
}

func TestMultimodalMessagesAdapter(t *testing.T) {
	jpegB64 := testMinimalJPEG()
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/messages" {
			t.Errorf("path = %s, want /v1/messages", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"model":       "claude-vision",
			"stop_reason": "end_turn",
			"content":     []any{map[string]any{"type": "text", "text": "saw calendar"}},
			"usage":       map[string]any{"input_tokens": 120, "output_tokens": 8},
		})
	}))
	defer srv.Close()

	c := New(Config{API: "messages", BaseURL: srv.URL, APIKey: "k", Model: "claude-vision"})
	reply, err := c.Chat(context.Background(), Request{
		System: "sys",
		Messages: []Message{
			{Role: RoleUser, Content: "step 1"},
			{Role: RoleAssistant, Content: "ok"},
			{Role: RoleUser, Content: "step 2"},
		},
		MessageParts: [][]ContentPart{
			nil,
			nil,
			{
				TextPart("step 2"),
				ImagePart(ImageMIMEJPEG, jpegB64),
			},
		},
		MaxTokens: 256,
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply.Text != "saw calendar" || reply.Usage.InputTokens != 120 {
		t.Fatalf("reply = %+v", reply)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 3 {
		t.Fatalf("messages len = %d, want 3", len(msgs))
	}
	// Earlier text-only turns remain plain strings for backward compatibility.
	if msgs[0].(map[string]any)["content"] != "step 1" {
		t.Fatalf("turn 0 content = %#v, want plain string", msgs[0])
	}
	if msgs[1].(map[string]any)["content"] != "ok" {
		t.Fatalf("turn 1 content = %#v, want plain string", msgs[1])
	}
	blocks, ok := msgs[2].(map[string]any)["content"].([]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("turn 2 content = %#v, want 2 blocks", msgs[2])
	}
	if blocks[0].(map[string]any)["type"] != "text" || blocks[0].(map[string]any)["text"] != "step 2" {
		t.Fatalf("block 0 = %#v", blocks[0])
	}
	imgBlock := blocks[1].(map[string]any)
	src, _ := imgBlock["source"].(map[string]any)
	if imgBlock["type"] != "image" || src["type"] != "base64" || src["media_type"] != "image/jpeg" || src["data"] != jpegB64 {
		t.Fatalf("image block = %#v", imgBlock)
	}
}

func TestMultimodalChatCompletionsAndOpenCodeAdapter(t *testing.T) {
	jpegB64 := testMinimalJPEG()
	var gotBody map[string]any
	var gotSession string
	c := NewWith(Config{
		API:     "chat",
		BaseURL: "https://opencode.ai/inference/go/openai/v1",
		APIKey:  "k",
		Model:   "vision-chat",
	}, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		gotSession = r.Header.Get(modelhttp.OpenCodeSessionHeader)
		if r.URL.Path != "/inference/go/openai/v1/chat/completions" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		sse := "data: {\"model\":\"vision-chat\",\"choices\":[{\"index\":0,\"delta\":{\"content\":\"tap 25\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(sse)), Request: r}, nil
	}))
	reply, err := c.Chat(context.Background(), Request{
		System:    "planner",
		SessionID: "phone-session-1",
		Messages: []Message{
			{Role: RoleUser, Content: "plain"},
			{Role: RoleAssistant, Content: "ack"},
			{Role: RoleUser, Content: "see image"},
		},
		MessageParts: [][]ContentPart{
			nil,
			nil,
			{
				TextPart("see image"),
				ImagePart(ImageMIMEJPEG, jpegB64),
			},
		},
		MaxTokens: 128,
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply.Text != "tap 25" {
		t.Fatalf("reply = %+v", reply)
	}
	if gotSession != modelhttp.OpenCodeSessionID("phone-session-1") {
		t.Fatalf("x-opencode-session = %q", gotSession)
	}
	msgs, _ := gotBody["messages"].([]any)
	if len(msgs) != 4 { // system + 3 turns
		t.Fatalf("messages len = %d, want 4", len(msgs))
	}
	if msgs[1].(map[string]any)["content"] != "plain" {
		t.Fatalf("turn 1 = %#v, want plain string", msgs[1])
	}
	blocks, ok := msgs[3].(map[string]any)["content"].([]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("turn 3 = %#v, want 2 blocks", msgs[3])
	}
	imgBlock := blocks[1].(map[string]any)
	imgURL, _ := imgBlock["image_url"].(map[string]any)
	wantURI := "data:image/jpeg;base64," + jpegB64
	if imgBlock["type"] != "image_url" || imgURL["url"] != wantURI {
		t.Fatalf("image block = %#v, want url %s", imgBlock, wantURI)
	}
}

func TestMultimodalResponsesAdapter(t *testing.T) {
	pngB64 := testMinimalPNG()
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/responses" {
			t.Errorf("path = %s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_, _ = w.Write([]byte("data: {\"type\":\"response.output_text.delta\",\"delta\":\"ok\"}\n\ndata: {\"type\":\"response.completed\",\"response\":{\"model\":\"gpt-vision\",\"usage\":{\"input_tokens\":80,\"output_tokens\":4}}}\n\n"))
	}))
	defer srv.Close()

	c := New(Config{API: "responses", BaseURL: srv.URL, APIKey: "k", Model: "gpt-vision"})
	reply, err := c.Chat(context.Background(), Request{
		System:   "planner",
		Messages: []Message{{Role: RoleUser, Content: "inspect"}},
		MessageParts: [][]ContentPart{{
			TextPart("inspect"),
			ImagePart(ImageMIMEPNG, pngB64),
		}},
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if reply.Text != "ok" || reply.Usage.InputTokens != 80 {
		t.Fatalf("reply = %+v", reply)
	}
	input, _ := gotBody["input"].([]any)
	if len(input) != 2 {
		t.Fatalf("input len = %d, want 2", len(input))
	}
	blocks, ok := input[1].(map[string]any)["content"].([]any)
	if !ok || len(blocks) != 2 {
		t.Fatalf("user content = %#v", input[1])
	}
	if blocks[0].(map[string]any)["type"] != "input_text" || blocks[0].(map[string]any)["text"] != "inspect" {
		t.Fatalf("block 0 = %#v", blocks[0])
	}
	wantURI := "data:image/png;base64," + pngB64
	if blocks[1].(map[string]any)["type"] != "input_image" || blocks[1].(map[string]any)["image_url"] != wantURI {
		t.Fatalf("block 1 = %#v", blocks[1])
	}
}

func TestMultimodalGeminiNativeAdapterAndSafetyAndRedirect(t *testing.T) {
	jpegB64 := testMinimalJPEG()
	var gotBody map[string]any
	var gotPath, gotAPIKey string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAPIKey = r.Header.Get("x-goog-api-key")
		if err := json.NewDecoder(r.Body).Decode(&gotBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"modelVersion": "gemini-2.5-flash",
			"candidates": []any{map[string]any{
				"finishReason": "STOP",
				"content": map[string]any{
					"role":  "model",
					"parts": []any{map[string]any{"text": `{"action":"tap_xy","x":300,"y":600}`}},
				},
			}},
			"usageMetadata": map[string]any{
				"promptTokenCount":        250,
				"candidatesTokenCount":    18,
				"cachedContentTokenCount": 50,
			},
		})
	}))
	defer srv.Close()

	c := New(Config{API: "gemini", BaseURL: srv.URL, APIKey: "gem-secret", Model: "gemini-2.5-flash"})
	reply, err := c.Chat(context.Background(), Request{
		System: "ui planner",
		Messages: []Message{
			{Role: RoleUser, Content: "step 1"},
			{Role: RoleAssistant, Content: "done 1"},
			{Role: RoleUser, Content: "step 2"},
		},
		MessageParts: [][]ContentPart{
			nil,
			nil,
			{
				TextPart("step 2"),
				ImagePart(ImageMIMEJPEG, jpegB64),
			},
		},
		MaxTokens: 512,
	})
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if gotPath != "/v1beta/models/gemini-2.5-flash:generateContent" || gotAPIKey != "gem-secret" {
		t.Fatalf("path=%s key=%q", gotPath, gotAPIKey)
	}
	if reply.Model != "gemini-2.5-flash" || reply.Usage.InputTokens != 200 || reply.Usage.CacheReadInputTokens != 50 || reply.Usage.OutputTokens != 18 {
		t.Fatalf("reply = %+v", reply)
	}
	contents, _ := gotBody["contents"].([]any)
	if len(contents) != 3 {
		t.Fatalf("contents len = %d", len(contents))
	}
	if contents[1].(map[string]any)["role"] != "model" {
		t.Fatalf("assistant role = %#v, want model", contents[1])
	}
	parts, _ := contents[2].(map[string]any)["parts"].([]any)
	if len(parts) != 2 {
		t.Fatalf("parts = %#v", parts)
	}
	inlineData, _ := parts[1].(map[string]any)["inline_data"].(map[string]any)
	if inlineData["mime_type"] != "image/jpeg" || inlineData["data"] != jpegB64 {
		t.Fatalf("inline_data = %#v", inlineData)
	}

	// Safety finishReason maps to RefusalError with content_filter.
	refusalSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"candidates": []any{map[string]any{"finishReason": "SAFETY"}},
		})
	}))
	defer refusalSrv.Close()
	_, err = New(Config{API: "gemini", BaseURL: refusalSrv.URL, APIKey: "k", Model: "gemini-2.5-flash"}).Chat(context.Background(), Request{
		Messages: []Message{{Role: RoleUser, Content: "x"}},
	})
	var ref *RefusalError
	if !errors.As(err, &ref) || ref.StopReason != "content_filter" {
		t.Fatalf("expected RefusalError(content_filter), got %v", err)
	}

	// Cross-origin redirect drops x-goog-api-key.
	var secondKey string
	redirClient := NewWith(Config{API: "gemini", BaseURL: "https://generativelanguage.googleapis.com", APIKey: "gem-secret", Model: "gemini-2.5-flash"}, roundTripFunc(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "generativelanguage.googleapis.com" {
			h := make(http.Header)
			h.Set("Location", "https://other.example.com/v1beta/models/gemini-2.5-flash:generateContent")
			return &http.Response{StatusCode: http.StatusFound, Header: h, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		}
		secondKey = r.Header.Get("X-Goog-Api-Key")
		return &http.Response{StatusCode: http.StatusOK, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(`{"candidates":[{"finishReason":"STOP","content":{"parts":[{"text":"ok"}]}}]}`)), Request: r}, nil
	}))
	if _, err := redirClient.Chat(context.Background(), Request{Messages: []Message{{Role: RoleUser, Content: "hi"}}}); err != nil {
		t.Fatalf("redirect chat: %v", err)
	}
	if secondKey != "" {
		t.Fatalf("cross-origin redirect leaked x-goog-api-key: %q", secondKey)
	}
}

func TestFailureClassificationImageInputUnsupported(t *testing.T) {
	cases := []struct {
		name   string
		status int
		body   string
	}{
		{"explicit code", http.StatusBadRequest, `{"error":{"code":"image_input_unsupported","message":"nope"}}`},
		{"openai wording", http.StatusBadRequest, `{"error":{"type":"invalid_request_error","message":"This model does not support image input."}}`},
		{"openrouter wording", http.StatusNotFound, `{"error":{"message":"No endpoints found that support image input"}}`},
		{"chat image_url wording", http.StatusUnprocessableEntity, `{"error":{"message":"image_url is not supported by this model"}}`},
		{"vision unsupported", http.StatusBadRequest, `{"error":{"message":"Selected model cannot process images or vision content"}}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			kind := FailureKindFor(tc.status, []byte(tc.body))
			if kind != FailureImageInputUnsupported {
				t.Fatalf("FailureKindFor(%d, %s) = %v, want FailureImageInputUnsupported", tc.status, tc.body, kind)
			}
			if kind == FailureModelUnavailable {
				t.Fatalf("must not misclassify image unsupported as model unavailable")
			}
		})
	}
	// Non-image 422 must stay FailureOther, never matching modelFailureWords.
	if got := FailureKindFor(http.StatusUnprocessableEntity, []byte(`{"error":{"message":"model foo not found"}}`)); got != FailureOther {
		t.Fatalf("422 non-image = %v, want FailureOther", got)
	}
	if !IsImageInputUnsupported(ErrImageInputUnsupported) {
		t.Fatal("IsImageInputUnsupported(ErrImageInputUnsupported) = false")
	}
	if !HasRecognizedErrorCode([]byte(`{"error":{"code":"image_input_unsupported","message":"no images"}}`)) {
		t.Fatal("HasRecognizedErrorCode(image_input_unsupported) = false")
	}
}

func TestProviderModelNoImageInput(t *testing.T) {
	boolPtr := func(v bool) *bool { return &v }
	models := []proto.ProviderModel{
		{ID: "text-only", ImageInput: boolPtr(false)},
		{ID: "vision", ImageInput: boolPtr(true)},
		{ID: "unknown"},
	}
	if !ProviderModelNoImageInput(models, "text-only") {
		t.Fatal("expected text-only to report NoImageInput=true")
	}
	if ProviderModelNoImageInput(models, "vision") {
		t.Fatal("expected vision to report NoImageInput=false")
	}
	if ProviderModelNoImageInput(models, "unknown") {
		t.Fatal("expected unknown to report NoImageInput=false")
	}
	if ProviderModelNoImageInput(models, "unlisted") {
		t.Fatal("expected unlisted to report NoImageInput=false")
	}
}
