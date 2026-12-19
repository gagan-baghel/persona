// The clear action loads when chosen from the conversation menu or composer.
import { t } from "../i18n";
import { toast } from "../ui/atoms";
import { api, ApiError, errorText } from "./api";
import { getComposerFiles } from "./composer-files";
import { getComposerImages } from "./composer-images";
import { hasImageDraft } from "./composer-images-index";
import { conversationPage } from "./conversation-page";
import { activityOf } from "./format";
import { forgetMainClearedIf, markMainCleared, type mainActionScope } from "./main-clear";
import { askConfirm } from "./node-ask";
import { navigate } from "./router";
import { getState, refreshAssistant } from "./store";

const CLEAR_MAIN_PATH = "/assistant/main/clear";

export interface ClearDeps {
  post: (expect: string) => Promise<unknown>;
  refresh: () => Promise<unknown>;
  /** To the main conversation's page (a conversation's own address showed the old one). */
  home: (changedElsewhere?: boolean) => void;
  toast: (text: string, tone: "error" | "info" | "ok", action?: { label: string; run: () => void; durationMs?: number }) => void;
  confirm: (title: string, body: string, label: string) => Promise<boolean>;
  risk: (sid: string) => MainClearRisk;
  /** Optional hook invoked right after `home()` (e.g. closing the mobile sidebar drawer). */
  afterHome?: () => void;
  /** Optional scope check for tests or controlled callers; defaults to tracking manager & credential scope. */
  isScopeCurrent?: () => boolean;
}

const defaultDeps: ClearDeps = {
  post: (expect) => api(CLEAR_MAIN_PATH, { method: "POST", json: { expect } }),
  refresh: () => refreshAssistant(),
  home: () => navigate({ name: "persona" }),
  toast: (text, tone, action) => toast(text, tone, action),
  confirm: (title, body, label) => askConfirm(title, body, label),
  risk: currentMainClearRisk,
};

export interface MainClearRisk {
  running: boolean;
  pending: boolean;
  attachments: boolean;
}

/** A main-chat clear is safe without a question only when none of these could be lost from view. */
export function mainClearNeedsConfirmation(risk: MainClearRisk): boolean {
  return risk.running || risk.pending || risk.attachments;
}

function currentMainClearRisk(sid: string): MainClearRisk {
  const state = getState();
  const mid = state.assistant?.machine_id ?? Object.values(state.sessions).flat().find((row) => row.session_id === sid)?.machine_id;
  const row = mid ? state.sessions[mid]?.find((session) => session.session_id === sid) : undefined;
  const key = mid ? `${mid}/${sid}` : "";
  return {
    running: Boolean(row && activityOf(row) === "working"),
    pending: (row?.pending_interactions ?? 0) > 0 ||
      state.interactions.some((ix) => ix.session_id === sid && (!mid || ix.machine_id === mid)),
    // Images survive a reload on the disk, but their live attachments hydrate only with the composer. The synchronous
    // presence marker keeps a menu clear from bypassing the confirmation before that hydration starts.
    attachments: Boolean(mid && (
      hasImageDraft(key) ||
      getComposerImages(key).length > 0 ||
      getComposerFiles(key).length > 0
    )),
  };
}

function archivedConversation(answer: unknown, fallback: string): string {
  if (answer && typeof answer === "object" && "archived" in answer) {
    const archived = (answer as { archived?: unknown }).archived;
    if (typeof archived === "string" && archived) return archived;
  }
  return fallback;
}

export async function runClearMainContext(
  sid: string,
  startedManager: string,
  scope: ReturnType<typeof mainActionScope>,
  overrides: Partial<ClearDeps>,
): Promise<boolean> {
  const deps = { ...defaultDeps, ...overrides };
  if (mainClearNeedsConfirmation(deps.risk(sid))) {
    const confirmed = await deps.confirm(
      t("assistant-assistantchat.clear_confirm_title"),
      t("assistant-assistantchat.clear_confirm_body"),
      t("assistant-assistantchat.clear"),
    );
    if (!confirmed) return false;
  }
  const started = getState();
  const mid = started.assistant?.machine_id ?? Object.values(started.sessions).flat().find((row) => row.session_id === sid)?.machine_id ?? "";
  const stillCurrent = () => scope.current() && (deps.isScopeCurrent?.() ?? true);
  const clearOwnMarked = () => {
    forgetMainClearedIf(sid, startedManager);
  };
  // before the request: the hub's push of the change can come before its answer, and the page must not show the
  // centered start page in between
  markMainCleared(sid, startedManager);
  let changedElsewhere = false;
  let archived = sid;
  try {
    archived = archivedConversation(await deps.post(sid), sid);
  } catch (e) {
    clearOwnMarked();
    if (!stillCurrent()) return false;
    if (!(e instanceof ApiError && e.code === "main_changed")) {
      deps.toast(t("assistant-assistantchat.clear_failed", { error: errorText(e) }), "error");
      return false;
    }
    changedElsewhere = true;
  }
  const openArchived = {
    label: t("assistant-assistantchat.open_archived"),
    run: () => navigate(conversationPage(archived, mid, startedManager)),
    durationMs: 8000,
  };
  if (!stillCurrent()) {
    clearOwnMarked();
    return true;
  }
  try {
    const updated = await deps.refresh();
    if (updated === false && getState().assistant?.main === sid) throw new Error(t("chat-chatview.refresh_failed"));
  } catch (e) {
    if (stillCurrent() && scope.samePage()) deps.toast(t("personaassistant.load_failed", { error: errorText(e) }), "error");
    if (stillCurrent() && !changedElsewhere) deps.toast(t("assistant-assistantchat.clear_done"), "ok", openArchived);
    // The mutation is settled. Do not put a destructive command back in the composer on a failed read.
    return true;
  }
  if (stillCurrent() && scope.samePage()) {
    deps.home(changedElsewhere);
    deps.afterHome?.();
    if (changedElsewhere) deps.toast(t("assistant-assistantchat.new_main_elsewhere"), "info");
    else deps.toast(t("assistant-assistantchat.clear_done"), "ok", openArchived);
  }
  return true;
}
