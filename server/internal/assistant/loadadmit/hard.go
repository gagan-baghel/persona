package loadadmit

import (
	"fmt"
	"math"

	"github.com/nwverse/persona/server/internal/assistant/admissionline"
	"github.com/nwverse/persona/server/internal/assistant/runtimebusy"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Violation is one existing hard-line refusal. The root turns it into the localized *i18n.Message
// and records it on the placement report.
type Violation struct {
	key  string
	args i18n.Args
}

// Key is the localization message key.
func (v Violation) Key() string { return v.key }

// Args are the message's localization arguments.
func (v Violation) Args() i18n.Args { return v.args }

func violation(key string, args i18n.Args) Violation { return Violation{key: key, args: args} }

// MemoryReserveKey refuses a start when protecting the configured memory floor and recent startup reservations
// would leave less than one session budget.
const MemoryReserveKey = "assistant-tasks.admission_memory_reserve"

// HostMemoryKey refuses a start when a fresh optional host/parent memory sample is below its threshold.
const HostMemoryKey = "assistant-tasks.admission_host_memory"

// MemoryPolicy is the resolved memory floor, workload budget and startup reservation for one decision.
type MemoryPolicy struct {
	floor         int64
	reserved      int64
	perSession    int64
	hardReserve   bool
	hostBlocked   bool
	hostAvailable int64
	hostThreshold int64
	external      ExternalReading
}

// NewMemoryPolicy resolves the session budget once and keeps the larger of the warm-up ledger and the active-claim
// estimate so the two accounting views are never added twice. An optional external reading adds the heavy-task ramp
// reservation and may freeze admission on a fresh low host-memory sample.
func NewMemoryPolicy(floor int64, workload string, override *int64, ledger int64, claims int,
	readings ...ExternalReading) MemoryPolicy {
	perSession := SessionBudget(workload, override)
	var reading ExternalReading
	if len(readings) > 0 {
		reading = readings[0]
	}
	heavy := reading.HeavyReservedBytes()
	return MemoryPolicy{floor: floor, perSession: perSession,
		hardReserve:   (override != nil && *override > 0) || heavy > 0,
		reserved:      saturatingAdd(ReservedMemory(ledger, claims, perSession), heavy),
		hostBlocked:   reading.HostBlocked(),
		hostAvailable: reading.HostAvailableBytes(), hostThreshold: reading.HostThresholdBytes(),
		external: reading}
}

// ExternalReading is the single snapshot policy this decision resolved for the hard and dynamic lines.
func (p MemoryPolicy) ExternalReading() ExternalReading { return p.external }

// ReservedMemory returns the effective recent-start reservation. Claims cover starts whose warm-up note expired or
// whose admission used another mode; max avoids counting the same start in both views.
func ReservedMemory(ledger int64, claims int, perSession int64) int64 {
	reserved := max(ledger, 0)
	if claims <= 0 || perSession <= 0 {
		return reserved
	}
	claimBytes := int64(claims)
	if claimBytes > math.MaxInt64/perSession {
		return math.MaxInt64
	}
	return max(reserved, claimBytes*perSession)
}

// Slots applies the same memory-slot formula as dynamic scoring.
func (p MemoryPolicy) Slots(available int64) int {
	return MemorySlots(available, p.floor, p.reserved, p.perSession)
}

func (p MemoryPolicy) reserveViolation(available int64) *Violation {
	if p.hostBlocked {
		v := violation(HostMemoryKey, i18n.Args{
			"available": admissionline.HumanBytes(p.hostAvailable),
			"limit":     admissionline.HumanBytes(p.hostThreshold),
		})
		return &v
	}
	if !p.hardReserve || available < p.floor || p.Slots(available) > 0 {
		return nil
	}
	v := violation(MemoryReserveKey, i18n.Args{
		"available": admissionline.HumanBytes(available),
		"limit":     admissionline.HumanBytes(p.floor),
		"reserved":  admissionline.HumanBytes(p.reserved),
		"budget":    admissionline.HumanBytes(p.perSession),
	})
	return &v
}

// CoreViolations evaluates memory, swap, working-session/process and load lines in the same order
// as the original root gate. working/hasWorking are the fleet's session count and whether a fresh
// snapshot exists; when present they replace the node's process count. claims are starts already
// admitted but not yet visible in the sample. maxProcs zero means automatic (no fixed process cap). The optional
// memory policy adds the configured startup-reservation check without changing existing callers.
func CoreViolations(f ResourceFacts, minMemory int64, maxProcs int, loadPerCore, maxSwap float64,
	claims, working int, hasWorking bool, memory ...MemoryPolicy) []Violation {
	var out []Violation
	if f.available < minMemory {
		out = append(out, violation("assistant-tasks.admission_memory", i18n.Args{
			"available": admissionline.HumanBytes(f.available), "limit": admissionline.HumanBytes(minMemory)}))
	}
	if len(memory) > 0 {
		if v := memory[0].reserveViolation(f.available); v != nil {
			out = append(out, *v)
		}
	}
	if key, args := admissionline.Swap(f.os, f.available, f.memTotal, f.swapUsed, f.swapTotal, maxSwap); key != "" {
		out = append(out, violation(key, args))
	}
	procs := f.claudeProcs
	if hasWorking {
		procs = &working
	}
	if procs != nil && maxProcs > 0 && *procs+claims >= maxProcs {
		out = append(out, violation("assistant-tasks.admission_procs", i18n.Args{
			"count": *procs + claims, "limit": maxProcs}))
	}
	if admissionline.EnforcesLoadGate(f.os) && f.load1 != nil && *f.load1 > float64(f.cores)*loadPerCore {
		out = append(out, violation("assistant-tasks.admission_load", i18n.Args{
			"load": fmt.Sprintf("%.1f", *f.load1), "cores": f.cores, "multiplier": loadPerCore}))
	}
	return out
}

// PoolViolations evaluates the launcher runtime worker-pool line. Without a launcher or a pool
// naming it, the line is skipped.
func PoolViolations(pools []proto.RuntimePool, launcher string) []Violation {
	busy, limit, full := runtimebusy.FullPool(pools, launcher)
	if !full {
		return nil
	}
	return []Violation{violation("assistant-tasks.admission_runtime_pool_full", i18n.Args{
		"launcher": launcher, "busy": busy, "limit": limit})}
}

// DiskViolations evaluates the optional free-disk floor. It runs after the machine-health line,
// matching the original gate's order.
func DiskViolations(f ResourceFacts, minFreeDisk int64) []Violation {
	key, args := admissionline.FreeDisk(f.disks, minFreeDisk)
	if key == "" {
		return nil
	}
	return []Violation{violation(key, args)}
}
