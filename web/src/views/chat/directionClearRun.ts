import type { Dispatch, MutableRefObject, SetStateAction } from "react";
import { t } from "../../i18n";
import { api, ApiError, errorText, READ_TIMEOUT_MS } from "../../lib/api";
import { uuid } from "../../lib/format";
import { mainActionScope } from "../../lib/main-clear";
import { askConfirm } from "../../lib/node-ask";
import { opDelay } from "../../lib/ops";
import { toast } from "../../ui/atoms";
import type { DirectionClearReceipt } from "./useDirectionClear";

// The clear itself (its request, polling, confirmation and failure texts) runs only on a press, so the chat loads it
// then, not with the first screen (src/startup-preload.ts FIRST_SCREEN_BUDGET).
type ClearRequest = { machine_id: string; operation_id: string; expected_epoch: number; confirmation_token?: string };
type ClearResult = Partial<DirectionClearReceipt> & { operation_id: string; phase: string };

// An interrupted transport can leave a durable operation behind. The next press checks that same attempt.
const attempts = new Map<string, { request: ClearRequest; running: boolean }>();
const POLL_LIMIT_MS = 60_000;

function clearErrorText(e: unknown): string {
  if (e instanceof ApiError && typeof e.body.message === "string" && e.body.message.trim()) {
    return e.body.message.trim();
  }
  return errorText(e);
}

export type DirectionClearRun = {
  key: string; mid: string; sid: string; epoch: number;
  current: MutableRefObject<{ key: string; enabled: boolean; onCleared: (receipt: DirectionClearReceipt) => void; onRefresh: () => void }>;
  setBusy: Dispatch<SetStateAction<string | undefined>>;
  setRefresh: Dispatch<SetStateAction<number>>;
  setError: Dispatch<SetStateAction<{ scope: string; text: string; id: number } | undefined>>;
  dismissError: () => void;
  onCleared: (receipt: DirectionClearReceipt) => void;
};

export async function runDirectionClear(run: DirectionClearRun): Promise<boolean> {
  const { key, mid, sid, epoch, current, setBusy, setRefresh, setError, dismissError, onCleared } = run;
  let attempt = attempts.get(key);
  if (attempt?.running) return false;
  attempt ??= { running: false, request: { machine_id: mid, operation_id: uuid(), expected_epoch: epoch } };
  const { request } = attempt;
  attempt.running = true;
  attempts.set(key, attempt);
  setBusy(key);
  dismissError();
  const scope = mainActionScope();
  const here = () => scope.current() && scope.samePage() && current.current.key === key && current.current.enabled;
  const refreshChat = (refreshTranscript = true) => {
    if (!here()) return;
    setRefresh((n) => n + 1);
    if (refreshTranscript) current.current.onRefresh();
  };
  const notify = (message: string, tone: "ok" | "error" | "info") => { if (here()) toast(message, tone); };
  const fail = (message: string) => {
    if (!here()) return;
    setError((prev) => ({ scope: key, text: message, id: (prev?.id ?? 0) + 1 }));
  };
  const until = Date.now() + POLL_LIMIT_MS;
  try {
    const { conversationAPIPath } = await import("../../lib/conversation-switch");
    for (let poll = 1; scope.current(); poll++) {
      try {
        let status = 0;
        const result = await api<ClearResult>(`${conversationAPIPath({ session_id: sid })}/clear`, {
          method: "POST", json: request, timeout: READ_TIMEOUT_MS, isAuthContextCurrent: scope.current,
          onResponse: (_headers, code) => { status = code; },
        });
        if (!scope.current()) return false;
        if (result.operation_id !== request.operation_id) throw new Error(t("assistant-assistantchat.direction_clear_check"));
        if (status === 202 && Date.now() < until) {
          await new Promise<void>((resolve) => setTimeout(resolve, opDelay(poll)));
          continue;
        }
        const { phase, epoch, history, clear_floor_seq, clear_floor_at } = result;
        if (status !== 200 || phase !== "accepted" || typeof epoch !== "number" || !history ||
            typeof clear_floor_seq !== "number" || !Number.isFinite(Date.parse(clear_floor_at ?? ""))) {
          throw new Error(t("assistant-assistantchat.direction_clear_check"));
        }
        attempts.delete(key);
        dismissError();
        onCleared({ epoch, history, clear_floor_seq, clear_floor_at: clear_floor_at! });
        refreshChat(false);
        notify(t("assistant-assistantchat.direction_clear_done"), "ok");
        return true;
      } catch (e) {
        if (!(e instanceof ApiError) || e.status !== 409) throw e;
        const state = e.body.state as { status?: string; turn_id?: string; expires_at?: string } | undefined;
        if (e.code === "segment_confirmation_required" && typeof e.body.confirmation_token === "string" &&
            state?.turn_id && Number.isFinite(Date.parse(state.expires_at ?? "")) && !request.confirmation_token) {
          if (!here() || !await askConfirm(t("assistant-assistantchat.direction_clear_confirm_title"),
            t("assistant-assistantchat.direction_clear_confirm_body", { turn: state.turn_id }),
            t("assistant-assistantchat.direction_clear_confirm")) || !here()) {
            attempts.delete(key);
            return false;
          }
          request.confirmation_token = e.body.confirmation_token;
          continue;
        }
        attempts.delete(key);
        const turn = state?.status === "working" && state.turn_id
          ? " " + t("assistant-assistantchat.direction_clear_current_turn", { turn: state.turn_id }) : "";
        switch (e.code) {
          case "segment_confirmation_expired":
            fail(t("assistant-assistantchat.direction_clear_expired") + turn);
            break;
          case "segment_turn_changed":
            fail(t("assistant-assistantchat.direction_clear_turn_changed") + turn);
            break;
          case "segment_interaction_pending":
            fail(t("assistant-assistantchat.direction_clear_pending"));
            break;
          default:
            fail(t("assistant-assistantchat.clear_failed", { error: clearErrorText(e) }));
        }
        refreshChat();
        return false;
      }
    }
  } catch (e) {
    if (e instanceof ApiError && e.status >= 400 && e.status < 500) attempts.delete(key);
    fail(t("assistant-assistantchat.clear_failed", { error: clearErrorText(e) }));
  } finally {
    attempt.running = false;
    if (current.current.key === key) setBusy(undefined);
  }
  return false;
}
