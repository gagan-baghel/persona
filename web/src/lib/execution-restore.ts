import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { errorText } from "./api";
import { agySpecAccount } from "./agy-account-group";
import { prepareConversationSwitch, submitConversationSwitch } from "./conversation-switch";
import { conversationLastGood, restoreConversationLastGood, sameSpec } from "./execution";
import { executionMachineId } from "./mesh";
import { requestModelPicker } from "./model-switch";
import { getSession, upsertSession } from "./store";
import type { Session } from "./types";

/** Restores `s`'s last working setup; the chat's pick is drawn at once. Returns whether it was restored. */
export async function restoreLastGood(s: Session, pickerKey: string): Promise<boolean> {
  try {
    const last = await conversationLastGood(s);
    if (!last) {
      toast(t("execution.restore_none"), "info");
      return false;
    }
    const launcher = agySpecAccount(last.spec);
    if (launcher !== undefined) {
      const latest = () => getSession(s.machine_id, s.session_id) ?? s;
      const machine = executionMachineId(s);
      const choose = () => {
        toast(t("agy-profiles.choose", { machine: executionMachineId(latest()) }), "info");
        requestModelPicker(pickerKey, { intent: "switch-account", launcher: launcher || s.launcher || "agy", model: last.spec.model });
        return false;
      };
      const unchanged = () => {
        const current = latest();
        return executionMachineId(current) === machine && current.launcher === launcher &&
          current.model_pick?.launcher === s.model_pick?.launcher && current.permission_mode === s.permission_mode;
      };
      if (!launcher || !machine || last.machine !== machine || launcher !== s.launcher || !unchanged()) return choose();
      const request = await prepareConversationSwitch(s, { ...last.spec, launcher }, machine);
      const verified = await conversationLastGood(s);
      if (!unchanged() || verified?.machine !== machine || verified.at !== last.at || !sameSpec(verified.spec, last.spec)) {
        return choose();
      }
      await submitConversationSwitch(s, request);
      toast(t("chat-modelpanel.switch_requested"), "ok");
      return true;
    }
    const r = await restoreConversationLastGood(s);
    if (!r) {
      toast(t("execution.restore_none"), "info");
      return false;
    }
    if (r.model_pick) upsertSession({ ...(getSession(s.machine_id, s.session_id) ?? s), model_pick: r.model_pick });
    toast(t("execution.restored"), "ok");
    return true;
  } catch (e) {
    toast(t("execution.restore_failed", { error: errorText(e) }), "error");
    return false;
  }
}
