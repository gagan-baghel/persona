package reworkescalation

import "testing"

func TestEventDetailOmitsEmpty(t *testing.T) {
	d := EventDetail("t1", "dev", 2, "seed", "max", ActionNext, "gpt", "max", "rework")
	if d["todo"] != "t1" || d["action"] != ActionNext || d["from_model"] != "seed" || d["to_model"] != "gpt" {
		t.Fatalf("detail=%v", d)
	}
	d2 := EventDetail("t2", "dev", 1, "", "", ActionRetry, "", "", "")
	if _, ok := d2["from_model"]; ok {
		t.Fatalf("empty keys must be omitted: %v", d2)
	}
}
