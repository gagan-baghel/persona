//go:build linux || darwin

package sysmon

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The real readers run without starting a process and find this machine healthy enough to run its tests.
func TestHealthReadsThisMachine(t *testing.T) {
	d, ok := readDisk(t.TempDir())
	if !ok || d.total <= 0 || d.used < 0 || d.used > d.total || d.mount == "" {
		t.Fatalf("readDisk = %+v, %v", d, ok)
	}
	if f, ok := openFiles(); !ok || f.used <= 0 || f.limit <= f.used {
		t.Fatalf("openFiles = %+v, %v", f, ok)
	}
	if p, ok := userProcesses(); ok && (p.used <= 0 || p.limit <= 0) {
		t.Fatalf("userProcesses = %+v", p)
	}
	for _, p := range Health([]HealthPath{{t.TempDir(), proto.DiskHoldsTemp}}) {
		if p.Kind != proto.ProblemDisk {
			t.Errorf("this machine near a limit while testing: %+v", p)
		}
	}
}
