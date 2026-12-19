package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/agentprompt"
	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistant/launch/launchadapt"
	"github.com/nwverse/persona/server/internal/assistant/models"
	"github.com/nwverse/persona/server/internal/assistant/startdefaults"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/rpc"
)

// startDefaultsPreviewRoutes serves POST /api/v1/assistant/start-defaults/preview: what a policy would do for a
// task, read-only. Matching, goal, candidate selection and the effective agent are the same a real start resolves
// (matchStartDefaults, startGoalSource, chooseStartPreset, the caller's or candidate's launcher), so a preview never
// advertises a value the start would not set. Nothing is written: no settings change, no task or plan, no Agent
// start, no admission claim, no note. A draft policy in the body is only decoded and validated, never stored, so it
// needs no expires_at; an empty draft previews the no-policy start (it does not clear the stored policy). Registered
// from startDefaultsRoutes (start_defaults_routes.go), same assistant.start_defaults scope and read-allowed role.
func (s *Service) startDefaultsPreviewRoutes() {
	s.handle("POST /api/v1/assistant/start-defaults/preview", func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Task struct {
				Machine    string `json:"machine"`
				Role       string `json:"role,omitempty"`
				Readonly   bool   `json:"readonly,omitempty"`
				Supervisor string `json:"supervisor,omitempty"`
				DoneWhen   int    `json:"done_when,omitempty"`
				Origin     string `json:"origin,omitempty"`
				Guest      bool   `json:"guest,omitempty"`
				Workload   string `json:"workload,omitempty"`
				Permission string `json:"permission,omitempty"`
				WorkMode   string `json:"work_mode,omitempty"`
				Direction  string `json:"direction,omitempty"`
				Project    string `json:"project,omitempty"`
			} `json:"task"`
			Caller struct {
				Launcher  string  `json:"launcher,omitempty"`
				Model     string  `json:"model,omitempty"`
				Tier      string  `json:"tier,omitempty"`
				Effort    string  `json:"effort,omitempty"`
				Ultracode *bool   `json:"ultracode,omitempty"`
				AgyMode   *string `json:"agy_mode,omitempty"`
			} `json:"caller"`
			StartDefaults *StartDefaultsPolicy `json:"start_defaults,omitempty"`
		}
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, startDefaultsBodyLimit))
		dec.DisallowUnknownFields()
		if err := dec.Decode(&in); err != nil {
			apierr.Write(w, http.StatusBadRequest, err)
			return
		}
		ctx := r.Context()
		if strings.TrimSpace(in.Task.Machine) == "" {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_required", i18n.Args{"field": i18n.Verbatim("task.machine")}))
			return
		}
		m, ok := s.machineByName(ctx, in.Task.Machine)
		if !ok {
			apierr.Write(w, http.StatusNotFound, models.ErrUnknownMachine)
			return
		}
		if in.Task.Role != "" && !slices.Contains(startDefaultsRoles, in.Task.Role) {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
				"field": i18n.Verbatim("task.role"), "values": i18n.Verbatim(strings.Join(startDefaultsRoles, ", ")),
			}))
			return
		}
		if in.Task.Supervisor != "" && !slices.Contains(dispatchClasses, in.Task.Supervisor) {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
				"field": i18n.Verbatim("task.supervisor"), "values": i18n.Verbatim(strings.Join(dispatchClasses, ", ")),
			}))
			return
		}
		if in.Task.DoneWhen < 0 {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_nonnegative", i18n.Args{"field": i18n.Verbatim("task.done_when")}))
			return
		}
		origin := strings.TrimSpace(in.Task.Origin)
		if origin == "origin:"+OriginInbox {
			origin = OriginInbox
		}
		allowedOrigins := []string{OriginUser, OriginChannel, OriginInbox, OriginTask, OriginSpawned, OriginLarkAgent, OriginExtension, OriginWeeklyReview, OriginAside, OriginSettingsAssist}
		if origin != "" && !slices.Contains(allowedOrigins, origin) {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
				"field": i18n.Verbatim("task.origin"), "values": i18n.Verbatim(strings.Join(allowedOrigins, ", ")),
			}))
			return
		}
		workload := strings.ToLower(strings.TrimSpace(in.Task.Workload))
		allowedWorkloads := []string{"light", "standard", "heavy"}
		if workload != "" && !slices.Contains(allowedWorkloads, workload) {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
				"field": i18n.Verbatim("task.workload"), "values": i18n.Verbatim(strings.Join(allowedWorkloads, ", ")),
			}))
			return
		}
		permission := strings.TrimSpace(in.Task.Permission)
		if permission != "" && !slices.Contains(proto.PermissionModes, permission) {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
				"field": i18n.Verbatim("task.permission"), "values": i18n.Verbatim(strings.Join(proto.PermissionModes, ", ")),
			}))
			return
		}
		workMode := strings.TrimSpace(in.Task.WorkMode)
		allowedWorkModes := []string{"execute", "research", "coordinate"}
		if workMode != "" && !slices.Contains(allowedWorkModes, workMode) {
			apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
				"field": i18n.Verbatim("task.work_mode"), "values": i18n.Verbatim(strings.Join(allowedWorkModes, ", ")),
			}))
			return
		}
		if in.Task.Direction != "" && !startdefaults.ValidMatcherID(in.Task.Direction) {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("task.direction must be 1 to %d valid identifier characters", startDefaultsMaxMatcherIDBytes))
			return
		}
		if in.Task.Project != "" && !startdefaults.ValidMatcherID(in.Task.Project) {
			apierr.Write(w, http.StatusBadRequest, fmt.Errorf("task.project must be 1 to %d valid identifier characters", startDefaultsMaxMatcherIDBytes))
			return
		}
		var callerAgyMode *string
		if in.Caller.AgyMode != nil {
			v := strings.TrimSpace(*in.Caller.AgyMode)
			if !agentprompt.ValidAgyMode(v) {
				apierr.Write(w, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
					"field": i18n.Verbatim("caller.agy_mode"), "values": i18n.Verbatim(strings.Join(agentprompt.AgyModes, ", ")),
				}))
				return
			}
			callerAgyMode = &v
		}
		policy := in.StartDefaults
		if policy != nil {
			// A draft is never stored: validate it as the owner's write would, but with no expiry requirement. An empty
			// rules list is the clear operation the PUT accepts, and previewing it must work too: it means the
			// no-policy start, not a validation error, and it leaves the stored policy untouched.
			if len(policy.Rules) > 0 {
				if err := policy.validate(true, time.Now().UTC()); err != nil {
					apierr.Write(w, http.StatusBadRequest, err)
					return
				}
			}
		} else {
			policy = s.activeStartDefaults(ctx)
		}
		facts := StartFacts{
			// roleOf: an ordinary task is a worker; only a task leader is a leader. An omitted role is a worker, exactly
			// as a real start reads it, so an empty role cannot silently dodge a worker-scoped rule.
			Machine: m.ID, Role: in.Task.Role, Readonly: in.Task.Readonly,
			Supervisor: in.Task.Supervisor, DoneWhen: in.Task.DoneWhen,
			Origin: origin, Guest: in.Task.Guest, Workload: workload, Permission: permission, WorkMode: workMode,
			Direction: in.Task.Direction, Project: in.Task.Project,
		}
		if facts.Role == "" {
			facts.Role = "worker"
		}
		out, status, err := s.previewStartDefaults(ctx, policy, facts, in.Caller.Launcher, in.Caller.Model, in.Caller.Tier, in.Caller.Effort, in.Caller.Ultracode, callerAgyMode)
		if err != nil {
			var re *rpc.Error
			if errors.As(err, &re) {
				apierr.CallStatus(w, status, err) // keep coded refusals and their structured data
			} else {
				apierr.Write(w, status, err)
			}
			return
		}
		apierr.WriteJSON(w, out)
	})
}

// startDefaultsPreviewErrorStatus separates deterministic resolve/fit refusals from operational read failures.
// Candidate-source failures keep their separate candidates_error fallback and never come through here.
func startDefaultsPreviewErrorStatus(err error) int {
	var re *rpc.Error
	if errors.As(err, &re) {
		return http.StatusBadRequest
	}
	var lr *assistantwire.LaunchRefusalError
	if errors.As(err, &lr) {
		return http.StatusBadRequest
	}
	var msg *i18n.Message
	if errors.As(err, &msg) {
		if strings.HasPrefix(msg.Key, "external-adapter.") || strings.HasPrefix(msg.Key, "assistant-execution.launch_") {
			return http.StatusBadRequest
		}
		switch msg.Key {
		case "assistant-model_profiles.err_active_profile_missing",
			"assistant-model_profiles.err_no_active_profile",
			"assistant-model_profiles.err_tier_not_found",
			"assistant-models.err_model_invalid",
			"assistant-models.err_not_launcher",
			"assistant-models.err_api_as_launcher",
			"assistant-tasks.launcher_not_on_machine",
			"assistant-tasks.launcher_kind_missing":
			return http.StatusBadRequest
		}
	}
	return http.StatusInternalServerError
}

// previewStartDefaults answers the preview body. A nil or empty policy, or no fitting rule, reports matched=false,
// which is exactly the no-policy start (the Codex default goal still applies). The illustrative start goes through the
// same read-only resolve -> machine fit -> speed validation as a plan edit, so goal, effort and ultracode follow the
// fitted agent. It performs only reads; the nonzero status accompanies an error and is otherwise zero.
func (s *Service) previewStartDefaults(ctx context.Context, policy *StartDefaultsPolicy, facts StartFacts, launcher, model, tier, effort string, ultracode *bool, agyMode *string) (map[string]any, int, error) {
	out := map[string]any{"matched": false}
	var d StartDefaults
	matched := false
	if policy != nil {
		if policy.By != "" {
			out["by"] = policy.By
		}
		d, matched = matchStartDefaults(policy, facts)
	}
	out["matched"] = matched

	// Resolve candidates first: the sampled pick's launcher decides the agent a start would actually run, so the
	// extras below are computed for that agent, not for an assumed one.
	callerNamedLaunch := strings.TrimSpace(launcher) != "" || strings.TrimSpace(model) != "" || strings.TrimSpace(tier) != ""
	var source map[string]startCandidate
	var usable []PresetChoice
	var skipped []skippedPreset
	sampled := ""
	if matched && !callerNamedLaunch && len(d.Presets) > 0 {
		src, err := s.candidateSource().candidates(ctx, facts.Machine, requestedStartCandidateNames(d.Presets))
		if err != nil {
			out["candidates_error"] = err.Error()
		} else {
			source = src
			usable, skipped = usablePresets(d.Presets, source)
			if len(usable) > 0 {
				sampled = weightedPreset(presetIntN, usable).Name
			}
		}
	}

	// Mirror applyStartPreset before the real resolve: a matched rule clears blank caller launch fields even when it
	// offers only extras. With no matching rule the raw caller fields stay, exactly as startTaskAgent leaves them.
	rawEffort := effort
	previewTask := PlanTask{Machine: facts.Machine, Launcher: launcher, Model: model, Tier: tier, Readonly: facts.Readonly, Permission: facts.Permission}
	if matched && !callerNamedLaunch {
		previewTask.Launcher, previewTask.Model, previewTask.Tier = "", "", ""
		rawEffort = strings.TrimSpace(effort)
		if sampled != "" {
			previewTask.Tier = sampled
		}
	}
	if _, ok := s.machineByName(ctx, facts.Machine); !ok {
		return nil, http.StatusNotFound, models.ErrUnknownMachine
	}
	resolved, _, fit, params, err := s.resolvePlanTask(ctx, &previewTask, launchadapt.DraftFromTaskPlan, nil)
	if err != nil {
		return nil, startDefaultsPreviewErrorStatus(err), err
	}
	if facts.Permission == "" && !facts.Readonly {
		if resolved.EffectiveLegacyMode() == "plan" && fit.SupportsPermissionMode("plan") {
			facts.Permission = "plan"
		}
	}
	agent := fit.Agent
	if vocab := previewEffortVocab(agent); rawEffort != "" && !slices.Contains(vocab, rawEffort) {
		return nil, http.StatusBadRequest, i18n.ErrEnglish("assistant-start_defaults_preview.field_one_of", i18n.Args{
			"field": i18n.Verbatim("caller.effort"), "values": i18n.Verbatim(strings.Join(vocab, ", ")),
		})
	}

	// The goal follows startGoalSource for that agent, with or without a fitting rule. A built-in Codex default is
	// omitted where the real start already knows the launcher cannot accept one; a rule's explicit goal still applies.
	goal, byDefault := startdefaults.GoalSource(d.Goal, matched, agent, false, facts.DoneWhen)
	if byDefault {
		if m, ok := s.machineByName(ctx, facts.Machine); ok && defaultGoalRefusedOn(m, params, fit) {
			goal = false
		}
	}
	if goal {
		if byDefault {
			out["goal_by_default"] = true
		} else {
			out["goal"] = d.Goal
		}
	}
	if !matched {
		return out, http.StatusOK, nil
	}
	ruleIndex := -1
	for i, r := range policy.Rules {
		if startDefaultsMatch(r.When, facts) {
			ruleIndex = i
			break
		}
	}
	out["rule_index"] = ruleIndex
	out["applies_when"] = policy.Rules[ruleIndex].When
	if d.PlanFirst {
		out["plan_first"] = true
	}

	// Caller values win, but only where the policy actually offers something it could apply on this agent: a caller
	// launcher, model or tier leaves no room for a preset only when the rule names candidates; the caller's effort (or
	// its tier's effort) wins only over an effort the rule could set on Claude Code; an explicit ultracode wins only
	// over a rule that would turn it on (applyStartExtras never acts on a policy's false).
	callerWins := []string{}
	tierEffort := false
	if strings.TrimSpace(tier) != "" {
		if pick, err := s.models().PickTierCandidate(ctx, tier, models.TierFacts{Machine: facts.Machine}); err == nil && pick.Tier.Effort != "" {
			tierEffort = true
		}
	}
	if d.Effort != "" && agent == "claude" && (strings.TrimSpace(effort) != "" || tierEffort) {
		callerWins = append(callerWins, "effort")
	}
	if d.Ultracode != nil && *d.Ultracode && agent == "claude" && ultracode != nil {
		callerWins = append(callerWins, "ultracode")
	}
	effAgyMode, agyIgnored := resolveStartDefaultsAgyMode(d.AgyMode, facts, agent)
	if effAgyMode != "" && agyMode != nil {
		callerWins = append(callerWins, "agy_mode")
	}
	if callerNamedLaunch && len(d.Presets) > 0 {
		out["preset_blocked_by_caller"] = true
	}

	if !callerNamedLaunch && len(d.Presets) > 0 && source != nil {
		// The winning group's candidates, each with the agent its own launcher runs, so a mixed-agent group is legible
		// per candidate rather than forced under one assumed agent.
		rows := make([]map[string]any, 0, len(usable))
		for _, c := range topPriorityGroup(usable) {
			rowAgent := source[c.Name].Agent
			if c.Name == sampled {
				rowAgent = agent // the full fit, including fallback, is authoritative for the illustrative start
			}
			rows = append(rows, map[string]any{
				"name": c.Name, "priority": c.Priority, "weight": c.Weight,
				"launcher": source[c.Name].Launcher, "agent": rowAgent,
			})
		}
		out["usable"] = rows
		if len(skipped) > 0 {
			passed := make([]map[string]any, 0, len(skipped))
			for _, sk := range skipped {
				passed = append(passed, map[string]any{"name": sk.Name, "reason": sk.Reason})
			}
			out["passed_over"] = passed
		}
		if sampled != "" {
			// One illustrative pick, whose launcher is the agent the extras above were computed for; it is not a
			// promise of what a later start rolls.
			out["sample"] = sampled
			out["sample_agent"] = agent
		}
	}
	// Effort and ultracode reach Claude Code only (applyStartExtras); on any other agent the policy's values are not
	// applied, so the preview leaves them out rather than advertising a start that would not carry them.
	if agent == "claude" {
		if d.Effort != "" {
			out["effort"] = d.Effort
		}
		// Only a rule that turns ultracode on is applied (applyStartExtras never acts on a policy's false), so a false
		// is left out rather than shown as a value the start would send over the caller's own choice.
		if d.Ultracode != nil && *d.Ultracode {
			out["ultracode"] = true
		}
	}
	// agy_mode reaches Antigravity starts only and obeys the same safety guardrails as startTaskAgent.
	if effAgyMode != "" {
		out["agy_mode"] = effAgyMode
	} else if agyIgnored != "" {
		out["agy_mode_ignored_reason"] = agyIgnored
	}
	if len(callerWins) > 0 {
		out["caller_wins"] = callerWins
	}
	return out, http.StatusOK, nil
}

// previewEffortVocab is the effort levels the preview accepts from a caller on agent. A known agent keeps its own
// vocabulary (providerEffortVocab). An agent the hub cannot tell (no live launcher list and no last-seen metadata for
// that launcher) is not assumed to be Claude Code: a real start sends the caller's effort to such a launcher as given
// and the node makes the final capability check, so the preview accepts any level some task agent takes.
func previewEffortVocab(agent string) []string {
	if agent != "" {
		return models.ProviderEffortVocab("", agent)
	}
	return slices.DeleteFunc(slices.Clone(proto.EffortWords), func(e string) bool {
		return !slices.Contains(proto.EffortLevels, e) && !slices.Contains(proto.CodexEffortLevels, e)
	})
}
