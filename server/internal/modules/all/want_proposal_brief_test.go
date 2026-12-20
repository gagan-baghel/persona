//go:build !persona_without_proposal_brief && !persona_core_only

package all

func init() { wantStandards = append(wantStandards, "proposal-brief") }
