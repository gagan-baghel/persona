package wire

import (
	"encoding/json"
	"testing"
)

func TestPendingLinkWireValues(t *testing.T) {
	for _, typ := range []ObjectType{"docx", "doc", "sheet", "bitable", "file", "mindnote", "slides", "wiki", "minutes"} {
		if !typ.Valid() {
			t.Fatalf("unrecognized object type %q", typ)
		}
	}
	for _, status := range []LinkStatus{"", "forbidden", "scope_missing", "failed"} {
		if !status.Valid() {
			t.Fatalf("unrecognized link status %q", status)
		}
	}
	var link PendingLink
	if err := json.Unmarshal([]byte(`{"token":"t","obj_type":"unknown","status":"unknown"}`), &link); err != nil {
		t.Fatal(err)
	}
	if link.ObjType.Valid() || link.Status.Valid() || link.ObjType != "unknown" || link.Status != "unknown" {
		t.Fatalf("unknown cursor values changed: %+v", link)
	}
}
