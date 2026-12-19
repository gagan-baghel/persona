package transcript

import (
	"fmt"
	"maps"
	"math/rand/v2"
	"testing"
)

// goesOnFrom walks up from a line's parent once (#28382). It must take back exactly the withdrawn messages that asking
// under(parent, w) of each of them did, on trees and on parent links that loop (a corrupt file), and stop on both.
func TestGoesOnFromTakesBackWhatAskingEachWithdrawnMessageDid(t *testing.T) {
	rng := rand.New(rand.NewPCG(28382, 1))
	for round := range 2000 {
		n := 2 + rng.IntN(60)
		ids := make([]string, n)
		for i := range ids {
			ids[i] = fmt.Sprintf("l%d", i)
		}
		up := map[string]string{}
		for i := 1; i < n; i++ {
			if rng.IntN(10) > 0 {
				up[ids[i]] = ids[rng.IntN(i)]
			}
		}
		for range rng.IntN(3) { // parent links that loop back
			up[ids[rng.IntN(n)]] = ids[rng.IntN(n)]
		}
		withdrawn := map[string]bool{}
		for range 1 + rng.IntN(6) {
			withdrawn[ids[rng.IntN(n)]] = true
		}
		parent := ids[rng.IntN(n)]

		ref := &branchTree{up: up}
		want := map[string]bool{}
		for w := range withdrawn {
			if !ref.under(parent, w) {
				want[w] = true
			}
		}
		got := &branchTree{up: up, withdrawn: maps.Clone(withdrawn)}
		got.goesOnFrom(treeRec{uuid: "new", parent: parent, reply: true})
		if !maps.Equal(got.withdrawn, want) {
			t.Fatalf("round %d: parent %s, up %v, withdrawn %v: left %v, want %v", round, parent, up, withdrawn, got.withdrawn, want)
		}
	}
}
