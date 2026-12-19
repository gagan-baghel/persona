// A module a first screen draws without until a view needs it (#18057): the approval rules of a "Needs you" row, the
// marks of an Agent's avatar, the layout of an Agent's menu. It loads once, on the first need; the views that read it
// draw again when it is in. A failed load (the hub was redeployed under the page, or it is offline) is not kept: the
// next need asks again. lazyPage (lib/lazy-page.ts) is the same for a whole page.
import { useEffect, useSyncExternalStore } from "react";

export interface OnDemand<M> {
  /** The module, loaded once (again after a failure). */
  load: () => Promise<M>;
  /** The module once it is in; undefined while it loads (and the load starts). */
  now: () => M | undefined;
  /** The module for a view that needs it (`wanted`): the view draws again when it arrives. */
  useModule: (wanted?: boolean) => M | undefined;
}

export function onDemand<M>(importer: () => Promise<M>): OnDemand<M> {
  let mod: M | undefined;
  let loading: Promise<M> | undefined;
  const listeners = new Set<() => void>();
  const load = () =>
    (loading ??= importer().then(
      (m) => {
        mod = m;
        for (const listener of listeners) listener();
        return m;
      },
      (err) => {
        loading = undefined;
        throw err;
      },
    ));
  const start = () => void load().catch(() => {});
  const subscribe = (listener: () => void) => {
    listeners.add(listener);
    return () => {
      listeners.delete(listener);
    };
  };
  const snapshot = () => mod;
  return {
    load,
    now: () => {
      if (!mod) start();
      return mod;
    },
    useModule: (wanted = true) => {
      const current = useSyncExternalStore(subscribe, snapshot, snapshot);
      // Recheck on a later render if the previous request failed. Pending requests share the same promise.
      useEffect(() => {
        if (wanted && !current) start();
      });
      return current;
    },
  };
}
