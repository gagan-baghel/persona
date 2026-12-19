// Shape check for the sign-in field before any request (UX review G3, round-2 finding 8): a typo or a foreign page is
// explained on the spot instead of being sent to the hub and reported as "link invalid or already used", which is the
// right message only for a link the hub actually rejected. A well-formed Persona sign-in link carries a NON-EMPTY
// `token` parameter (`<hub>/#token=jp_…` from Settings › Devices, or `?token=…`); bare credentials (the hub's master
// key is 48 hex chars, device/pairing tokens start `jd_`/`jp_` and are long) are accepted as before.

export type SignInInputCheck =
  | { kind: "ready"; value: string }
  | { kind: "malformed" }
  | { kind: "not_signin_link" };

// A bare credential pasted into the link field: long enough to be a token, no spaces or punctuation beyond _-.
const BARE_TOKEN = /^[A-Za-z0-9_-]{16,}$/;

/** The non-empty token carried by a URL's query or fragment (`?token=` / `#token=`), or "". */
function tokenOf(url: URL): string {
  const query = url.searchParams.get("token")?.trim() ?? "";
  if (query) return query;
  const hash = new URLSearchParams(url.hash.replace(/^#/, ""));
  return hash.get("token")?.trim() ?? "";
}

/** Whether the URL spells a `token` parameter at all (even an empty one). */
function hasTokenParam(url: URL): boolean {
  return url.searchParams.has("token") || new URLSearchParams(url.hash.replace(/^#/, "")).has("token");
}

export function checkSignInInput(raw: string): SignInInputCheck {
  const value = raw.trim();
  if (!value || /\s/.test(value)) return { kind: "malformed" };
  const scheme = /^([a-z][a-z0-9+.-]*):/i.exec(value)?.[1]?.toLowerCase();
  if (!scheme) {
    return BARE_TOKEN.test(value) ? { kind: "ready", value } : { kind: "malformed" };
  }
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return { kind: "malformed" };
  }
  if (scheme !== "http" && scheme !== "https" && scheme !== "persona") {
    return { kind: "malformed" };
  }
  // A Persona pairing link must carry its token too; a tokenless `persona://pair` is not a sign-in link.
  if (!hasTokenParam(url)) return { kind: "not_signin_link" };
  // An empty `#token=` / `?token=` is a broken link, not a foreign page.
  return tokenOf(url) ? { kind: "ready", value } : { kind: "malformed" };
}
