/** Test helper producing deterministic short-lived signed URLs for `POST /api/v1/auth/url-sign`. */
export function mockUrlSignResponse(init?: { json?: unknown; body?: BodyInit | null }): { urls: string[]; expires_at: string } {
  const raw = init?.json ?? (typeof init?.body === "string" ? JSON.parse(init.body) : {});
  const urls = Array.isArray((raw as { urls?: unknown }).urls)
    ? ((raw as { urls: string[] }).urls).map((u) => `${u}${u.includes("?") ? "&" : "?"}sig=v1.test`)
    : [];
  return { urls, expires_at: new Date(Date.now() + 300_000).toISOString() };
}

/** `fetch` stub answering `POST /api/v1/auth/url-sign` with deterministic short-lived signed URLs. */
export function mockUrlSignFetch(fallback?: typeof fetch): typeof fetch {
  return (async (input: RequestInfo | URL, init?: RequestInit) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url.endsWith("/api/v1/auth/url-sign")) {
      return new Response(JSON.stringify(mockUrlSignResponse(init)), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      });
    }
    if (fallback) return init === undefined ? fallback(input) : fallback(input, init);
    return new Response("{}", { status: 404 });
  }) as typeof fetch;
}
