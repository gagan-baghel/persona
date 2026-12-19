package assistantwire

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestAdmissionSessionMemoryWireFields(t *testing.T) {
	var cfg AdmissionSettings
	raw := `{"session_memory_bytes":3221225472,"machines":{"worker":{"session_memory_bytes":5368709120}}}`
	if err := json.Unmarshal([]byte(raw), &cfg); err != nil {
		t.Fatal(err)
	}
	if cfg.SessionMemoryBytes == nil || *cfg.SessionMemoryBytes != 3221225472 {
		t.Fatalf("global session budget = %v", cfg.SessionMemoryBytes)
	}
	machine, ok := cfg.Machines["worker"]
	if !ok || machine.SessionMemoryBytes == nil || *machine.SessionMemoryBytes != 5368709120 {
		t.Fatalf("machine session budget = %+v", machine)
	}
	effective := AdmissionEffective{MinMemoryBytes: 2147483648}
	withoutBudget, err := json.Marshal(effective)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(withoutBudget), "session_memory_bytes") {
		t.Fatalf("unset effective budget must stay omitted: %s", withoutBudget)
	}
	budget := int64(3221225472)
	effective.SessionMemoryBytes = &budget
	withBudget, err := json.Marshal(effective)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(withBudget), `"session_memory_bytes":3221225472`) {
		t.Fatalf("effective budget missing from management view: %s", withBudget)
	}
}
