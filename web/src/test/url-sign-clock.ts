/**
 * Test helper signing like the hub (#29512): every `POST /api/v1/auth/url-sign` answer carries new numbered signatures
 * (`sig=v1.s1`, `v1.s2`, …) that expire `ttlMs` after the clock at signing (a faked `Date` moves them), so a test can tell
 * an older URL from a newer one and ask whether the one on screen has expired.
 */
export function expiringUrlSign(ttlMs = 5 * 60_000) {
  let n = 0;
  const expiry = new Map<string, number>();
  const fetchStub = (async (input: RequestInfo | URL, init?: RequestInit & { json?: unknown }) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (!url.endsWith("/api/v1/auth/url-sign")) return new Response("{}", { status: 404 });
    const raw = (init?.json ?? (typeof init?.body === "string" ? JSON.parse(init.body) : {})) as { urls?: string[] };
    const expiresAt = Date.now() + ttlMs;
    const urls = (raw.urls ?? []).map((u) => {
      const sig = `v1.s${++n}`;
      expiry.set(sig, expiresAt);
      return `${u}${u.includes("?") ? "&" : "?"}sig=${sig}`;
    });
    return new Response(JSON.stringify({ urls, expires_at: new Date(expiresAt).toISOString() }), {
      status: 200,
      headers: { "Content-Type": "application/json" },
    });
  }) as typeof fetch;
  const sigOf = (src: string | null | undefined) => (src ? new URL(src, "http://hub.test").searchParams.get("sig") ?? "" : "");
  return {
    fetch: fetchStub,
    /** The signature in a URL ("" without one). */
    sigOf,
    /** How many signatures were made. */
    signed: () => n,
    /** Whether the URL's signature has expired by now (an unknown or missing one counts as expired). */
    expired: (src: string | null | undefined) => (expiry.get(sigOf(src)) ?? -Infinity) <= Date.now(),
  };
}

/**
 * The steps that put an expired URL back on screen before #29512, for a picture drawn by `render(both)`: the first copy
 * alone; past its URL's refresh point a second copy of the same file beside it (it signs the file again) and the first
 * drawn again while that newer URL is fresh; then, once the first URL has expired and the newer one is past its own
 * refresh point, the first copy alone again. Returns the URL the first copy showed after each of the three steps.
 */
export async function acrossExpiry(opts: {
  render: (both: boolean) => Promise<void>;
  shown: () => string | null | undefined;
  advance: (ms: number) => void;
  ttlMs?: number;
}): Promise<[string | null | undefined, string | null | undefined, string | null | undefined]> {
  const ttl = opts.ttlMs ?? 5 * 60_000;
  await opts.render(false);
  const first = opts.shown();
  opts.advance(ttl * 0.6); // past the first URL's refresh point (half its life), not expired
  await opts.render(true); // the second copy signs the file again
  await opts.render(true); // the first copy draws again while that newer URL is fresh
  const middle = opts.shown();
  opts.advance(ttl * 0.6); // the first URL expired; the newer one past its refresh point
  await opts.render(false); // the first copy draws again (a status dot, a count, a route change…)
  return [first, middle, opts.shown()];
}
