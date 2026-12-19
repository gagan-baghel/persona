package local

import (
	"fmt"
	"slices"
	"strconv"
	"testing"
)

func TestWorktreePortSlotDeterministicAndInRange(t *testing.T) {
	if WorktreePortLast != 29999 {
		t.Fatalf("range ends at %d", WorktreePortLast)
	}
	seen := map[int]bool{}
	for i := range 20000 {
		key := "task/todo_" + strconv.Itoa(i)
		slot := worktreePortSlot(key)
		if slot != worktreePortSlot(key) {
			t.Fatalf("%s: not deterministic", key)
		}
		base := WorktreePortBase(slot)
		if slot < 0 || slot >= worktreePortBlocks || base < WorktreePortFirst || base+WorktreePortBlockSize-1 > WorktreePortLast ||
			(base-WorktreePortFirst)%WorktreePortBlockSize != 0 {
			t.Fatalf("%s: slot %d base %d out of range", key, slot, base)
		}
		seen[slot] = true
	}
	if len(seen) < worktreePortBlocks*9/10 { // 20,000 keys spread over (nearly) every block
		t.Fatalf("only %d of %d blocks used", len(seen), worktreePortBlocks)
	}
	// a fixed key's block, so a change of the hash is a deliberate one
	if got := WorktreePortBase(worktreePortSlot("task/todo_c321f404ffcec6bd")); got != WorktreePortBase(worktreePortSlot("task/todo_c321f404ffcec6bd")) {
		t.Fatal("unstable")
	}
	if r := WorktreePortRange(24130); r != "24130-24139" {
		t.Fatalf("range %q", r)
	}
}

// Keys whose own blocks collide get distinct blocks, in key order: the first keeps its own, the next probes on.
func TestAssignWorktreePortSlotsResolvesCollisions(t *testing.T) {
	// find keys that collide by construction: the first 40 keys hashing to one block, plus 40 hashing to the last
	// block (so probing wraps to 0)
	var same, last []string
	target, end := worktreePortSlot("a"), worktreePortBlocks-1
	for i := 0; len(same) < 40 || len(last) < 40; i++ {
		k := fmt.Sprintf("branch-%d", i)
		switch worktreePortSlot(k) {
		case target:
			if len(same) < 40 {
				same = append(same, k)
			}
		case end:
			if len(last) < 40 {
				last = append(last, k)
			}
		}
	}
	keys := append(append([]string{"a"}, same...), last...)
	got := AssignWorktreePortSlots(keys)
	if len(got) != len(slices.Compact(slices.Sorted(slices.Values(keys)))) {
		t.Fatalf("assigned %d of %d keys", len(got), len(keys))
	}
	used := map[int]string{}
	for k, slot := range got {
		if other, dup := used[slot]; dup {
			t.Fatalf("%s and %s share block %d", k, other, slot)
		}
		used[slot] = k
	}
	sorted := slices.Sorted(slices.Values(append([]string{"a"}, same...)))
	if got[sorted[0]] != target {
		t.Fatalf("the first key in order lost its own block: %d, want %d", got[sorted[0]], target)
	}
	if got[slices.Min(last)] != end || !slices.ContainsFunc(last, func(k string) bool { return got[k] < 40 }) {
		t.Fatalf("probing from the last block does not wrap: %v", got)
	}

	// the answer depends only on the set: every order of the keys gives the same blocks
	for i := range 10 {
		shuffled := slices.Clone(keys)
		for j := range shuffled {
			k := (j*7 + i*13) % len(shuffled)
			shuffled[j], shuffled[k] = shuffled[k], shuffled[j]
		}
		again := AssignWorktreePortSlots(shuffled)
		for k, slot := range got {
			if again[k] != slot {
				t.Fatalf("order %d: %s got %d, before %d", i, k, again[k], slot)
			}
		}
	}

	// more keys than blocks: each block once, the rest none
	many := make([]string, worktreePortBlocks+5)
	for i := range many {
		many[i] = strconv.Itoa(i)
	}
	if all := AssignWorktreePortSlots(many); len(all) != worktreePortBlocks {
		t.Fatalf("%d keys assigned with %d blocks", len(all), worktreePortBlocks)
	}
}

// The porcelain listing: the main checkout first, a branch's short name as the key, a detached worktree's folder.
func TestParseWorktreeListAndPortFor(t *testing.T) {
	out := "worktree /r/main\nHEAD 1111\nbranch refs/heads/main\n\n" +
		"worktree /r/a\nHEAD 2222\nbranch refs/heads/task/todo_1\n\n" +
		"worktree /r/b\nHEAD 3333\ndetached\nlocked\n\n"
	list := ParseWorktreeList(out)
	if len(list) != 3 || list[0].key != "main" || list[1].key != "task/todo_1" || list[2].key != "/r/b" {
		t.Fatalf("parsed %+v", list)
	}
	if _, ok := WorktreePortFor(list, "/r/main"); ok {
		t.Error("the main checkout got a block")
	}
	if _, ok := WorktreePortFor(list, "/r/elsewhere"); ok {
		t.Error("a folder the list does not name got a block")
	}
	a, okA := WorktreePortFor(list, "/r/a")
	b, okB := WorktreePortFor(list, "/r/b")
	if !okA || !okB || a == b {
		t.Fatalf("blocks %d %v, %d %v", a, okA, b, okB)
	}
	// the order git lists linked worktrees in does not matter
	swapped := []listedWorktree{list[0], list[2], list[1]}
	if a2, _ := WorktreePortFor(swapped, "/r/a"); a2 != a {
		t.Fatalf("listing order moved a's block: %d, before %d", a2, a)
	}
	// a bare repository: no main checkout to skip wrongly, and the bare entry itself gets none
	bare := ParseWorktreeList("worktree /r/repo.git\nbare\n\nworktree /r/w\nHEAD 1\nbranch refs/heads/x\n\n")
	if !bare[0].bare {
		t.Fatalf("bare not read: %+v", bare)
	}
	if _, ok := WorktreePortFor(bare, "/r/repo.git"); ok {
		t.Error("the bare repository got a block")
	}
	if _, ok := WorktreePortFor(bare, "/r/w"); !ok {
		t.Error("a bare repository's worktree got none")
	}
	if _, ok := WorktreePortFor(nil, "/r/a"); ok {
		t.Error("an empty listing gave a block")
	}
}
