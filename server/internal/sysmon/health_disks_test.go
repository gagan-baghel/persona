package sysmon

import (
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

// The health read also reports each writable disk once, with its free space and everything of the paths it holds; a
// read-only disk and one whose size cannot be read are left out, however full they look.
func TestHealthDisksListsWritableDisksOnce(t *testing.T) {
	disks := map[string]diskReading{
		"/home/u/.persona": {dev: 1, mount: "/", used: 60 * gib, total: 100 * gib},
		"/home/u":          {dev: 1, mount: "/", used: 60 * gib, total: 100 * gib},
		"/tmp":             {dev: 2, mount: "/tmp", used: 8 * gib, total: 8 * gib},
		"/media/cd":        {dev: 3, mount: "/media/cd", used: 4 * gib, total: 4 * gib, readOnly: true},
		"/proc/x":          {dev: 4, mount: "/proc"},
		"/data/ws":         {dev: 5, mount: "/data", used: 500*gib + 1, total: 500 * gib},
	}
	reads := map[string]int{}
	r := healthReader{disk: func(dir string) (diskReading, bool) { reads[dir]++; d, ok := disks[dir]; return d, ok }}
	problems, got := r.readDisks([]HealthPath{
		{"/home/u/.persona", proto.DiskHoldsPersona},
		{"/media/cd", proto.DiskHoldsWorkspace},
		{"/home/u", proto.DiskHoldsHome},
		{"/proc/x", proto.DiskHoldsWorkspace},
		{"/gone", proto.DiskHoldsWorkspace},
		{"/tmp", proto.DiskHoldsTemp},
		{"/data/ws", proto.DiskHoldsWorkspace},
	})
	want := []proto.DiskSpace{
		{Mount: "/", Holds: []string{proto.DiskHoldsPersona, proto.DiskHoldsHome}, Free: 40 * gib, Total: 100 * gib},
		{Mount: "/tmp", Holds: []string{proto.DiskHoldsTemp}, Free: 0, Total: 8 * gib},
		{Mount: "/data", Holds: []string{proto.DiskHoldsWorkspace}, Free: 0, Total: 500 * gib}, // never negative
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("disks =\n%+v\nwant\n%+v", got, want)
	}
	for dir, n := range reads {
		if n != 1 {
			t.Fatalf("%s read %d times, want once", dir, n)
		}
	}
	// The problems are the ones Health alone reports: the disks are a second view of the same read.
	if alone := r.read([]HealthPath{{"/tmp", proto.DiskHoldsTemp}}); len(alone) != 1 || len(problems) != 2 {
		t.Fatalf("problems = %+v, alone = %+v", problems, alone)
	}
	if _, none := (healthReader{}).readDisks([]HealthPath{{"/", proto.DiskHoldsSystem}}); len(none) != 0 {
		t.Fatalf("no reader, disks: %+v", none)
	}
}
