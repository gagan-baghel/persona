package nodekit

import (
	"os"
	"path/filepath"

	"github.com/nwverse/persona/server/internal/assistantwire"
	"github.com/nwverse/persona/server/internal/prompts"
)

// PromptProfileDirect is assistant.prepare's prompt_profile for the direct profile.
const PromptProfileDirect = "direct"

// WriteSupervisionReference keeps the full main policy for direct and slim guided instructions.
// An empty reference removes a previous profile's file.
func WriteSupervisionReference(dir, profile, reference string, writeIfChanged func(string, []byte) error) error {
	path := filepath.Join(dir, prompts.SupervisionReferenceFile)
	if (profile == PromptProfileDirect || profile == "") && reference != "" {
		return writeIfChanged(path, []byte(reference))
	}
	if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
		return err
	}
	return nil
}

// DirectRole reports whether a conversation with these marks takes the direct launch in a direct directory: the main
// conversation, or a direction leader the manager names for it (directLeader: its leaderDirectOn, which leaves out a
// scheduled task's own conversation and an Inbox conversation). An Inbox-origin leader keeps the standard launch here
// too, whatever the manager sent. Side chats, the background supervisor and task Agents keep the standard launch.
func DirectRole(isMain bool, role assistantwire.SupervisionRole, directLeader, inbox bool) bool {
	return isMain || (role == assistantwire.SupervisionRoleLeader && directLeader && !inbox)
}

// GuidedMainPolicy shortens the launch text only when the manager, directory and file agree.
// Callers keep the full policy in session state and process fingerprints.
func GuidedMainPolicy(cwd, prepared string, role assistantwire.SupervisionRole, policy string) string {
	if role != assistantwire.SupervisionRoleMain || policy == "" || cwd == "" || prepared != policy {
		return policy
	}
	data, err := os.ReadFile(filepath.Join(cwd, prompts.SupervisionReferenceFile))
	if err != nil || string(data) != policy {
		return policy
	}
	return prompts.RenderGuidedSupervisionPointer()
}
