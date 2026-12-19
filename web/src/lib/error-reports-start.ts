// Wires the page's error reporter (lib/error-reports.ts) to the hub: reports go to POST /api/v1/error-reports, and the
// hello's `features` say whether to send them at all. A frozen page (lib/freeze-watch.ts) uses the same gate, and the
// page's own timings (lib/web-telemetry.ts) the hello's `telemetry`, and its operations (lib/rum/rum.ts) `telemetry_rum`.
import { api, ApiError } from "./api";
import { ERROR_REPORTS_FEATURE, opCrumb, pathPattern, reportFreeze, setErrorContext, setFreezeDropListener, startErrorReports, type SendResult } from "./error-reports";
import { startFreezeWatch } from "./freeze-watch";
import { devModeSince, watchSockets } from "./dev-probe";
import type { ErrorReport } from "./extension-wire";
import { uuid } from "./format";
import { getState, subscribe } from "./store";

export async function sendErrorReports(reports: ErrorReport[]): Promise<SendResult> {
  try {
    const r = await api<{ enabled?: boolean }>("/error-reports", { method: "POST", json: { reports } });
    return { ok: true, enabled: r.enabled !== false };
  } catch (e) {
    return { ok: false, status: e instanceof ApiError ? e.status : 0 };
  }
}

export function startDiagnostics() {
  startErrorReports({
    send: sendErrorReports,
    subscribe,
    features: () => {
      const s = getState();
      return { online: s.conn === "online", features: s.features };
    },
    uuid,
  });

  // After the reporter, so a hello applies the feature before the watch starts and a buffered freeze can be queued.
  // A warning still in the queue when the feature turns off did not count: watch again if it comes back.
  const watchFreezes = startFreezeWatch({
    subscribe,
    enabled: () => getState().features.includes(ERROR_REPORTS_FEATURE),
    report: reportFreeze,
  });
  setFreezeDropListener(() => watchFreezes.rearm());

  // The page's own timings, only while the hello says `telemetry` (lib/web-telemetry.ts, loaded then and not before).
  let telemetry = false;
  const startTelemetry = () => {
    if (telemetry || !getState().features.includes("telemetry")) return;
    telemetry = true;
    void import("./web-telemetry")
      .then((m) =>
        m.startWebTelemetry({
          send: async (measures) => {
            const r = await api<{ enabled?: boolean }>("/telemetry/web", { method: "POST", json: { measures } });
            return r.enabled !== false;
          },
          enabled: () => getState().features.includes(m.TELEMETRY_FEATURE),
        }),
      )
      .catch(() => {});
  };
  startTelemetry();
  subscribe(startTelemetry);

  // The page's operations and traces, only while the hello says `telemetry_rum` (lib/rum/rum.ts, loaded then and not
  // before); stopped, with the fetch wrapper taken off, when a hello no longer says it.
  let rum: Promise<(() => void) | null> | null = null;
  const watchRum = () => {
    const on = getState().features.includes("telemetry_rum");
    if (on && !rum) {
      rum = import("./rum/rum-start").then((m) => m.startPageRum({ pathPattern, crumb: opCrumb, errorContext: setErrorContext })).catch(() => null);
    } else if (!on && rum) {
      const running = rum;
      rum = null;
      void running.then((stop) => stop?.());
    }
  };
  watchRum();
  subscribe(watchRum);

  // Developing Persona (docs/operations/developing-persona.md): wrap the socket before the app opens it and load the recorder.
  if (devModeSince()) {
    watchSockets();
    void import("./dev-mode").then((m) => m.startDevMode());
  }
}
