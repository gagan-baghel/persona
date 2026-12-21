import { useEffect, useState } from "react";
import { t } from "../../i18n";
import { conversationSwitchState } from "../../lib/conversation-switch";
import { requestModelPicker, type ModelPickerIntent } from "../../lib/model-switch";
import { resolveAgyEffortVariant } from "../../lib/model-variant-groups";
import { openNewAgent } from "../../lib/new-agent";
import { executionMachineId } from "../../lib/mesh";
import type { Session } from "../../lib/types";
import { Button } from "../../ui/atoms";
import { ErrorNotice } from "../../ui/ErrorNotice";
import { assistantPickerKey } from "./ModelPill";

export function AgyQuotaNotice({ session, assistant, limit, canPick, onDismiss }: {
  session: Session;
  assistant: boolean;
  limit?: string;
  canPick: boolean;
  onDismiss?: () => void;
}) {
  const { machine_id: machine, session_id: id, manager } = session;
  const [pending, setPending] = useState(false);
  const switchAccount = () => {
    const model = session.model_pick?.model || session.requested_model || session.model;
    const intent: ModelPickerIntent = { intent: "switch-account", launcher: session.launcher || "agy",
      model: resolveAgyEffortVariant(model, session.model_pick?.effort) ?? model };
    if (assistant) requestModelPicker(assistantPickerKey(machine, id), intent);
    else openNewAgent({ machineId: executionMachineId(session), cwd: session.current_cwd || session.cwd, accountIntent: intent });
  };
  useEffect(() => {
    if (!assistant) return;
    const controller = new AbortController();
    const read = () => {
      void conversationSwitchState({ machine_id: machine, session_id: id }, controller.signal, manager, true)
        .then((state) => {
          if (!controller.signal.aborted) setPending(state.agy_fallback_handoff_pending === true);
        }, () => {});
    };
    read();
    const interval = setInterval(read, 5000);
    return () => {
      controller.abort();
      clearInterval(interval);
    };
  }, [assistant, machine, id, manager]);
  return (
    <ErrorNotice role="status" data-error-banner="" onDismiss={onDismiss}
      message={limit || t("chat-chatview.agy_quota_reached", { launcher: session.launcher ?? "agy" })}
      description={pending ? t("chat-chatview.agy_handoff_pending") : undefined}
      actions={canPick && !pending ? (
        <Button onClick={switchAccount}>
          {assistant ? t("chat-chatview.agy_switch_account") : t("agy-profiles.new_chat")}
        </Button>
      ) : undefined}
    />
  );
}
