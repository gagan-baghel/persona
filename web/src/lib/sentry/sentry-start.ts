// The Sentry SDK in the web app (docs/web/web.md "Sentry SDK"): lib/error-reports-start.ts loads this chunk only while
// the hello's `features` has `telemetry_sdk`, after the first screen, and stops it when a hello no longer says it. The
// SDK posts its envelopes through the app's own API client to the Persona server (POST /api/v1/telemetry/envelope,
// docs/protocol/protocol.md "Sentry SDK envelopes"), which forwards them to the operator's Sentry-compatible backend:
// the page has neither its address nor its key, only a placeholder DSN the server drops.
//
// It traces page loads, navigations, the app's own API requests (with `traceparent`, so the server continues the same
// trace), Web Vitals, interactions (INP), long tasks and long animation frames, at the server's own trace ratio. It
// takes the page's errors from lib/error-hook.ts's listeners (lib/error-reports.ts hands them over while it runs), so
// they are reported once, here, and not to the server's error reports. An error also sends the masked replay of the
// minute before it (lib/sentry/sentry-replay.ts, its own chunk). Where the hub's Document-Policy allows the JS
// Self-Profiling API (Chromium), it profiles the page while a sampled trace runs. Everything passes lib/sentry/scrub.ts
// first.
// Never throws.
import {
  addBreadcrumb,
  breadcrumbsIntegration,
  browserProfilingIntegration,
  browserSessionIntegration,
  browserTracingIntegration,
  captureException,
  close,
  createTransport,
  dedupeIntegration,
  eventFiltersIntegration,
  functionToStringIntegration,
  init,
  linkedErrorsIntegration,
  type BrowserOptions,
  type SeverityLevel,
} from "@sentry/react";
import { registeredModules } from "../../core/module-host";
import { api, ApiError } from "../api";
import { BASE, stripBase } from "../base";
import { parse } from "../router";
import { entryBuild, pageType, regionOf, testidOp } from "../rum/names";
import { scrubBreadcrumb, scrubEnvelope, scrubEvent, scrubSpan, type Scrubbers } from "./scrub";

export const SDK_FEATURE = "telemetry_sdk";
/** The forwarding route, under the API (api() adds /api/v1). */
export const TUNNEL_PATH = "/telemetry/envelope";
/** A DSN the SDK needs in order to start; the Persona server drops it from every envelope and uses the backend's. */
export const PLACEHOLDER_DSN = "https://web@persona.invalid/1";
/** The page's own reports are no request of the app's. */
const OWN_REPORTS = /\/api\/v1\/(?:telemetry\/|error-reports)/;
/** A body this big or smaller may go with keepalive as the page is hidden (the browser's limit is 64 KB in all). */
const KEEPALIVE_MOST = 60_000;
/** A body bigger than this goes gzipped (Content-Encoding: gzip, which the server takes). */
const GZIP_FROM = 16_384;
/** The items whose payload the transport scrubs itself (scrub.ts scrubEnvelope): replay recordings and profiles. */
const SCRUBBED_ITEMS = /"type":"(?:replay_recording|profile_chunk|profile)"/;

/** What the transport sends for an envelope: replay recordings scrubbed, and gzipped when it is big; null: not sent. */
async function prepared(body: string | Uint8Array, s: Scrubbers): Promise<{ body: BodyInit; size: number; gzip: boolean } | null> {
  let bytes: Uint8Array;
  if (typeof body === "string") {
    const text = SCRUBBED_ITEMS.test(body) ? scrubEnvelope(body, s) : body;
    if (text === null) return null;
    bytes = new TextEncoder().encode(text);
  } else {
    // a binary envelope is one with a compressed recording, which cannot be scrubbed: never sent
    if (SCRUBBED_ITEMS.test(new TextDecoder().decode(body))) return null;
    bytes = body;
  }
  if (bytes.length > GZIP_FROM && typeof CompressionStream === "function") {
    const gz = await new Response(new Blob([bytes as BlobPart]).stream().pipeThrough(new CompressionStream("gzip"))).arrayBuffer();
    return { body: gz, size: gz.byteLength, gzip: true };
  }
  return { body: bytes as BodyInit, size: bytes.length, gzip: false };
}

/** What the page hands the SDK: the error reporter's scrubbing (passed in so this chunk shares none of its code). */
export interface SentryDeps {
  pathPattern(path: string): string;
  scrubText(text: string): string;
}

/** The running SDK: where the page's errors and its operations' breadcrumbs go, and how to stop it. */
export interface SentryHandle {
  capture(error: unknown, how: { mechanism?: string; level?: SeverityLevel; componentStack?: string | null }): void;
  crumb(category: string, message: string, level: SeverityLevel): void;
  stop(): void;
}

function escapeRegExp(s: string): string {
  return s.replace(/[.*+?^${}()|[\]\\]/g, "\\$&");
}

/** A page's type from a URL or a path, as lib/rum/ names it. */
function pageOf(url: string): string {
  try {
    const u = new URL(url, location.href);
    const search = u.search.replace(/^\?/, "");
    return pageType(parse(stripBase(u.pathname), search, u.hash), search, registeredModules().map((m) => m.id));
  } catch {
    return "other";
  }
}

/** The SDK's transport: each envelope through api(), which carries the device's credentials; the server's 429 and its
 *  Retry-After back off the SDK, and `{"enabled": false}` stops it. */
function apiTransport(off: () => void, s: Scrubbers): NonNullable<BrowserOptions["transport"]> {
  return (options) =>
    createTransport(options, async ({ body }) => {
      const out = await prepared(body, s).catch(() => null);
      if (!out) return { statusCode: 200 }; // dropped on purpose: the SDK must not try it again
      try {
        const r = await api<{ enabled?: boolean }>(TUNNEL_PATH, {
          method: "POST",
          body: out.body,
          headers: out.gzip ? { "Content-Type": "text/plain;charset=UTF-8", "Content-Encoding": "gzip" } : { "Content-Type": "text/plain;charset=UTF-8" },
          keepalive: out.size <= KEEPALIVE_MOST,
        });
        if (r?.enabled === false) off();
        return { statusCode: 200 };
      } catch (e) {
        if (!(e instanceof ApiError)) throw e; // no answer: the SDK counts it as a network error
        return { statusCode: e.status, headers: { "retry-after": e.retryAfter === undefined ? null : String(e.retryAfter), "x-sentry-rate-limits": null } };
      }
    });
}

/** The share of traces the Persona server keeps of those it starts (its answer's trace_ratio); 0 while it sends none. */
async function traceRatio(): Promise<number> {
  try {
    const r = await api<{ enabled?: boolean; trace_ratio?: number }>("/telemetry/web", { method: "POST", json: { spans: [] } });
    const ratio = r?.trace_ratio;
    return r?.enabled !== false && typeof ratio === "number" && ratio >= 0 && ratio <= 1 ? ratio : 0;
  } catch {
    return 0;
  }
}

/** Starts the SDK; null when it cannot start. */
export async function startSentry(deps: SentryDeps): Promise<SentryHandle | null> {
  try {
    const ratio = await traceRatio();
    const scrubbers: Scrubbers = {
      pathPattern: deps.pathPattern,
      scrubText: deps.scrubText,
      page: pageOf,
      control: (el) => testidOp(el) ?? regionOf(el),
      origin: location.origin,
      base: BASE,
    };
    const build = entryBuild(Array.from(document.querySelectorAll<HTMLScriptElement>('script[type="module"][src]'), (s) => s.src), location.href);
    let stopped = false;
    const stop = () => {
      if (stopped) return;
      stopped = true;
      void close(2_000).catch(() => {});
    };
    init({
      dsn: PLACEHOLDER_DSN,
      tunnel: `${BASE}/api/v1${TUNNEL_PATH}`,
      transport: apiTransport(stop, scrubbers),
      release: build ? `persona-web@${build}` : undefined,
      environment: "production",
      // nothing about the user, their cookies, headers, bodies or queries
      dataCollection: { userInfo: false, cookies: false, httpHeaders: false, httpBodies: [], urlQueryParams: false, graphQL: { document: false, variables: false }, genAI: { inputs: false, outputs: false } },
      defaultIntegrations: false,
      integrations: [
        eventFiltersIntegration(),
        functionToStringIntegration(),
        linkedErrorsIntegration(),
        dedupeIntegration(),
        breadcrumbsIntegration({ dom: true, fetch: true, xhr: true, history: true, sentry: false }),
        browserSessionIntegration(),
        // the JS Self-Profiling API, where the hub's Document-Policy allows it (Chromium); off by itself elsewhere
        browserProfilingIntegration(),
        browserTracingIntegration({
          beforeStartSpan: (options) => ({ ...options, name: pageOf(location.href) }),
          shouldCreateSpanForRequest: (url) => !OWN_REPORTS.test(url),
          enableInp: true,
          enableLongTask: true,
          enableLongAnimationFrame: true,
          ignoreResourceSpans: ["resource.img", "resource.other", "resource.media"],
          linkPreviousTrace: "in-memory",
        }),
      ],
      tracesSampleRate: ratio,
      // replay on error only (lib/sentry/sentry-replay.ts): never a whole session
      replaysSessionSampleRate: 0,
      replaysOnErrorSampleRate: 1,
      // profiles while a sampled trace runs (page loads, navigations, interactions), sent as profile chunks
      profileSessionSampleRate: 1,
      profileLifecycle: "trace",
      tracePropagationTargets: [new RegExp(`^${escapeRegExp(BASE)}/api/v1/(?!telemetry/|error-reports)`)],
      propagateTraceparent: true,
      maxBreadcrumbs: 50,
      beforeBreadcrumb: (crumb, hint) => scrubBreadcrumb(crumb, hint, scrubbers),
      beforeSend: (event) => scrubEvent(event, scrubbers),
      beforeSendSpan: (span) => scrubSpan(span, scrubbers),
    });
    // the replay's own chunk, once the SDK runs
    void import("./sentry-replay")
      .then((m) => {
        if (!stopped) m.addReplay(scrubbers);
      })
      .catch(() => {});
    return {
      capture(error, how) {
        if (stopped) return;
        try {
          captureException(error, {
            mechanism: { type: how.mechanism ?? "generic", handled: false },
            captureContext: { level: how.level ?? "error", contexts: how.componentStack ? { react: { componentStack: how.componentStack } } : undefined },
          });
        } catch {
          // an error report is never worth an error
        }
      },
      crumb(category, message, level) {
        if (!stopped) addBreadcrumb({ category, message, level });
      },
      stop,
    };
  } catch {
    return null;
  }
}
