//go:build healthlive && (linux || darwin)

package sysmon

import (
	"os"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// TestLiveHealth logs what this computer reads now, for runs under a lowered limit or with the temporary directory on
// a nearly full disk (docs/server/machines.md "Health problems"), for example in a container:
//
//	GOOS=linux go test -c -tags healthlive -o sysmon.test ./internal/sysmon
//	docker run --rm --user 1000 --pids-limit 12 -v "$PWD:/t" ubuntu /t/sysmon.test -test.run TestLiveHealth -test.v
func TestLiveHealth(t *testing.T) {
	if p, ok := userProcesses(); ok {
		t.Logf("processes: %d of %d (culprit %q holding %d)", p.used, p.limit, p.culprit, p.culpritCount)
	} else {
		t.Log("processes: no limit applies")
	}
	if f, ok := openFiles(); ok {
		t.Logf("open files: %d of %d", f.used, f.limit)
	}
	for _, p := range Health([]HealthPath{DirHolding(os.TempDir(), proto.DiskHoldsTemp), DirHolding("/", proto.DiskHoldsSystem)}) {
		t.Logf("problem: %+v", p)
	}
}
