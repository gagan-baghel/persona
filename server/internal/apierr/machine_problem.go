package apierr

import (
	"fmt"

	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// The words of a machine problem (#20496, docs/server/machines.md "Health problems"): the node refuses an Agent start
// with proto.MachineUnhealthy and the problem as its data (MachineProblemData), and the hub words it again in the
// reader's language (localizeFailure); the admission gate names the same numbers (MachineProblemArgs).

// MachineProblemData is the data of a machine_unhealthy refusal: the problem's fields, its kind as the reason.
func MachineProblemData(p proto.MachineProblem) map[string]any {
	data := map[string]any{"reason": string(p.Kind), "severity": p.Severity, "used": p.Used, "limit": p.Limit}
	if p.Mount != "" {
		data["mount"] = p.Mount
	}
	if len(p.Holds) > 0 {
		data["holds"] = p.Holds
	}
	if p.Culprit != "" {
		data["culprit"], data["culprit_count"] = p.Culprit, p.CulpritCount
	}
	return data
}

// machineProblemOf reads the problem back from a refusal's flattened body (numbers decode as float64); false when it
// is not one this hub can word (a kind from a newer node).
func machineProblemOf(body map[string]any) (proto.MachineProblem, bool) {
	reason, _ := body["reason"].(string)
	kind := proto.MachineProblemKind(reason)
	if !kind.Valid() {
		return proto.MachineProblem{}, false
	}
	num := func(k string) int64 { f, _ := body[k].(float64); return int64(f) }
	p := proto.MachineProblem{Kind: kind, Used: num("used"), Limit: num("limit"), CulpritCount: int(num("culprit_count"))}
	p.Severity, _ = body["severity"].(string)
	p.Mount, _ = body["mount"].(string)
	p.Culprit, _ = body["culprit"].(string)
	return p, p.Limit > 0
}

// MachineProblemArgs are what the sentences about p name: used and limit, free and mount (a disk), culprit and
// culprit_count (processes held by a program that never reaped them).
func MachineProblemArgs(p proto.MachineProblem) i18n.Args {
	args := i18n.Args{"used": p.Used, "limit": p.Limit}
	if p.Kind == proto.ProblemDisk {
		args["free"], args["mount"] = binaryBytes(max(p.Limit-p.Used, 0)), p.Mount
	}
	if p.Culprit != "" {
		args["culprit"], args["culprit_count"] = p.Culprit, p.CulpritCount
	}
	return args
}

// MachineProblemText is why a start was refused for p, and what to do, in l.
func MachineProblemText(l i18n.Lang, p proto.MachineProblem) string {
	key, args := machineProblemWords(p)
	return i18n.T(l, key, args)
}

// machineProblemWords are the key and arguments of MachineProblemText.
func machineProblemWords(p proto.MachineProblem) (string, i18n.Args) {
	key := "rpc-errors.machine_unhealthy_" + string(p.Kind)
	if p.Kind == proto.ProblemProcesses && p.Culprit != "" {
		key += "_culprit"
	}
	return key, MachineProblemArgs(p)
}

// binaryBytes is a size in binary units, the same in every language ("1.2 GiB").
func binaryBytes(n int64) string {
	if n < 1024 {
		return fmt.Sprintf("%d B", n)
	}
	v, unit := float64(n), ""
	for _, u := range []string{"KiB", "MiB", "GiB", "TiB", "PiB"} {
		v /= 1024
		unit = u
		if v < 1024 {
			break
		}
	}
	return fmt.Sprintf("%.1f %s", v, unit)
}
