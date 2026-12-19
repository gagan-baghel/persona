package botcodec

import "testing"

// Frozen from the pre-migration client's HTTP bodies. The inner card has
// literal HTML characters, the outer request escapes them. Use a sequence
// above the exact integer range of a JSON number decoded as float64.
func TestCardKitBytes(t *testing.T) {
	const id = "id/<&"
	const card = `{"schema":"2.0","config":{"streaming_config":{"print_frequency_ms":{"default":50},"print_step":{"default":2},"print_strategy":"fast"},"streaming_mode":true,"summary":{"content":"Working"},"update_multi":true},"body":{"elements":[{"content":"x < y & z","element_id":"live","tag":"markdown"}]}}`
	const create = `{"data":"{\"schema\":\"2.0\",\"config\":{\"streaming_config\":{\"print_frequency_ms\":{\"default\":50},\"print_step\":{\"default\":2},\"print_strategy\":\"fast\"},\"streaming_mode\":true,\"summary\":{\"content\":\"Working\"},\"update_multi\":true},\"body\":{\"elements\":[{\"content\":\"x \u003c y \u0026 z\",\"element_id\":\"live\",\"tag\":\"markdown\"}]}}","type":"card_json"}`
	if got, want := CardEntityContent(id), `{"data":{"card_id":"id/\u003c\u0026"},"type":"card"}`; got != want {
		t.Fatalf("entity = %s, want %s", got, want)
	}
	if got := string(CardCreate(card)); got != create {
		t.Fatalf("create = %s, want %s", got, create)
	}
	for _, tc := range []struct {
		name       string
		write      CardWrite
		path, body string
	}{
		{"update", CardUpdate(id, card, 9007199254740993), "/id%2F%3C&", `{"card":` + create + `,"sequence":9007199254740993,"uuid":"ck-id/\u003c\u0026-9007199254740993"}`},
		{"stream", CardStream(id, "el/1", "a\n\"<&", 8), "/id%2F%3C&/elements/el%2F1/content", `{"content":"a\n\"\u003c\u0026","sequence":8,"uuid":"ck-id/\u003c\u0026-8"}`},
		{"disable", CardSettings(id, false, 9), "/id%2F%3C&/settings", `{"sequence":9,"settings":"{\"config\":{\"streaming_mode\":false}}","uuid":"ck-id/\u003c\u0026-9"}`},
		{"enable", CardSettings(id, true, 10), "/id%2F%3C&/settings", `{"sequence":10,"settings":"{\"config\":{\"streaming_mode\":true}}","uuid":"ck-id/\u003c\u0026-10"}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.write.Path != tc.path || string(tc.write.Body) != tc.body {
				t.Fatalf("got %s %s\nwant %s %s", tc.write.Path, tc.write.Body, tc.path, tc.body)
			}
		})
	}
}
