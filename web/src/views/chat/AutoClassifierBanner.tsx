import { useState } from "react";
import { t } from "../../i18n";
import { modeTitle } from "../../lib/session-actions";
import type { Session } from "../../lib/types";
import { Button, IconButton } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { applyModes } from "./SessionDialogs";

/** Session-top notice shown when Auto-review is blocked by a model provider without safety-classifier support.
 *  Loaded lazily so it adds zero bytes to the first screen when not needed. */
export function AutoClassifierBanner({
  session,
  canSwitch,
  onDismiss,
}: {
  session: Session;
  canSwitch: boolean;
  onDismiss: () => void;
}) {
  const [switching, setSwitching] = useState(false);
  const targetLabel = modeTitle("default");

  const switchToDefault = async () => {
    if (switching || !canSwitch) return;
    setSwitching(true);
    try {
      await applyModes(() => session, { permission_mode: "default" });
    } finally {
      setSwitching(false);
    }
  };

  return (
    <div
      role="alert"
      data-testid="auto-classifier-banner"
      className="shrink-0 border-b border-line bg-inset px-3 py-2.5 sm:px-4"
    >
      <div className="mx-auto flex max-w-[760px] flex-wrap items-start gap-2.5 sm:flex-nowrap sm:items-center">
        <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full bg-surface text-attention shadow-hairline sm:mt-0">
          <Icon name="warning" size={14} stroke={2} />
        </span>
        <div className="min-w-0 flex-1">
          <p className="text-meta font-semibold leading-snug text-ink">{t("chat-auto-classifier.title")}</p>
          <p className="mt-0.5 text-label leading-snug text-ink-2">
            {canSwitch ? t("chat-auto-classifier.body", { mode: targetLabel }) : t("chat-auto-classifier.body_offline", { mode: targetLabel })}
          </p>
        </div>
        <div className="flex shrink-0 items-center gap-1.5 max-sm:w-full max-sm:justify-end">
          <Button
            tone="primary"
            size="sm"
            busy={switching}
            disabled={!canSwitch || switching}
            title={!canSwitch ? t("chat-auto-classifier.switch_unavailable") : undefined}
            onClick={() => void switchToDefault()}
            className="rounded-control whitespace-nowrap"
          >
            {t("chat-auto-classifier.switch_action", { mode: targetLabel })}
          </Button>
          <IconButton
            icon="x"
            size={28}
            label={t("common.close")}
            onClick={onDismiss}
          />
        </div>
      </div>
    </div>
  );
}
