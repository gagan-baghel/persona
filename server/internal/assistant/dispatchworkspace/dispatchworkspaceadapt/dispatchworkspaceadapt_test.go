package dispatchworkspaceadapt_test

import (
	"testing"

	"github.com/nwverse/persona/server/internal/assistant/dispatchworkspace/dispatchworkspaceadapt"
)

func TestResolveRecord(t *testing.T) {
	const space, root = "example-space", "/state/tracks/example-space"
	for _, tc := range []struct {
		name, caller, cwd, workspace string
		mode, space, target, failure string
	}{
		{"automatic", space, "", "", "space", space, "outputs", ""},
		{"explicit space", space, "", "space", "space", space, "outputs", ""},
		{"automatic subdirectory", space, root + "/work", "", "project", "", "", ""},
		{"none in space", space, "", "none", "", "", "", "dispatchworkspace.none_requires_cwd"},
		{"none outside space", "", "", "none", "", "", "", "dispatchworkspace.none_requires_cwd"},
		{"none at root", space, root, "none", "", "", "", "dispatchworkspace.subpath.control"},
		{"none in subdirectory", space, root + "/work", "none", "project", "", "", ""},
		{"none in control directory", space, root + "/.space", "none", "", "", "", "dispatchworkspace.subpath.control"},
		{"none in external project", space, "/repo", "none", "project", "", "", ""},
		{"scratch", space, "", "scratch", "scratch", "", "", ""},
		{"scratch with cwd", space, root, "scratch", "", "", "", "dispatchworkspace.scratch_with_cwd"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := dispatchworkspaceadapt.Record{CallerSpace: tc.caller, Cwd: tc.cwd, Workspace: tc.workspace}
			if tc.caller != "" {
				in.SpaceDir = root
			}
			got := dispatchworkspaceadapt.Resolve(in)
			if got.Mode != tc.mode || got.Space != tc.space || got.TargetSubpath != tc.target || got.Failure != tc.failure {
				t.Fatalf("Resolve = %+v, want %+v", got, tc)
			}
		})
	}
}

func TestResolveRecordMapsFailureCode(t *testing.T) {
	got := dispatchworkspaceadapt.Resolve(dispatchworkspaceadapt.Record{
		CallerSpace:   "example-space",
		SpaceDir:      "/state/tracks/example-space",
		Cwd:           "/state/assistant",
		MainAssistant: true,
	})
	if got.Failure != "dispatchworkspace.cwd.main_assistant" {
		t.Fatalf("Failure = %q", got.Failure)
	}
}

func TestValidateSpaceTargetUsesCoreRules(t *testing.T) {
	if got := dispatchworkspaceadapt.ValidateSpaceTarget("trips"); got.Failure != "" {
		t.Fatalf("valid target rejected: %+v", got)
	}
	for _, raw := range []string{".SPACE/history", "SPACE.md", ".agents/skills/demo", "../private"} {
		if got := dispatchworkspaceadapt.ValidateSpaceTarget(raw); got.Failure == "" {
			t.Errorf("accepted forbidden target %q", raw)
		}
	}
}
