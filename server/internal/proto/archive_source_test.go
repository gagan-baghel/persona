package proto

import (
	"encoding/json"
	"testing"
)

func TestSessionArchiveSourceCopyOnWriteAndWireRoundTrip(t *testing.T) {
	base := Session{MachineID: "m1", SessionID: "s1", Archived: true}
	if base.ArchiveSource() != nil {
		t.Fatalf("expected nil ArchiveSource on fresh session")
	}

	src := &ArchiveSource{
		Kind:   ArchiveSourceUser,
		Action: ArchiveActionArchiveClose,
		Client: "web",
		Device: "Browser",
		Reason: "done",
	}
	copyRow := base
	copyRow.SetArchiveSource(src)
	if base.ArchiveSource() != nil {
		t.Fatalf("SetArchiveSource mutated original copy")
	}
	if !copyRow.ArchiveSource().Equal(src) {
		t.Fatalf("ArchiveSource = %+v, want %+v", copyRow.ArchiveSource(), src)
	}

	raw, err := json.Marshal(copyRow)
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	var got Session
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if !got.ArchiveSource().Equal(src) {
		t.Fatalf("round-trip ArchiveSource = %+v, want %+v", got.ArchiveSource(), src)
	}

	got.SetArchiveSource(nil)
	if got.Hierarchy != nil {
		t.Fatalf("clearing sole hierarchy field should clear Hierarchy pointer, got %+v", got.Hierarchy)
	}
}
