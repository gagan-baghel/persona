// W3C Trace Context for the page's operations (lib/rum/rum.ts): random lowercase hex ids, never all zero, and the
// `traceparent` the page's own requests carry so the Persona server can continue the trace.

function randomHex(bytes: number, fill: (a: Uint8Array) => void): string {
  const a = new Uint8Array(bytes);
  for (;;) {
    fill(a);
    if (a.some((b) => b !== 0)) return Array.from(a, (b) => b.toString(16).padStart(2, "0")).join("");
  }
}

const cryptoFill = (a: Uint8Array) => {
  crypto.getRandomValues(a);
};

/** A trace id: 32 hex characters. */
export function newTraceId(fill: (a: Uint8Array) => void = cryptoFill): string {
  return randomHex(16, fill);
}

/** A span id: 16 hex characters. */
export function newSpanId(fill: (a: Uint8Array) => void = cryptoFill): string {
  return randomHex(8, fill);
}

/** The `traceparent` header (version 00) for a span of a trace. */
export function traceparent(trace: string, span: string, sampled: boolean): string {
  return `00-${trace}-${span}-${sampled ? "01" : "00"}`;
}
