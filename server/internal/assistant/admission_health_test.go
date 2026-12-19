//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/proto"
)

// healthSample is a healthy 8-core reading of the busy computer with the machine problems given, so only the health
// line can refuse it.
func healthSample(d *resourceDevs, problems ...proto.MachineProblem) {
	d.machines["busy"] = admissionMachine(8)
	s := admissionSample(1.0, 16*gib, 6*gib, 2)
	s.Problems = problems
	d.samples["busy"] = s
}

// A problem the node would refuse every start for keeps the task off the computer with that reason, and the
// recommendation passes the computer over (#20496).
func TestAdmissionHealthDenied(t *testing.T) {
	for _, c := range []struct {
		name string
		p    proto.MachineProblem
		key  string
	}{
		{"out of processes", proto.MachineProblem{Kind: proto.ProblemProcesses, Severity: proto.ProblemCritical, Used: 2666, Limit: 2666},
			"admission_out_of_processes"},
		{"out of open files", proto.MachineProblem{Kind: proto.ProblemOpenFiles, Severity: proto.ProblemCritical, Used: 10100, Limit: 10240},
			"admission_out_of_files"},
		{"Persona's disk full", proto.MachineProblem{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 100*gib - 100<<20,
			Limit: 100 * gib, Mount: "/", Holds: []string{proto.DiskHoldsPersona, proto.DiskHoldsSystem}}, "admission_disk_full"},
		{"home's disk full", proto.MachineProblem{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 100*gib - 100<<20,
			Limit: 100 * gib, Mount: "/home", Holds: []string{proto.DiskHoldsHome}}, "admission_disk_full"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, f, d := admissionHub(t)
			healthyIdle(d)
			healthSample(d, c.p)
			ctx := context.Background()
			task := admissionPlanTask("busy", machineFixed)
			_, err := s.admitTaskStart(ctx, task)
			if err == nil {
				t.Fatal("admitted")
			}
			if want := admissionText(s, c.key, apierr.MachineProblemArgs(c.p)); !strings.Contains(err.Error(), want) {
				t.Fatalf("want %q, got %q", want, err.Error())
			}
			if starts := taskStartMachines(f); len(starts) != 0 {
				t.Fatalf("a refused start reached a node: %v", starts)
			}
			if got, ok := s.recommendMachine(ctx, "", nil); !ok || got.ID != "idle" {
				t.Fatalf("recommendation = %+v %v, want idle", got, ok)
			}
		})
	}
}

// Warnings, a full disk holding only other directories, a kind a newer node reports and no problems at all leave the
// computer admitting: the node itself checks the start's own directory.
func TestAdmissionHealthAllowed(t *testing.T) {
	for _, c := range []struct {
		name string
		p    []proto.MachineProblem
	}{
		{"none", nil},
		{"processes near the limit", []proto.MachineProblem{{Kind: proto.ProblemProcesses, Severity: proto.ProblemWarning, Used: 2500, Limit: 2666}}},
		{"a low disk", []proto.MachineProblem{{Kind: proto.ProblemDisk, Severity: proto.ProblemWarning, Used: 99 * gib, Limit: 100 * gib,
			Mount: "/", Holds: []string{proto.DiskHoldsPersona}}}},
		{"a full temporary disk", []proto.MachineProblem{{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 8 * gib, Limit: 8 * gib,
			Mount: "/tmp", Holds: []string{proto.DiskHoldsTemp}}}},
		{"another Agent's full disk", []proto.MachineProblem{{Kind: proto.ProblemDisk, Severity: proto.ProblemCritical, Used: 8 * gib, Limit: 8 * gib,
			Mount: "/data", Holds: []string{proto.DiskHoldsWorkspace}}}},
		{"a newer node's kind", []proto.MachineProblem{{Kind: "inodes", Severity: proto.ProblemCritical, Used: 10, Limit: 10}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _, d := admissionHub(t)
			healthyIdle(d)
			healthSample(d, c.p...)
			task := admissionPlanTask("busy", machineFixed)
			if _, err := s.admitTaskStart(context.Background(), task); err != nil {
				t.Fatalf("refused: %v", err)
			}
		})
	}
}
