import { useState } from "react";
import { t } from "../../i18n";
import { Button, Dialog, Pill } from "../../ui/atoms";
import { Segmented } from "../assistant/parts";
import { Row } from "./SettingsParts";

/** The two autonomy tiers, in ascending autonomy order: Default (guided) and Autonomous. The hub retired model_led: it
 *  reads and saves it as guided and says so once with orchestration_policy_notice (#29028). */
export const ORCHESTRATION_POLICIES = ["guided", "autonomous"] as const;
export type OrchestrationPolicy = (typeof ORCHESTRATION_POLICIES)[number];

/** orchestration_policy_notice when the hub moved a stored or written model_led to guided. */
export const MODEL_LED_RETIRED_NOTICE = "model_led_retired";
const NOTICE_SEEN_KEY = "persona.settings.orchestration_policy_notice.model_led_retired";
/** The retired middle tier. Only a hub from before #29028 still reports it; it shows by its old name, selecting neither
 *  tier, until the owner picks one. */
const LEGACY_MODEL_LED = "model_led";

export function isKnownOrchestrationPolicy(value: string): value is OrchestrationPolicy {
  return (ORCHESTRATION_POLICIES as readonly string[]).includes(value);
}

function noticeSeen(): boolean {
  try {
    return localStorage.getItem(NOTICE_SEEN_KEY) === "1";
  } catch {
    return false;
  }
}

function markNoticeSeen() {
  try {
    localStorage.setItem(NOTICE_SEEN_KEY, "1");
  } catch {
    // Private mode: the notice shows again next time, which is harmless.
  }
}

/** The one-time note that the middle tier was retired and this hub now runs Default. Dismissed once per browser. */
function ModelLedRetiredNotice() {
  const [open, setOpen] = useState(() => !noticeSeen());
  if (!open) return null;
  return (
    <div
      role="status"
      data-orchestration-policy-notice={MODEL_LED_RETIRED_NOTICE}
      className="flex flex-wrap items-start gap-x-3 gap-y-2 rounded-card border border-line bg-inset px-3.5 py-2.5 text-submeta leading-relaxed text-ink-2"
    >
      <p className="min-w-0 flex-1">{t("settings-assistantsettings.orchestration_policy_model_led_retired")}</p>
      <Button
        tone="quiet"
        testId="orchestration-policy-notice-dismiss"
        onClick={() => {
          markNoticeSeen();
          setOpen(false);
        }}
      >
        {t("settings-assistantsettings.orchestration_policy_notice_dismiss")}
      </Button>
    </div>
  );
}

function tierHint(value: string): string {
  if (isKnownOrchestrationPolicy(value)) {
    return t(`settings-assistantsettings.orchestration_policy_desc_${value}`);
  }
  if (value === LEGACY_MODEL_LED) return t("settings-assistantsettings.orchestration_policy_model_led_legacy");
  return t("settings-assistantsettings.orchestration_policy_hint");
}

/**
 * Shared two-tier autonomy selector (Default / Autonomous) used by both Settings v2 AutomationPage and legacy
 * AssistantSettings. model_led from an older hub shows by its old name and a value from a newer hub as it is; neither
 * selects a tier. notice is the hub's orchestration_policy_notice.
 */
export function OrchestrationPolicyRow({
  value,
  notice,
  disabled,
  onSelect,
}: {
  value: string;
  notice?: string;
  disabled?: boolean;
  onSelect: (policy: OrchestrationPolicy) => void;
}) {
  // The notice sits under the row at full width (the row's control column does not shrink, so text there would not
  // wrap); one wrapper keeps the two a single item between the group's dividers.
  return (
    <div>
      <Row
        anchor="orchestration-policy"
        label={t("settings-assistantsettings.orchestration_policy")}
        hint={tierHint(value)}
        wrapHint
        wrapLabel
        stackOnNarrow
      >
        <div className="flex flex-wrap items-center gap-2">
          {!isKnownOrchestrationPolicy(value) && (
            <Pill data-orchestration-policy-current={value}>
              {value === LEGACY_MODEL_LED ? t("settings-assistantsettings.orchestration_policy_model_led") : value}
            </Pill>
          )}
          <Segmented<string>
            label={t("settings-assistantsettings.orchestration_policy")}
            testId="orchestration-policy-segmented"
            value={isKnownOrchestrationPolicy(value) ? value : ""}
            disabled={disabled}
            compact
            wrap
            options={ORCHESTRATION_POLICIES.map((policy) => ({
              v: policy,
              label: t(`settings-assistantsettings.orchestration_policy_${policy}`),
              testId: `orchestration-policy-${policy}`,
            }))}
            onChange={(next) => {
              if (isKnownOrchestrationPolicy(next)) onSelect(next);
            }}
          />
        </div>
      </Row>
      {notice === MODEL_LED_RETIRED_NOTICE && (
        <div className="px-4 pb-2.5">
          <ModelLedRetiredNotice />
        </div>
      )}
    </div>
  );
}

/**
 * Explicit second-step confirmation dialog shown before escalating to Full Autonomy (`autonomous`).
 * Submits only when confirmed; downgrades never open this dialog.
 */
export function AutonomousConfirmDialog({
  open,
  busy,
  onCancel,
  onConfirm,
}: {
  open: boolean;
  busy?: boolean;
  onCancel: () => void;
  onConfirm: () => void;
}) {
  return (
    <Dialog
      open={open}
      onClose={() => {
        if (!busy) onCancel();
      }}
      title={t("settings-assistantsettings.autonomous_confirm_title")}
      width={480}
      footer={
        <div className="flex flex-wrap items-center justify-end gap-2">
          <Button tone="quiet" disabled={busy} onClick={onCancel}>
            {t("common.cancel")}
          </Button>
          <Button
            tone="primary"
            busy={busy}
            disabled={busy}
            testId="autonomous-confirm-submit"
            onClick={onConfirm}
          >
            {t("settings-assistantsettings.autonomous_confirm_action")}
          </Button>
        </div>
      }
    >
      <div className="space-y-3" data-autonomous-confirm-dialog="">
        <p className="text-meta leading-relaxed text-ink-2">
          {t("settings-assistantsettings.autonomous_confirm_intro")}
        </p>
        <ul className="list-disc space-y-2 rounded-card border border-line bg-inset py-3 pr-3.5 pl-7 text-submeta leading-relaxed text-ink-2">
          <li>{t("settings-assistantsettings.autonomous_confirm_boundary_physical")}</li>
          <li>{t("settings-assistantsettings.autonomous_confirm_boundary_owner_only")}</li>
          <li>{t("settings-assistantsettings.autonomous_confirm_boundary_downgrade")}</li>
        </ul>
      </div>
    </Dialog>
  );
}
