// Public assistant identity for the signed-out web page (server/internal/hub/signin_identity.go):
// reads the server-injected #persona-signin-identity JSON synchronously on first paint so there is no
// Persona-to-look flash, refreshes live from GET /api/v1/auth/identity (important after an in-app
// sign-out or a cached service-worker shell), and keeps document.title + favicons aligned while signed out.
// Imported only by the lazy Login and PasswordLogin chunks so FIRST_SCREEN_BUDGET is untouched.
import { useEffect, useState } from "react";
import { setFaviconBadge, setFaviconBase } from "./attention-signals";
import { BASE } from "./base";
import { BUILTIN_PERSONA } from "./persona";
import type { Pair } from "../ui/look";

export interface SignInIdentity {
  assistant_name: string;
  look_id: string;
  look_rev?: string;
  avatar_light?: string;
  avatar_dark?: string;
  accent?: Pair;
}

export const DEFAULT_SIGNIN_IDENTITY: SignInIdentity = {
  assistant_name: "Persona",
  look_id: BUILTIN_PERSONA,
};

const BOOT_ELEMENT_ID = "persona-signin-identity";
const CACHE_KEY = "persona.signin-identity";
const HEX = /^#[0-9a-f]{6}$/i;

export function isDefaultSignInBranding(id: SignInIdentity | null): boolean {
  if (!id) return false;
  return (!id.look_id || id.look_id === BUILTIN_PERSONA) && (!id.assistant_name || id.assistant_name === "Persona");
}

/** Resolves a server-returned avatar path onto the current hub base while rejecting external or unsafe URLs. */
export function resolveSignInAvatarURL(raw: unknown): string {
  if (typeof raw !== "string") return "";
  const s = raw.trim();
  if (!s || s.startsWith("//") || /^[a-zA-Z][a-zA-Z0-9+.-]*:/.test(s)) return "";
  if (s.startsWith("/api/")) {
    if (BASE && !s.startsWith(`${BASE}/`)) return `${BASE}${s}`;
    return s;
  }
  if (s.startsWith("api/")) return `${BASE}/${s}`;
  if (BASE && s.startsWith(`${BASE}/api/`)) return s;
  return "";
}

function parseAccent(raw: unknown): Pair | undefined {
  if (!raw || typeof raw !== "object") return undefined;
  const obj = raw as { light?: unknown; dark?: unknown };
  const l = typeof obj.light === "string" && HEX.test(obj.light) ? obj.light.toLowerCase() : "";
  const d = typeof obj.dark === "string" && HEX.test(obj.dark) ? obj.dark.toLowerCase() : "";
  if (!l && !d) return undefined;
  return { light: l || d, dark: d || l };
}

export function parseSignInIdentity(raw: unknown): SignInIdentity | null {
  if (!raw || typeof raw !== "object") return null;
  const obj = raw as Record<string, unknown>;
  const name = typeof obj.assistant_name === "string" ? obj.assistant_name.trim() : "";
  const lookId = typeof obj.look_id === "string" ? obj.look_id.trim() : "";
  if (!name && !lookId) return null;
  const out: SignInIdentity = {
    assistant_name: name || "Persona",
    look_id: lookId || BUILTIN_PERSONA,
  };
  if (out.look_id !== BUILTIN_PERSONA) {
    const rev = typeof obj.look_rev === "string" ? obj.look_rev.trim() : "";
    const light = resolveSignInAvatarURL(obj.avatar_light);
    const dark = resolveSignInAvatarURL(obj.avatar_dark) || light;
    if (rev && light) {
      out.look_rev = rev;
      out.avatar_light = light;
      out.avatar_dark = dark;
    } else {
      out.look_id = BUILTIN_PERSONA;
    }
    const accent = parseAccent(obj.accent);
    if (accent) out.accent = accent;
  }
  return out;
}

export function readBootSignInIdentity(doc: Document | undefined = typeof document === "undefined" ? undefined : document): SignInIdentity | null {
  const el = doc?.getElementById(BOOT_ELEMENT_ID);
  if (!el?.textContent) return null;
  try {
    return parseSignInIdentity(JSON.parse(el.textContent));
  } catch {
    return null;
  }
}

export function readCachedSignInIdentity(): SignInIdentity | null {
  try {
    const raw = localStorage.getItem(CACHE_KEY);
    if (!raw) return null;
    return parseSignInIdentity(JSON.parse(raw));
  } catch {
    return null;
  }
}

export function saveCachedSignInIdentity(id: SignInIdentity): void {
  try {
    localStorage.setItem(CACHE_KEY, JSON.stringify(id));
  } catch {
    // private mode or storage quota
  }
}

export async function fetchSignInIdentity(signal?: AbortSignal): Promise<SignInIdentity | null> {
  const response = await fetch(`${BASE}/api/v1/auth/identity`, {
    method: "GET",
    cache: "no-store",
    credentials: "omit",
    redirect: "error",
    signal,
  });
  if (!response.ok) return null;
  const data = (await response.json()) as unknown;
  return parseSignInIdentity(data);
}

/** Keeps the browser tab title and favicon aligned with the signed-out assistant identity. */
export function applySignInDocumentIdentity(id: SignInIdentity, doc: Document | undefined = typeof document === "undefined" ? undefined : document): void {
  if (!doc) return;
  const title = id.assistant_name || "Persona";
  if (doc.title !== title) doc.title = title;
  setFaviconBadge(0);
  if (id.look_id !== BUILTIN_PERSONA && id.avatar_light) {
    setFaviconBase({ light: id.avatar_light, dark: id.avatar_dark || id.avatar_light });
  } else {
    setFaviconBase(null);
  }
}

export interface SignInIdentityState {
  identity: SignInIdentity | null;
  ready: boolean;
}

/**
 * Loads the signed-out assistant identity with zero brand flash:
 * 1. Synchronous server-injected #persona-signin-identity (authoritative on first load).
 * 2. Cached localStorage identity when no server tag is present (dev server / offline shell).
 * 3. Live GET /api/v1/auth/identity refresh so in-app sign-outs and look changes stay current.
 */
export function useSignInIdentity(fetchLive = true): SignInIdentityState {
  const [state, setState] = useState<SignInIdentityState>(() => {
    const boot = readBootSignInIdentity();
    if (boot) return { identity: boot, ready: true };
    const cached = readCachedSignInIdentity();
    if (cached) return { identity: cached, ready: true };
    if (!fetchLive) return { identity: DEFAULT_SIGNIN_IDENTITY, ready: true };
    return { identity: null, ready: false };
  });

  useEffect(() => {
    if (state.ready && state.identity) {
      applySignInDocumentIdentity(state.identity);
    }
  }, [state.ready, state.identity]);

  useEffect(() => {
    if (!fetchLive) return;
    let live = true;
    const controller = new AbortController();
    fetchSignInIdentity(controller.signal)
      .then((next) => {
        if (!live) return;
        if (next) {
          saveCachedSignInIdentity(next);
          setState({ identity: next, ready: true });
        } else {
          setState((prev) => (prev.ready ? prev : { identity: DEFAULT_SIGNIN_IDENTITY, ready: true }));
        }
      })
      .catch(() => {
        if (!live) return;
        setState((prev) => (prev.ready ? prev : { identity: DEFAULT_SIGNIN_IDENTITY, ready: true }));
      });
    return () => {
      live = false;
      controller.abort();
    };
  }, [fetchLive]);

  return state;
}
