package tooltelemetry

import (
	"context"
	"testing"

	"github.com/nwverse/persona/server/internal/apierr"
	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/i18n"
	"github.com/nwverse/persona/server/internal/rpc"
)

func TestInspectSkillResolvesManagerOwnedEnvironment(t *testing.T) {
	const cwd = "/fixture/assistant"
	const configDir = "/fixture/profile"
	var machine string
	var request assistantwire.SkillInspectRequest
	modelCalls := 0
	in := Inventory{
		profile: func(context.Context) assistantwire.Profile {
			return assistantwire.Profile{MachineID: "shared-computer"}
		},
		device: func(context.Context, string) (assistantwire.Device, bool) {
			return assistantwire.Device{Online: true}, true
		},
		cwd:   func(assistantwire.Device) string { return cwd },
		owner: func() string { return "manager" },
		model: func(_ context.Context, target, sid string, params map[string]any, _ i18n.Lang) error {
			if target != "cli-computer" || sid != "" || params["launcher"] != "claude" {
				t.Fatalf("CLI skill discovery received %q, %q, %v", target, sid, params)
			}
			modelCalls++
			params["config_dir"] = configDir
			return nil
		},
		requestLanguage: func(context.Context) i18n.Lang { return i18n.Default },
		call: func(_ context.Context, target, method string, params, out any) error {
			if method != assistantwire.DeviceSkillInspect {
				t.Fatalf("unexpected device method %q", method)
			}
			machine, request = target, params.(assistantwire.SkillInspectRequest)
			*out.(*assistantwire.SkillInspection) = assistantwire.SkillInspection{Status: assistantwire.SkillInspectReady, Content: "Instructions"}
			return nil
		},
	}
	want := assistantwire.SkillInspectRequest{Scope: assistantwire.SkillInspectShared, Name: "review", File: "SKILL.md"}
	if out := in.inspectSkill(t.Context(), "ignored", want); out.Content != "Instructions" {
		t.Fatalf("shared response = %+v", out)
	}
	want.Cwd = cwd
	if request != want || machine != "shared-computer" || modelCalls != 0 {
		t.Fatalf("shared inspection called %q with %+v and resolved %d launchers", machine, request, modelCalls)
	}
	want.Scope, want.File, want.Launcher = assistantwire.SkillInspectCLI, "references/example.md", "claude"
	if out := in.inspectSkill(t.Context(), "cli-computer", want); out.Status != assistantwire.SkillInspectReady {
		t.Fatalf("CLI response = %+v", out)
	}
	want.ConfigDir, want.Owner, want.Machine = configDir, "manager", "cli-computer"
	if request != want || machine != "cli-computer" || modelCalls != 1 {
		t.Fatalf("CLI inspection called %q with %+v and resolved %d launchers", machine, request, modelCalls)
	}
}

func TestInspectSkillHandlesOfflineAndOlderNodes(t *testing.T) {
	for _, tc := range []struct {
		name   string
		online bool
		err    error
		want   assistantwire.SkillInspectStatus
	}{
		{"offline", false, nil, assistantwire.SkillInspectOffline},
		{"lost connection", true, apierr.ErrOffline, assistantwire.SkillInspectOffline},
		{"older node", true, &rpc.Error{Code: "node_outdated"}, assistantwire.SkillInspectUnavailable},
		{"empty reply", true, nil, assistantwire.SkillInspectUnavailable},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := Inventory{
				profile: func(context.Context) assistantwire.Profile { return assistantwire.Profile{MachineID: "computer"} },
				device: func(context.Context, string) (assistantwire.Device, bool) {
					return assistantwire.Device{Online: tc.online}, true
				},
				cwd: func(assistantwire.Device) string { return "/fixture/assistant" },
				call: func(context.Context, string, string, any, any) error {
					if !tc.online {
						t.Fatal("called the offline node")
					}
					return tc.err
				},
			}
			out := s.inspectSkill(t.Context(), "", assistantwire.SkillInspectRequest{Scope: assistantwire.SkillInspectShared})
			if out.Status != tc.want || out.Files == nil || out.Content != "" {
				t.Fatalf("response = %+v, want %s", out, tc.want)
			}
		})
	}
}
