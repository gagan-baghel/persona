package netdiag

import (
	"fmt"
	"os"
	"runtime"
	"strings"

	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/sysmon"
)

// HealthPaths are the directories whose disks a node checks (Node.healthPaths), for home, Persona's runtime directory
// data and the directories of the latest starts; personad sysmon shows the same.
func HealthPaths(home, data string, workspaces []string) []sysmon.HealthPath {
	out := []sysmon.HealthPath{sysmon.DirHolding(data, proto.DiskHoldsPersona)}
	for _, w := range workspaces {
		out = append(out, sysmon.DirHolding(w, proto.DiskHoldsWorkspace))
	}
	out = append(out, sysmon.DirHolding(home, proto.DiskHoldsHome),
		sysmon.DirHolding(os.TempDir(), proto.DiskHoldsTemp))
	if runtime.GOOS == "linux" {
		out = append(out, sysmon.DirHolding("/", proto.DiskHoldsSystem))
	}
	return out
}

// HealthChanges are the log lines for the problems that appeared, changed severity or went away between before and
// after (one per kind and disk), so a node log says when a computer stopped being able to run Agents and why.
func HealthChanges(before, after []proto.MachineProblem) []string {
	key := func(p proto.MachineProblem) string { return string(p.Kind) + " " + p.Mount }
	find := func(ps []proto.MachineProblem, k string) (proto.MachineProblem, bool) {
		for _, p := range ps {
			if key(p) == k {
				return p, true
			}
		}
		return proto.MachineProblem{}, false
	}
	var out []string
	for _, p := range after {
		if old, ok := find(before, key(p)); !ok || old.Severity != p.Severity {
			out = append(out, "machine health: "+HealthLine(p))
		}
	}
	for _, p := range before {
		if _, ok := find(after, key(p)); !ok {
			out = append(out, "machine health: "+strings.TrimSpace(key(p))+" is fine again")
		}
	}
	return out
}

// HealthLine is p for the log, in English (the node's log is not the reader's).
func HealthLine(p proto.MachineProblem) string {
	switch p.Kind {
	case proto.ProblemDisk:
		return fmt.Sprintf("disk %s (%s) has %d MiB free of %d MiB, %s", p.Mount, strings.Join(p.Holds, ", "),
			max(p.Limit-p.Used, 0)>>20, p.Limit>>20, p.Severity)
	case proto.ProblemProcesses:
		line := fmt.Sprintf("processes %d of their limit %d, %s", p.Used, p.Limit, p.Severity)
		if p.Culprit != "" {
			line += fmt.Sprintf("; %s holds %d ended processes it never reaped", p.Culprit, p.CulpritCount)
		}
		return line
	default:
		return fmt.Sprintf("%s %d of the limit %d, %s", strings.ReplaceAll(string(p.Kind), "_", " "), p.Used, p.Limit, p.Severity)
	}
}
