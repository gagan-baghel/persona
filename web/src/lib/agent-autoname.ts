// Auto Rename's request, loaded when the action is chosen (agent-naming.ts starts it and has already marked the session
// "Renaming…"). The server names the session with the model and publishes the name to every client before it answers
// (docs/protocol/protocol.md "Naming an Agent on request"), so nothing here writes the new title: a late answer must
// never overwrite a rename made meanwhile (as on the iPhone, AppModel.autoRenameAgent). Done says the new name and offers
// Undo, which writes the previous title back as a manual rename; a failure keeps the old name and says why.
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { ApiError, api, errorText, sessionPath } from "./api";
import { setAgentNaming, startAutoRename } from "./agent-naming";
import { sessionTitle } from "./format";
import { getSession, upsertSession } from "./store";
import type { Session } from "./types";

/** The manager waits for the model up to 45 s; the protocol gives the request 60. */
const AUTONAME_TIMEOUT_MS = 60_000;

/** The route's refusals the server words in the reader's language (assistant-agent_naming.json and the hub's own). */
const WORDED = new Set([
  "assistant_session", "forbidden", "model_not_configured", "no_dialogue", "renamed_meanwhile", "agent_autoname_unsupported",
  "invalid_name", "model_failed", "dialogue_unavailable", "assistant_offline", "names_unavailable", "canceled", "timeout",
  "save_failed",
]);

function reasonOf(e: unknown): string {
  if (e instanceof ApiError && e.code && WORDED.has(e.code) && typeof e.body.error === "string" && e.body.error.trim()) return e.body.error.trim();
  return errorText(e);
}

/** A failure worth asking again: the server says so, or the answer never came. */
function retryable(e: unknown): boolean {
  return e instanceof ApiError ? e.body.retryable === true : true;
}

export async function autoRenameAgent(s: Session): Promise<void> {
  const { machine_id: mid, session_id: sid } = s;
  const before = getSession(mid, sid)?.title?.trim() ?? s.title?.trim() ?? "";
  try {
    const answer = await api<{ title?: string; changed?: boolean }>(`${sessionPath(mid, sid)}/autoname`, {
      method: "POST", json: {}, timeout: AUTONAME_TIMEOUT_MS,
    });
    const title = answer?.title?.trim() || sessionTitle(getSession(mid, sid) ?? s);
    const undoable = answer?.changed !== false && Boolean(before) && before !== title;
    const restore = () => void restoreTitle(s, before);
    toast(t("agent-autoname.renamed_to", { title }), "ok", undoable ? { label: t("agent-autoname.undo"), run: restore } : undefined);
  } catch (e) {
    const reason = reasonOf(e);
    // a rename in the app or the Agent finished first: that name stands, which is not a failure
    if (e instanceof ApiError && e.code === "renamed_meanwhile") toast(reason, "info");
    else {
      // only the reason: the action is chosen on this session's own page, and its title can be a whole first prompt
      const retry = () => startAutoRename(getSession(mid, sid) ?? s);
      toast(reason, "error", retryable(e) ? { label: t("agent-autoname.retry"), run: retry } : undefined);
    }
  } finally {
    setAgentNaming(mid, sid, false);
  }
}

/** Puts the title the action replaced back, through the manual rename: from then on it counts as hand-written, so
 *  background naming leaves it alone. */
async function restoreTitle(s: Session, title: string) {
  const { machine_id: mid, session_id: sid } = s;
  try {
    await api(`${sessionPath(mid, sid)}/rename`, { method: "POST", json: { title } });
    // the list shows it at once; the server's push confirms it (as the Rename dialog does)
    const latest = getSession(mid, sid);
    if (latest) upsertSession({ ...latest, title });
    toast(t("agent-autoname.restored"), "ok");
  } catch (e) {
    toast(t("agent-autoname.undo_failed", { error: errorText(e) }), "error");
  }
}
