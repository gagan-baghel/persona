import { useEffect, useRef, useState } from "react";
import { t } from "../../i18n";
import { errorText } from "../../lib/api";
import { conversationDeletionScope } from "../../lib/conversation-deleted";

export const DIRECTION_CLEAR_FEATURE = "assistant_direction_clear";

export type DirectionClearReceipt = { epoch: number; history: string; clear_floor_seq: number; clear_floor_at: string };

export function useDirectionClear(mid: string, sid: string, enabled: boolean, history: string | undefined,
  onCleared: (receipt: DirectionClearReceipt) => void, onRefresh: () => void) {
  const key = JSON.stringify([conversationDeletionScope(), mid, sid]);
  const [ready, setReady] = useState<{ scope: string; epoch?: number }>();
  const [busy, setBusy] = useState<string>();
  const [error, setError] = useState<{ scope: string; text: string; id: number }>();
  const [refresh, setRefresh] = useState(0);
  const eligibility = JSON.stringify([key, history, refresh]);
  const current = useRef({ key, enabled, onCleared, onRefresh });
  current.current = { key, enabled, onCleared, onRefresh };
  useEffect(() => {
    if (!enabled) return;
    const ctl = new AbortController();
    void import("../../lib/conversation-switch").then(({ directionClearState }) =>
      directionClearState({ machine_id: mid, session_id: sid }, ctl.signal, history, refresh)).then((state) => {
        if (ctl.signal.aborted) return;
        const epoch = state.direction_clear === true && Number.isSafeInteger(state.epoch) && state.epoch > 0 ? state.epoch : undefined;
        setReady({ scope: eligibility, epoch });
      }, () => { if (!ctl.signal.aborted) setReady({ scope: eligibility }); });
    return () => ctl.abort();
  }, [mid, sid, enabled, eligibility]);
  const epoch = enabled && ready?.scope === eligibility ? ready.epoch : undefined;
  const dismissError = () => setError((cur) => (cur?.scope === key ? undefined : cur));

  const pressing = useRef(false);
  const clear = async (): Promise<boolean> => {
    if (epoch === undefined || pressing.current) return false;
    pressing.current = true;
    try {
      const { runDirectionClear } = await import("./directionClearRun");
      return await runDirectionClear({ key, mid, sid, epoch, current, setBusy, setRefresh, setError, dismissError, onCleared });
    } catch (e) {
      if (current.current.key === key && current.current.enabled) {
        setError((prev) => ({ scope: key, text: t("assistant-assistantchat.clear_failed", { error: errorText(e) }), id: (prev?.id ?? 0) + 1 }));
      }
      return false;
    } finally {
      pressing.current = false;
    }
  };
  return {
    available: epoch !== undefined,
    checking: enabled && ready?.scope !== eligibility,
    busy: busy === key,
    error: enabled && error?.scope === key ? error.text : undefined,
    errorId: enabled && error?.scope === key ? error.id : 0,
    dismissError,
    clear,
  };
}
