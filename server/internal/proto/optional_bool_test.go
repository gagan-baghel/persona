package proto_test

import (
	"encoding/json"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestOptionalBoolWireCompatibility(t *testing.T) {
	type flags struct {
		Advertised proto.OptionalBool `json:"advertised"`
		Optional   proto.OptionalBool `json:"optional,omitzero"`
	}
	for _, tc := range []struct {
		choice   proto.OptionalBool
		document string
	}{
		{proto.BoolUnset, `{"advertised":null}`},
		{proto.BoolOf(false), `{"advertised":false,"optional":false}`},
		{proto.BoolOf(true), `{"advertised":true,"optional":true}`},
	} {
		want := flags{tc.choice, tc.choice}
		if raw, err := json.Marshal(want); err != nil || string(raw) != tc.document {
			t.Fatalf("marshal %+v = %s, %v", want, raw, err)
		}
		var got flags
		if err := json.Unmarshal([]byte(tc.document), &got); err != nil || got != want {
			t.Fatalf("decode %s = %+v, %v", tc.document, got, err)
		}
	}
	var choice proto.OptionalBool
	if json.Unmarshal([]byte(`"false"`), &choice) == nil {
		t.Fatal("accepted a string in place of a boolean")
	}
}
