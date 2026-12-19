// Package secondopinionadapt enforces the owner's review source and model budgets.
//
//persona:layer application
package secondopinionadapt

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/nwverse/persona/sdk/go/wire"
	"github.com/nwverse/persona/server/internal/ai"
	"github.com/nwverse/persona/server/internal/assistant/isolatedreview"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/db"
	"github.com/nwverse/persona/server/internal/extmgr"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/wireids"
)

const (
	PolicySettingKey   = "second_opinion.policy"
	cacheSettingKey    = "second_opinion.cache.v1"
	quotaSettingKey    = "second_opinion.quota.v1"
	reviewedSettingKey = "second_opinion.reviewed.v1"

	defaultDailyLimit = 10
	minDailyLimit     = 1
	maxDailyLimit     = 100
	cacheTTL          = 24 * time.Hour
	cacheMaxEntries   = 200
	reviewedMaxItems  = 200
	maxContextFiles   = 8

	workEventRequested = "second_opinion_requested"
	workEventOutcome   = "second_opinion_outcome"
)

type Settings interface {
	Setting(ctx context.Context, key string, dst any) (bool, error)
	PutSetting(ctx context.Context, key string, value any) error
}

type Host interface {
	ReviewSettings() Settings
	ResolveReviewPlan(ctx context.Context) (assistantwire.ModelBinding, ai.Config, string, error)
	AIClient(cfg ai.Config) *ai.Client
	Fleet() isolatedreview.Fleet
	Location(ctx context.Context) *time.Location
	LoadPlan(ctx context.Context, id assistantwire.PlanID, scope *ReviewScope) (assistantwire.SecondOpinionPlanInput, bool, error)
	LoadDecision(ctx context.Context, id wireids.TodoID, scope *ReviewScope) (assistantwire.SecondOpinionDecisionInput, bool, error)
	SessionWorktree(ctx context.Context, machine wireids.MachineID, session wireids.SessionID) (assistantwire.SecondOpinionSessionWorktree, bool)
	GitIdentity(ctx context.Context, machine wireids.MachineID, cwd string) (proto.RepositoryIdentity, error)
	ReadTrackedFiles(ctx context.Context, machine wireids.MachineID, params proto.WorktreeReadTrackedParams) (proto.WorktreeReadTrackedResult, error)
	RecordWorkEvent(ctx context.Context, e db.WorkEvent)
	Now() time.Time
}

type cacheEntry struct {
	Key        string                              `json:"key"`
	Response   assistantwire.SecondOpinionResponse `json:"response"`
	CreatedAt  time.Time                           `json:"created_at"`
	LastUsedAt time.Time                           `json:"last_used_at"`
}

type reviewedRecord struct {
	OpinionID   assistantwire.SecondOpinionID          `json:"opinion_id"`
	Kind        assistantwire.SecondOpinionKind        `json:"kind"`
	DirectionID assistantwire.SecondOpinionDirectionID `json:"direction_id"`
	ContentHash string                                 `json:"content_hash"`
	At          time.Time                              `json:"at"`
}

type Client struct {
	extensions func() any
	language   func(context.Context) i18n.Lang
	host       Host
	mu         sync.Mutex
}

func NewClient(host Host) *Client { return &Client{host: host} }

func (p *Client) setting(ctx context.Context, key string, dst any) (bool, error) {
	store := p.host.ReviewSettings()
	if store == nil {
		return false, reviewUnavailable
	}
	return store.Setting(ctx, settingKey(ctx, key), dst)
}
func (p *Client) putSetting(ctx context.Context, key string, value any) error {
	store := p.host.ReviewSettings()
	if store == nil {
		return reviewUnavailable
	}
	return store.PutSetting(ctx, settingKey(ctx, key), value)
}

// ClassifyDecisionAcceptAction categorizes a decision acceptance for adoption telemetry.
func ClassifyDecisionAcceptAction(option, response, recommend string, hasAnswers bool) assistantwire.SecondOpinionAction {
	if response == "not_what_i_asked" {
		return assistantwire.SecondOpinionActionRejected
	}
	if response != "" || hasAnswers {
		return assistantwire.SecondOpinionActionEdited
	}
	if opt := strings.TrimSpace(option); opt != "" {
		if rec := strings.TrimSpace(recommend); rec != "" && !strings.EqualFold(opt, rec) {
			return assistantwire.SecondOpinionActionEdited
		}
	}
	return assistantwire.SecondOpinionActionApprovedAsIs
}

func (p *Client) now() time.Time {
	if p != nil && p.host != nil {
		if t := p.host.Now(); !t.IsZero() {
			return t
		}
	}
	return time.Now()
}

// loc is the owner's time zone for the daily quota; UTC when the host gives none, never the machine's (tzguard).
func (p *Client) loc(ctx context.Context) *time.Location {
	if p != nil && p.host != nil {
		if loc := p.host.Location(ctx); loc != nil {
			return loc
		}
	}
	return time.UTC
}

type reviewModel struct {
	binding     assistantwire.ModelBinding
	cfg         ai.Config
	fingerprint string
}

// directModel keeps the cache fingerprint and the direct API binding from the same resolution.
func (p *Client) directModel(ctx context.Context) (reviewModel, bool) {
	if p == nil || p.host == nil {
		return reviewModel{}, false
	}
	binding, cfg, fingerprint, err := p.host.ResolveReviewPlan(ctx)
	return reviewModel{binding, cfg, fingerprint}, err == nil && binding.Provider != "" && cfg.RunLauncher == "" && cfg.Configured()
}

func (p *Client) configured(ctx context.Context) bool {
	_, ok := p.directModel(ctx)
	return ok
}

// status reports current review.plan readiness and policy summary.
func (p *Client) status(ctx context.Context) (assistantwire.SecondOpinionStatus, error) {
	if p == nil || p.host == nil {
		return assistantwire.SecondOpinionStatus{DailyLimit: defaultDailyLimit}, nil
	}
	pol := p.loadPolicy(ctx)
	allowCount := 0
	for _, repos := range pol.ProviderRepoAllowlist {
		allowCount += len(repos)
	}
	model, configured := p.directModel(ctx)
	st := assistantwire.SecondOpinionStatus{
		Configured:                 configured,
		DailyLimit:                 pol.DailyLimit,
		ProviderRepoAllowlistCount: allowCount,
	}
	if configured {
		st.Provider = model.binding.Provider
		st.Model = cmp.Or(model.cfg.Model, model.binding.Model)
	}
	return st, nil
}

// SavePolicy validates and persists the second-opinion policy in settings KV.
func (p *Client) SavePolicy(ctx context.Context, in assistantwire.SecondOpinionPolicy) (assistantwire.SecondOpinionPolicy, error) {
	if p == nil || p.host == nil {
		return assistantwire.SecondOpinionPolicy{}, &assistantwire.SecondOpinionError{
			Code:       assistantwire.SecondOpinionErrReviewerUnavailable,
			Message:    "second opinion host unavailable",
			HTTPStatus: http.StatusServiceUnavailable,
		}
	}
	if in.DailyLimit < minDailyLimit || in.DailyLimit > maxDailyLimit {
		return assistantwire.SecondOpinionPolicy{}, invalidRequest(fmt.Sprintf("daily_limit must be between %d and %d", minDailyLimit, maxDailyLimit))
	}
	cleanAllow := map[string][]string{}
	for provider, repos := range in.ProviderRepoAllowlist {
		prov := strings.TrimSpace(provider)
		if prov == "" {
			return assistantwire.SecondOpinionPolicy{}, invalidRequest("provider_repo_allowlist keys must be non-empty")
		}
		var list []string
		for _, repo := range repos {
			r := strings.TrimSpace(repo)
			if r == "" {
				continue
			}
			if strings.Contains(r, "*") {
				return assistantwire.SecondOpinionPolicy{}, invalidRequest("wildcard entries are not allowed in provider_repo_allowlist")
			}
			if !slices.Contains(list, r) {
				list = append(list, r)
			}
		}
		if len(list) > 0 {
			cleanAllow[prov] = list
		}
	}
	saved := assistantwire.SecondOpinionPolicy{
		DailyLimit:            in.DailyLimit,
		ProviderRepoAllowlist: cleanAllow,
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if slot, bound := ctx.Value(reviewInstallation{}).(extmgr.Installation); bound && !slot.Current(ctx) {
		return assistantwire.SecondOpinionPolicy{}, unavailableReviewer()
	}
	if err := p.putSetting(ctx, PolicySettingKey, saved); err != nil {
		return assistantwire.SecondOpinionPolicy{}, err
	}
	return saved, nil
}

// RecordPlanOutcome records a second_opinion_outcome work event if planID had a recorded second opinion.
func (p *Client) RecordPlanOutcome(ctx context.Context, planID assistantwire.PlanID, action assistantwire.SecondOpinionAction, finalHash string) {
	p.recordOutcome(ctx, targetReviewedKey(assistantwire.SecondOpinionKindPlan, planID, ""), planID, "", action, finalHash)
}

// RecordDecisionOutcome records a second_opinion_outcome work event if todoID had a recorded second opinion.
func (p *Client) RecordDecisionOutcome(ctx context.Context, todoID wireids.TodoID, action assistantwire.SecondOpinionAction, finalHash string) {
	p.recordOutcome(ctx, targetReviewedKey(assistantwire.SecondOpinionKindDecision, "", todoID), "", todoID, action, finalHash)
}

func (p *Client) recordOutcome(ctx context.Context, key string, planID assistantwire.PlanID, todoID wireids.TodoID, action assistantwire.SecondOpinionAction, finalHash string) {
	if p == nil || p.host == nil || key == "" {
		return
	}
	// A decision can arrive after its reviewer was switched off.
	if p.extensions != nil {
		slot, ok := extmgr.ResolveInstallation(ctx, p.extensions(), ID)
		if !ok {
			return
		}
		ctx = context.WithValue(ctx, reviewInstallation{}, slot)
	}
	p.mu.Lock()
	m := p.loadReviewedLocked(ctx)
	rec, ok := m[key]
	if !ok {
		p.mu.Unlock()
		return
	}
	delete(m, key)
	_ = p.putSetting(ctx, reviewedSettingKey, m)
	p.mu.Unlock()

	stale := finalHash != "" && rec.ContentHash != "" && finalHash != rec.ContentHash
	if action == assistantwire.SecondOpinionActionApprovedAsIs && stale {
		action = assistantwire.SecondOpinionActionEdited
	}
	detail := map[string]any{
		"opinion_id":    string(rec.OpinionID),
		"kind":          string(rec.Kind),
		"direction_id":  string(rec.DirectionID),
		"action":        string(action),
		"reviewed_hash": rec.ContentHash,
		"final_hash":    finalHash,
		"stale":         stale,
	}
	if planID != "" {
		detail["plan_id"] = string(planID)
	}
	if todoID != "" {
		detail["todo_id"] = string(todoID)
	}
	p.host.RecordWorkEvent(ctx, db.WorkEvent{
		At:     p.now(),
		Kind:   workEventOutcome,
		Detail: detail,
	})
}

func (p *Client) emitRequestedEvent(ctx context.Context, caller assistantwire.SecondOpinionCaller, resp assistantwire.SecondOpinionResponse) {
	blocking := 0
	for _, f := range resp.Findings {
		if f.Severity == assistantwire.FindingSeverityBlocking {
			blocking++
		}
	}
	detail := map[string]any{
		"opinion_id":         string(resp.OpinionID),
		"kind":               string(resp.Kind),
		"direction_id":       string(resp.Quota.DirectionID),
		"outcome":            string(resp.Outcome),
		"finding_count":      len(resp.Findings),
		"blocking_count":     blocking,
		"content_hash":       resp.ContentHash,
		"provider":           resp.Provider,
		"model":              resp.Model,
		"cached":             resp.Cached,
		"context_file_count": len(resp.ContextFiles),
		"from_http":          caller.FromHTTP,
	}
	if resp.PlanID != "" {
		detail["plan_id"] = string(resp.PlanID)
	}
	if resp.TodoID != "" {
		detail["todo_id"] = string(resp.TodoID)
	}
	p.host.RecordWorkEvent(ctx, db.WorkEvent{
		At:        p.now(),
		MachineID: string(caller.MachineID),
		SessionID: string(caller.SessionID),
		Kind:      workEventRequested,
		Detail:    detail,
	})
}

// Only the snapshot leaves the host for the extension. The document goes to the configured model.
type reviewTarget struct {
	document  string
	direction assistantwire.SecondOpinionDirectionID
	snapshot  wire.ReviewSnapshot
}

func (p *Client) assembleTarget(ctx context.Context, req assistantwire.SecondOpinionRequest, scope *ReviewScope) (reviewTarget, error) {
	var target reviewTarget
	switch req.Kind {
	case assistantwire.SecondOpinionKindPlan:
		if req.PlanID == "" || req.TodoID != "" {
			return reviewTarget{}, invalidRequest("plan review requires plan_id and forbids todo_id")
		}
		plan, ok, loadErr := p.host.LoadPlan(ctx, req.PlanID, scope)
		if loadErr != nil {
			return reviewTarget{}, loadErr
		}
		if !ok || plan.PlanID != req.PlanID {
			return reviewTarget{}, &assistantwire.SecondOpinionError{
				Code:       assistantwire.SecondOpinionErrTargetNotFound,
				Message:    "task plan not found",
				HTTPStatus: http.StatusNotFound,
			}
		}
		merged, mergeErr := mergeDraftTasks(plan, req.DraftTasks)
		if mergeErr != nil {
			return reviewTarget{}, invalidRequest(mergeErr.Error())
		}
		target.document = assemblePlanDocument(merged, req.Focus)
		target.snapshot.ContentHash = PlanContentHash(merged)
		target.direction = merged.DirectionID

	case assistantwire.SecondOpinionKindDecision:
		if req.TodoID == "" || req.PlanID != "" {
			return reviewTarget{}, invalidRequest("decision review requires todo_id and forbids plan_id")
		}
		dec, ok, loadErr := p.host.LoadDecision(ctx, req.TodoID, scope)
		if loadErr != nil {
			return reviewTarget{}, loadErr
		}
		if !ok || dec.TodoID != req.TodoID || dec.AskedAt.IsZero() {
			return reviewTarget{}, &assistantwire.SecondOpinionError{
				Code:       assistantwire.SecondOpinionErrTargetNotFound,
				Message:    "decision todo not found",
				HTTPStatus: http.StatusNotFound,
			}
		}
		target.document = assembleDecisionDocument(dec, req.Focus)
		target.snapshot.ContentHash = DecisionContentHash(dec)
		target.direction = dec.DirectionID
	default:
		return reviewTarget{}, invalidRequest("kind must be 'plan' or 'decision'")
	}
	target.direction = assistantwire.SecondOpinionDirectionID(cmp.Or(strings.TrimSpace(string(target.direction)), "default"))
	target.snapshot.Kind = wire.ReviewSourceKind(req.Kind)
	target.snapshot.Files = []wire.ReviewFileReceipt{}
	return target, nil
}

func defaultPolicy() assistantwire.SecondOpinionPolicy {
	return assistantwire.SecondOpinionPolicy{
		DailyLimit:            defaultDailyLimit,
		ProviderRepoAllowlist: map[string][]string{},
	}
}

func (p *Client) loadPolicy(ctx context.Context) assistantwire.SecondOpinionPolicy {
	pol := defaultPolicy()
	var stored assistantwire.SecondOpinionPolicy
	if ok, err := p.setting(ctx, PolicySettingKey, &stored); err == nil && ok {
		if stored.DailyLimit >= minDailyLimit && stored.DailyLimit <= maxDailyLimit {
			pol.DailyLimit = stored.DailyLimit
		}
		if stored.ProviderRepoAllowlist != nil {
			pol.ProviderRepoAllowlist = stored.ProviderRepoAllowlist
		}
	}
	return pol
}

func quotaBucket(directionID assistantwire.SecondOpinionDirectionID, now time.Time, loc *time.Location) (key string, resetsAt time.Time) {
	local := now.In(loc)
	day := local.Format("2006-01-02")
	nextMidnight := time.Date(local.Year(), local.Month(), local.Day()+1, 0, 0, 0, 0, loc)
	return string(directionID) + "|" + day, nextMidnight
}

func recentQuotas(raw map[string]int, now time.Time, loc *time.Location) map[string]int {
	cutoff := now.In(loc).AddDate(0, 0, -7).Format("2006-01-02")
	clean := make(map[string]int, len(raw))
	for key, count := range raw {
		if separator := strings.LastIndexByte(key, '|'); separator >= 0 && key[separator+1:] >= cutoff && count > 0 {
			clean[key] = count
		}
	}
	return clean
}

func (p *Client) loadCacheLocked(ctx context.Context, now time.Time) []cacheEntry {
	var entries []cacheEntry
	if _, err := p.setting(ctx, cacheSettingKey, &entries); err != nil {
		return nil
	}
	cutoff := now.Add(-cacheTTL)
	out := make([]cacheEntry, 0, len(entries))
	for _, e := range entries {
		if e.Key != "" && !e.CreatedAt.Before(cutoff) {
			out = append(out, e)
		}
	}
	return out
}

func (p *Client) lookupCacheLocked(ctx context.Context, key string, now time.Time) (assistantwire.SecondOpinionResponse, bool) {
	entries := p.loadCacheLocked(ctx, now)
	for i := range entries {
		if entries[i].Key == key {
			entries[i].LastUsedAt = now
			_ = p.putSetting(ctx, cacheSettingKey, entries)
			return entries[i].Response, true
		}
	}
	return assistantwire.SecondOpinionResponse{}, false
}

func (p *Client) saveCacheLocked(ctx context.Context, key string, resp assistantwire.SecondOpinionResponse, now time.Time) {
	entries := p.loadCacheLocked(ctx, now)
	updated := false
	for i := range entries {
		if entries[i].Key == key {
			entries[i].Response = resp
			entries[i].CreatedAt = now
			entries[i].LastUsedAt = now
			updated = true
			break
		}
	}
	if !updated {
		entries = append(entries, cacheEntry{
			Key:        key,
			Response:   resp,
			CreatedAt:  now,
			LastUsedAt: now,
		})
	}
	if len(entries) > cacheMaxEntries {
		sort.Slice(entries, func(i, j int) bool {
			return entries[i].LastUsedAt.After(entries[j].LastUsedAt)
		})
		entries = entries[:cacheMaxEntries]
	}
	_ = p.putSetting(ctx, cacheSettingKey, entries)
}

func (p *Client) loadReviewedLocked(ctx context.Context) map[string]reviewedRecord {
	var m map[string]reviewedRecord
	if _, err := p.setting(ctx, reviewedSettingKey, &m); err != nil || m == nil {
		return map[string]reviewedRecord{}
	}
	return m
}

func (p *Client) rememberReviewedLocked(ctx context.Context, key string, rec reviewedRecord) {
	if key == "" {
		return
	}
	m := p.loadReviewedLocked(ctx)
	m[key] = rec
	if len(m) > reviewedMaxItems {
		type kv struct {
			k  string
			at time.Time
		}
		list := make([]kv, 0, len(m))
		for k, v := range m {
			list = append(list, kv{k: k, at: v.At})
		}
		sort.Slice(list, func(i, j int) bool { return list[i].at.After(list[j].at) })
		trimmed := make(map[string]reviewedRecord, reviewedMaxItems)
		for _, item := range list[:reviewedMaxItems] {
			trimmed[item.k] = m[item.k]
		}
		m = trimmed
	}
	_ = p.putSetting(ctx, reviewedSettingKey, m)
}

func targetReviewedKey(kind assistantwire.SecondOpinionKind, planID assistantwire.PlanID, todoID wireids.TodoID) string {
	switch kind {
	case assistantwire.SecondOpinionKindPlan:
		if planID != "" {
			return "plan:" + string(planID)
		}
	case assistantwire.SecondOpinionKindDecision:
		if todoID != "" {
			return "decision:" + string(todoID)
		}
	}
	return ""
}

func computeCacheKey(
	kind assistantwire.SecondOpinionKind,
	assembled string,
	receipts []assistantwire.SecondOpinionFileReceipt,
	reviewerFingerprint, focus string,
	lang i18n.Lang,
) string {
	h := sha256.New()
	_, _ = h.Write([]byte(kind))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(assembled))
	_, _ = h.Write([]byte{0})
	sorted := slices.Clone(receipts)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i].Path < sorted[j].Path })
	for _, r := range sorted {
		_, _ = h.Write([]byte(r.Path))
		_, _ = h.Write([]byte{':'})
		_, _ = h.Write([]byte(r.SHA256))
		if r.Truncated {
			_, _ = h.Write([]byte(":1"))
		} else {
			_, _ = h.Write([]byte(":0"))
		}
		_, _ = h.Write([]byte{0})
	}
	_, _ = h.Write([]byte(reviewerFingerprint))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.TrimSpace(focus)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(lang))
	return hex.EncodeToString(h.Sum(nil))
}
