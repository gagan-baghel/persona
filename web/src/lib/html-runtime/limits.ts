// The bounds an html card or Tier 1 extension Web bundle runs within on the web (#4215, #22675,
// docs/assistant/assistant-views.md "Do not overstate execution-time limits"). Over any of them the runtime stops
// and shows why, with Retry; none is a hard quota on the browser tab, only on what the isolated runtime and the
// page's copy of its drawing may take.

import {
  WEB_BUNDLE_ACTION_BYTES_MOST, WEB_BUNDLE_FILE_BYTES_MOST, WEB_BUNDLE_FILES_MOST, WEB_BUNDLE_PAGE_BYTES_MOST,
  WEB_BUNDLE_PAYLOAD_BYTES_MOST, WEB_BUNDLE_QUERY_REQUEST_BYTES_MOST, WEB_BUNDLE_QUERY_RESPONSE_BYTES_MOST,
} from "../extension-wire";

/** One turn of the card's code (a script, an event handler, a timer): QuickJS's interrupt handler stops it past this. */
export const TURN_MS = 200;
/** Runtime the card's code may use in any BUDGET_WINDOW_MS. */
export const BUDGET_MS = 2000;
export const BUDGET_WINDOW_MS = 10_000;

/** The page pings the worker this often; no answer for STALL_MS and the worker is terminated from outside. */
export const PING_MS = 1000;
export const STALL_MS = 3000;

/** The card's heap and stack inside QuickJS. */
export const HEAP_BYTES = 32 * 1024 * 1024;
export const STACK_BYTES = 512 * 1024;

/** Timers the card may have waiting at once, how soon they may fire, and how often an animation frame comes. */
export const TIMERS_MOST = 32;
export const TIMER_MIN_MS = 16;
export const FRAME_MS = 33;

/** What the page draws for the card: elements and text nodes, text, CSS, operations per batch, batches a second. */
export const NODES_MOST = 4000;
export const TEXT_BYTES_MOST = 512 * 1024;
export const CSS_BYTES_MOST = 64 * 1024;
export const OPS_PER_BATCH_MOST = 5000;
export const BATCHES_PER_SECOND_MOST = 60;
/** One batch as the worker sends it (JSON). */
export const BATCH_BYTES_MOST = 2 * 1024 * 1024;

/** What the display frame may tell the page: events a second (more are dropped), and one message's size. */
export const FRAME_EVENTS_PER_SECOND_MOST = 120;
export const FRAME_MESSAGE_BYTES_MOST = 72 * 1024;

/** A canvas: each side and its area. An inline image (data: URL) on an img. */
export const CANVAS_SIDE_MOST = 4096;
export const CANVAS_AREA_MOST = 4096 * 4096;
export const IMAGE_BYTES_MOST = 256 * 1024;

/** Cards running at once: on a phone-width screen, on a wide one. The rest wait with a Run button. */
export const RUNNING_NARROW = 2;
export const RUNNING_WIDE = 4;
/** Off screen this long and the card is torn down; back on screen, it starts again from the beginning. */
export const HIDDEN_GRACE_MS = 1000;

// ── Runtime profiles (Assistant HTML chat cards vs Tier 1 extension Web bundles) ──

export type RuntimeProfile = "card" | "extension_web";

/** Bounds for a Tier 1 extension Web bundle page (larger than the 64 KB chat card limit while keeping strict guards). */
export const BUNDLE_HTML_BYTES_MOST = WEB_BUNDLE_FILE_BYTES_MOST;
export const BUNDLE_IMAGE_BYTES_MOST = Math.ceil(WEB_BUNDLE_FILE_BYTES_MOST / 3) * 4 + 64;
export const BUNDLE_ASSETS_BYTES_MOST = WEB_BUNDLE_PAYLOAD_BYTES_MOST;
export const BUNDLE_ASSETS_COUNT_MOST = WEB_BUNDLE_FILES_MOST;
export const BUNDLE_PAYLOAD_BYTES_MOST = WEB_BUNDLE_PAYLOAD_BYTES_MOST;
export const ACTION_BYTES_MOST = WEB_BUNDLE_ACTION_BYTES_MOST;
export const QUERY_REQUEST_BYTES_MOST = WEB_BUNDLE_QUERY_REQUEST_BYTES_MOST;
export const QUERY_RESPONSE_BYTES_MOST = WEB_BUNDLE_QUERY_RESPONSE_BYTES_MOST;

export interface SanitizerLimits {
  nodesMost: number;
  textBytesMost: number;
  cssBytesMost: number;
  opsPerBatchMost: number;
  imageBytesMost: number;
}

export interface RuntimeLimits extends SanitizerLimits {
  turnMs: number;
  budgetMs: number;
  budgetWindowMs: number;
  heapBytes: number;
  stackBytes: number;
  timersMost: number;
  timerMinMs: number;
  frameMs: number;
  batchesPerSecondMost: number;
  batchBytesMost: number;
  frameEventsPerSecondMost: number;
  htmlBytesMost: number;
}

/** Exact limits for Assistant HTML chat cards (unchanged). */
export const LIMITS_CARD: Readonly<RuntimeLimits> = Object.freeze({
  turnMs: TURN_MS,
  budgetMs: BUDGET_MS,
  budgetWindowMs: BUDGET_WINDOW_MS,
  heapBytes: HEAP_BYTES,
  stackBytes: STACK_BYTES,
  timersMost: TIMERS_MOST,
  timerMinMs: TIMER_MIN_MS,
  frameMs: FRAME_MS,
  nodesMost: NODES_MOST,
  textBytesMost: TEXT_BYTES_MOST,
  cssBytesMost: CSS_BYTES_MOST,
  opsPerBatchMost: OPS_PER_BATCH_MOST,
  batchesPerSecondMost: BATCHES_PER_SECOND_MOST,
  batchBytesMost: BATCH_BYTES_MOST,
  frameEventsPerSecondMost: FRAME_EVENTS_PER_SECOND_MOST,
  imageBytesMost: IMAGE_BYTES_MOST,
  htmlBytesMost: 64 * 1024,
});

/** Strictly bounded limits for Tier 1 extension Web bundle pages (hover, tile tables, verified local image sprites). */
export const LIMITS_EXTENSION_WEB: Readonly<RuntimeLimits> = Object.freeze({
  turnMs: 250,
  budgetMs: 4000,
  budgetWindowMs: BUDGET_WINDOW_MS,
  heapBytes: 64 * 1024 * 1024,
  stackBytes: STACK_BYTES,
  timersMost: 48,
  timerMinMs: TIMER_MIN_MS,
  frameMs: FRAME_MS,
  nodesMost: 8000,
  textBytesMost: WEB_BUNDLE_PAGE_BYTES_MOST,
  cssBytesMost: WEB_BUNDLE_PAGE_BYTES_MOST * 2,
  opsPerBatchMost: 10_000,
  batchesPerSecondMost: 90,
  batchBytesMost: BUNDLE_PAYLOAD_BYTES_MOST,
  frameEventsPerSecondMost: 180,
  imageBytesMost: BUNDLE_IMAGE_BYTES_MOST,
  htmlBytesMost: BUNDLE_HTML_BYTES_MOST,
});

export function runtimeLimits(profile: RuntimeProfile = "card"): Readonly<RuntimeLimits> {
  return profile === "extension_web" ? LIMITS_EXTENSION_WEB : LIMITS_CARD;
}
