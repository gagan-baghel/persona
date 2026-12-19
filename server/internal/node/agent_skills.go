package node

import (
	"context"

	"github.com/nwverse/persona/server/internal/assistantskills"
	"github.com/nwverse/persona/server/internal/nodeproto"
)

// The extensions' skills for the Agents Persona starts on this computer (skills[].agents, #16265,
// docs/extensions/extensions.md "Skills for Agents on every computer"): the manager hands the whole set with
// agent.skills.apply, digests first and files only for those this computer lacks. They are kept under the Agents'
// plugin root and put in the plugin beside the built-in skills (assistantskills.ApplyAgentSkills); a session already
// running keeps the version it started with, and the next start or resume takes the new one (pluginDir). They never get
// a no-ask rule: only the built-ins' own scripts do (agentAllowedTools).

func init() { nodeRPC(nodeproto.MethodAgentSkillsApply, (*Node).applyAgentSkills) }

// applyAgentSkills answers agent.skills.apply. A skill whose files did not check is left as it was and named in the
// log; the others are applied, and the answer says which skills to send with their files. A set refused as a whole (a
// name or a path that is not one) changes nothing and is the call's error.
func (n *Node) applyAgentSkills(_ context.Context, p nodeproto.AgentSkillsApply) (nodeproto.AgentSkillsApplied, error) {
	if p.Skills == nil {
		return nodeproto.AgentSkillsApplied{Need: []string{}}, nil // a manager that cannot say: nothing changes
	}
	skills := make([]assistantskills.PluginSkill, 0, len(p.Skills))
	for _, s := range p.Skills {
		skills = append(skills, assistantskills.PluginSkill{Name: s.Name, Plugin: s.Extension, Digest: s.Digest, Files: s.Files, Programs: s.Programs, Granted: s.Granted})
	}
	need, skipped, err := assistantskills.ApplyAgentSkills(n.pluginRoot(), skills)
	if err != nil {
		return nodeproto.AgentSkillsApplied{}, err
	}
	if skipped != nil {
		n.logger.Printf("agent skills: %v", skipped)
	}
	if need == nil {
		need = []string{}
	}
	return nodeproto.AgentSkillsApplied{Need: need}, nil
}
