package node

import (
	"context"
	"net/http"
	"path/filepath"
	"time"

	"github.com/nwverse/persona/server/internal/node/assistantrecovery"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/transcript"
)

// Visible, reversible model recovery for the main and leader/supervisor conversations (#7824).
//
// The runtime's own refusal fallback is recorded by the runtime itself (ModelRefusal). When the runtime does not
// switch, the node's bounded recovery (assistant_recovery.go) restarts it on the next launcher model. That switch used
// to exist only in memory and was invisible to clients; the records here make it a Session field the apps render,
// persist it through session state so a node restart keeps it, and return the conversation to its configured model as
// soon as that model answers an availability probe again. Worker Agent conversations keep their own cheaper-tier
// behavior and carry no marker.

// ModelRecoveryReason classifies the failure that moved a conversation off its configured model; the pure rule is
// assistantrecovery.Reason. This exported root identifier stays for existing callers and tests.
var ModelRecoveryReason = assistantrecovery.Reason

const modelRecoveryProbeEvery = time.Minute

// GatewayAvailableAgain shares the transcript parser used by worker usage-limit waits.
var GatewayAvailableAgain = transcript.GatewayAvailableAgain

// recoveryProtected says the conversation is the main one or a leader/supervisor one, the only conversations the
// owner's auto-switch-and-return rule applies to. The manager marks both through follows_setting (assistant/start.go);
// worker Agents have neither flag and keep their own fallback behavior.
func (n *Node) recoveryProtected(id string) bool {
	if n.state == nil {
		return false
	}
	st, ok := n.state.get(id)
	return ok && (st.IsMain || st.FollowsSetting)
}

// modelRecovery is the node-owned switch record for a conversation, hydrated from persisted session state.
// Returned markers are immutable snapshots: copy one before changing any field.
func (n *Node) modelRecovery(id string) *proto.ModelRecovery {
	n.mu.Lock()
	r := n.recoveryMarks[id]
	n.mu.Unlock()
	if r != nil {
		return r
	}
	if st, ok := n.state.get(id); ok && st.ModelRecovery != nil {
		return st.ModelRecovery
	}
	return nil
}

// modelRecoverySwitched says the marker is an active move to another model, not an exhausted or no-switch record.
// From may legitimately be empty when the conversation follows the launcher default. Pure core: recovery.Switched.
var modelRecoverySwitched = assistantrecovery.Switched

// modelRecoveryProbeFrom is the concrete model to probe. Explicit and older persisted records use From; a launcher
// default keeps its requested From and carries its resolved identity separately. Pure core: recovery.ProbeFrom.
var modelRecoveryProbeFrom = assistantrecovery.ProbeFrom

// putModelRecovery stores the marker in memory and persists the session state so a node restart keeps it.
func (n *Node) putModelRecovery(id string, r *proto.ModelRecovery) {
	n.mu.Lock()
	n.putModelRecoveryLocked(id, r)
	n.mu.Unlock()
	n.persistModelRecovery(id)
}

// putModelRecoveryLocked updates only the in-memory marker. Caller must hold n.mu.
func (n *Node) putModelRecoveryLocked(id string, r *proto.ModelRecovery) {
	if r == nil {
		delete(n.recoveryMarks, id)
		return
	}
	if n.recoveryMarks == nil {
		n.recoveryMarks = map[string]*proto.ModelRecovery{}
	}
	n.recoveryMarks[id] = r
}

// persistModelRecovery copies the in-memory marker into just that field of the latest session record. The dedicated
// mutex keeps an older snapshot from persisting after a newer one. n.mu must not be held: it is taken only for the
// snapshot, before state.update takes the state lock and may notify over the peer.
func (n *Node) persistModelRecovery(id string) {
	n.recoveryPersistMu.Lock()
	defer n.recoveryPersistMu.Unlock()
	n.mu.Lock()
	r := n.recoveryMarks[id]
	n.mu.Unlock()
	n.state.update(id, func(v *sessionState) bool {
		v.ModelRecovery = r
		return true
	})
}

// recordRecoverySwitch marks that recovery moved id from its configured model to the model that answers now. The
// marker accumulates every model the chain tried and keeps the first failure's reason, reset time and probe identity.
func (n *Node) recordRecoverySwitch(id, launcher, from, probeFrom, to, reason string, resets *time.Time, tried []string, original ...modelExecution) {
	if !n.recoveryProtected(id) {
		return
	}
	prev := n.modelRecovery(id)
	var choice *proto.ModelRecoveryChoice
	if len(original) > 0 {
		e := original[0]
		choice = &proto.ModelRecoveryChoice{Effort: e.Effort, UseEffort: e.UseEffort, Fingerprint: e.Fingerprint, Launcher: launcher}
	} else {
		n.mu.Lock()
		if current := n.recoveryReg().Lookup(id); current != nil {
			e := current.from
			choice = &proto.ModelRecoveryChoice{Effort: e.Effort, UseEffort: e.UseEffort, Fingerprint: e.Fingerprint, Launcher: launcher}
		}
		n.mu.Unlock()
	}
	r := assistantrecovery.BuildSwitch(prev, from, probeFrom, to, reason, resets, tried, choice, launcher, time.Now().UTC())
	n.putModelRecovery(id, r)
	n.notifySessions()
}

// recordRecoveryExhausted marks that every model the chain could try failed: the turn ends on the failure card, which
// offers Retry with the cause and, when known, the reset time.
func (n *Node) recordRecoveryExhausted(id, reason string, resets *time.Time, tried []string) {
	if !n.recoveryProtected(id) {
		return
	}
	prev := n.modelRecovery(id)
	r := assistantrecovery.BuildExhausted(prev, reason, resets, tried, time.Now().UTC())
	n.putModelRecovery(id, r)
	n.notifySessions()
}

// clearModelRecovery ends the marker once the configured model runs again, the conversation compacted its refused
// turns, or the owner picked another model.
func (n *Node) clearModelRecovery(id string) {
	if n.modelRecovery(id) == nil {
		return
	}
	n.putModelRecovery(id, nil)
	n.notifySessions()
}

// modelRecoveryLoop probes the configured model of every protected conversation while it answers on a fallback, and
// flips the marker to Returning once that model is reachable again. The actual switch happens on the next request
// (assistantSend), so a probe never spends a real conversation turn.
func (n *Node) modelRecoveryLoop(ctx context.Context) {
	t := time.NewTicker(modelRecoveryProbeEvery)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
			n.probeModelRecoveries(ctx)
		}
	}
}

func (n *Node) probeModelRecoveries(ctx context.Context) {
	n.mu.Lock()
	var stateSessions map[string]sessionState
	if n.state != nil {
		n.state.mu.Lock()
		stateSessions = n.state.Sessions
	}
	// A reconnect starts with an empty recoveryMarks map. Include markers that exist only in session state, with any
	// live map entry winning over its persisted copy. n.mu -> state.mu is the established lock order.
	launchers := make(map[string]string, len(stateSessions))
	persisted := make(map[string]*proto.ModelRecovery, len(stateSessions))
	for id, st := range stateSessions {
		launchers[id] = st.Launcher
		if st.ModelRecovery != nil {
			persisted[id] = st.ModelRecovery
		}
	}
	targets := assistantrecovery.CollectProbeTargets(n.recoveryMarks, persisted, launchers)
	if n.state != nil {
		n.state.mu.Unlock()
	}
	n.mu.Unlock()
	for id, want := range targets {
		if ctx.Err() != nil {
			return
		}
		cctx, cancel := context.WithTimeout(ctx, 20*time.Second)
		ok := n.launcherModelAnswers(cctx, want.Launcher(), want.ProbeFrom())
		cancel()
		if !ok {
			continue
		}
		updated := false
		n.mu.Lock()
		r := n.recoveryMarks[id]
		var curLauncher string
		if n.state != nil {
			n.state.mu.Lock()
			st := n.state.Sessions[id]
			curLauncher = st.Launcher
			if r == nil && !want.FromLive() {
				r = st.ModelRecovery
			}
			n.state.mu.Unlock()
		}
		if assistantrecovery.ProbeTargetCurrent(r, want.From(), want.ProbeFrom(), want.To(), want.At(), want.Launcher(), curLauncher) {
			c := *r
			c.Returning = true
			n.putModelRecoveryLocked(id, &c)
			updated = true
		}
		n.mu.Unlock()
		if updated {
			n.persistModelRecovery(id)
			n.notifySessions()
		}
	}
}

// returnToConfiguredAt decides whether id's next request must run on its configured model again. A successful
// availability probe (or an exhausted reset time that has passed) ends the fallback hold; an unprobed or still-failing
// configured model keeps the conversation on the fallback.
func (n *Node) returnToConfiguredAt(ctx context.Context, id string, at time.Time) bool {
	r := n.modelRecovery(id)
	if !modelRecoverySwitched(r) {
		return true
	}
	if r.ResetsAt != nil && at.After(*r.ResetsAt) {
		return true
	}
	if r.Returning {
		return true
	}
	return n.configuredModelAvailable(ctx, id)
}

// applyModelRecoveryReturn applies a protected conversation's temporary recovery to its next ordinary assistantSend.
// askedModel is the request before heldFallback, so an empty or literal default remains distinguishable from a concrete
// model. ProbeFrom is deliberately never copied into the execution.
func (n *Node) applyModelRecoveryReturn(ctx context.Context, id, askedModel string, execution modelExecution, holdExpired bool) modelExecution {
	if execution.NewModelChoice {
		// An explicit choice wins even when it names marker.To. Its old marker and hold are committed only after delivery.
		return execution
	}
	marker := n.modelRecovery(id)
	if !modelRecoverySwitched(marker) || !n.recoveryProtected(id) {
		return execution
	}
	if askedModel != marker.From && askedModel != marker.To {
		// Compatibility for callers that do not carry full-choice provenance. End the old marker without rewriting the request.
		n.clearModelRecovery(id)
		return execution
	}
	now := time.Now()
	natural := assistantrecovery.NaturalExpiry(askedModel, execution.Model, marker.From, holdExpired, marker.At, now, assistantRefusalSticky)
	confirmed := assistantrecovery.ConfirmedReturn(marker.Returning, marker.ResetsAt, now)
	probeAvailable := false
	if !confirmed && !natural {
		probeAvailable = n.returnToConfiguredAt(ctx, id, now)
	}
	// The two-hour sticky record must still skip a wasted same-model retry. A confirmed recovery/reset releases all
	// recovery bookkeeping; the pure branch order lives in assistantrecovery.DecideReturn.
	d := assistantrecovery.DecideReturn(askedModel, execution.Model, marker.From, marker.To, holdExpired, probeAvailable,
		marker.At, now, assistantRefusalSticky, marker.Returning, marker.ResetsAt)
	switch {
	case d.Restore():
		// Confirmed recovery is stronger than simultaneous natural expiry: release the hold and unavailable record too.
		execution.Model = marker.From
		n.releaseModelRecovery(id, marker.From)
	case d.Expire():
		execution.Model = marker.From
		n.clearModelRecovery(id)
	case d.ColdSwitch():
		// A cold restart has no hold, but the persisted fallback still applies.
		execution.Model = marker.To
		execution.PersistedModel = false
		execution.FromRecovery = true
	}
	return execution
}

// releaseModelRecovery clears every in-memory bookkeeping that would keep id off its configured model: the fallback
// hold, the sticky refusal window and the "unavailable" entry for the configured model. It takes n.mu itself, so it
// must not be called while n.mu is held; use releaseModelRecoveryLocked there.
func (n *Node) releaseModelRecovery(id, configured string) {
	n.mu.Lock()
	had := n.releaseModelRecoveryLocked(id, configured)
	n.mu.Unlock()
	if had {
		n.persistModelRecovery(id)
		n.notifySessions()
	}
}

// releaseModelRecoveryLocked does the n.mu-guarded half of a release and reports whether an in-memory or persisted
// marker was dropped. Caller must hold n.mu and must persist and notify only after releasing it (see
// releaseModelRecovery and clearAssistantRecovery, which already holds n.mu).
func (n *Node) releaseModelRecoveryLocked(id, configured string) (dropped bool) {
	marker := n.recoveryMarks[id]
	if marker == nil {
		st, ok := n.state.get(id) // n.mu -> state.mu is the established order; a reconnect may have state only.
		if ok {
			marker = st.ModelRecovery
		}
	}
	delete(n.fallbacks, id)
	launcher := ""
	if marker != nil && marker.Choice != nil {
		launcher = marker.Choice.Launcher
	}
	if launcher == "" {
		if st, ok := n.state.get(id); ok {
			launcher = st.Launcher
		}
	}
	// The key selection is the pure recovery.DropUnavailableKeys rule; the map mutation stays here under n.mu.
	for _, k := range assistantrecovery.DropUnavailableKeys(n.unavailable, launcher, configured, marker) {
		delete(n.unavailable, k)
	}
	if marker == nil {
		return false
	}
	n.putModelRecoveryLocked(id, nil)
	return true
}

// unavailableKey is the launcher/model map key; the pure key rule lives in assistantrecovery.UnavailableKey.
var unavailableKey = assistantrecovery.UnavailableKey

// configuredModelAvailable asks the launcher's gateway whether the conversation's configured model can answer now.
// A 2xx (including a content refusal, which still proves the model is served) or a 4xx other than 429 counts as
// reachable: the model exists and is authenticated. A 429/5xx or a connection failure keeps the fallback in place.
// Launchers without a reachable gateway answer false rather than guess, so the probe can never strand a conversation.
func (n *Node) configuredModelAvailable(ctx context.Context, id string) bool {
	// Probe the concrete configured model, never session state's Model: a recovery send overwrites that with the
	// fallback. For a launcher default, ProbeFrom carries that concrete identity without changing the requested From.
	r := n.modelRecovery(id)
	st, ok := n.state.get(id)
	probeFrom := modelRecoveryProbeFrom(r)
	if !modelRecoverySwitched(r) || probeFrom == "" || !ok || st.Launcher == "" {
		return false
	}
	return n.launcherModelAnswers(ctx, st.Launcher, probeFrom)
}

// launcherModelAnswers is one availability probe of model through launcher's gateway (assistantModelProbe, replaceable
// in tests): a one-token request whose answer says whether the model is served and has quota right now.
func (n *Node) launcherModelAnswers(ctx context.Context, launcher, model string) bool {
	return assistantModelProbe(ctx, n, launcher, model)
}

// assistantModelProbe is the real probe; tests replace it with a scripted upstream. Only a 2xx answer counts as
// available: a 429 (quota or throttle), a 5xx, a 404 (model not served), an auth failure or a connection error all keep
// the conversation on its fallback. A 200 that the upstream ends with a refusal still proves the model is served and
// has quota, so the conversation returns to it.
var assistantModelProbe = func(ctx context.Context, n *Node, launcher, model string) bool {
	base, key, headers := n.launcherGateway(ctx, launcher)
	if base == "" || key == "" || model == "" {
		return false
	}
	return probeGateway(ctx, base, key, n.resolvedLauncherModel(ctx, launcher, model), headers)
}

// probeGateway is the node shell for the probe's HTTP core: it parses the custom headers and injects the
// timeout-bounded client. The request build and status rule live in assistantrecovery.ProbeGateway.
func probeGateway(ctx context.Context, base, key, model, headers string) bool {
	return assistantrecovery.ProbeGateway(ctx, base, key, model, headers, piHeaders(headers), modelProbeHTTPClient)
}

// probeStatusOK is the probe's rule: only a 2xx proves the configured model is served and has quota right now.
var probeStatusOK = assistantrecovery.StatusOK

// modelProbeHTTPClient sends availability probes; a gateway that hangs must not hold the probe loop.
var modelProbeHTTPClient = &http.Client{Timeout: 15 * time.Second,
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}

// launcherGateway is the gateway address, key, and custom headers the launcher's agent sends with, layered as Claude Code layers them:
// the launcher's --settings env wins, then the user settings of its config directory, then the process environment.
// The key never leaves this machine and is never logged.
func (n *Node) launcherGateway(ctx context.Context, launcher string) (base, key, headers string) {
	p, err := n.launcherProbe(ctx, launcher)
	if err != nil {
		return "", "", ""
	}
	flag := map[string]string{}
	if arg := settingsArg(p.Args); arg != "" {
		if s, err := readLauncherSettings(arg, n.home, n.home); err == nil {
			flag = settingsEnv(s)
		}
	}
	dir := p.Env["CLAUDE_CONFIG_DIR"]
	if dir == "" {
		dir = filepath.Join(n.home, ".claude")
	}
	user := map[string]string{}
	if s, err := readLauncherSettings(filepath.Join(dir, "settings.json"), n.home, n.home); err == nil {
		user = settingsEnv(s)
	}
	get := func(k string) string {
		if v, ok := flag[k]; v != "" || (k == "ANTHROPIC_CUSTOM_HEADERS" && ok) {
			return v
		}
		if v, ok := user[k]; v != "" || (k == "ANTHROPIC_CUSTOM_HEADERS" && ok) {
			return v
		}
		return p.Env[k]
	}
	return firstNonEmpty(get("ANTHROPIC_BASE_URL"), get("OPENAI_BASE_URL")),
		firstNonEmpty(get("ANTHROPIC_AUTH_TOKEN"), get("ANTHROPIC_API_KEY"), get("OPENAI_API_KEY")),
		get("ANTHROPIC_CUSTOM_HEADERS")
}

// settingsEnv is a Claude Code settings document's string env values.
// settingsEnv is the recovery package's settings-document env reader, kept under the root name for the launcher env
// callers and tests.
var settingsEnv = assistantrecovery.SettingsEnv

// resolvedLauncherModel is the concrete model an alias (opus, default…) stands for on launcher, so the probe asks the
// gateway for the model the conversation actually runs; the model itself when the list does not say.
func (n *Node) resolvedLauncherModel(ctx context.Context, launcher, model string) string {
	list, err := assistantRecoveryModels(ctx, n, launcher)
	if err != nil {
		return model
	}
	if r := resolvedAssistantDefault(list, model); r != "" {
		return r
	}
	for _, m := range list.Models {
		if m.ID == model && m.Resolved != "" {
			return m.Resolved
		}
	}
	return model
}

// rootURL validates and trims a gateway base URL; the pure rule is assistantrecovery.RootURL.
var rootURL = assistantrecovery.RootURL

// decorateModelRecovery projects the node-owned marker onto Session.model_fallback, the shape every shipped client
// already renders as "switched to X" with "back to the configured model" (#2528, #5202). The runtime's own
// ModelFallback always wins: it is first-hand evidence. An exhausted chain is projected too (RecoveryExhausted, no
// FallbackModel), so the failure card can name the cause and reset time; the clients' fallback card stays hidden for
// it because their gate needs a fallback model (#7824).
func (n *Node) decorateModelRecovery(s *proto.Session) {
	if s == nil || s.ModelFallback != nil {
		return // no marker to show, or the runtime's own refusal fallback is the stronger record
	}
	r := n.modelRecovery(s.SessionID)
	f := assistantrecovery.DecorateMarker(r)
	if f == nil {
		return // nothing true to show yet
	}
	s.ModelFallback = f
}

// ModelRecoveryExplanation is the public, non-internal reason text for a recovery reason enum. The text lives in
// assistantrecovery.Explanation; this exported root identifier keeps existing callers.
var ModelRecoveryExplanation = assistantrecovery.Explanation
