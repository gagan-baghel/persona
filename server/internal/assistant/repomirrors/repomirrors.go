// Package repomirrors coordinates repository mirror policy and synchronization
// between the Manager's Postgres store and the machines holding the caches.
//
//persona:layer application
package repomirrors

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math/rand/v2"
	"net/http"
	"strings"
	"time"
	"unicode"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/kernel/seam"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/repositorywire"
	"github.com/nwverse/persona/server/internal/wireids"
)

type repoMirrorStore interface {
	RepoMirror(ctx context.Context, machineID, repoID string) (*repositorywire.RepoMirrorRecord, error)
	ListRepoMirrors(ctx context.Context, machineID, repoID string) ([]repositorywire.RepoMirrorRecord, error)
	CreateOnDemandRepoMirror(ctx context.Context, machineID, repoID string, policy repositorywire.RepoMirrorDefaultPolicy, now time.Time) (*repositorywire.RepoMirrorRecord, error)
	ListDueAutoSyncRepoMirrors(ctx context.Context, now time.Time) ([]repositorywire.RepoMirrorRecord, error)
	UpsertRepoMirrorConfig(ctx context.Context, cfg repositorywire.RepoMirrorRecord) (repositorywire.RepoMirrorRecord, error)
	SaveRepoMirrorSyncResult(ctx context.Context, machineID, repoID string, res repositorywire.RepoMirrorSyncUpdate) error
	DeleteRepoMirror(ctx context.Context, machineID, repoID string) error
	DisableRepoMirror(ctx context.Context, machineID, repoID string, now time.Time) error
}

const (
	repoMirrorLoopIdleWait   = time.Minute
	repoMirrorCallTimeout    = repositorywire.MirrorEnsureTimeout
	repoMirrorMaxBackoff     = 6 * time.Hour
	repoMirrorErrorMaxRunes  = 300
	repoMirrorJitterFraction = 0.15
)

// Component manages the mirrors owned by this Manager.
type Component struct {
	host     Host
	wake     chan struct{}
	now      func() time.Time
	jitter   func(time.Duration) time.Duration
	activity activity
}

func New(host Host) *Component {
	return &Component{host: host, wake: make(chan struct{}, 1)}
}

func (c *Component) Name() seam.ModuleName { return seam.NewModuleName("repo-mirrors") }

func (c *Component) signal() {
	select {
	case c.wake <- struct{}{}:
	default:
	}
}

func (c *Component) clock() time.Time {
	if c.now != nil {
		return c.now().UTC()
	}
	return time.Now().UTC()
}

func (c *Component) jitterDelta(base time.Duration) time.Duration {
	if c.jitter != nil {
		return c.jitter(base)
	}
	spread := int64(float64(base) * repoMirrorJitterFraction)
	if spread <= 0 {
		return 0
	}
	// Uniformly distributed in [-spread, +spread].
	return time.Duration(rand.Int64N(2*spread+1) - spread)
}

type repoMirrorProblem struct{ code string }

func (e repoMirrorProblem) Error() string { return e.code }

func (c *Component) repoMirrorStore() (repoMirrorStore, error) {
	st, ok := c.host.Store().(repoMirrorStore)
	if !ok {
		return nil, repoMirrorProblem{code: "store"}
	}
	return st, nil
}

func (c *Component) writeError(w http.ResponseWriter, err error) {
	code, status := "store", http.StatusServiceUnavailable
	var prob repoMirrorProblem
	switch {
	case errors.As(err, &prob):
		code = prob.code
		status = map[string]int{
			"invalid":          http.StatusBadRequest,
			"not_found":        http.StatusNotFound,
			"readonly":         http.StatusForbidden,
			"store":            http.StatusServiceUnavailable,
			"node_unavailable": http.StatusServiceUnavailable,
			"unsupported":      http.StatusConflict,
			"sync_failed":      http.StatusBadGateway,
			"remove_failed":    http.StatusBadGateway,
			"busy":             http.StatusConflict,
		}[code]
	default:
		c.host.WriteRepositoryError(w, err)
		return
	}
	if status == 0 {
		code, status = "store", http.StatusServiceUnavailable
	}
	apierr.WriteCode(w, status, "repo_mirror_"+code, i18n.Err("repo-mirrors."+code))
}

func (c *Component) readConfigBody(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	if err := d.Decode(out); err != nil {
		c.writeError(w, repoMirrorProblem{code: "invalid"})
		return false
	}
	if err := d.Decode(new(any)); err != io.EOF {
		c.writeError(w, repoMirrorProblem{code: "invalid"})
		return false
	}
	return true
}

func sanitizeMirrorError(err error) string {
	if err == nil {
		return ""
	}
	msg := strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, strings.TrimSpace(err.Error()))
	runes := []rune(msg)
	if len(runes) > repoMirrorErrorMaxRunes {
		return string(runes[:repoMirrorErrorMaxRunes])
	}
	return msg
}

func isUnknownMirrorMethodError(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	return strings.Contains(msg, "unknown method repo.mirror.") || strings.Contains(msg, "unknown method")
}

// nextRepoMirrorSyncTime computes the next periodic sync time with exponential backoff on failures and jitter.
func nextRepoMirrorSyncTime(now time.Time, intervalMinutes, consecutiveFailures int, jitterFn func(time.Duration) time.Duration) time.Time {
	if intervalMinutes < repositorywire.MinMirrorSyncIntervalMinutes {
		intervalMinutes = repositorywire.DefaultMirrorSyncIntervalMinutes
	}
	if intervalMinutes > repositorywire.MaxMirrorSyncIntervalMinutes {
		intervalMinutes = repositorywire.MaxMirrorSyncIntervalMinutes
	}
	base := time.Duration(intervalMinutes) * time.Minute
	delay := base
	if consecutiveFailures > 0 {
		shift := min(consecutiveFailures-1, 4)
		delay = base << shift
		capDelay := max(repoMirrorMaxBackoff, base)
		if delay > capDelay {
			delay = capDelay
		}
	}
	if jitterFn != nil {
		delta := jitterFn(delay)
		if delay+delta >= time.Minute {
			delay += delta
		}
	}
	return now.UTC().Add(delay)
}

func (c *Component) defaultMirrorRecord(machineID, repoID string) repositorywire.RepoMirrorRecord {
	return repositorywire.RepoMirrorRecord{
		MachineID:           wireids.MachineID(machineID),
		RepoID:              repositorywire.RepositoryID(repoID),
		Enabled:             false,
		AutoSync:            false,
		SyncIntervalMinutes: repositorywire.DefaultMirrorSyncIntervalMinutes,
	}
}

func (c *Component) Register(k seam.Kernel) {
	k.Loop(seam.NewLoopName("repo-mirror-sync"), c.repoMirrorSyncLoop)
	handle := func(pattern string, fn http.HandlerFunc) {
		k.Route(seam.NewRoute(pattern, func(w http.ResponseWriter, r *http.Request) {
			if !k.Full(r) {
				c.writeError(w, repoMirrorProblem{code: "readonly"})
				return
			}
			fn(w, r)
		}))
	}
	handle(assistantwire.RouteGetRepoMirrorDefaults, c.getDefaultPolicy)
	handle(assistantwire.RoutePutRepoMirrorDefaults, c.putDefaultPolicy)
	handle("GET /api/v1/assistant/repositories/mirrors", func(w http.ResponseWriter, r *http.Request) {
		st, err := c.repoMirrorStore()
		if err != nil {
			c.writeError(w, err)
			return
		}
		machineID := strings.TrimSpace(r.URL.Query().Get("machine_id"))
		repoID := strings.TrimSpace(r.URL.Query().Get("repo_id"))
		if machineID != "" && !repositorywire.ValidateMirrorMachineID(machineID) {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		if repoID != "" && !repositorywire.ValidateMirrorRepoID(repoID) {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		records, err := st.ListRepoMirrors(r.Context(), machineID, repoID)
		if err != nil {
			c.writeError(w, repoMirrorProblem{code: "store"})
			return
		}
		apierr.WriteJSON(w, map[string]any{"manager": c.host.ManagerIdentity(), "mirrors": records})
	})

	handle("GET /api/v1/assistant/repositories/{id}/mirrors/{machine_id}", func(w http.ResponseWriter, r *http.Request) {
		repoID := r.PathValue("id")
		machineID := r.PathValue("machine_id")
		if !repositorywire.ValidateMirrorRepoID(repoID) || !repositorywire.ValidateMirrorMachineID(machineID) {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		st, err := c.repoMirrorStore()
		if err != nil {
			c.writeError(w, err)
			return
		}
		rec, err := st.RepoMirror(r.Context(), machineID, repoID)
		if err != nil {
			c.writeError(w, repoMirrorProblem{code: "store"})
			return
		}
		out := c.defaultMirrorRecord(machineID, repoID)
		if rec != nil {
			out = *rec
		}
		resp := map[string]any{"manager": c.host.ManagerIdentity(), "mirror": out, "configured": rec != nil}
		if r.URL.Query().Get("live") == "1" {
			if _, ok := c.host.Device(r.Context(), machineID); ok {
				var live repositorywire.MirrorStatusResponse
				callCtx, cancel := context.WithTimeout(r.Context(), 15*time.Second)
				err := c.host.Call(callCtx, machineID, repositorywire.MethodRepoMirrorStatus, repositorywire.MirrorStatusRequest{RepoID: repositorywire.RepositoryID(repoID)}, &live)
				cancel()
				if err == nil && live.Mirror != nil {
					resp["live"] = live.Mirror
				}
			}
		}
		apierr.WriteJSON(w, resp)
	})

	handle("PUT /api/v1/assistant/repositories/{id}/mirrors/{machine_id}", func(w http.ResponseWriter, r *http.Request) {
		repoID := r.PathValue("id")
		machineID := r.PathValue("machine_id")
		if !repositorywire.ValidateMirrorRepoID(repoID) || !repositorywire.ValidateMirrorMachineID(machineID) {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		var in repositorywire.RepoMirrorConfigInput
		if !c.readConfigBody(w, r, &in) {
			return
		}
		in, err := in.Normalized()
		if err != nil {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		if _, _, err := c.host.MirrorSource(r.Context(), repoID); err != nil {
			c.writeError(w, err)
			return
		}
		release := c.activity.begin(machineID, repoID, false)
		if release == nil {
			c.writeError(w, repoMirrorProblem{code: "busy"})
			return
		}
		defer release()
		st, err := c.repoMirrorStore()
		if err != nil {
			c.writeError(w, err)
			return
		}
		now := c.clock()
		existing, err := st.RepoMirror(r.Context(), machineID, repoID)
		if err != nil {
			c.writeError(w, repoMirrorProblem{code: "store"})
			return
		}
		var nextSyncAt time.Time
		if in.Enabled && in.AutoSync {
			if existing != nil && !existing.LastSyncedAt.IsZero() {
				nextSyncAt = nextRepoMirrorSyncTime(now, in.SyncIntervalMinutes, 0, c.jitterDelta)
			} else {
				// Never synced yet: eligible on the next pass immediately.
				nextSyncAt = now
			}
		}
		saved, err := st.UpsertRepoMirrorConfig(r.Context(), repositorywire.RepoMirrorRecord{
			MachineID:           wireids.MachineID(machineID),
			RepoID:              repositorywire.RepositoryID(repoID),
			Enabled:             in.Enabled,
			AutoSync:            in.AutoSync,
			ManualOnly:          in.ManualOnly,
			SyncIntervalMinutes: in.SyncIntervalMinutes,
			NextSyncAt:          nextSyncAt,
			UpdatedAt:           now,
		})
		if err != nil {
			c.writeError(w, repoMirrorProblem{code: "store"})
			return
		}
		if saved.Enabled && saved.AutoSync {
			c.signal()
		}
		apierr.WriteJSON(w, map[string]any{"manager": c.host.ManagerIdentity(), "mirror": saved})
	})

	handle(assistantwire.RouteRepoMirrorSync, func(w http.ResponseWriter, r *http.Request) {
		repoID := r.PathValue("id")
		machineID := r.PathValue("machine_id")
		if !repositorywire.ValidateMirrorRepoID(repoID) || !repositorywire.ValidateMirrorMachineID(machineID) {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		var in struct {
			Force      bool `json:"force,omitempty"`
			TTLSeconds int  `json:"ttl_seconds,omitempty"`
		}
		if r.Body != nil {
			r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
			d := json.NewDecoder(r.Body)
			d.DisallowUnknownFields()
			if err := d.Decode(&in); err != nil {
				if !errors.Is(err, io.EOF) {
					c.writeError(w, repoMirrorProblem{code: "invalid"})
					return
				}
			} else if err := d.Decode(new(any)); !errors.Is(err, io.EOF) {
				c.writeError(w, repoMirrorProblem{code: "invalid"})
				return
			}
		}
		if _, err := repositorywire.NormalizeMirrorTTLSeconds(in.TTLSeconds); err != nil {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		rec, live, err := c.ensure(r.Context(), machineID, repoID, in.TTLSeconds, in.Force)
		if err != nil {
			c.writeError(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{"manager": c.host.ManagerIdentity(), "mirror": rec, "live": live})
	})

	handle("DELETE /api/v1/assistant/repositories/{id}/mirrors/{machine_id}", func(w http.ResponseWriter, r *http.Request) {
		repoID := r.PathValue("id")
		machineID := r.PathValue("machine_id")
		if !repositorywire.ValidateMirrorRepoID(repoID) || !repositorywire.ValidateMirrorMachineID(machineID) {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		query := r.URL.Query()
		force, disable := query.Get("force"), query.Get("disable")
		if (force != "" && force != "0" && force != "1") || (disable != "" && disable != "0" && disable != "1") ||
			force == "1" && disable == "1" {
			c.writeError(w, repoMirrorProblem{code: "invalid"})
			return
		}
		outcome := repositorywire.RepoMirrorCacheDeleted
		if disable == "1" {
			outcome = repositorywire.RepoMirrorDisabled
		}
		if force == "1" {
			outcome = repositorywire.RepoMirrorForgotten
		}
		res, err := c.remove(r.Context(), machineID, repoID, outcome)
		if err != nil {
			c.writeError(w, err)
			return
		}
		apierr.WriteJSON(w, map[string]any{
			"manager": c.host.ManagerIdentity(), "outcome": outcome, "removed": res.Removed, "freed_bytes": res.FreedBytes,
		})
	})
}

// ensure handles an explicit refresh, enrolling the mirror if the defaults allow it.
func (c *Component) ensure(ctx context.Context, machineID, repoID string, ttlSeconds int, force bool) (repositorywire.RepoMirrorRecord, repositorywire.MirrorInfo, error) {
	st, err := c.repoMirrorStore()
	if err != nil {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, err
	}
	release := c.activity.begin(machineID, repoID, false)
	if release == nil {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "busy"}
	}
	defer release()
	rec, err := st.RepoMirror(ctx, machineID, repoID)
	if err != nil {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "store"}
	}
	if rec != nil && !rec.Enabled {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "not_found"}
	}
	identity, cloneURL, err := c.host.MirrorSource(ctx, repoID)
	if err != nil {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, err
	}
	if d, ok := c.host.Device(ctx, machineID); !ok || !d.Online && !d.Reachable {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "node_unavailable"}
	}
	if rec == nil {
		rec, err = c.enroll(ctx, st, machineID, repoID)
		if err != nil {
			return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "store"}
		}
		if rec == nil || !rec.Enabled {
			return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "not_found"}
		}
	}
	info, err := c.callAndRecordRepoMirrorEnsure(ctx, st, *rec, identity, cloneURL, ttlSeconds, force, false)
	if err != nil {
		return repositorywire.RepoMirrorRecord{}, repositorywire.MirrorInfo{}, err
	}
	updated, readErr := st.RepoMirror(ctx, machineID, repoID)
	if readErr != nil || updated == nil {
		return *rec, info, nil
	}
	return *updated, info, nil
}

func (c *Component) remove(ctx context.Context, machineID, repoID string, outcome repositorywire.RepoMirrorRemovalOutcome, expected ...storageMirrorExpectation) (repositorywire.MirrorRemoveResponse, error) {
	st, err := c.repoMirrorStore()
	if err != nil {
		return repositorywire.MirrorRemoveResponse{}, err
	}
	release := c.activity.begin(machineID, repoID, true)
	if release == nil {
		return repositorywire.MirrorRemoveResponse{}, repoMirrorProblem{code: "busy"}
	}
	defer release()
	var res repositorywire.MirrorRemoveResponse
	if outcome != repositorywire.RepoMirrorForgotten {
		if d, ok := c.host.Device(ctx, machineID); !ok || !d.Online && !d.Reachable {
			return repositorywire.MirrorRemoveResponse{}, repoMirrorProblem{code: "node_unavailable"}
		}
		method := repositorywire.MethodRepoMirrorRemove
		var request any = repositorywire.MirrorRemoveRequest{RepoID: repositorywire.RepositoryID(repoID)}
		if len(expected) != 0 {
			rec, err := st.RepoMirror(ctx, machineID, repoID)
			if err != nil {
				return res, repoMirrorProblem{code: "store"}
			}
			var version time.Time
			if rec != nil {
				version = rec.UpdatedAt
			}
			if !version.Equal(expected[0].updatedAt) {
				return res, repoMirrorProblem{code: "resource_changed"}
			}
			method, request = repositorywire.MethodRepoMirrorRemoveConfirmed, expected[0].target
		}
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		err = c.host.Call(callCtx, machineID, method, request, &res)
		cancel()
		if isUnknownMirrorMethodError(err) {
			return repositorywire.MirrorRemoveResponse{}, repoMirrorProblem{code: "unsupported"}
		}
		if err != nil || res.RepoID != repositorywire.RepositoryID(repoID) {
			return repositorywire.MirrorRemoveResponse{}, repoMirrorProblem{code: "remove_failed"}
		}
		if len(expected) != 0 && (!res.Removed || res.SkipReason != "") {
			return res, nil
		}
		// Finish saving the removal after the Node confirms it, even if the
		// device that requested it has disconnected.
		saveCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 10*time.Second)
		defer cancel()
		ctx = saveCtx
	}
	if outcome == repositorywire.RepoMirrorDisabled {
		err = st.DisableRepoMirror(ctx, machineID, repoID, c.clock())
	} else {
		err = st.DeleteRepoMirror(ctx, machineID, repoID)
	}
	if err != nil {
		return res, repoMirrorProblem{code: "store"}
	}
	return res, nil
}

func repoMirrorTimePtr(t time.Time) *time.Time {
	if t.IsZero() {
		return nil
	}
	return &t
}

func (c *Component) callAndRecordRepoMirrorEnsure(ctx context.Context, st repoMirrorStore, rec repositorywire.RepoMirrorRecord, identity repositorywire.Identity, cloneURL string, ttlSeconds int, force, periodic bool) (repositorywire.MirrorInfo, error) {
	if ttlSeconds == 0 {
		ttlSeconds = repositorywire.DefaultMirrorFetchTTLSeconds
	}
	machineID := rec.MachineID.String()
	var info repositorywire.MirrorInfo
	callCtx, cancel := context.WithTimeout(ctx, repoMirrorCallTimeout)
	err := c.host.Call(callCtx, machineID, repositorywire.MethodRepoMirrorEnsure, repositorywire.MirrorEnsureRequest{
		RepoID:     rec.RepoID,
		Identity:   identity,
		CloneURL:   cloneURL,
		TTLSeconds: ttlSeconds,
		Force:      force,
	}, &info)
	cancel()
	if isUnknownMirrorMethodError(err) {
		err = repoMirrorProblem{code: "unsupported"}
		if periodic {
			c.recordSync(ctx, st, rec, info, err, true)
		}
		return repositorywire.MirrorInfo{}, err
	}
	c.recordSync(ctx, st, rec, info, err, periodic)
	if err != nil {
		return repositorywire.MirrorInfo{}, repoMirrorProblem{code: "sync_failed"}
	}
	return info, nil
}

func (c *Component) recordSync(ctx context.Context, st repoMirrorStore, rec repositorywire.RepoMirrorRecord, info repositorywire.MirrorInfo, syncErr error, periodic bool) {
	// A TTL hit leaves the schedule alone. It can still repair a missed status write.
	if !periodic && syncErr == nil && info.SkippedReason == "ttl_fresh" &&
		!rec.LastSyncedAt.IsZero() && !info.LastSyncedAt.Truncate(time.Microsecond).After(rec.LastSyncedAt) && rec.LastError == "" {
		return
	}
	now := c.clock()
	update := repositorywire.RepoMirrorSyncUpdate{
		ExpectedUpdatedAt: rec.UpdatedAt,
		UpdatedAt:         now,
		NextSyncAt:        repoMirrorTimePtr(rec.NextSyncAt),
	}
	if syncErr != nil {
		update.LastError = sanitizeMirrorError(syncErr)
		update.ConsecutiveFailures = rec.ConsecutiveFailures
		if periodic {
			update.ConsecutiveFailures++
		}
	} else {
		syncedAt := info.LastSyncedAt.UTC()
		if syncedAt.IsZero() {
			syncedAt = now
		}
		update.LastSyncedAt = &syncedAt
		update.LastHeadCommit = info.HeadCommit
		update.LastDefaultRef = info.DefaultRef
		update.DiskBytes, update.HasDiskBytes = info.DiskBytes, info.DiskBytes > 0
	}
	if periodic {
		next := nextRepoMirrorSyncTime(now, rec.SyncIntervalMinutes, update.ConsecutiveFailures, c.jitterDelta)
		update.NextSyncAt = &next
	}
	if err := st.SaveRepoMirrorSyncResult(ctx, rec.MachineID.String(), string(rec.RepoID), update); err != nil {
		c.host.Logf("repository mirror: saving sync result: %v", err)
	}
}

// repoMirrorSyncLoop runs low-frequency periodic mirror syncs.
// When no mirrors have enabled=true && auto_sync=true, it performs zero Node RPCs.
func (c *Component) repoMirrorSyncLoop(ctx context.Context) {
	for {
		wait := repoMirrorLoopIdleWait
		if !c.host.Hello(ctx).Assistant.Standby {
			if next := c.runRepoMirrorSyncPass(ctx); !next.IsZero() {
				if delta := next.Sub(c.clock()); delta < wait {
					wait = max(delta, time.Second)
				}
			}
		}
		t := time.NewTimer(wait)
		select {
		case <-ctx.Done():
			t.Stop()
			return
		case <-c.wake:
			t.Stop()
		case <-t.C:
		}
	}
}

// runRepoMirrorSyncPass executes one sweep of due auto-sync mirrors and returns the earliest
// next scheduled sync time (zero if none are due or no auto-sync mirrors exist).
func (c *Component) runRepoMirrorSyncPass(ctx context.Context) time.Time {
	st, err := c.repoMirrorStore()
	if err != nil {
		return time.Time{}
	}
	now := c.clock()
	due, err := st.ListDueAutoSyncRepoMirrors(ctx, now)
	if err != nil || len(due) == 0 {
		return time.Time{}
	}
	var earliest time.Time
	for _, rec := range due {
		if ctx.Err() != nil {
			break
		}
		next := c.syncDueMirror(ctx, st, rec)
		if !next.IsZero() && (earliest.IsZero() || next.Before(earliest)) {
			earliest = next
		}
	}
	return earliest
}

func (c *Component) syncDueMirror(ctx context.Context, st repoMirrorStore, rec repositorywire.RepoMirrorRecord) time.Time {
	machineID, repoID := rec.MachineID.String(), string(rec.RepoID)
	release := c.activity.begin(machineID, repoID, false)
	if release == nil {
		return time.Time{}
	}
	defer release()
	// A queued row can have been deleted or edited while an earlier row synced.
	current, err := st.RepoMirror(ctx, machineID, repoID)
	if err != nil || current == nil || !current.UpdatedAt.Equal(rec.UpdatedAt) {
		return time.Time{}
	}
	if d, ok := c.host.Device(ctx, machineID); !ok || !d.Online && !d.Reachable {
		c.recordSync(ctx, st, rec, repositorywire.MirrorInfo{}, repoMirrorProblem{code: "node_unavailable"}, true)
	} else if identity, cloneURL, err := c.host.MirrorSource(ctx, repoID); err != nil {
		c.recordSync(ctx, st, rec, repositorywire.MirrorInfo{}, err, true)
	} else {
		_, _ = c.callAndRecordRepoMirrorEnsure(ctx, st, rec, identity, cloneURL, repositorywire.DefaultMirrorFetchTTLSeconds, false, true)
	}
	if updated, err := st.RepoMirror(ctx, machineID, repoID); err == nil && updated != nil {
		return updated.NextSyncAt
	}
	return time.Time{}
}
