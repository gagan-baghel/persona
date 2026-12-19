package sessionauth

import "testing"

func TestStartsAsideNamesTheSourceWhileItRuns(t *testing.T) {
	var b Starts
	release := b.BeginAside("mac", "main")
	if parent, known := b.Aside("mac", false); !known || parent != "main" {
		t.Fatalf("parent %q known %v", parent, known)
	}
	if _, known := b.Aside("mac", true); known {
		t.Fatal("a recorded id borrowed the in-flight start")
	}
	if _, known := b.Aside("other", false); known {
		t.Fatal("another machine borrowed the start")
	}
	release()
	release() // idempotent
	if _, known := b.Aside("mac", false); known {
		t.Fatal("the source outlived its start")
	}
}

func TestStartsAsideRefusesDisagreeingStarts(t *testing.T) {
	var b Starts
	one, two := b.BeginAside("mac", "main"), b.BeginAside("mac", "other")
	if _, known := b.Aside("mac", false); known {
		t.Fatal("concurrent sides of different sources resolved one")
	}
	two()
	if parent, known := b.Aside("mac", false); !known || parent != "main" {
		t.Fatalf("parent %q known %v", parent, known)
	}
	one()
}

// AsideStarting is true while any side start runs on the machine, disagreeing sources included: the backfill holds
// off for each of them, though Aside names a source only when they agree.
func TestStartsAsideStartingCoversEveryStartOnItsMachine(t *testing.T) {
	var b Starts
	if b.AsideStarting("mac") || b.AsideStarting("") {
		t.Fatal("a side start with none begun")
	}
	one, two := b.BeginAside("mac", "main"), b.BeginAside("mac", "other")
	if !b.AsideStarting("mac") || b.AsideStarting("other") || b.AsideStarting("") {
		t.Fatalf("mac %v, another machine %v, no machine %v", b.AsideStarting("mac"), b.AsideStarting("other"), b.AsideStarting(""))
	}
	one()
	if !b.AsideStarting("mac") {
		t.Fatal("the first start's end hid the second")
	}
	two()
	two() // idempotent
	if b.AsideStarting("mac") {
		t.Fatal("the starts ended and one still shows")
	}
	defer b.Begin("mac", "", "")() // an ordinary start is no side start
	if b.AsideStarting("mac") {
		t.Fatal("an ordinary start counted as a side start")
	}
}
