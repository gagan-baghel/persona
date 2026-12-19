package upgrade

import (
	"testing"

	"github.com/nwverse/persona/server/internal/proto"
)

func TestPublicUpgradeFindingUsesOnlyDeclaredDetails(t *testing.T) {
	result := NewCheckResult(DBCategory(), Blocking(), "database_incompatible",
		[]string{"postgres://example.com/private"}, "Open /opt/example/backup with the local recovery tool")
	view := result.PublicFinding([]proto.HubUpgradeAffected{
		proto.HubUpgradeAffectedHubDatabase,
		proto.HubUpgradeAffected("key-id-private"),
	}, proto.HubUpgradeNextStepCheckBackup)
	if view.Category != proto.HubUpgradeCategoryDb || view.Severity != proto.HubUpgradeSeverityBlocking ||
		view.Code != proto.HubUpgradeCodeDatabaseIncompatible || view.NextStep != proto.HubUpgradeNextStepCheckBackup ||
		len(view.Affected) != 1 || view.Affected[0] != proto.HubUpgradeAffectedHubDatabase {
		t.Fatalf("public finding = %+v", view)
	}
	custom := NewCheckResult(ConfigCategory(), Warning(), "private-code", nil, "local guidance")
	generic := custom.PublicFinding(nil, proto.HubUpgradeNextStep("tool stdout"))
	if generic.Code != proto.HubUpgradeCodeCheckRequired || generic.NextStep != proto.HubUpgradeNextStepReviewUpdate {
		t.Fatalf("unregistered details reached the wire: %+v", generic)
	}
}
