// What the Sentry SDK's spans say of the page's link (docs/web/web.md "Sentry SDK"), for lib/sentry/sentry-start.ts:
//
//  - the connection, as navigator.connection and navigator.onLine say when a request or a trace's root span starts
//    (the SDK itself puts the effective type and RTT on page loads and navigations only);
//  - a request's sizes from the browser's resource timing: what came over the wire (`http.response.size`), the body as
//    sent (`http.response.body.size`, gzipped when it was) and as decoded (`http.response.body.decoded_size`), and
//    where it came from (`http.response_delivery_type`). The SDK reads only Content-Length, which a gzipped answer
//    does not have, and takes resource timing for its request spans' times only;
//  - two of a response's headers: how it was encoded, and the Persona server's request id (the same id as its own log
//    lines for that request).
//
// Numbers and closed sets only; never a host, an address, a header's other values or a body. Never throws.

/** Response headers a request span carries, as `http.response.header.<name>`. */
export const SPAN_RESPONSE_HEADERS = ["content-encoding", "x-request-id"];
/** Resource timing entries kept to find a request's sizes: the page's latest requests. */
const KEPT = 300;

type Attrs = Record<string, string | number | boolean>;

interface Connection {
  type?: string;
  effectiveType?: string;
  rtt?: number;
  downlink?: number;
  saveData?: boolean;
}

/** The connection now, under the SDK's own names for it (`network.connection.*`) and `network.online`. */
export function connectionAttributes(nav: { onLine?: boolean; connection?: unknown } | undefined = typeof navigator === "undefined" ? undefined : navigator): Attrs {
  const out: Attrs = {};
  if (!nav) return out;
  out["network.online"] = nav.onLine !== false;
  const c = nav.connection as Connection | undefined;
  if (!c || typeof c !== "object") return out;
  if (typeof c.effectiveType === "string" && /^(?:slow-2g|[234]g)$/.test(c.effectiveType)) out["network.connection.effective_type"] = c.effectiveType;
  if (typeof c.type === "string" && /^[a-z]{2,10}$/.test(c.type)) out["network.connection.type"] = c.type;
  if (typeof c.rtt === "number" && Number.isFinite(c.rtt)) out["network.connection.rtt"] = c.rtt;
  if (typeof c.downlink === "number" && Number.isFinite(c.downlink)) out["network.connection.downlink"] = c.downlink;
  if (typeof c.saveData === "boolean") out["network.connection.save_data"] = c.saveData;
  return out;
}

/** A response's kept headers as span attributes. */
export function responseHeaderAttributes(headers: { get(name: string): string | null } | undefined): Attrs {
  const out: Attrs = {};
  for (const name of SPAN_RESPONSE_HEADERS) {
    const v = headers?.get(name);
    // a header value of a word or an id: never a sentence, a URL or a list of anything
    if (v && /^[A-Za-z0-9._-]{1,64}$/.test(v)) out[`http.response.header.${name.replace(/-/g, "_")}`] = v;
  }
  return out;
}

interface ResourceEntry {
  name: string;
  initiatorType: string;
  startTime: number;
  fetchStart: number;
  transferSize?: number;
  encodedBodySize?: number;
  decodedBodySize?: number;
  deliveryType?: string;
}

/** The page's latest fetch and XHR resource timings, to look a request span's sizes up by its URL and start. */
export class ResourceSizes {
  private entries: ResourceEntry[] = [];
  private observer: PerformanceObserver | null = null;

  constructor(private timeOrigin = typeof performance === "undefined" ? 0 : performance.timeOrigin) {
    if (typeof PerformanceObserver === "undefined") return;
    try {
      this.observer = new PerformanceObserver((list) => this.add(list.getEntries() as unknown as ResourceEntry[]));
      this.observer.observe({ type: "resource", buffered: true });
    } catch {
      this.observer = null;
    }
  }

  add(entries: ResourceEntry[]) {
    for (const e of entries) if (e.initiatorType === "fetch" || e.initiatorType === "xmlhttprequest") this.entries.push(e);
    if (this.entries.length > KEPT) this.entries.splice(0, this.entries.length - KEPT);
  }

  /** The sizes of the request to `url` (absolute) that started nearest `startMs` (Unix milliseconds), within 100 ms. */
  sizes(url: string, startMs: number): Attrs {
    let best: ResourceEntry | null = null;
    let gap = 100;
    for (const e of this.entries) {
      if (e.name !== url) continue;
      const d = Math.abs(this.timeOrigin + (e.fetchStart || e.startTime) - startMs);
      if (d <= gap) {
        best = e;
        gap = d;
      }
    }
    if (!best) return {};
    const out: Attrs = {};
    const n = (v: number | undefined) => typeof v === "number" && Number.isFinite(v) && v >= 0;
    if (n(best.transferSize)) out["http.response.size"] = best.transferSize!;
    if (n(best.encodedBodySize)) out["http.response.body.size"] = best.encodedBodySize!;
    if (n(best.decodedBodySize)) out["http.response.body.decoded_size"] = best.decodedBodySize!;
    out["http.response_delivery_type"] = best.deliveryType || "network";
    return out;
  }

  /** A request span's attributes with its sizes added, when its entry is found (StreamedSpan's attributes, start). */
  fill(attrs: Record<string, unknown>, startSeconds: number, origin: string) {
    const url = typeof attrs["url.full"] === "string" ? (attrs["url.full"] as string) : "";
    if (attrs["sentry.op"] !== "http.client" || !url) return;
    let abs: string;
    try {
      abs = new URL(url, origin).href;
    } catch {
      return;
    }
    const fetchStart = typeof attrs["http.request.fetch_start"] === "number" ? (attrs["http.request.fetch_start"] as number) : startSeconds;
    const found = this.sizes(abs, fetchStart * 1000);
    // Content-Length, where there was one, is the same as the encoded body; it stays as the SDK put it
    if ("http.response.body.size" in attrs) delete found["http.response.body.size"];
    Object.assign(attrs, found);
  }

  stop() {
    this.observer?.disconnect();
    this.observer = null;
    this.entries = [];
  }
}
