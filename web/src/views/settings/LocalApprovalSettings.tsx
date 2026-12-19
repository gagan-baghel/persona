import { Group, Row, SettingMetaBadge, Switch } from "./SettingsParts";
import { setConfirmationEnabled, useApprovalConfirmation } from "../../lib/approval-confirmation";
import { t } from "../../i18n";

export function LocalApprovalSettings() {
  const confirm = useApprovalConfirmation();
  return (
    <Group title={t("approval-impact.approvals")} right={<SettingMetaBadge kind="device" />} anchor="outward-confirmation">
      <Row label={t("approval-impact.setting")} hint={t("approval-impact.hint")} wrapHint>
        <Switch label={t("approval-impact.setting")} on={confirm} onChange={setConfirmationEnabled} />
      </Row>
    </Group>
  );
}
