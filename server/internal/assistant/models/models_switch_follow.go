package models

import (
	"cmp"
	"context"
	"maps"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
	"github.com/nwverse/persona/server/internal/textfmt"
	"github.com/nwverse/persona/server/internal/wireids"
)

// SwitchAllConversationHost is what the assistant tells Switch all models about one of its conversations: its title,
// what it is to the assistant, and the purpose whose default it follows without a model of its own
// (Service.conversationModelPurpose). A host without it shows the short session id, role other and the Persona chat
// default.
type SwitchAllConversationHost interface {
	SwitchAllConversation(ctx context.Context, machine, sid string) (title string, role assistantwire.ModelConversationRole, purpose string)
}

// FollowAcrossAgentsHost says whether a conversation whose defaults run another kind of agent can follow them too,
// handed off on its next message: assistant.follow_defaults_across_agents is on and conversation segments are enabled
// (a handoff is a segment switch, so without segments none would start). A host without it keeps it off.
type FollowAcrossAgentsHost interface {
	FollowAcrossAgents(ctx context.Context) bool
}

func (c *Component) followAcrossAgents(ctx context.Context) bool {
	h, ok := c.host.(FollowAcrossAgentsHost)
	return ok && h.FollowAcrossAgents(ctx)
}

func (c *Component) switchAllConversation(ctx context.Context, machine, sid string) (string, assistantwire.ModelConversationRole, string) {
	if h, ok := c.host.(SwitchAllConversationHost); ok {
		title, role, purpose := h.SwitchAllConversation(ctx, machine, sid)
		if !role.Valid() {
			role = assistantwire.ModelConversationRoleOther
		}
		return cmp.Or(strings.TrimSpace(title), textfmt.Short(sid)), role, cmp.Or(purpose, "assistant")
	}
	return textfmt.Short(sid), assistantwire.ModelConversationRoleOther, "assistant"
}

// conversationPicks is every assistant conversation that runs on a model of its own, with what following the
// defaults e evaluates would mean for it.
func (c *Component) conversationPicks(e modelEvaluator, providers []ModelProvider) []assistantwire.ModelConversationPick {
	ctx := e.ctx
	picks, _ := c.ModelPicksSet()
	out := []assistantwire.ModelConversationPick{}
	name := func(id string) string { return overrideProvider(id, providers).Name }
	var leads []string
	for sid := range picks {
		if c.isDirectionLead(ctx, sid) {
			leads = append(leads, sid)
		}
	}
	pinned := c.PinnedPicks(ctx, "", leads, picks)
	for _, sid := range slices.Sorted(maps.Keys(picks)) {
		pick := picks[sid]
		title, role, purpose := c.switchAllConversation(ctx, pick.MachineID, sid)
		row := assistantwire.ModelConversationPick{
			SessionID: wireids.SessionID(sid), MachineID: wireids.MachineID(pick.MachineID), Title: title, Role: role, Source: pick.Source, PickedAt: pick.At, Pinned: pinned[sid],
			Current: assistantwire.ModelSwitchBinding{
				Provider: LauncherProvider(pick.Launcher), ProviderName: name(LauncherProvider(pick.Launcher)), Model: pick.Model, Effort: pick.Effort,
			},
		}
		execMachine := c.host.LogicalExecutionMachine(ctx, pick.MachineID, sid)
		if binding, err := e.resolve(purpose, nil); err == nil {
			launcher, isLauncher := strings.CutPrefix(binding.Provider, "launcher.")
			targetKind := AssistantKind(c.LauncherAgent(ctx, execMachine, launcher))
			currentKind := AssistantKind(c.LauncherAgent(ctx, execMachine, pick.Launcher))
			if currentKind == "" && pick.Source == assistantwire.ModelPickSourceSwitch {
				if lc, err := c.host.LogicalPickConversation(ctx, pick.MachineID, sid); err == nil && lc != nil {
					if a, ok := lc.Active(); ok {
						currentKind = AssistantKind(proto.AssistantEngineKind(a.Engine))
					}
				}
			}
			switch {
			case !isLauncher || launcher == "":
				row.OtherEngine = true
			case targetKind != currentKind:
				row.OtherEngine = true
			case launcher != pick.Launcher:
				row.LauncherChange = true
			}
		}
		out = append(out, row)
	}
	return out
}

// planFollow lists the conversations follow_defaults makes follow the new defaults; one whose defaults run another
// kind of agent keeps its own and is listed as skipped, a pinned direction lead is left alone (planPins), and a
// pinned conversation is listed as skipped (pinned_conversation).
func (s *switchAllPlan) planFollow(pinned map[string]bool) []assistantwire.ModelConversationPick {
	var follow []assistantwire.ModelConversationPick
	c := s.plan.next.c
	marked, _ := c.PinnedConversations(s.plan.live.ctx) // an unreadable book pins nothing, as before pins
	for _, pick := range c.conversationPicks(s.plan.next, s.plan.inputs.providers) {
		if pinned[string(pick.SessionID)] {
			continue // listed by planPins
		}
		if machine, ok := marked[string(pick.SessionID)]; ok && machine == string(pick.MachineID) {
			// Its own model is pinned (model_pick_pins.go): it keeps it, and the preview says so.
			s.skip(assistantwire.ModelSwitchTargetKindConversation, string(pick.SessionID), pick.Title, assistantwire.ModelSwitchSkipCodePinnedConversation, "")
			continue
		}
		curLauncher := strings.TrimPrefix(pick.Current.Provider, "launcher.")
		if pick.OtherEngine && (!s.plan.next.c.followAcrossAgents(s.plan.live.ctx) || proto.IsExternalLauncher(curLauncher)) {
			s.skip(assistantwire.ModelSwitchTargetKindConversation, string(pick.SessionID), pick.Title, assistantwire.ModelSwitchSkipCodeKeepsItsAgent, "")
			continue
		}
		s.out.Conversations = append(s.out.Conversations, pick)
		follow = append(follow, pick)
	}
	return follow
}

type followDefaultsResetKey struct{}

// FollowDefaultsReset reports whether ctx is clearing a conversation's pick on behalf of Switch all models'
// follow_defaults option.
func FollowDefaultsReset(ctx context.Context) bool {
	v, _ := ctx.Value(followDefaultsResetKey{}).(bool)
	return v
}

// followDefaults drops each listed conversation's own model, so its next turn runs on the defaults. A conversation the
// drop is refused for (another agent after all, or its pick book unreadable) moves to skipped.
func (c *Component) followDefaults(ctx context.Context, out *assistantwire.ModelSwitchAllResult, follow []assistantwire.ModelConversationPick) {
	lang := c.RequestCtxLang(ctx)
	resetCtx := context.WithValue(ctx, followDefaultsResetKey{}, true)
	kept := out.Conversations[:0]
	for _, pick := range follow {
		if err := c.SetModelPick(resetCtx, string(pick.SessionID), nil); err != nil {
			c.host.Logf("switch all: follow the defaults in %s: %v", textfmt.Short(string(pick.SessionID)), err)
			out.Skipped = append(out.Skipped, assistantwire.ModelSwitchSkipped{
				Kind: assistantwire.ModelSwitchTargetKindConversation, ID: assistantwire.ModelSwitchTargetID(pick.SessionID), Name: pick.Title,
				Code: assistantwire.ModelSwitchSkipCodeKeepsItsAgent, Reason: i18n.Localize(err, lang),
			})
			continue
		}
		kept = append(kept, pick)
	}
	out.Conversations = kept
	marks := make(map[string]string, len(kept))
	for _, pick := range kept {
		marks[string(pick.SessionID)] = string(pick.MachineID)
	}
	if err := c.markFollowDefaults(ctx, marks, time.Now()); err != nil {
		c.host.Logf("switch all: mark the conversations following the defaults: %v", err)
	}
}

func (c *Component) serveConversationPicks(w http.ResponseWriter, r *http.Request) {
	ctx := c.withInheritanceSnapshot(c.host.WithRequestDeviceMemo(r.Context()))
	inputs, err := c.inheritanceInputs(ctx)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	e := c.modelEvaluator(ctx)
	catalog, err := c.projectInheritance(e, inputs, false)
	if err != nil {
		apierr.Write(w, http.StatusInternalServerError, err)
		return
	}
	out := assistantwire.ModelConversationPicks{Conversations: c.conversationPicks(e, inputs.providers), Routines: []assistantwire.ModelRoutinePick{}}
	for _, row := range catalog.Purposes {
		if !IsTaskPurpose(row.ID) || len(modelOverrideFields(row.Override)) == 0 {
			continue
		}
		out.Routines = append(out.Routines, assistantwire.ModelRoutinePick{
			TaskID: assistantwire.ModelRoutineID(strings.TrimPrefix(row.ID, "task.")), Title: row.Name,
			Current: assistantwire.ModelSwitchBinding{
				Provider: row.Effective.Provider, ProviderName: overrideProvider(row.Effective.Provider, inputs.providers).Name,
				Model: row.Effective.Model, Effort: row.Effective.Effort,
			},
		})
	}
	apierr.WriteJSON(w, out)
}
