//go:build linux

package node

import (
	"bytes"
	"os"
	"slices"
	"strconv"
	"strings"
	"sync"

	"github.com/nwverse/persona/server/internal/herdr"
)

var (
	selfPIDNSOnce  sync.Once
	selfPIDNSValue string

	// Test hooks for simulating Linux PID namespace mismatches without root/unshare.
	readSelfPIDNS  = defaultReadSelfPIDNS
	readProcPIDNS  = defaultReadProcPIDNS
	readProcNSpids = defaultReadProcNSpids
)

func defaultReadSelfPIDNS() string {
	selfPIDNSOnce.Do(func() {
		if target, err := os.Readlink("/proc/self/ns/pid"); err == nil {
			selfPIDNSValue = target
		}
	})
	return selfPIDNSValue
}

func defaultReadProcPIDNS(pid int) string {
	if pid <= 0 {
		return ""
	}
	target, err := os.Readlink("/proc/" + strconv.Itoa(pid) + "/ns/pid")
	if err != nil {
		return ""
	}
	return target
}

func procPIDNSOf(pid int) string { return readProcPIDNS(pid) }

func defaultReadProcNSpids(pid int) []int {
	if pid <= 0 {
		return nil
	}
	b, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/status")
	if err != nil {
		return nil
	}
	return parseStatusNSpid(b)
}

// parseStatusNSpid extracts the integer PIDs from the "NSpid:" line of Linux /proc/<pid>/status.
// For a process inside a child PID namespace, Linux reports outermost (host) PID first and
// innermost (container) PID last, e.g. "NSpid:\t3981990\t1802499".
func parseStatusNSpid(data []byte) []int {
	const prefix = "NSpid:"
	for len(data) > 0 {
		var line []byte
		if idx := bytes.IndexByte(data, '\n'); idx >= 0 {
			line, data = data[:idx], data[idx+1:]
		} else {
			line, data = data, nil
		}
		if !bytes.HasPrefix(line, []byte(prefix)) {
			continue
		}
		fields := strings.Fields(string(line[len(prefix):]))
		if len(fields) == 0 {
			return nil
		}
		out := make([]int, 0, len(fields))
		for _, f := range fields {
			v, err := strconv.Atoi(f)
			if err != nil || v <= 0 {
				return nil
			}
			out = append(out, v)
		}
		return out
	}
	return nil
}

// procInnerNSPID returns pid's innermost container-namespace PID when pid runs in a child PID
// namespace of this node, or 0 when pid shares this node's PID namespace (or cannot be inspected).
func procInnerNSPID(hostPID int) int {
	if hostPID <= 0 {
		return 0
	}
	nspids := readProcNSpids(hostPID)
	if len(nspids) < 2 {
		return 0
	}
	inner := nspids[len(nspids)-1]
	if inner <= 0 || inner == hostPID {
		return 0
	}
	return inner
}

// classifyPeerPIDNS reports whether peerHostPID shares this node's PID namespace (pidNSSame),
// runs in a different inspectable PID namespace (pidNSForeign with ns), or could not be verified
// (pidNSUnknown, e.g. sibling container where SO_PEERCRED reports pid 0 or /proc/<peer>/ns/pid is unreadable).
func classifyPeerPIDNS(peerHostPID int) (pidNSState, string) {
	if peerHostPID <= 0 {
		return pidNSUnknown, ""
	}
	selfNS := readSelfPIDNS()
	peerNS := readProcPIDNS(peerHostPID)
	if selfNS == "" || peerNS == "" {
		return pidNSUnknown, ""
	}
	if peerNS == selfNS {
		return pidNSSame, ""
	}
	return pidNSForeign, peerNS
}

type nsPIDKey struct {
	ns  string
	pid int
}

type nsPIDEntry struct {
	hostPID int
	start   string
}

var nsPIDCache = struct {
	sync.Mutex
	m map[nsPIDKey]nsPIDEntry
}{m: map[nsPIDKey]nsPIDEntry{}}

func resetNSPIDCache() {
	nsPIDCache.Lock()
	nsPIDCache.m = map[nsPIDKey]nsPIDEntry{}
	nsPIDCache.Unlock()
}

// translateNSPID translates nsPID (a PID inside targetNS) to its host PID in this node's PID
// namespace by scanning /proc/<pid>/ns/pid and /proc/<pid>/status NSpid. Returns 0 when not found.
func translateNSPID(nsPID int, targetNS string) int {
	if nsPID <= 0 || targetNS == "" {
		return 0
	}
	selfNS := readSelfPIDNS()
	if selfNS != "" && targetNS == selfNS {
		return nsPID
	}
	key := nsPIDKey{ns: targetNS, pid: nsPID}
	nsPIDCache.Lock()
	cached, ok := nsPIDCache.m[key]
	nsPIDCache.Unlock()
	if ok && cached.hostPID > 0 && processAlive(cached.hostPID, cached.start) {
		if readProcPIDNS(cached.hostPID) == targetNS {
			if nspids := readProcNSpids(cached.hostPID); len(nspids) >= 2 && nspids[len(nspids)-1] == nsPID {
				return cached.hostPID
			}
		}
	}
	pids := runningPIDs()
	if len(pids) == 0 {
		return 0
	}
	for hostPID := range pids {
		if hostPID <= 0 {
			continue
		}
		if readProcPIDNS(hostPID) != targetNS {
			continue
		}
		nspids := readProcNSpids(hostPID)
		if len(nspids) < 2 || nspids[len(nspids)-1] != nsPID {
			continue
		}
		nsPIDCache.Lock()
		if len(nsPIDCache.m) > 512 {
			nsPIDCache.m = map[nsPIDKey]nsPIDEntry{}
		}
		nsPIDCache.m[key] = nsPIDEntry{hostPID: hostPID, start: procStartMark(hostPID)}
		nsPIDCache.Unlock()
		return hostPID
	}
	return 0
}

// findHostPIDsByNSPID returns host PIDs whose innermost NSpid equals nsPID in targetNS.
func findHostPIDsByNSPID(nsPID int, targetNS string) []int {
	if nsPID <= 0 || targetNS == "" {
		return nil
	}
	if hostPID := translateNSPID(nsPID, targetNS); hostPID > 0 {
		return []int{hostPID}
	}
	return nil
}

// translatePeerPID translates a PID reported over a unix socket (e.g. a Claude hook's req.AgentPID)
// when the connected peer runs in a different PID namespace from this node. If the peer's PID namespace
// cannot be determined (pidNSUnknown), returns (0, "") instead of treating the PID as a host PID.
func translatePeerPID(connPeerHostPID, reportedPID int, reportedStart string) (int, string) {
	if reportedPID <= 0 {
		return 0, ""
	}
	state, ns := classifyPeerPIDNS(connPeerHostPID)
	switch state {
	case pidNSSame:
		return reportedPID, reportedStart
	case pidNSForeign:
		hostPID := translateNSPID(reportedPID, ns)
		if hostPID <= 0 {
			return 0, ""
		}
		// Translating the PID must not replace the reported process identity after PID reuse.
		return hostPID, reportedStart
	default:
		return 0, ""
	}
}

// translateHerdrPIDs translates container-namespace PIDs returned by a herdr client into host PIDs.
// When herdr shares this node's PID namespace, pids are returned unchanged. When herdr's PID namespace
// is unknown (for example a sibling container), returns nil so herdr's PIDs are never looked up as host PIDs.
func translateHerdrPIDs(c *herdr.Client, pids []int) []int {
	if c == nil || len(pids) == 0 {
		return nil
	}
	state, ns := classifyPeerPIDNS(c.PeerPID())
	switch state {
	case pidNSSame:
		return slices.Clone(pids)
	case pidNSForeign:
		out := make([]int, 0, len(pids))
		for _, p := range pids {
			if hostPID := translateNSPID(p, ns); hostPID > 0 {
				out = append(out, hostPID)
			}
		}
		return out
	default:
		return nil
	}
}

// translateHerdrPIDChecked translates a single PID reported by herdr into a host PID.
// ok is false when pid <= 0, when herdr's PID namespace is unknown, or when translation fails.
func translateHerdrPIDChecked(c *herdr.Client, pid int) (int, bool) {
	if c == nil || pid <= 0 {
		return 0, false
	}
	state, ns := classifyPeerPIDNS(c.PeerPID())
	switch state {
	case pidNSSame:
		return pid, true
	case pidNSForeign:
		hostPID := translateNSPID(pid, ns)
		return hostPID, hostPID > 0
	default:
		return 0, false
	}
}
