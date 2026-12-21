package node

import "github.com/nwverse/persona/server/internal/node/codexrewrite"

// Only file names of the selected app-server processes are retained, never contents or their other descriptors.
func openCodexRollouts(processes []codexProcess) map[int][]string {
	out, _ := scanOpenRollouts(processes)
	return out
}

// scanOpenRollouts is openCodexRollouts, and whether every process could be read: a resume (codex_resume.go) must
// not take "could not tell" for "nothing holds it". Windows reads each process's handle table (scanOpenRolloutsOS).
func scanOpenRollouts(processes []codexProcess) (map[int][]string, bool) {
	pids := make([]int, 0, len(processes))
	for _, p := range processes {
		if p.pid > 0 {
			pids = append(pids, p.pid)
		}
	}
	return codexrewrite.ScanOpenRollouts(pids, func() (map[int][]string, bool) { return scanOpenRolloutsOS(processes) })
}
