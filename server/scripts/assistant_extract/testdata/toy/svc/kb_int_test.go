package svc

import "testing"

// An integration test that runs the set through the whole Service: it stays here and is rewritten as a caller.
func TestKBThroughTheService(t *testing.T) {
	s := &Service{logf: t.Logf, lang: "en"}
	s.kbAdd("note")
	if s.kbStamp() == "" {
		t.Fatal("no stamp")
	}
}
