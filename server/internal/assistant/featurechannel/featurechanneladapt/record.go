package featurechanneladapt

import (
	"github.com/nwverse/persona/server/internal/assistant/featurechannel"
	"github.com/nwverse/persona/server/internal/domainkit/opt"
)

// Record is the manager settings featurechannel reads, other than the Labs choices in assistantwire.UILabs: the
// feature channel, and the owner's choice for a registered feature (nil is no choice). The manager's settings embed
// it, so each field keeps its JSON name in the stored settings document.
type Record struct {
	// FeatureChannel is the channel the owner chose: "stable", "beta" or "dev". Empty, or a channel this version does
	// not know, is stable (Channel).
	FeatureChannel string `json:"feature_channel,omitempty"`
	// FeatureSeenStage is the stage the manager saw for each feature at its last start, by id (SeeStages). Only the
	// manager writes it.
	FeatureSeenStage map[string]string `json:"feature_seen_stage,omitempty"`
	// FeatureKeptPrevious is the features whose previous behavior the manager keeps, by id: each replaced something
	// familiar and reached stable while the owner had not chosen (SeeStages). Only the manager writes it.
	FeatureKeptPrevious []string `json:"feature_kept_previous,omitempty"`
	// CoveredByTask is opt-in (nil/false by default): lets a supervisor record that remaining work is covered by
	// another open, actively worked task via task_review's covered_by_todo_id (#31238). Off keeps the historical
	// follow-up / internal-date-park paths unchanged.
	CoveredByTask *bool `json:"covered_by_task,omitempty"`
	// AgentsHighlights enables the experimental Agents Highlights tab (#18803). nil is off (the default).
	AgentsHighlights *bool `json:"agents_highlights,omitempty"`
	// TimelineHighlights enables experimental important-turn markers on the chat timeline (#18813). nil is off (the
	// default).
	TimelineHighlights *bool `json:"timeline_highlights,omitempty"`
	ReadableWorkRows   *bool `json:"readable_work_rows,omitempty"`
	// CollaborationRoles opts this assistant into collaboration roles and compact handoff (#26447).
	CollaborationRoles *bool `json:"collaboration_roles,omitempty"`
	// WorkspaceCheckpointRewind enables the Labs trial of atomic workspace and conversation rewind from a turn's
	// hidden-Git-ref checkpoint (default off).
	WorkspaceCheckpointRewind *bool `json:"workspace_checkpoint_rewind,omitempty"`
	IntelligentUIV1           *bool `json:"intelligent_ui_v1,omitempty"`
	VisualAnswersLane2B       *bool `json:"visual_answers_lane2b,omitempty"`
	// WorktreeBuildCache opts into reusing warm Cargo target/ build caches across Git worktrees (#26264). nil is off
	// (the default).
	WorktreeBuildCache *bool `json:"worktree_build_cache,omitempty"`
	// HealthStrengthAtlas enables the experimental exercise reference and muscle maps. Nil is off.
	HealthStrengthAtlas *bool `json:"health_strength_atlas,omitempty"`
	// SidebarDerivedNav enables the 3-tab Assistant sidebar and derived work navigation across clients (#25221). nil
	// is off (the default).
	SidebarDerivedNav *bool `json:"sidebar_derived_nav,omitempty"`
	// MemoryDreaming consolidates durable preferences and explicit corrections from the idle main chat into
	// dreaming.md in Memory. Nil follows manager.json's assistant.memory_dreaming, then the channel.
	MemoryDreaming *bool `json:"memory_dreaming,omitempty"`
	// outside is what manager.json, the environment and settings kept elsewhere say for the features they still
	// decide (WithLock, WithFileDefault, WithChoiceElsewhere); the caller adds it for each decision, and it is never
	// stored.
	outside outside
}

// fields is every choice r holds, by the field's JSON name.
func (r Record) fields() map[string]*bool {
	return map[string]*bool{
		"covered_by_task":             r.CoveredByTask,
		"agents_highlights":           r.AgentsHighlights,
		"timeline_highlights":         r.TimelineHighlights,
		"readable_work_rows":          r.ReadableWorkRows,
		"collaboration_roles":         r.CollaborationRoles,
		"workspace_checkpoint_rewind": r.WorkspaceCheckpointRewind,
		"intelligent_ui_v1":           r.IntelligentUIV1,
		"visual_answers_lane2b":       r.VisualAnswersLane2B,
		"worktree_build_cache":        r.WorktreeBuildCache,
		"health_strength_atlas":       r.HealthStrengthAtlas,
		"sidebar_derived_nav":         r.SidebarDerivedNav,
		"memory_dreaming":             r.MemoryDreaming,
	}
}

// Channel is the channel r stores: stable when it stores none, or one this version does not know.
func (r Record) Channel() featurechannel.Channel {
	return opt.Fold(ChannelFromWire(r.FeatureChannel), func(c featurechannel.Channel) featurechannel.Channel { return c },
		featurechannel.ChannelStable)
}
