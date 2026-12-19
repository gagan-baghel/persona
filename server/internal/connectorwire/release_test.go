package connectorwire

import "testing"

func TestReleaseEntityIdentity(t *testing.T) {
	e := ReleaseEntity{Platform: "example", Site: "region-a", Scope: "workspace", ID: "0009007199254740993"}
	if e.Key() == "" {
		t.Fatal("valid string identity rejected")
	}
	for _, other := range []ReleaseEntity{
		{"other", e.Site, e.Scope, e.ID}, {e.Platform, "other", e.Scope, e.ID}, {e.Platform, e.Site, "other", e.ID}, {e.Platform, e.Site, e.Scope, "9007199254740993"},
	} {
		if other.Key() == e.Key() {
			t.Fatal("identity collision")
		}
	}
	for _, id := range []string{"", " a", "a/b", "a\nb", "a?b"} {
		other := e
		other.ID = ReleaseID(id)
		if other.Key() != "" {
			t.Fatalf("invalid ID %q accepted", id)
		}
	}
	var missing *ReleaseEntity
	if missing.Key() != "" {
		t.Fatal("nil reference accepted")
	}
}
