package nodecmd

import (
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/compat"
	"github.com/nwverse/persona/server/internal/testhome"
)

// TestMain isolates nodecmd tests in a throw-away HOME with PERSONA_HOME (and its legacy name) unset, so no test can
// bind or unlink the developer's real ~/.persona sockets or rewrite node files. Linux child-process test modes run
// before testhome so they keep the isolated environment their parent test gave them.
func TestMain(m *testing.M) {
	if code, handled := runNodeCmdTestChild(); handled {
		os.Exit(code)
	}
	os.Exit(testhome.Main(m.Run))
}

func TestTestsRunInAThrowAwayHome(t *testing.T) {
	current, legacy := compat.EnvNames("PERSONA_HOME")
	if !testhome.Active() || os.Getenv(current) != "" || os.Getenv(legacy) != "" {
		t.Fatalf("not isolated: active %v, %s=%q, %s=%q", testhome.Active(), current, os.Getenv(current), legacy, os.Getenv(legacy))
	}
}
