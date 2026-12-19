// The weekly review's hub routes (docs/assistant/weekly-review.md "API"); their bodies are the generated wire types.
import { useCallback, useEffect, useState } from "react";
import { api, credentialOwner, errorText, isAbort } from "../../lib/api";
import { MANAGER_HEADER } from "../../lib/manager-choice";
import { integrationHref } from "../../lib/settings-href";
import type { WeeklyReview, WeeklyReviewList, WeeklyReviewMeetingPick, WeeklyReviewSettings } from "../../lib/weekly-review-wire";

const managerHeaders = (manager?: string): HeadersInit | undefined =>
  manager ? { [MANAGER_HEADER]: manager } : undefined;

/** The presenter's address for a review. */
export const reviewPath = (id: string, manager?: string) =>
  `/reviews/${encodeURIComponent(id)}${manager ? `?manager=${encodeURIComponent(manager)}` : ""}`;

export const reviewSettingsHref = (manager?: string) =>
  integrationHref({ kind: "builtin_module", id: "weekly-review" }, manager);

export const listReviews = (manager?: string) =>
  api<WeeklyReviewList>("/weekly-reviews", manager ? { headers: managerHeaders(manager) } : undefined);
export const getReview = (id: string, signal?: AbortSignal, manager?: string) =>
  api<WeeklyReview>(`/weekly-reviews/${encodeURIComponent(id)}`, { signal, headers: managerHeaders(manager) });
/** Prepares the last seven days now: the hub answers at once with the review as preparing. */
export const startReview = (manager?: string) =>
  api<WeeklyReview>("/weekly-reviews", { method: "POST", ...(manager ? { headers: managerHeaders(manager) } : {}) });
/** The owner's pick for a review's meeting; the hub answers the review with its meeting as it is now. */
export const pickMeeting = (id: string, pick: WeeklyReviewMeetingPick, manager?: string) =>
  api<WeeklyReview>(`/weekly-reviews/${encodeURIComponent(id)}/meeting`, { method: "POST", json: pick, headers: managerHeaders(manager) });
export const getReviewSettings = (manager?: string) =>
  api<WeeklyReviewSettings>("/weekly-review/settings", manager ? { headers: managerHeaders(manager) } : undefined);
export const putReviewSettings = (v: WeeklyReviewSettings, manager?: string) =>
  api<WeeklyReviewSettings>("/weekly-review/settings", { method: "PUT", json: v, ...(manager ? { headers: managerHeaders(manager) } : {}) });

/** How often a review being prepared is read again. */
export const PREPARING_POLL_MS = 2000;

/** One review, read again while the hub is still preparing it (the hub sends no event when it is ready). */
export function useReview(id: string, pollPreparing = true, manager?: string): { review: WeeklyReview | null; error: string | null; reload: () => void; replace: (r: WeeklyReview) => void } {
  const [loaded, setLoaded] = useState<{ id: string; review: WeeklyReview | null }>({ id, review: null });
  const [failed, setFailed] = useState<{ id: string; error: string | null }>({ id, error: null });
  const [round, setRound] = useState(0);
  useEffect(() => {
    let active = true;
    const ac = new AbortController();
    const owner = credentialOwner();
    let timer: ReturnType<typeof setTimeout> | undefined;
    const current = () => active && !ac.signal.aborted && credentialOwner() === owner;
    const read = () => {
      getReview(id, ac.signal, manager).then((r) => {
        if (!current()) return;
        setLoaded({ id, review: r });
        setFailed({ id, error: null });
        if (pollPreparing && r.state === "preparing") timer = setTimeout(read, PREPARING_POLL_MS);
      }, (e: unknown) => {
        if (current() && !isAbort(e)) setFailed({ id, error: errorText(e) });
      });
    };
    read();
    return () => {
      active = false;
      ac.abort();
      if (timer !== undefined) clearTimeout(timer);
    };
  }, [id, pollPreparing, manager, round]);
  const reload = useCallback(() => {
    setFailed({ id, error: null });
    setRound((n) => n + 1);
  }, [id]);
  const replace = useCallback((r: WeeklyReview) => {
    setLoaded({ id, review: r });
  }, [id]);
  return {
    review: loaded.id === id ? loaded.review : null,
    error: failed.id === id ? failed.error : null,
    reload,
    replace,
  };
}
