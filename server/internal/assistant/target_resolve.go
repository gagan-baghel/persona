package assistant

import (
	"context"
	"errors"
	"time"

	"github.com/nwverse/persona/server/internal/assistant/admissionline"
	"github.com/nwverse/persona/server/internal/assistant/devicelist"
	"github.com/nwverse/persona/server/internal/botcard"
	"github.com/nwverse/persona/server/internal/channel"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/proto"
)

// Which conversation a chat message resolves to (moved out of feishu_route.go, #13404).

// botAllowed says, in l, why the chat may not send to t now (nil: it may).
func botAllowed(l i18n.Lang, f FeishuFeatures, t botTarget) error {
	return botcard.BotAllowed(l, f.Main, f.Agents, t.Agent())
}

// resolvedTarget is a target as it is now: the machine and conversation, and what to call it.
type resolvedTarget struct {
	machine     string
	machineName string
	session     proto.Session
	label       string
	secondary   string
	main        bool
	isNew       bool // no conversation yet: the message starts one
}

func (s *Service) newChannelTarget(ctx context.Context, channelID string, m channel.Message) (resolvedTarget, error) {
	target := botTarget{Kind: targetPersona}
	if m.MachineID != "" || len(m.CandidateMachines) > 0 {
		target.MachineID = s.channelStartMachine(ctx, m)
		if target.MachineID == "" {
			s.logf("channels: %s: no requested computer is available; using the default computer", channelID)
		}
	}
	return s.resolveBotTarget(ctx, target)
}

func (s *Service) channelStartMachine(ctx context.Context, m channel.Message) string {
	admCfg := s.admissionSettings(ctx)
	return devicelist.PickChannelStartMachine(s.devices(ctx), m.MachineID, m.CandidateMachines, machineNamed,
		func(id string) bool { return len(admissionline.DedicatedCapabilitiesFor(admCfg, id, s.canonical)) > 0 },
		func(id string) bool { _, managed, _ := s.machineFacts(id); return managed },
		func(keep func(Device) bool) (Device, bool) { return s.recommendMachine(ctx, "", keep) })
}

func (s *Service) resolveBotTarget(ctx context.Context, t botTarget) (resolvedTarget, error) {
	l := s.botLang(ctx)
	switch t.Kind {
	case targetAgent:
		d, sess, err := s.findAgent(ctx, t.MachineID, t.SessionID)
		if err != nil {
			if errors.Is(err, errAgentStateUnknown) {
				return resolvedTarget{}, errors.New(i18n.Localize(err, l))
			}
			return resolvedTarget{}, botcard.WrapUserError("agent_not_found", i18n.T(l, "assistant-feishu.agent_not_found", i18n.Args{"id": short(t.SessionID)}))
		}
		if err := devicelist.CheckAgentTarget(l, sess, stoppedAgent(sess)); err != nil {
			return resolvedTarget{}, err
		}
		label, secondary := feishuSessionNames(sess, s.useHerdrTabName(ctx))
		return resolvedTarget{machine: d.ID, machineName: d.Name, session: sess, label: label + " · " + d.Name, secondary: secondary}, nil
	default:
		cfg := s.settings(ctx)
		sid := t.SessionID
		if t.Kind == targetMain {
			sid = cfg.Main
		}
		explicit := t.MachineID
		if explicit == "" && sid != "" {
			explicit = s.directionMachine(ctx, cfg, sid)
		}
		d, err := devicelist.ResolveTargetMachine(ctx, explicit, cfg.MachineID, s.resolveDeviceForTarget)
		if err != nil {
			if errors.Is(err, botcard.ErrNoAssistantMachine) {
				return resolvedTarget{}, botcard.WrapLocalizedError(botcard.ErrNoAssistantMachine, i18n.T(l, "assistant-feishu.no_assistant_machine"))
			}
			return resolvedTarget{}, err
		}
		r := resolvedTarget{machine: d.ID, machineName: d.Name, main: sid != "" && sid == cfg.Main}
		if sid == "" {
			if t.Kind == targetPersona && t.Space != "" && !s.schedule().TaskSpaceAllowed(ctx, t.Space) {
				return resolvedTarget{}, botcard.WrapUserError("unknown_space", i18n.T(l, "assistant-schedule.unknown_space"))
			}
			if t.Kind == targetPersona && t.Space != "" && t.MachineID == "" && len(cfg.MachineFallbacks) > 0 && !d.Online && !d.Reachable {
				d = s.spaceRoute(cfg).Pick(ctx, t, d, time.Now(), s.spaceConversationDispatch(ctx, t.Space), s.models())
				r.machine, r.machineName = d.ID, d.Name
			}
			r.isNew, r.main, r.label = true, t.Kind == targetMain, i18n.T(l, "assistant-feishu.new_chat")
			if r.main {
				r.label = i18n.T(l, "assistant-feishu.main_chat")
			} else if t.Space != "" {
				r.label = t.Space
			}
			return r, nil
		}
		sess, _ := s.session(ctx, d.ID, sid)
		sess.SessionID, sess.MachineID = sid, d.ID
		r.session = sess
		r.label = conversationName(sess, cfg.Main)
		return r, nil
	}
}

func (s *Service) targetLabel(ctx context.Context, t botTarget) string {
	r, err := s.resolveBotTarget(ctx, t)
	if err != nil {
		return i18n.T(s.botLang(ctx), "assistant-feishu.not_found")
	}
	if t.Kind == targetPersona && r.isNew {
		return i18n.T(s.botLang(ctx), "assistant-feishu.new_chat_next")
	}
	return r.label
}

func (s *Service) spaceRoute(cfg Settings) devicelist.SpaceRoute {
	return devicelist.NewSpaceRoute(cfg.MachineID, machineFallbacksOf(cfg), machineFallbackThreshold(cfg),
		s.nodeOfflineSince, s.machineLink, s.physicalSameMachine, s.trackSpaceNode,
		func(ctx context.Context, space string) bool {
			_, ok := s.spaceTrack(ctx, space)
			return ok && s.trackPolicy(ctx, space).strictness() == 0
		}, s.resolveDeviceForTarget, func(ctx context.Context, machine, required string) string {
			candidates := []string{required}
			if required == "" {
				candidates = s.models().MachineFallbackCandidates(ctx, machine, "", cfg.Launcher, limitFallbacksOf(cfg))
			}
			selected, _ := s.compatibleFallbackLauncher(ctx, machine, candidates, true)
			return selected
		})
}
