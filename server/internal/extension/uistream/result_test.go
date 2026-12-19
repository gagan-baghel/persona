package uistream

import (
	"bytes"
	"testing"

	"github.com/nwverse/persona/sdk/go/wire"
)

func TestPageResultRawBoundary(t *testing.T) {
	maximum := append([]byte(`{"lines":{"path":"fixture.go","start":1,"lines":[`), bytes.Repeat([]byte(`"",`), 19999)...)
	maximum = append(maximum, []byte(`""]}}`)...)
	if err := ValidateActionResult(maximum); err != nil {
		t.Fatalf("native maximum line count: %v", err)
	}
	for _, raw := range [][]byte{
		[]byte(`{"toast":"","pop":false}`),
		[]byte(`{"lines":{"path":"fixture.go","start":1,"lines":[],"total":0}}`),
		[]byte(`{"push":{"ui":"detail","state":"fixture"}}`),
		[]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a"}}`),
	} {
		if err := ValidateActionResult(raw); err != nil {
			t.Fatalf("valid result %s: %v", raw, err)
		}
	}
	for _, raw := range [][]byte{
		[]byte(`null`), []byte(`[]`),
		[]byte(`{"toast":"first","toast":"second"}`),
		[]byte(`{"Toast":"alias"}`),
		[]byte(`{"toast":"\ud800"}`),
		[]byte(`{"pop":"true"}`),
		[]byte(`{"lines":{"path":"fixture.go","start":0,"lines":[]}}`),
		[]byte(`{"view":{"sections":[]}}`),
		[]byte(`{"push":{"page":"other"}}`),
		[]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a","send_now":true}}`),
		[]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a","object_ref":"obj_aaaa"}}`),
		[]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a"},"pop":true}`),
		[]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a"},"push":{}}`),
		[]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a"},"open_url":"https://example.com/"}`),
		append([]byte(`{"conversation":{"scope":"checklist","object_ref":"obj_7f2a"`), append(bytes.Repeat([]byte(" "), wire.WorkspaceEnvelopeMost), '}', '}')...),
		append([]byte(`{"toast":"`), append(bytes.Repeat([]byte("x"), RequestMost), []byte(`"}`)...)...),
	} {
		if err := ValidateActionResult(raw); err == nil {
			t.Fatalf("invalid result accepted: %.100s", raw)
		}
	}
}
