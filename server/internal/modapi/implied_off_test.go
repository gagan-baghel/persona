package modapi

import (
	"slices"
	"testing"
)

// Switching a module off switches off what ImpliedOff names with it, once, after the ids the owner wrote; an id with
// nothing implied, or none, stays as it is.
func TestWithImpliedOff(t *testing.T) {
	for _, c := range []struct{ off, want []string }{
		{nil, []string{}},
		{[]string{"glasses"}, []string{"glasses"}},
		{[]string{"knowledge-ui"}, []string{"knowledge-ui", "knowledge-history"}},
		{[]string{"knowledge-ui", "knowledge-history"}, []string{"knowledge-ui", "knowledge-history"}},
		{[]string{"knowledge-history", "knowledge-ui", "knowledge-ui"}, []string{"knowledge-history", "knowledge-ui"}},
	} {
		if got := WithImpliedOff(c.off); !slices.Equal(got, c.want) {
			t.Errorf("WithImpliedOff(%v) = %v, want %v", c.off, got, c.want)
		}
	}
}

// What a module switches off with it is never itself, and every module that switches something off with it and every
// module it switches off is a client-only one or not (each id in its own place): the list only maps a split's old id
// to its new one. The full-edition client modules are all client-only.
func TestImpliedOffAndEditionListsAreConsistent(t *testing.T) {
	for id, also := range ImpliedOff() {
		if slices.Contains(also, id) || len(also) == 0 {
			t.Errorf("ImpliedOff[%s] = %v", id, also)
		}
	}
	for _, id := range FullEditionClientModules() {
		if !slices.Contains(ClientModules(), id) {
			t.Errorf("%s is a full-edition client module but not in ClientModules", id)
		}
	}
}
