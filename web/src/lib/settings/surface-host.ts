import { browserStorage } from "../compatibility";
import { isSafeUiMode } from "./safe-ui";

type FallbackReason = "idle" | "safe-ui" | "labs-off" | "disabled" | "incompatible" | "timeout" | "error";

export type SurfaceState<T> =
  | { kind: "builtin"; reason: FallbackReason }
  | { kind: "custom"; value: T };

interface SurfaceOptions {
  id: string;
  enabled: boolean;
  search: string;
  version: number;
  hostVersion: number;
  storage?: Pick<Storage, "getItem" | "setItem" | "removeItem"> | null;
  timeoutMs?: number;
}

/** Controls one surface. The caller supplies the Settings v2 flag and both contract versions. */
export function createSurfaceHost<T>({
  id, enabled, search, version, hostVersion, storage = browserStorage(), timeoutMs = 3_000,
}: SurfaceOptions) {
  const key = `persona.surface-disabled:${id}`;
  let localOverride: boolean | undefined;
  let state: SurfaceState<T> = { kind: "builtin", reason: "idle" };
  let complete: ((result: SurfaceState<T>) => void) | undefined;

  function isDisabled(): boolean {
    if (localOverride !== undefined) return localOverride;
    try {
      return storage?.getItem(key) === "1";
    } catch {
      return false;
    }
  }

  function setDisabled(disabled: boolean) {
    localOverride = disabled;
    if (!storage) return;
    try {
      if (disabled) storage.setItem(key, "1");
      else storage.removeItem(key);
      localOverride = undefined;
    } catch {
      // Keep the choice on this host if the browser cannot save it.
    }
  }

  function fallback(reason: FallbackReason): SurfaceState<T> {
    const builtin = { kind: "builtin", reason } as const;
    if (complete) complete(builtin);
    else state = builtin;
    return builtin;
  }

  return {
    get state() { return state; },

    async load(load: (signal: AbortSignal) => T | Promise<T>): Promise<SurfaceState<T>> {
      if (isSafeUiMode(search)) return fallback("safe-ui");
      if (!enabled) return fallback("labs-off");
      if (isDisabled()) return fallback("disabled");
      if (version !== hostVersion) return fallback("incompatible");

      fallback("idle");
      return new Promise((resolve) => {
        const controller = new AbortController();
        const finish = (result: SurfaceState<T>) => {
          if (complete !== finish) return;
          clearTimeout(timer);
          complete = undefined;
          state = result;
          resolve(result);
          if (result.kind === "builtin") controller.abort();
        };
        const timer = setTimeout(() => finish({ kind: "builtin", reason: "timeout" }), timeoutMs);
        complete = finish;
        void Promise.resolve().then(async () => {
          if (controller.signal.aborted) return;
          const value = await load(controller.signal);
          finish(isDisabled() ? { kind: "builtin", reason: "disabled" } : { kind: "custom", value });
        }).catch(() => finish({ kind: "builtin", reason: "error" }));
      });
    },

    /** A runtime error boundary can put an already loaded surface back on the built-in screen. */
    reportRuntimeError: () => fallback("error"),

    disable() {
      setDisabled(true);
      return fallback("disabled");
    },

    reset() {
      setDisabled(false);
      return fallback("idle");
    },
  };
}
