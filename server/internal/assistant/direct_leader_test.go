//go:build !assistant_shard || assistant_todo

package assistant

import (
	"context"
	"strings"
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/schedule"
	"github.com/nwverse/persona/server/internal/assistant/supervisionrole"
	"github.com/nwverse/persona/server/internal/prompts"
)

// The direct prompt profile for direction leaders (docs/assistant/assistant.md "Prompt profiles"). A leader's system prompt is its complete role policy followed by its direction's notes in every case,
// never a pointer or a file. Under the direct profile its per-turn context is the direct one and keeps its role line, the
// direction's name and project status and the owner's rulebooks and decisions; with prompt_direct stored false it is
// the standard leader context (TestStandardPromptProfileParity pins those bytes, and guided's).
func TestDirectLeaderProfile(t *testing.T) {
	for _, direct := range []bool{true, false} {
		s, _ := notesEnv(t)
		ctx := context.Background()
		setSettings(t, s, func(v *Settings) {
			v.Main, v.MachineID, v.OrchestrationPolicy = "conv1", "server", orchestrationAutonomous
			if !direct {
				standardUnderAutonomous(v)
			}
		})
		if _, _, err := s.setDirectionNotes(ctx, "conv_lead", "Readings: the store build number.\n- Never deploy on Fridays.", nil); err != nil {
			t.Fatal(err)
		}
		parts := s.settings(ctx).supervisionParts(supervisionrole.RoleLeader())
		full := prompts.RenderSupervisionReference(parts)
		notes := prompts.RenderDirectionNotes(s.directionPrompt(ctx, "conv_lead"))
		if got := dispatchedPolicy(t, s, "conv_lead"); parts.Direct || got != full+"\n\n"+notes || !strings.Contains(got, "Never deploy on Fridays.") ||
			strings.Contains(got, prompts.SupervisionReferenceFile) || mustSupervisionInstructions(t, s, ctx, "server", "conv_other") != full {
			t.Fatalf("direct=%v: a leader's policy is not its complete role policy and notes:\n%s", direct, got)
		}
		for _, id := range []string{"conv_lead", "conv_other"} {
			text := s.Context(ctx, ContextParams{MachineID: "server", SessionID: id}).Text
			if !strings.HasPrefix(text, "**这是 leader 对话**（主管，方向「") || strings.Contains(text, "需要时用工具查") != direct ||
				direct && strings.Contains(text, "Autonomous tier active") {
				t.Fatalf("direct=%v %s: not the leader's context:\n%s", direct, id, text)
			}
			if id == "conv_lead" && (!strings.Contains(text, "「Weather」") || !strings.Contains(text, "天气 App 的 iOS 和安卓版")) {
				t.Fatalf("direct=%v: leader context lost the direction or its project status:\n%s", direct, text)
			}
			want := map[bool]string{true: "direct leader", false: "standard leader"}[direct]
			if logged, _ := s.live.profiles.Load(id); logged != want {
				t.Fatalf("direct=%v %s: the logged prompt profile is %v", direct, id, logged)
			}
			if direct {
				for _, kept := range []string{s.leaderRulebooksSection(ctx, "server", id), s.leaderDecisionsSection(ctx, "server", id)} {
					if !strings.Contains(text, kept) {
						t.Fatalf("direct %s context lost the owner's rules or decisions %q", id, kept)
					}
				}
			}
		}
	}
}

// directSnapshotTail is the last line of snapshot_direct.md (zh-Hans), which only the direct snapshot carries.
const directSnapshotTail = "其余（任务、验收、跟进、知识库、Agent、电脑）需要时用工具查。" // i18n-ignore

// Which leaders the direct profile covers, and that the manager's context and the node's launch mark (direct_leader)
// agree. A leader with no main conversation gets the direct snapshot inside the direct context, never the standard
// one (it lists every task, as snapshotScope gives it). A scheduled task's own conversation and an Inbox conversation
// pinned as leaders keep the standard context and the standard launch (docs/assistant/assistant.md "Prompt profiles").
func TestDirectLeaderProfileCoversOnlyOrdinaryLeaders(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(t *testing.T, s *Service, v *Settings)
		direct bool
	}{
		{"leader", nil, true},
		{"leader without main", func(_ *testing.T, _ *Service, v *Settings) { v.Main = "" }, true},
		{"scheduled leader", func(t *testing.T, s *Service, _ *Settings) {
			sc, err := s.schedule().LockedSchedule(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			sc.Tasks = append(sc.Tasks, schedule.Task{ID: "digest", RunMachineID: "server", RunSessionID: "conv_lead"})
			sc.Mu.Unlock()
		}, false},
		{"inbox leader", func(_ *testing.T, s *Service, _ *Settings) {
			s.originSet(context.Background(), "server", "conv_lead", OriginInbox, "item-1", "")
		}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s, _ := notesEnv(t)
			ctx := context.Background()
			setSettings(t, s, func(v *Settings) {
				v.Main, v.MachineID, v.OrchestrationPolicy = "conv1", "server", orchestrationAutonomous
				if tc.setup != nil {
					tc.setup(t, s, v)
				}
			})
			if !s.isLeader(ctx, "conv_lead") {
				t.Fatal("conv_lead is not a leader")
			}
			if s.leaderDirectOn(ctx, "conv_lead") != tc.direct {
				t.Fatalf("leaderDirectOn = %v, want %v", !tc.direct, tc.direct)
			}
			text := s.Context(ctx, ContextParams{MachineID: "server", SessionID: "conv_lead"}).Text
			if !strings.HasPrefix(text, "**这是 leader 对话**") || strings.Contains(text, "需要时用工具查") != tc.direct ||
				strings.Contains(text, directSnapshotTail) != tc.direct {
				t.Fatalf("direct=%v: context and snapshot disagree with the profile:\n%s", tc.direct, text)
			}
			want := map[bool]string{true: "direct leader", false: "standard leader"}[tc.direct]
			if logged, _ := s.live.profiles.Load("conv_lead"); logged != want {
				t.Fatalf("the logged prompt profile is %v, want %s", logged, want)
			}
			p := map[string]any{"direct_leader": true} // a caller's value never survives
			if err := s.putSupervisionInstructions(ctx, "server", "conv_lead", p); err != nil {
				t.Fatal(err)
			}
			if got, _ := p["direct_leader"].(bool); got != tc.direct || p["supervision_role"] != "leader" {
				t.Fatalf("node mark direct_leader=%v role=%v, want %v", p["direct_leader"], p["supervision_role"], tc.direct)
			}
		})
	}
	// The main conversation never carries the mark: it takes the direct launch as the main conversation (is_main).
	s, _ := notesEnv(t)
	setSettings(t, s, func(v *Settings) {
		v.Main, v.MachineID, v.OrchestrationPolicy = "conv1", "server", orchestrationAutonomous
	})
	p := map[string]any{"direct_leader": true}
	if err := s.putSupervisionInstructions(context.Background(), "server", "conv1", p); err != nil || p["direct_leader"] != nil {
		t.Fatalf("the main conversation carried direct_leader: %v %v", p["direct_leader"], err)
	}
}
