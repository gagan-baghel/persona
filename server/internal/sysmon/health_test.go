package sysmon

import (
	"reflect"
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

const gib = int64(1) << 30

// A disk is low under 2 GiB free (a tenth of a small one) and full under 512 MiB (1/40); a read-only one never is.
func TestDiskProblemThresholds(t *testing.T) {
	for _, c := range []struct {
		name        string
		used, total int64
		readOnly    bool
		want        string // "" none, else the severity
	}{
		{"plenty", 100 * gib, 500 * gib, false, ""},
		{"just at 2 GiB free", 498 * gib, 500 * gib, false, ""},
		{"under 2 GiB free", 498*gib + 1, 500 * gib, false, proto.ProblemWarning},
		{"at 512 MiB free", 500*gib - 512<<20, 500 * gib, false, proto.ProblemWarning},
		{"under 512 MiB free", 500*gib - 512<<20 + 1, 500 * gib, false, proto.ProblemCritical},
		{"completely full", 500 * gib, 500 * gib, false, proto.ProblemCritical},
		{"a small tmpfs with a tenth free", 900 << 20, 1000 << 20, false, ""},
		{"a small tmpfs under a tenth free", 901 << 20, 1000 << 20, false, proto.ProblemWarning},
		{"a small tmpfs under 1/40 free", 976 << 20, 1000 << 20, false, proto.ProblemCritical},
		{"read-only and full", 10 * gib, 10 * gib, true, ""},
		{"nothing read", 0, 0, false, ""},
	} {
		p, ok := diskProblem(diskReading{mount: "/", used: c.used, total: c.total, readOnly: c.readOnly}, []string{proto.DiskHoldsSystem})
		got := ""
		if ok {
			got = p.Severity
			if p.Kind != proto.ProblemDisk || p.Used != c.used || p.Limit != c.total || p.Mount != "/" {
				t.Errorf("%s: %+v", c.name, p)
			}
		}
		if got != c.want {
			t.Errorf("%s: severity %q, want %q", c.name, got, c.want)
		}
	}
}

// Processes are a problem from 90% and critical at the limit; open files critical from 98%; no limit is no problem.
func TestCountProblemThresholds(t *testing.T) {
	for _, c := range []struct {
		kind        proto.MachineProblemKind
		used, limit int64
		want        string
	}{
		{proto.ProblemProcesses, 2399, 2666, ""},
		{proto.ProblemProcesses, 2400, 2666, proto.ProblemWarning},
		{proto.ProblemProcesses, 2665, 2666, proto.ProblemWarning},
		{proto.ProblemProcesses, 2666, 2666, proto.ProblemCritical},
		{proto.ProblemProcesses, 2669, 2666, proto.ProblemCritical},
		{proto.ProblemProcesses, 5, 0, ""},
		{proto.ProblemOpenFiles, 9215, 10240, ""},
		{proto.ProblemOpenFiles, 9216, 10240, proto.ProblemWarning},
		{proto.ProblemOpenFiles, 10035, 10240, proto.ProblemWarning},
		{proto.ProblemOpenFiles, 10036, 10240, proto.ProblemCritical},
	} {
		p, ok := countProblem(c.kind, limitReading{used: c.used, limit: c.limit})
		got := ""
		if ok {
			got = p.Severity
		}
		if got != c.want {
			t.Errorf("%s %d/%d: %q, want %q", c.kind, c.used, c.limit, got, c.want)
		}
	}
}

// The parent holding the most ended processes is named from 50 of them on, not below.
func TestProcessesCulprit(t *testing.T) {
	p, _ := countProblem(proto.ProblemProcesses, limitReading{used: 2666, limit: 2666, culprit: "Helper", culpritCount: 900})
	if p.Culprit != "Helper" || p.CulpritCount != 900 {
		t.Fatalf("culprit not named: %+v", p)
	}
	p, _ = countProblem(proto.ProblemProcesses, limitReading{used: 2666, limit: 2666, culprit: "Helper", culpritCount: 49})
	if p.Culprit != "" || p.CulpritCount != 0 {
		t.Fatalf("named below 50: %+v", p)
	}
	name, n := culpritOf(map[int]int{40: 3, 12: 7, 9: 7}, map[int]string{9: "a", 12: "b", 40: "c"})
	if name != "a" || n != 7 {
		t.Fatalf("culpritOf = %q %d, want the lowest pid of the most", name, n)
	}
	if name, n := culpritOf(nil, nil); name != "" || n != 0 {
		t.Fatalf("no zombies: %q %d", name, n)
	}
}

// The tighter of two limits is the one nearer its own; a reading without a limit never wins, and the culprit found
// by the one that walked the processes stays.
func TestTighter(t *testing.T) {
	user := limitReading{used: 100, limit: 60000, culprit: "x", culpritCount: 70}
	cg := limitReading{used: 4800, limit: 4915}
	got := tighter(user, cg)
	if got.used != 4800 || got.limit != 4915 || got.culprit != "x" || got.culpritCount != 70 {
		t.Fatalf("tighter = %+v", got)
	}
	if got := tighter(limitReading{used: 10, limit: 20}, limitReading{used: 5000}); got.limit != 20 {
		t.Fatalf("a limitless reading won: %+v", got)
	}
	if got := tighter(limitReading{used: 10}, limitReading{used: 3, limit: 4}); got.limit != 4 {
		t.Fatalf("the only limit lost: %+v", got)
	}
}

// One disk holding several paths is one problem naming all they hold, in the paths' order; a disk with room and an
// unreadable path add nothing; processes and open files follow the disks.
func TestHealthReadsEachDiskOnce(t *testing.T) {
	disks := map[string]diskReading{
		"/home/u/.persona": {dev: 1, mount: "/", used: 99*gib + 3*gib/4, total: 100 * gib},
		"/home/u":          {dev: 1, mount: "/", used: 99*gib + 3*gib/4, total: 100 * gib},
		"/":                {dev: 1, mount: "/", used: 99*gib + 3*gib/4, total: 100 * gib},
		"/tmp":             {dev: 2, mount: "/tmp", used: 1 << 20, total: 8 * gib},
		"/data/ws":         {dev: 3, mount: "/data", used: 4000 * gib, total: 4000*gib + 100<<20},
	}
	r := healthReader{
		disk: func(dir string) (diskReading, bool) { d, ok := disks[dir]; return d, ok },
		procs: func() (limitReading, bool) {
			return limitReading{used: 4915, limit: 4915, culprit: "agentd", culpritCount: 312}, true
		},
		files: func() (limitReading, bool) { return limitReading{used: 12, limit: 1 << 20}, true },
	}
	got := r.read([]HealthPath{
		{"/home/u/.persona", proto.DiskHoldsPersona},
		{"/data/ws", proto.DiskHoldsWorkspace},
		{"/home/u", proto.DiskHoldsHome},
		{"/gone", proto.DiskHoldsWorkspace},
		{"/tmp", proto.DiskHoldsTemp},
		{"/", proto.DiskHoldsSystem},
		{"", proto.DiskHoldsTemp},
	})
	want := []proto.MachineProblem{
		{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 99*gib + 3*gib/4, Limit: 100 * gib, Mount: "/",
			Holds: []string{proto.DiskHoldsPersona, proto.DiskHoldsHome, proto.DiskHoldsSystem}},
		{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 4000 * gib, Limit: 4000*gib + 100<<20, Mount: "/data",
			Holds: []string{proto.DiskHoldsWorkspace}},
		{Kind: proto.ProblemProcesses, Severity: proto.ProblemCritical, Used: 4915, Limit: 4915, Culprit: "agentd", CulpritCount: 312},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("read =\n%+v\nwant\n%+v", got, want)
	}
	if got := (healthReader{}).read([]HealthPath{{"/", proto.DiskHoldsSystem}}); len(got) != 0 {
		t.Fatalf("no readers, problems: %+v", got)
	}
}
