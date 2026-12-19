// The Persona-only session filter's state for one computer, shared by the Management tab switch
// (PersonaSessionFilter) and the Work tab filter chip (PersonaSessionFilterChip). It reads and writes
// /api/v1/machines/{mid}/persona-session-filter, scopes live event refreshes to the matching computer (or manager on
// legacy events), and falls back to the legacy manager-wide route when an older hub answers 404/405. The machine
// route may carry the node's hidden/total session counts for the Work chip.
import { useCallback, useEffect, useRef, useState } from "react";
import { ApiError, api, errorText, enc } from "../../lib/api";
import { defaultManager, messageManager, withManager } from "../../lib/manager-choice";
import { onHello, onHubEvent } from "../../lib/store";
import { toast } from "../../ui/atoms";
import { t } from "../../i18n";

const LEGACY_PATH = "/machines/persona-session-filter";

// While the chip is mounted and the page is visible, re-read the count at most this often. Session events and
// focus/visibility also trigger a (debounced) refresh; the poll is the bounded backstop for hidden-count changes
// that do not produce a visible-list push on the node.
const COUNT_POLL_MS = 30_000;
const COUNT_REFRESH_DEBOUNCE_MS = 500;

export type PersonaFilterScope = "machine" | "hub";
export type PersonaFilterSource = "machine" | "default";

export interface PersonaFilterValue {
  scope: PersonaFilterScope;
  on: boolean;
  /** Machine route: where the effective switch came from. */
  source?: PersonaFilterSource;
  /** Legacy hub-wide route: whether the default was ever saved. */
  configured?: boolean;
  /** Machine route only: sessions the node's inventory hides under the filter (newer nodes). */
  hiddenCount?: number;
  totalCount?: number;
}

interface MachineFilterState {
  on: boolean;
  source: PersonaFilterSource;
  hidden_count?: number;
  total_count?: number;
}

interface LegacyFilterState {
  on: boolean;
  configured: boolean;
}

function isMissingRoute(e: unknown): boolean {
  return e instanceof ApiError && (e.status === 404 || e.status === 405);
}

export function usePersonaSessionFilter(machineID: string, manager?: string) {
  const [value, setValue] = useState<PersonaFilterValue | null>(null);
  // null while no mutation is in flight (the switch shows the loaded value); a boolean is the pending switch target.
  const [pending, setPending] = useState<boolean | null>(null);
  const [error, setError] = useState("");
  const [retry, setRetry] = useState(0);
  const refresh = useCallback(() => setRetry((attempt) => attempt + 1), []);

  const machinePath = `/machines/${enc(machineID)}/persona-session-filter`;
  const legacyPath = withManager(LEGACY_PATH, manager);
  const currentTarget = useRef("");
  currentTarget.current = `${machinePath}\0${legacyPath}`;
  // The bounded poll is only meaningful for the machine route while the filter is on; event-driven refreshes
  // (filter events, session hints, focus/visibility) still run for every scope.
  const pollActiveRef = useRef(false);
  pollActiveRef.current = value?.scope === "machine" && value.on === true;

  useEffect(() => {
    setValue(null);
    setPending(null);
    setError("");
  }, [machinePath, legacyPath]);

  useEffect(() => {
    const offEvent = onHubEvent("persona_session_filter", (msg) => {
      const eventMachine = typeof msg?.machine_id === "string" ? msg.machine_id : "";
      if (eventMachine) {
        if (eventMachine === machineID) refresh();
        return;
      }
      if (messageManager(msg) === (manager || defaultManager())) refresh();
    });
    const offHello = onHello(refresh);
    return () => {
      offEvent();
      offHello();
    };
  }, [machineID, manager, refresh]);

  // Keep the hidden count fresh while the view is open: session-list change hints, window focus / tab visibility,
  // and a bounded visible-only poll. Bursts (a list refresh emits several hints) are debounced.
  useEffect(() => {
    let debounce: ReturnType<typeof setTimeout> | undefined;
    const schedule = () => {
      if (debounce) clearTimeout(debounce);
      debounce = setTimeout(() => refresh(), COUNT_REFRESH_DEBOUNCE_MS);
    };
    const onVisible = () => {
      if (document.visibilityState === "visible") schedule();
    };
    const offSessions = onHubEvent("sessions_list", schedule);
    document.addEventListener("visibilitychange", onVisible);
    window.addEventListener("focus", schedule);
    const poll = setInterval(() => {
      if (document.visibilityState === "visible" && pollActiveRef.current) refresh();
    }, COUNT_POLL_MS);
    return () => {
      offSessions();
      document.removeEventListener("visibilitychange", onVisible);
      window.removeEventListener("focus", schedule);
      clearInterval(poll);
      if (debounce) clearTimeout(debounce);
    };
  }, [refresh]);

  useEffect(() => {
    if (pending !== null) return;
    const controller = new AbortController();
    api<MachineFilterState>(machinePath, { signal: controller.signal })
      .then((state) => {
        if (controller.signal.aborted) return;
        setValue({
          scope: "machine",
          on: state.on,
          source: state.source,
          hiddenCount: state.hidden_count,
          totalCount: state.total_count,
        });
        setError("");
      })
      .catch((e) => {
        if (controller.signal.aborted) return;
        if (!isMissingRoute(e)) {
          setValue(null);
          setError(errorText(e));
          return;
        }
        // Older hubs and managers expose only the manager-wide route; fall back and keep its hub-wide explanation.
        api<LegacyFilterState>(legacyPath, { signal: controller.signal })
          .then((state) => {
            if (controller.signal.aborted) return;
            setValue({ scope: "hub", on: state.on, configured: state.configured });
            setError("");
          })
          .catch((legacyErr) => {
            if (controller.signal.aborted) return;
            // Hubs and managers from before either setting have neither route.
            setValue(null);
            setError(isMissingRoute(legacyErr) ? "" : errorText(legacyErr));
          });
      });
    return () => controller.abort();
  }, [machinePath, legacyPath, retry, pending]);

  const change = useCallback(
    async (on: boolean) => {
      if (!value) return;
      const target = currentTarget.current;
      const scope = value.scope;
      setPending(on);
      try {
        if (scope === "machine") {
          const next = await api<MachineFilterState>(machinePath, { method: "PUT", json: { on } });
          if (currentTarget.current === target) {
            setValue({
              scope: "machine",
              on: next.on,
              source: next.source,
              hiddenCount: next.hidden_count,
              totalCount: next.total_count,
            });
          }
        } else {
          const next = await api<LegacyFilterState>(legacyPath, { method: "PUT", json: { on } });
          if (currentTarget.current === target) {
            setValue({ scope: "hub", on: next.on, configured: next.configured });
          }
        }
      } catch (e) {
        toast(t("machines-machinedetail.persona_sessions_save_failed", { error: errorText(e) }), "error");
      } finally {
        if (currentTarget.current === target) setPending(null);
      }
    },
    [value, machinePath, legacyPath],
  );

  return { value, pending, error, retry, refresh, change };
}
