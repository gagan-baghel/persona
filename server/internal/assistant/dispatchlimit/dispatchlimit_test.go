package dispatchlimit

import (
	"strings"
	"testing"
)

func TestMessageA2ASurfaceNamesOnlyA2ATools(t *testing.T) {
	got := Message(3, DefaultLimit, SurfaceA2A)
	for _, want := range []string{
		"3 tasks you dispatched are still working",
		"(the limit is 3)",
		"a2a_get",
		"agents_list",
		"nothing was started",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("A2A message %q missing %q", got, want)
		}
	}
	if strings.Contains(got, "dispatch_read") {
		t.Errorf("A2A message must not name dispatch_read (the Space/A2A caller has no such tool): %q", got)
	}
}

func TestMessageDispatchSurfaceKeepsDispatchRead(t *testing.T) {
	got := Message(2, 5, SurfaceDispatch)
	for _, want := range []string{"2 tasks you dispatched are still working", "(the limit is 5)", "dispatch_read"} {
		if !strings.Contains(got, want) {
			t.Errorf("dispatch message %q missing %q", got, want)
		}
	}
	if !strings.Contains(got, "wait for one to stop") {
		t.Errorf("dispatch message %q should tell the caller to wait for a slot", got)
	}
}

func TestMessageSurfacesDifferOnlyInGuidance(t *testing.T) {
	a2a := Message(4, 3, SurfaceA2A)
	dispatch := Message(4, 3, SurfaceDispatch)
	if a2a == dispatch {
		t.Fatal("the two surfaces must give different tool guidance")
	}
	if !strings.HasPrefix(a2a, "4 tasks you dispatched are still working (the limit is 3):") {
		t.Errorf("A2A message prefix changed: %q", a2a)
	}
	if !strings.HasPrefix(dispatch, "4 tasks you dispatched are still working (the limit is 3):") {
		t.Errorf("dispatch message prefix changed: %q", dispatch)
	}
}

func TestAdvertised(t *testing.T) {
	cases := map[int]int{
		0:  DefaultLimit,
		-1: DefaultLimit,
		3:  3,
		7:  7,
	}
	for configured, want := range cases {
		if got := Advertised(configured); got != want {
			t.Errorf("Advertised(%d) = %d, want %d", configured, got, want)
		}
	}
}
