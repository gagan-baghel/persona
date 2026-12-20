package probeutil

import (
	"cmp"
	"encoding/json"
	"slices"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
)

var (
	modelKindFields = []string{"kind", "type", "mode", "model_type", "task"}
	nonChatKinds    = []string{"image", "images", "image_generation", "image-generation", "video", "video_generation",
		"video-generation", "embedding", "embeddings", "rerank", "reranker", "reranking", "moderation", "moderations",
		"audio", "audio_speech", "audio_transcription", "speech", "tts", "stt", "transcription"}
	nonChatEndpoints = []string{"image-generation", "image-edit", "embeddings", "embedding", "jina-rerank", "rerank",
		"openai-video", "video", "audio", "tts", "moderation"}
	reasoningParameters = []string{"reasoning", "reasoning_effort", "reasoning_budget", "include_reasoning", "thinking"}
	samplingParameters  = []string{"temperature", "top_p", "top_k", "max_tokens", "max_completion_tokens", "stop", "seed"}
)

// ReadModelMeta reads what one entry of a model list or capability report says beyond id, name and window into m.
func ReadModelMeta(fields map[string]json.RawMessage, m *proto.ProviderModel) (chat, guessed bool) {
	for _, k := range modelKindFields {
		if v := strings.ToLower(RawString(fields[k])); v != "" && slices.Contains(nonChatKinds, v) {
			return false, false
		}
	}
	modalities := RawObject(fields["modalities"])
	architecture := RawObject(fields["architecture"])
	if out, ok := FirstStrings(modalities["output"], fields["output_modalities"], architecture["output_modalities"]); ok &&
		!ModalityHasText(out) {
		return false, false
	}
	if ends, ok := RawStrings(fields["supported_endpoint_types"]); ok && len(ends) > 0 &&
		!slices.ContainsFunc(ends, func(e string) bool { return !slices.Contains(nonChatEndpoints, e) }) {
		return false, false
	}
	m.AllEfforts, m.NoEffort, guessed, m.DefaultEffort = ReportedEfforts(fields)
	limit := RawObject(fields["limit"])
	top := RawObject(fields["top_provider"])
	m.MaxOutputTokens = FirstTokens(fields["max_output_tokens"], fields["max_completion_tokens"], fields["output_token_limit"],
		fields["outputTokenLimit"], fields["maxOutputTokens"], limit["output"], top["max_completion_tokens"])
	capabilities := RawObject(fields["capabilities"])
	m.ImageInput = FirstBool(fields["supports_image_input"], fields["supports_vision"], fields["vision"],
		capabilities["vision"], capabilities["image_input"], RawObject(capabilities["image_input"])["supported"])
	if m.ImageInput == nil {
		if in, ok := FirstStrings(modalities["input"], fields["input_modalities"], architecture["input_modalities"]); ok {
			b := ModalityHasImage(in)
			m.ImageInput = &b
		}
	}
	params, _ := RawStrings(fields["supported_parameters"])
	m.ToolCalls = FirstBool(fields["tool_call"], fields["tool_calls"], fields["supports_tool_calls"], fields["supports_tools"],
		fields["supports_function_calling"], fields["function_calling"], capabilities["tool_use"], capabilities["function_calling"])
	if m.ToolCalls == nil && (slices.Contains(params, "tools") || fullParameters(params)) {
		b := slices.Contains(params, "tools")
		m.ToolCalls = &b
	}
	return true, guessed
}

func fullParameters(params []string) bool {
	return slices.ContainsFunc(params, func(p string) bool { return slices.Contains(samplingParameters, p) })
}

// ReportedEfforts extracts reported reasoning/thinking levels and default level from a model metadata entry.
func ReportedEfforts(fields map[string]json.RawMessage) (levels []string, none, guessed bool, def string) {
	reasoning := RawObject(fields["reasoning"])
	def = EffortWord(cmp.Or(RawString(fields["default_reasoning_level"]), RawString(fields["default_reasoning_effort"]),
		RawString(fields["default_effort"]), RawString(reasoning["default"]), RawString(reasoning["default_effort"])))
	if def == "none" {
		def = ""
	}
	status := strings.ToLower(RawString(reasoning["status"]))
	for _, raw := range []json.RawMessage{fields["reasoning_levels"], fields["supported_reasoning_levels"],
		fields["supported_efforts"], fields["reasoning_efforts"], fields["efforts"]} {
		if words, ok := RawStrings(raw); ok {
			if levels, none, said := effortList(words); said {
				return levels, none, false, def
			}
		}
	}
	if status == "unsupported" {
		return nil, true, false, ""
	}
	if status != "unknown" {
		for _, raw := range []json.RawMessage{reasoning["allowed"], reasoning["supported_efforts"], reasoning["efforts"], reasoning["levels"]} {
			if words, ok := RawStrings(raw); ok && len(words) > 0 {
				if levels, none, said := effortList(words); said {
					return levels, none, false, def
				}
			}
		}
	}
	thinks := false
	for _, raw := range []json.RawMessage{fields["reasoning"], fields["supports_reasoning"], fields["supports_reasoning_effort"]} {
		if b, ok := RawBool(raw); ok && !b {
			return nil, true, false, ""
		} else if ok {
			thinks = true
		}
	}
	if params, _ := RawStrings(fields["supported_parameters"]); !thinks && fullParameters(params) &&
		!slices.ContainsFunc(params, func(p string) bool { return slices.Contains(reasoningParameters, p) }) {
		return nil, false, true, def
	}
	return nil, false, false, def
}

func effortList(words []string) (levels []string, none, said bool) {
	known := KnownEfforts(words)
	if len(words) > 0 && len(known) == 0 {
		return nil, false, false
	}
	if !slices.ContainsFunc(known, func(e string) bool { return e != "none" }) {
		return nil, true, true
	}
	return known, false, true
}

// KnownEfforts returns words lowered, filtered to proto.EffortWords, deduplicated, weakest first.
func KnownEfforts(words []string) []string {
	var out []string
	for _, w := range proto.EffortWords {
		if slices.ContainsFunc(words, func(x string) bool { return EffortWord(x) == w }) {
			out = append(out, w)
		}
	}
	return out
}

// EffortWord returns s as a proto.EffortWords level, or "" if unrecognized.
func EffortWord(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if slices.Contains(proto.EffortWords, s) {
		return s
	}
	return ""
}

// RawString decodes raw as a trimmed JSON string, or "".
func RawString(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) != nil {
		return ""
	}
	return strings.TrimSpace(s)
}

// RawBool decodes raw as a JSON boolean (returning ok=false for null or non-bool).
func RawBool(raw json.RawMessage) (b, ok bool) {
	var v *bool
	if len(raw) == 0 || json.Unmarshal(raw, &v) != nil || v == nil {
		return false, false
	}
	return *v, true
}

// RawObject decodes raw as a JSON object map, or nil.
func RawObject(raw json.RawMessage) map[string]json.RawMessage {
	var o map[string]json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &o) != nil {
		return nil
	}
	return o
}

// RawStrings decodes raw as a list of lowered, trimmed words (strings or {effort|value|id|name} objects).
func RawStrings(raw json.RawMessage) (out []string, ok bool) {
	var list []json.RawMessage
	if len(raw) == 0 || json.Unmarshal(raw, &list) != nil || list == nil {
		return nil, false
	}
	for _, item := range list {
		var s string
		if json.Unmarshal(item, &s) == nil && strings.TrimSpace(s) == "" && string(item) != "null" {
			continue
		}
		s = RawString(item)
		if s == "" {
			o := RawObject(item)
			s = cmp.Or(RawString(o["effort"]), RawString(o["value"]), RawString(o["id"]), RawString(o["name"]))
		}
		if s == "" {
			return nil, false
		}
		out = append(out, strings.ToLower(s))
	}
	if len(list) > 0 && len(out) == 0 {
		return nil, false
	}
	return out, true
}

// FirstStrings returns the first non-empty decoded string list from raws.
func FirstStrings(raws ...json.RawMessage) ([]string, bool) {
	for _, raw := range raws {
		if out, ok := RawStrings(raw); ok && len(out) > 0 {
			return out, true
		}
	}
	return nil, false
}

// FirstBool returns a pointer to the first decoded boolean in raws, or nil.
func FirstBool(raws ...json.RawMessage) *bool {
	for _, raw := range raws {
		if b, ok := RawBool(raw); ok {
			v := b
			return &v
		}
	}
	return nil
}

// FirstTokens returns the first positive token count (<= 1e9) in raws, or 0.
func FirstTokens(raws ...json.RawMessage) int {
	for _, raw := range raws {
		var f float64
		if len(raw) > 0 && json.Unmarshal(raw, &f) == nil && f > 0 && f <= 1e9 {
			return int(f)
		}
	}
	return 0
}

func isValidMIMESubtypeOrWildcard(sub string) bool {
	if sub == "*" {
		return true
	}
	if sub == "" || len(sub) > 127 {
		return false
	}
	for i := 0; i < len(sub); i++ {
		ch := sub[i]
		if (ch >= 'a' && ch <= 'z') || (ch >= '0' && ch <= '9') {
			continue
		}
		switch ch {
		case '!', '#', '$', '&', '^', '_', '.', '+', '-':
		default:
			return false
		}
	}
	return true
}

// ModalityHasImage reports whether a lowered, trimmed input-modality list advertises image input.
func ModalityHasImage(in []string) bool {
	return slices.ContainsFunc(in, func(v string) bool {
		if v == "image" {
			return true
		}
		sub, ok := strings.CutPrefix(v, "image/")
		return ok && isValidMIMESubtypeOrWildcard(sub)
	})
}

// ModalityHasText reports whether a lowered, trimmed output-modality list advertises text output.
func ModalityHasText(out []string) bool {
	return slices.ContainsFunc(out, func(v string) bool {
		if v == "text" {
			return true
		}
		sub, ok := strings.CutPrefix(v, "text/")
		return ok && isValidMIMESubtypeOrWildcard(sub)
	})
}
