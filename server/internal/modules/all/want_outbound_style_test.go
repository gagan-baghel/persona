//go:build !persona_without_outbound_style && !persona_core_only

package all

func init() { wantStandards = append(wantStandards, "outbound-style") }
