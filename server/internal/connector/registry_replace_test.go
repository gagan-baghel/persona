package connector

import (
	"context"
	"sync"
	"sync/atomic"
	"testing"
)

// TestRegistryReplaceAtomicallySwaps verifies the hand-off primitive behind the imessage one-connector invariant
// (#16271, T16271-5 follow-up): Replace removes the incumbent and appends the replacement under one lock, so
// concurrent All/Get readers never observe the id missing or registered twice, and it returns the replaced
// incumbent.
func TestRegistryReplaceAtomicallySwaps(t *testing.T) {
	r := NewRegistry(nil)
	old := &fake{id: "imessage", status: Status{State: StateOK}}
	if err := r.Add(old); err != nil {
		t.Fatalf("add old: %v", err)
	}
	next := &fake{id: "imessage", status: Status{State: StateOK}}

	var readers sync.WaitGroup
	stop := make(chan struct{})
	var badSnapshots atomic.Int64
	for range 4 {
		readers.Add(1)
		go func() {
			defer readers.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				n := 0
				for _, c := range r.All() {
					if c.ID() == "imessage" {
						n++
					}
				}
				if n != 1 {
					badSnapshots.Add(1)
					return
				}
				if got := r.Get("imessage"); got == nil || got.ID() != "imessage" {
					badSnapshots.Add(1)
					return
				}
			}
		}()
	}

	replaced, err := r.Replace(next)
	if err != nil {
		t.Fatalf("replace: %v", err)
	}
	if replaced != old {
		t.Fatalf("Replace returned %p, want the incumbent %p", replaced, old)
	}
	close(stop)
	readers.Wait()
	if bad := badSnapshots.Load(); bad != 0 {
		t.Fatalf("concurrent readers saw %d snapshots without exactly one imessage connector", bad)
	}
	if got := r.Get("imessage"); got != next {
		t.Fatalf("Get after Replace = %p, want the new connector %p", got, next)
	}
	if all := r.All(); len(all) != 1 || all[0] != next {
		t.Fatalf("All after Replace = %#v, want only the new connector", all)
	}
}

// TestRegistryReplaceRejectsInvalidLeavingIncumbent ensures validation happens before the registry is touched: a
// replacement that fails Check (or has an invalid id) leaves the incumbent registered and serving.
func TestRegistryReplaceRejectsInvalidLeavingIncumbent(t *testing.T) {
	r := NewRegistry(nil)
	old := &fake{id: "imessage", status: Status{State: StateOK}}
	if err := r.Add(old); err != nil {
		t.Fatalf("add old: %v", err)
	}

	// An unknown capability fails Check before any mutation.
	bad := &badReplaceFake{fake: &fake{id: "imessage"}}
	if _, err := r.Replace(bad); err == nil {
		t.Fatal("Replace with an invalid manifest must fail")
	}
	if got := r.Get("imessage"); got != old {
		t.Fatalf("after a rejected Check replacement Get = %p, want incumbent %p", got, old)
	}
	if all := r.All(); len(all) != 1 || all[0] != old {
		t.Fatalf("after a rejected replacement All = %#v, want only the incumbent", all)
	}

	// An id that fails the id pattern is rejected the same way.
	badID := &fake{id: "Bad-ID"}
	if _, err := r.Replace(badID); err == nil {
		t.Fatal("Replace with an invalid id must fail")
	}
	if got := r.Get("imessage"); got != old {
		t.Fatalf("after a rejected id replacement Get = %p, want incumbent %p", got, old)
	}
	if all := r.All(); len(all) != 1 || all[0] != old {
		t.Fatalf("after a rejected id replacement All = %#v, want only the incumbent", all)
	}
}

// TestRegistryReplaceInheritsOffState checks that replacing a connector the user switched off keeps the replacement
// switched off (the registry's off map is id-keyed and applied to the new instance, as Add does).
func TestRegistryReplaceInheritsOffState(t *testing.T) {
	r := NewRegistry(nil)
	old := &fake{id: "imessage", status: Status{State: StateOK}}
	if err := r.Add(old); err != nil {
		t.Fatalf("add old: %v", err)
	}
	if err := r.SetEnabled("imessage", false); err != nil {
		t.Fatalf("switch off: %v", err)
	}
	// The replacement is healthy on its own; the inherited off marker must make StatusOf report it disabled.
	next := &fake{id: "imessage", status: Status{State: StateOK}}
	if _, err := r.Replace(next); err != nil {
		t.Fatalf("replace: %v", err)
	}
	if r.Enabled("imessage") {
		t.Fatal("the replacement must inherit the persisted switched-off state")
	}
	if got := StatusOf(context.Background(), next); got.State != StateDisabled {
		t.Fatalf("the replacement status = %q, want %q from the inherited off state", got.State, StateDisabled)
	}
	if got := r.Get("imessage"); got != next {
		t.Fatalf("Get after Replace = %p, want the new connector %p", got, next)
	}
}

// badReplaceFake is a fake whose manifest declares a capability the registry does not know, so Check rejects it.
type badReplaceFake struct{ *fake }

func (b *badReplaceFake) Manifest() Manifest {
	m := b.fake.Manifest()
	m.Capabilities = append(append([]Capability(nil), m.Capabilities...), Capability("not_a_real_capability"))
	return m
}
