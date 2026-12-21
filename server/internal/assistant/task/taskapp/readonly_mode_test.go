package taskapp

import "testing"

func TestGuidedTier1ReadonlyContinuation(t *testing.T) {
	for flags := 0; flags < 16; flags++ {
		if ReadonlyContinuationMode(flags&1 != 0, flags&2 != 0, flags&4 != 0, flags&8 != 0) != (flags == 15) {
			t.Fatal(flags)
		}
	}
}
