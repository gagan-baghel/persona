package nodeproto

// AgentSkills: the node answers agent.skills.apply (MethodAgentSkillsApply), the extensions' skills marked
// skills[].agents that the Agents Persona starts on this computer get beside the built-in ones, in the Agents' plugin
// (docs/extensions/extensions.md "Skills for Agents on every computer", #16265). A node without it does not know the
// method: the manager sends it nothing, and its Agents keep the built-in skills alone.
const AgentSkills = "agent_skills_v1"

func init() { Announced = append(Announced, AgentSkills) }

// MethodAgentSkillsApply hands the node the whole set of extension skills its Agents get (AgentSkillsApply); it
// answers the names it lacks (AgentSkillsApplied).
const MethodAgentSkillsApply = "agent.skills.apply"

// AgentSkill is one extension skill as agent.skills.apply carries it: Files only when the manager sends them (after
// the node said it lacks the skill). Digest is the skill's program digest ("p2-…", ProgramSkillDigest in
// assistantskills) over the files as this computer gets them; the node keeps files only when they hash to it.
// Programs name the programs it carries for this computer's platform, each at bin/<name> (bin/<name>.exe on Windows).
// Granted: the manager grants the skill the place of the built-in skill of its name (docs/assistant/office.md "From the
// office extension"); the node takes it only for the extension and programs its own table names. A node before it
// ignores the field and keeps the built-in.
type AgentSkill struct {
	Name      string            `json:"name"`
	Extension string            `json:"plugin"`
	Digest    string            `json:"digest"`
	Files     map[string][]byte `json:"files,omitempty"`
	Programs  []string          `json:"programs,omitempty"`
	Granted   bool              `json:"granted,omitempty"`
}

// AgentSkillsApply is agent.skills.apply's params: every extension skill the computer's Agents get. A skill not
// listed is removed; an empty list removes them all. Skills nil changes nothing (a manager that cannot say).
type AgentSkillsApply struct {
	Skills []AgentSkill `json:"skills"`
}

// AgentSkillsApplied is agent.skills.apply's answer: the skills listed without files that the computer does not have
// (or whose files did not check), which the manager sends next with their files.
type AgentSkillsApplied struct {
	Need []string `json:"need"`
}
