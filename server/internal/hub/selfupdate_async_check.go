package hub

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"time"

	"github.com/nwverse/persona/server/internal/hub/updateprogram"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/update"
)

const (
	checkRecentFor = 15 * time.Second
	checkReadFor   = 2 * time.Minute
	checkReadKeep  = 32
)

type updateCheckID struct{ value string }

func (id updateCheckID) MarshalText() ([]byte, error) { return []byte(id.value), nil }

type updateCheckProgress struct {
	ID      updateCheckID       `json:"check_id"`
	Stage   updateprogram.Stage `json:"check_stage"`
	Version string              `json:"candidate_version,omitempty"`
}

type updateCheckKey struct{}

type updateCheckRun struct {
	done       chan struct{}
	generation uint64
	preview    bool
	dev        bool
	auto       bool
	requester  upgradeRequester
	// Mutated under updater.mu until done closes.
	progress   updateCheckProgress
	requesters []upgradeRequester
	http       bool
	applyAuto  bool
	finishedAt time.Time
	candidate  *update.Published
	err        error
	reusable   bool
	views      map[i18n.Lang]updateView
}

type updateCheckOptions struct {
	preview, fromHTTP, async, autoAfter bool
}

// Reserve the selected source until its manifest and candidate have been checked.
func (u *updater) reserveCheck(ctx context.Context, options updateCheckOptions) (*updateCheckRun, bool, error) {
	if err := u.admitUpdate(); err != nil {
		return nil, false, err
	}
	if err := u.load(ctx); err != nil {
		return nil, false, err
	}
	requester := upgradeRequestedBy(ctx)
	u.mu.Lock()
	defer u.mu.Unlock()
	now := time.Now()
	job := u.checkRun
	if job != nil && job.finishedAt.IsZero() {
		job.http = job.http || options.fromHTTP
		job.applyAuto = job.applyAuto || options.autoAfter
		if requester != (upgradeRequester{}) && !slices.Contains(job.requesters, requester) {
			job.requesters = append(job.requesters, requester)
		}
	} else {
		if u.checking || (u.developmentLocked() && u.updateActiveLocked()) {
			return nil, false, nil
		}
		if options.async && job != nil && job.reusable && job.generation == u.opGen && job.candidate == u.release &&
			job.preview == options.preview && job.requester == requester && job.auto == u.autoLocked() &&
			!u.updateActiveLocked() && now.Sub(job.finishedAt) < checkRecentFor {
			return job, false, nil
		}
		u.checking = true
		u.opGen++
		job = &updateCheckRun{
			done: make(chan struct{}), generation: u.opGen, preview: options.preview, dev: u.developmentLocked(),
			auto: u.autoLocked(), requester: requester, http: options.fromHTTP, applyAuto: options.autoAfter,
			progress:   updateCheckProgress{ID: updateCheckID{randomHex(16)}, Stage: updateprogram.Resolving()},
			requesters: []upgradeRequester{requester},
		}
		u.checkRun = job
		if options.async {
			u.retainCheckLocked(job, now)
		}
		return job, true, nil
	}
	if options.async {
		u.retainCheckLocked(job, now)
	}
	return job, false, nil
}

func (u *updater) retainCheckLocked(job *updateCheckRun, now time.Time) {
	u.checkReads = slices.DeleteFunc(u.checkReads, func(other *updateCheckRun) bool {
		return !other.finishedAt.IsZero() && now.Sub(other.finishedAt) >= checkReadFor
	})
	if !slices.Contains(u.checkReads, job) {
		u.checkReads = append(u.checkReads, job)
		if len(u.checkReads) > checkReadKeep {
			clear(u.checkReads[:1])
			u.checkReads = u.checkReads[1:]
		}
	}
}

func (u *updater) findCheckLocked(id updateCheckID, now time.Time) *updateCheckRun {
	for _, job := range u.checkReads {
		if job.progress.ID == id && (job.finishedAt.IsZero() || now.Sub(job.finishedAt) < checkReadFor) {
			return job
		}
	}
	return nil
}

func (u *updater) setCheckStage(ctx context.Context, stage updateprogram.Stage, version string) {
	if job, _ := ctx.Value(updateCheckKey{}).(*updateCheckRun); job != nil {
		u.mu.Lock()
		job.progress.Stage, job.progress.Version = stage, version
		u.mu.Unlock()
	}
}

func (u *updater) finishHTTPCheck(ctx context.Context, job *updateCheckRun) {
	ctx, cancel := updateprogram.BackgroundCheckContext(ctx, u.h.deployCtx)
	defer cancel()
	u.finishCheck(ctx, job, u.h.deployCtx)
}

func (u *updater) finishCheck(ctx context.Context, job *updateCheckRun, automationCtx context.Context) {
	if !job.preview {
		u.recordRolledBack(ctx)
	}
	r, err := u.performCheck(context.WithValue(ctx, updateCheckKey{}, job), job.preview, job.dev)
	managers, nodes := u.h.layerInputs()
	u.mu.Lock()
	job.candidate, job.err = r, err
	job.finishedAt = time.Now()
	job.reusable = job.http && err == nil && r != nil && r == u.release && !u.candidateBlockedLocked(r) && u.blocked == nil
	if job.http {
		job.views = make(map[i18n.Lang]updateView, 3)
		for _, lang := range []i18n.Lang{i18n.En, i18n.ZhHans, i18n.Ja} {
			job.views[lang] = u.viewLocked(lang, managers, nodes)
		}
	}
	auto := job.applyAuto && (err == nil || errors.Is(err, errNotRelease))
	u.checking = false
	u.mu.Unlock()
	if auto {
		if job.preview {
			u.recordRolledBack(ctx)
		}
		if automationCtx == nil {
			automationCtx = context.WithoutCancel(ctx)
		}
		u.afterCheck(automationCtx)
	}
	close(job.done)
}

func (u *updater) afterCheck(ctx context.Context) {
	if u.wantsAuto() {
		go u.install(ctx, true)
	} else {
		u.noteHeld(ctx)
	}
}

func (job *updateCheckRun) wait(ctx context.Context) error {
	select {
	case <-job.done:
		return job.err
	case <-ctx.Done():
		return ctx.Err()
	}
}

func (u *updater) writeAsyncCheck(w http.ResponseWriter, r *http.Request, job *updateCheckRun, brief bool) {
	w.Header().Set("Cache-Control", "no-store")
	if brief && !updateprogram.WaitForReply(r.Context(), job.done) {
		return
	}
	lang := u.h.requestLang(r)
	u.mu.Lock()
	progress := job.progress
	done := !job.finishedAt.IsZero()
	err := job.err
	view, ok := job.views[lang]
	if !ok {
		view, ok = job.views[i18n.Fallback]
	}
	u.mu.Unlock()
	if !done {
		w.Header().Set("Content-Type", "application/json; charset=utf-8")
		w.WriteHeader(http.StatusAccepted)
		writeJSON(w, progress)
		return
	}
	if ok {
		u.writeCheckResult(w, r, err, &view)
	} else {
		u.writeCheckResult(w, r, err, nil)
	}
}

func (u *updater) writeCheckResult(w http.ResponseWriter, r *http.Request, err error, view *updateView) {
	if err != nil && !errors.Is(err, errNotRelease) {
		if errors.Is(err, errUpgradeRecovery) {
			if view == nil {
				u.writeUpdateConflict(w, r, err)
				return
			}
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.WriteHeader(http.StatusConflict)
			writeJSON(w, view)
			return
		}
		writeErr(w, http.StatusBadGateway, err)
		return
	}
	if view == nil {
		current := u.viewIn(u.h.requestLang(r))
		view = &current
	}
	writeJSON(w, view)
}
