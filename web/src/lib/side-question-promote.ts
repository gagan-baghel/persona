import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { api, enc, errorText, sessionPath } from "./api";
import { conversationPage } from "./conversation-page";
import { askChoice } from "./node-ask";
import { openPanel } from "./panel";
import { navigate } from "./router";
import { refresh } from "./store";
import type { Session } from "./types";

export async function promoteSideQuestion(session: Session) {
  if (await askChoice(t("side-question.promote"), t("side-question.promote_confirm"), t("side-question.promote"), t("common.cancel")) !== "primary") return;
  try {
    await api(session.assistant ? `/assistant/conversations/${enc(session.session_id)}/aside/promote` : `${sessionPath(session.machine_id, session.session_id)}/fork`,
      { method: "POST", json: session.assistant ? {} : { promote_side: true } });
    await refresh();
    openPanel(null);
    navigate(session.assistant ? conversationPage(session.session_id, session.machine_id, session.manager) : { name: "session", mid: session.machine_id, sid: session.session_id, standalone: true });
  } catch (error) {
    toast(t("side-question.promote_failed", { error: errorText(error) }), "error");
  }
}
