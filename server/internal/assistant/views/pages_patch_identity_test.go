package views

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/db"
)

func TestPagePatchExpectedVersionInteger(t *testing.T) {
	for literal, want := range map[string]int64{
		"1": 1, "1.0": 1, "1.000e0": 1, "10e-1": 1, "1.2e1": 12,
		"9007199254740990.0": 9007199254740990,
		"0.0":                0, "-1": 0, "1.5": 0, "1.0000000000000000001": 0,
		"9007199254740990.1": 0, "9007199254740991": 0, "9223372036854775808": 0,
		`"1"`: 0, "true": 0, "null": 0,
	} {
		var input pageToolInput
		err := input.decode(json.RawMessage(`{"action":"patch","expected_version":` + literal + `}`))
		if want == 0 {
			if err == nil {
				t.Errorf("accepted %s", literal)
			}
		} else if err != nil || input.ExpectedVersion == nil || *input.ExpectedVersion != want {
			t.Errorf("expected_version %s: want %d, got %v (%v)", literal, want, input.ExpectedVersion, err)
		}
	}
}

func TestPagePatchIdentity(t *testing.T) {
	input := pageToolInput{Items: json.RawMessage(`[{"key":"count","data":{"value":9007199254740992,"unit":"m"}}]`)}
	for _, size := range []int{43, 128, 129} {
		raw, err := json.Marshal(map[string]any{"action": "patch", "idempotency_key": strings.Repeat("\u754c", size)})
		if err != nil {
			t.Fatal(err)
		}
		var decoded pageToolInput
		if err := decoded.decode(raw); (err != nil) != (size > 128) {
			t.Fatalf("%d characters: %v", size, err)
		}
	}
	input.IdempotencyKey = "test"
	digest := func() []byte {
		_, request, err := patchIdentity(input, db.AssistantPageWriter{})
		if err != nil {
			t.Fatal(err)
		}
		return request
	}
	first := digest()
	input.Items = json.RawMessage(`[{"data": {"unit":"m","value":9007199254740992}, "key":"count"}]`)
	if !bytes.Equal(first, digest()) {
		t.Fatal("object order changed request identity")
	}
	input.Items = bytes.ReplaceAll(input.Items, []byte("992"), []byte("993"))
	if bytes.Equal(first, digest()) {
		t.Fatal("lost integer precision")
	}
}
