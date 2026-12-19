package knowledge

import (
	"context"
	"testing"
)

// A panic inside one part of a knowledge-base round is recovered, not let through to the round; a cancelled round
// does not run the part at all.
func TestKBGuardedRecoversAPanic(t *testing.T) {
	c := kbServiceOn(t, newFakeHub(), nil, t.TempDir(), func(string, ...any) {})
	c.guarded(context.Background(), func() { panic("malformed item") }) // recovered: the test goes on
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ran := false
	c.guarded(ctx, func() { ran = true })
	if ran {
		t.Fatal("guarded ran f on a cancelled context")
	}
}
