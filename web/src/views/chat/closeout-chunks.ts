import { createElement, type ComponentProps } from "react";
import { shownCloseout } from "../../lib/closeout";
import { onDemand } from "../../lib/on-demand";
import { getState, subscribe, type State } from "../../lib/store";
import { preloadCloseoutEvidence } from "./closeout-evidence-chunk";

const closeout = onDemand(() => import("./CloseoutCard"));
export const loadCloseoutCard = closeout.load;

export function LazyCloseoutCard(props: ComponentProps<typeof import("./CloseoutCard").CloseoutCard>) {
  const module = closeout.useModule();
  return module ? createElement(module.CloseoutCard, props) : null;
}

/** Keep the full reply visible until the card can show its report. Both use the same module snapshot. */
export function useCloseoutReader(shown: boolean) {
  const module = closeout.useModule(shown);
  return shown ? module?.stripCloseout : undefined;
}

type SaverWindow = { navigator?: { connection?: { saveData?: boolean } } };

/** Preloads the card and its evidence once a session has a visible closeout. Data Saver waits until the card opens. */
export function preloadCloseout(w: SaverWindow = globalThis as SaverWindow): () => void {
  if (w.navigator?.connection?.saveData) return () => {};
  let sessions: State["sessions"] | undefined;
  let summaries: State["sessionSummaries"] | undefined;
  const check = () => {
    const s = getState();
    if (s.sessions === sessions && s.sessionSummaries === summaries) return;
    sessions = s.sessions;
    summaries = s.sessionSummaries;
    if (!Object.values(sessions).some((rows) => rows.some((row) => shownCloseout(row))) && !summaries.some((row) => shownCloseout(row))) return;
    stop();
    void loadCloseoutCard().catch(() => {});
    preloadCloseoutEvidence(w);
  };
  const stop = subscribe(check);
  check();
  return stop;
}
