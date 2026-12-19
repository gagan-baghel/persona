package settings

import "testing"

func TestGuidedTier1SettingRisk(t *testing.T) {
	for _, key := range []string{"assistant.main_background_folded", "assistant.machine_fallbacks", "model_profiles.tiers"} {
		if SettingRiskTier(key, "set", false, true) != Tier1InternalReversible || SettingRiskTier(key, "set", true, true) != Tier3HardRedLine || SettingRiskTier(key, "set", false, false) != Tier3HardRedLine {
			t.Fatal(key)
		}
	}
	for _, key := range []string{DeliveryGateKey, DoneNeedsDeliveryKey, ParkWatchAutoApproveKey, OrchestrationPolicyKey, "mail.accounts", "assistant.password", "assistant.recording_days",
		CrossSpaceBorrowKey, DiscoveredOptInKey, AutoApproveReversibleSettingsKey,
		"assistant.outbound_privacy", "assistant.outbound_identity", "assistant.agent_communication",
		"assistant.standing_authorizations", "assistant.modules", "assistant.recording_audio_days",
		"assistant.recording_text_days", "assistant.minutes_days",
	} {
		if SettingRiskTier(key, "set", false, true) != Tier3HardRedLine {
			t.Fatal(key)
		}
	}
	for _, key := range []string{"extension.example.enabled", "assistant.leaders", "assistant.leader_acceptance_prompt", "direction.lead1.prompt"} {
		if SettingRiskTier(key, "set", false, true) != Tier2OwnerSixClassSoft {
			t.Fatal(key)
		}
	}
}
