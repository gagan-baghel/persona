package todolist

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// Lookup reasons are fixed labels: never put a query, id, version hash or error text in them.
const (
	LookupHit                = "hit"
	LookupCold               = "cold"
	LookupRevision           = "revision"
	LookupRevisionRows       = "revision_rows"
	LookupRevisionCategories = "revision_categories"
	LookupRevisionBoth       = "revision_both"
	LookupView               = "view"
	LookupDeadline           = "deadline"
	LookupInput              = "input"
	LookupIncomplete         = "incomplete"
	LookupStore              = "store"
	LookupStoreError         = "store_error"
	LookupCanceled           = "canceled"
	LookupUnknown            = "unknown"
)

// Bypass reasons name the fixed classes that never enter lookup or retention accounting.
const (
	SkipExtension   = "extension"
	SkipReadOnly    = "readonly"
	SkipOtherRole   = "other_role"
	SkipUnversioned = "unversioned"
	SkipUnknown     = "unknown"
)

// Retention outcomes for a rebuilt response. Empty means the first checks allowed it; BuildStoreReason finishes the
// decision. StoreReused accounts for a request that reused the entry without rebuilding.
const (
	StoreKept       = "kept"
	StoreReused     = "reused"
	StoreStatus     = "status"
	StoreEmpty      = "empty"
	StoreSize       = "size"
	StoreIncomplete = "incomplete"
	StoreCanceled   = "canceled"
	StoreError      = "store_error"
	StoreChanged    = "changed"
	StoreDeadline   = "deadline"
	StoreUnknown    = "unknown"
)

// SourceStore reads the global source-row fingerprint used by cache validation.
type SourceStore interface {
	TodoListSourceVersion(context.Context) (string, error)
}

// Version is the global revision, pushed-view generation and source-version fingerprint a list was built from.
// Its fields stay private; only the cache compares them. Store hashes are diagnostic-free and never logged.
type Version struct {
	rows, categories, view uint64
	store                  string
}

// NewVersion names one cache version snapshot.
func NewVersion(rows, categories, view uint64, store string) Version {
	return Version{rows: rows, categories: categories, view: view, store: store}
}

// CacheSkipReason classifies a request that must build without entering the response cache. Role values are not
// logged: every non-full role other than extension and read-only shares the fixed other_role bucket.
func CacheSkipReason(role string, extensionScoped, versioned bool) string {
	switch {
	case extensionScoped || role == "extension":
		return SkipExtension
	case role == "readonly":
		return SkipReadOnly
	case role != "" && role != "full":
		return SkipOtherRole
	case !versioned:
		return SkipUnversioned
	default:
		return ""
	}
}

// CheapVersionReason classifies the entry absence and the two in-process guards read before any input check.
func CheapVersionReason(present bool, cached, latest Version) string {
	if !present {
		return LookupCold
	}
	if reason := revisionReason(cached.rows != latest.rows, cached.categories != latest.categories); reason != "" {
		return reason
	}
	if cached.view != latest.view {
		return LookupView
	}
	return ""
}

// CurrentLookupReason finishes the reuse decision after the projection checks and the source-version read.
// latest is a fresh in-process reading that catches a change during that read. Its store field is unused.
func CurrentLookupReason(storeErr bool, cached, current, latest Version, contextCurrent, deadlineCurrent bool) string {
	if storeErr {
		return LookupStoreError
	}
	if cached != current {
		if reason := revisionReason(cached.rows != current.rows, cached.categories != current.categories); reason != "" {
			return reason
		}
		if cached.view != current.view {
			return LookupView
		}
		return LookupStore
	}
	if !contextCurrent {
		return LookupCanceled
	}
	if !deadlineCurrent {
		return LookupDeadline
	}
	if reason := revisionReason(current.rows != latest.rows, current.categories != latest.categories); reason != "" {
		return reason
	}
	if current.view != latest.view {
		return LookupView
	}
	return ""
}

func revisionReason(rows, categories bool) string {
	switch {
	case rows && categories:
		return LookupRevisionBoth
	case rows:
		return LookupRevisionRows
	case categories:
		return LookupRevisionCategories
	default:
		return ""
	}
}

type inputsKey struct{}

// Inputs records the projection dependencies a captured response was built from. The zero value is ready to use.
type Inputs struct {
	checks      []func(context.Context) bool
	incomplete  bool
	validating  bool
	at, expires time.Time
}

// NewInputs makes a dependency set. validating marks the temporary set used while re-running checks.
func NewInputs(validating bool) *Inputs { return &Inputs{validating: validating} }

// WithInputs attaches the build's dependency recorder to ctx.
func WithInputs(ctx context.Context, inputs *Inputs) context.Context {
	return context.WithValue(ctx, inputsKey{}, inputs)
}

// InputsFromContext returns the dependency recorder attached to ctx.
func InputsFromContext(ctx context.Context) (*Inputs, bool) {
	inputs, ok := ctx.Value(inputsKey{}).(*Inputs)
	return inputs, ok
}

// ObserveInput records observed and re-reads it on a later lookup. A validation read does not append another check.
func ObserveInput[Value any](ctx context.Context, observed Value, read func(context.Context) Value) {
	if inputs, ok := InputsFromContext(ctx); ok && !inputs.validating {
		inputs.checks = append(inputs.checks, func(ctx context.Context) bool {
			return reflect.DeepEqual(observed, read(ctx))
		})
	}
}

// RejectInput marks the current projection incomplete, so its response is not retained.
func RejectInput(ctx context.Context) {
	if inputs, ok := InputsFromContext(ctx); ok {
		inputs.incomplete = true
	}
}

// Incomplete reports whether any projection read was incomplete or failed.
func (inputs *Inputs) Incomplete() bool { return inputs.incomplete }

// MarkRead records the projection's read time.
func (inputs *Inputs) MarkRead(at time.Time) { inputs.at = at }

// CurrentAt reports whether the projection's time-dependent placement is still valid at now.
func (inputs *Inputs) CurrentAt(now time.Time) bool {
	return !now.Before(inputs.at) && (inputs.expires.IsZero() || now.Before(inputs.expires))
}

// Deadline moves the nearest expiring time boundary forward.
func (inputs *Inputs) Deadline(at time.Time) {
	if at.After(inputs.at) && (inputs.expires.IsZero() || at.Before(inputs.expires)) {
		inputs.expires = at
	}
}

// InvalidReason re-runs the dependency checks and returns the first failure, or an empty string when all hold.
func (inputs *Inputs) InvalidReason(ctx context.Context) string {
	validation := NewInputs(true)
	checkCtx := WithInputs(ctx, validation)
	for _, check := range inputs.checks {
		if !check(checkCtx) {
			return LookupInput
		}
		if validation.incomplete {
			return LookupIncomplete
		}
	}
	return ""
}

// ReplyStoreReason rejects a captured reply before the post-build version read. An empty result means it is eligible.
func ReplyStoreReason(status, bodyLen, maxBody int, incomplete, canceled bool) string {
	switch {
	case status != 0 && status != http.StatusOK:
		return StoreStatus
	case bodyLen == 0:
		return StoreEmpty
	case bodyLen > maxBody:
		return StoreSize
	case incomplete:
		return StoreIncomplete
	case canceled:
		return StoreCanceled
	default:
		return ""
	}
}

// BuildStoreReason finishes the retention decision after the second source-version read.
func BuildStoreReason(versionErr, unchanged, deadlineCurrent bool) string {
	switch {
	case versionErr:
		return StoreError
	case !unchanged:
		return StoreChanged
	case !deadlineCurrent:
		return StoreDeadline
	default:
		return StoreKept
	}
}

// CacheStats accumulates fixed-label counters. Its own mutex lets cache misses, retained responses and early
// bypasses share one once-per-minute summary; callers may hold the response-cache lock while calling it.
type CacheStats struct {
	mu        sync.Mutex
	next      time.Time
	lookups   map[string]uint64
	stores    map[string]uint64
	skips     map[string]uint64
	evictions uint64
}

// Evict counts one oldest entry removed by the existing entry/byte bounds.
func (stats *CacheStats) Evict() {
	stats.mu.Lock()
	defer stats.mu.Unlock()
	stats.evictions++
}

// Record adds one request outcome and returns at most one summary per minute. The returned line contains only fixed
// labels and numbers, so it is safe for the manager log. Unknown values collapse to "unknown" rather than becoming a
// new label, so a future call site cannot leak request text or create unbounded cardinality.
func (stats *CacheStats) Record(now time.Time, lookup, store string) string {
	stats.mu.Lock()
	defer stats.mu.Unlock()
	stats.beginWindowLocked(now)
	lookup = boundedLookupReason(lookup)
	store = boundedStoreReason(store)
	if lookup != "" {
		if stats.lookups == nil {
			stats.lookups = make(map[string]uint64)
		}
		stats.lookups[lookup]++
		switch lookup {
		case LookupRevisionRows, LookupRevisionCategories, LookupRevisionBoth:
			// Keep the original aggregate while the detail labels identify which revision counter changed.
			stats.lookups[LookupRevision]++
		}
	}
	if store != "" {
		if stats.stores == nil {
			stats.stores = make(map[string]uint64)
		}
		stats.stores[store]++
	}
	return stats.flushLocked(now)
}

// RecordSkip adds one request that bypassed lookup and retention accounting.
func (stats *CacheStats) RecordSkip(now time.Time, reason string) string {
	stats.mu.Lock()
	defer stats.mu.Unlock()
	stats.beginWindowLocked(now)
	reason = boundedSkipReason(reason)
	if reason != "" {
		if stats.skips == nil {
			stats.skips = make(map[string]uint64)
		}
		stats.skips[reason]++
	}
	return stats.flushLocked(now)
}

func (stats *CacheStats) beginWindowLocked(now time.Time) {
	if stats.next.IsZero() {
		stats.next = now.Add(time.Minute)
	}
}

func (stats *CacheStats) flushLocked(now time.Time) string {
	if now.Before(stats.next) {
		return ""
	}
	stats.next = now.Add(time.Minute)
	var line strings.Builder
	line.WriteString("todo list cache")
	for _, name := range slices.Sorted(maps.Keys(stats.lookups)) {
		fmt.Fprintf(&line, " lookup_%s=%d", name, stats.lookups[name])
	}
	for _, name := range slices.Sorted(maps.Keys(stats.stores)) {
		fmt.Fprintf(&line, " store_%s=%d", name, stats.stores[name])
	}
	for _, name := range slices.Sorted(maps.Keys(stats.skips)) {
		fmt.Fprintf(&line, " skip_%s=%d", name, stats.skips[name])
	}
	if stats.evictions != 0 {
		fmt.Fprintf(&line, " evictions=%d", stats.evictions)
	}
	stats.lookups = nil
	stats.stores = nil
	stats.skips = nil
	stats.evictions = 0
	return line.String()
}

// ObservationRefreshDue reports whether an unchanged provider observation may advance its served read time.
// Periodic deployment observations share the global to-do revision, so identical facts keep their prior time for
// the recheck interval. A malformed timestamp fails open and leaves the existing ordering path in charge.
func ObservationRefreshDue(previous, next string, interval time.Duration) bool {
	prior, priorErr := time.Parse(time.RFC3339Nano, previous)
	at, atErr := time.Parse(time.RFC3339Nano, next)
	if priorErr != nil || atErr != nil {
		return true
	}
	return !at.Before(prior.Add(interval))
}

func boundedLookupReason(reason string) string {
	switch reason {
	case "", LookupHit, LookupCold, LookupRevision, LookupRevisionRows, LookupRevisionCategories, LookupRevisionBoth,
		LookupView, LookupDeadline, LookupInput, LookupIncomplete, LookupStore, LookupStoreError, LookupCanceled:
		return reason
	default:
		return LookupUnknown
	}
}

func boundedSkipReason(reason string) string {
	switch reason {
	case "", SkipExtension, SkipReadOnly, SkipOtherRole, SkipUnversioned:
		return reason
	default:
		return SkipUnknown
	}
}

func boundedStoreReason(reason string) string {
	switch reason {
	case "", StoreKept, StoreReused, StoreStatus, StoreEmpty, StoreSize, StoreIncomplete, StoreCanceled, StoreError,
		StoreChanged, StoreDeadline:
		return reason
	default:
		return StoreUnknown
	}
}
