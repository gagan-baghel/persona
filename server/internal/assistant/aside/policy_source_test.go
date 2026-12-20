package aside

import (
	"errors"
	"testing"
)

func TestResolveRecordedSide(t *testing.T) {
	parent, aside, err := NewPolicySource("side", "main", true, true, true, false, true, "", false).Resolve(true, errors.New("unverified"), nil)
	if err != nil || !aside || parent != "main" {
		t.Fatalf("parent %q aside %v err %v", parent, aside, err)
	}
}

// A runtime side's first discovery arrives under the id its start chose, before the origin book can hold it: the
// manager's own in-flight start names the source (the prewarm/originSet race).
func TestResolveStartingRuntimeSide(t *testing.T) {
	parent, aside, err := NewPolicySource("session-abc", "", false, true, false, false, true, "main", true).Resolve(true,
		errors.New("unverified"), func(p string) error {
			if p != "main" {
				t.Fatalf("availability asked for %q", p)
			}
			return nil
		})
	if err != nil || !aside || parent != "main" {
		t.Fatalf("parent %q aside %v err %v", parent, aside, err)
	}
}

func TestResolveUnrecordedSideRefused(t *testing.T) {
	unverified := errors.New("unverified")
	for _, c := range []struct {
		name string
		src  policySource
	}{
		{"no start", NewPolicySource("s", "", false, true, false, false, false, "", false)},
		{"starts disagree", NewPolicySource("s", "", false, true, false, false, false, "main", false)},
		{"book unreadable", NewPolicySource("s", "", false, false, false, false, false, "main", true)},
		{"recorded ordinary", NewPolicySource("s", "", false, true, true, false, false, "main", true)},
	} {
		if parent, aside, err := c.src.Resolve(true, unverified, nil); !errors.Is(err, unverified) || aside || parent != "" {
			t.Errorf("%s: parent %q aside %v err %v", c.name, parent, aside, err)
		}
	}
}

func TestResolveOrdinaryCaller(t *testing.T) {
	if parent, aside, err := NewPolicySource("chat", "", false, true, true, false, false, "", false).Resolve(false, nil, nil); err != nil || aside || parent != "chat" {
		t.Fatalf("parent %q aside %v err %v", parent, aside, err)
	}
}

func TestResolveBadSource(t *testing.T) {
	for _, src := range []policySource{
		NewPolicySource("side", "", true, true, true, false, true, "", false),
		NewPolicySource("side", "side", true, true, true, false, true, "", false),
		NewPolicySource("side", "main", true, true, true, false, false, "", false),
		NewPolicySource("side", "main", true, true, true, true, true, "", false),
	} {
		if _, aside, err := src.Resolve(false, nil, nil); err == nil || aside {
			t.Errorf("%+v: aside %v err %v", src, aside, err)
		}
	}
}
