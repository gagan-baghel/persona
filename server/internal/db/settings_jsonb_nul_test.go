package db

import (
	"encoding/json"
	"errors"
	"testing"
)

func TestSanitizeSettingJSONB(t *testing.T) {
	t.Run("clean payload returns unchanged fast path", func(t *testing.T) {
		in := []byte(`{"ok":true,"nested":{"msg":"hello world","arr":["a","b"]}}`)
		got, err := sanitizeSettingJSONB("test.clean", in)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(got) != string(in) {
			t.Fatalf("got %s, want %s", got, in)
		}
	})

	t.Run("strips raw NUL escapes from string values including nested and arrays", func(t *testing.T) {
		type payload struct {
			Msg   string   `json:"msg"`
			Items []string `json:"items"`
		}
		got, err := marshalSettingJSONB("test.values", payload{
			Msg:   "before\x00after\x00",
			Items: []string{"\x00lead", "mid\x00dle", "clean"},
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var out payload
		if err := json.Unmarshal(got, &out); err != nil {
			t.Fatalf("unmarshal sanitized JSON: %v (raw=%s)", err, got)
		}
		if out.Msg != "beforeafter" {
			t.Fatalf("Msg = %q, want %q", out.Msg, "beforeafter")
		}
		if len(out.Items) != 3 || out.Items[0] != "lead" || out.Items[1] != "middle" || out.Items[2] != "clean" {
			t.Fatalf("Items = %#v", out.Items)
		}
	})

	t.Run("preserves literal backslash-u0000 and handles odd backslash parity", func(t *testing.T) {
		type payload struct {
			Literal string `json:"literal"`
			Odd     string `json:"odd"`
			Even    string `json:"even"`
		}
		got, err := marshalSettingJSONB("test.backslashes", payload{
			Literal: `\u0000`,
			Odd:     "\\\x00tail",
			Even:    `\\u0000`,
		})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var out payload
		if err := json.Unmarshal(got, &out); err != nil {
			t.Fatalf("unmarshal: %v (raw=%s)", err, got)
		}
		if out.Literal != `\u0000` {
			t.Fatalf("Literal = %q, want %q", out.Literal, `\u0000`)
		}
		if out.Odd != `\tail` {
			t.Fatalf("Odd = %q, want %q", out.Odd, `\tail`)
		}
		if out.Even != `\\u0000` {
			t.Fatalf("Even = %q, want %q", out.Even, `\\u0000`)
		}
	})

	t.Run("strips raw 0x00 and uppercase U0000 in caller-supplied RawMessage values", func(t *testing.T) {
		raw := []byte("{\"msg\":\"a\x00b\\U0000c\",\"arr\":[\"x\\u0000y\"]}")
		got, err := sanitizeSettingJSONB("test.raw", raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var out map[string]any
		if err := json.Unmarshal(got, &out); err != nil {
			t.Fatalf("unmarshal: %v (raw=%s)", err, got)
		}
		if out["msg"] != "abc" {
			t.Fatalf("msg = %#v, want abc", out["msg"])
		}
	})

	t.Run("rejects NUL in top-level and nested JSON object keys", func(t *testing.T) {
		for _, tc := range []struct {
			name string
			val  any
		}{
			{"top-level map key", map[string]int{"m1\x00s1": 1}},
			{"nested map key", map[string]any{"entries": map[string]string{"a\x00b": "ok"}}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				if _, err := marshalSettingJSONB("test.key", tc.val); !errors.Is(err, ErrSettingJSONBNULKey) {
					t.Fatalf("err = %v, want ErrSettingJSONBNULKey", err)
				}
			})
		}
	})

	t.Run("allows literal backslash-u0000 in object key", func(t *testing.T) {
		got, err := marshalSettingJSONB("test.literal_key", map[string]int{`\u0000`: 42})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var out map[string]int
		if err := json.Unmarshal(got, &out); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if out[`\u0000`] != 42 {
			t.Fatalf("got %#v", out)
		}
	})

	t.Run("encodeSettings rejects map key NUL and sanitizes values", func(t *testing.T) {
		if _, _, err := encodeSettings(map[string]any{"bad": map[string]int{"x\x00y": 1}}); !errors.Is(err, ErrSettingJSONBNULKey) {
			t.Fatalf("err = %v, want ErrSettingJSONBNULKey", err)
		}
		_, raws, err := encodeSettings(map[string]any{"good": map[string]string{"err": "oops\x00!"}})
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		var decoded map[string]string
		if err := json.Unmarshal(raws[0], &decoded); err != nil || decoded["err"] != "oops!" {
			t.Fatalf("decoded = %#v, err = %v", decoded, err)
		}
	})

	t.Run("strips raw 0x00 immediately after backslash and rejects in keys", func(t *testing.T) {
		raw := []byte("{\"msg\":\"a\\\x00b\"}")
		got, err := sanitizeSettingJSONB("test.bs_nul", raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		for _, b := range got {
			if b == 0 {
				t.Fatalf("sanitized output still contains raw NUL: %q", got)
			}
		}
		badKey := []byte("{\"k\\\x00\":1}")
		if _, err := sanitizeSettingJSONB("test.bs_nul_key", badKey); !errors.Is(err, ErrSettingJSONBNULKey) {
			t.Fatalf("err = %v, want ErrSettingJSONBNULKey", err)
		}
	})

	t.Run("does not truncate 8-digit \\U0000XXXX escape into trailing digits", func(t *testing.T) {
		raw := []byte(`{"msg":"\U00000041"}`)
		got, err := sanitizeSettingJSONB("test.u8", raw)
		if err != nil {
			t.Fatalf("unexpected error: %v", err)
		}
		if string(got) != string(raw) {
			t.Fatalf("got %s, want %s", got, raw)
		}
	})
}
