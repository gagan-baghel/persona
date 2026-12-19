// The readers extension-ui.ts and extension-ui-v6.ts both use, in a module of their own so that neither imports the
// other's values (extension-ui.ts re-exports isHttps, which the views import from there).
import type { UIAction, UIPush } from "./extension-ui";
import type { CopyAction } from "./extension-wire";

export const isObject = (v: unknown): v is Record<string, unknown> => typeof v === "object" && v !== null && !Array.isArray(v);
const isExprValue = (v: unknown): boolean => isObject(v) && Array.isArray(v.$expr) && Object.keys(v).length === 1;
const runeLen = (s: string) => Array.from(s).length;

function hasCtrlOrSpace(url: string): boolean {
  for (let i = 0; i < url.length; i++) {
    const c = url.charCodeAt(i);
    if (c <= 0x20 || c === 0x7f) return true;
  }
  return /\s/.test(url);
}

/** Only credential-free https links with an explicit authority and host open (the hub checks too). */
export function isHttps(url?: string): boolean {
  if (!url || hasCtrlOrSpace(url) || !/^https:\/\//i.test(url)) return false;
  const auth = url.slice(8).split(/[/?#]/, 1)[0];
  if (!auth || auth.includes("@") || auth.includes("\\")) return false;
  try {
    const u = new URL(url);
    return u.protocol === "https:" && u.hostname !== "" && u.username === "" && u.password === "";
  } catch {
    return false;
  }
}

/** A UI v18 local clipboard copy action; undefined when invalid. */
export function readCopy(raw: unknown): CopyAction | undefined {
  if (!isObject(raw) || typeof raw.text !== "string") return undefined;
  const textLen = runeLen(raw.text);
  if (textLen < 1 || textLen > 4096) return undefined;
  const copy: CopyAction = { text: raw.text };
  if (typeof raw.sensitive === "boolean") copy.sensitive = raw.sensitive;
  if (typeof raw.clear_after_seconds === "number" && Number.isSafeInteger(raw.clear_after_seconds) && raw.clear_after_seconds >= 5 && raw.clear_after_seconds <= 300) {
    copy.clear_after_seconds = raw.clear_after_seconds;
  }
  if (typeof raw.label === "string") {
    const len = runeLen(raw.label);
    if (len >= 1 && len <= 200) copy.label = raw.label;
  }
  if (typeof raw.toast === "string") {
    const len = runeLen(raw.toast);
    if (len >= 1 && len <= 2000) copy.toast = raw.toast;
  }
  return copy;
}

/** An action as the web uses it (an id at least), its push/copy read too; undefined when it is not one. */
export function readAction(raw: unknown): UIAction | undefined {
  if (!isObject(raw) || typeof raw.id !== "string" || !raw.id) return undefined;
  if ("copy" in raw && raw.copy !== undefined) {
    const copy = readCopy(raw.copy);
    if (!copy) return undefined;
    // Copy actions are local-only and must not combine with RPC or navigation behaviors.
    if (raw.confirm !== undefined || raw.submit !== undefined || raw.open !== undefined || raw.push !== undefined || raw.set !== undefined || raw.values !== undefined) {
      return undefined;
    }
    return { id: raw.id, copy };
  }
  const a: UIAction = { id: raw.id };
  if (typeof raw.confirm === "string") a.confirm = raw.confirm;
  if (raw.submit === true) a.submit = true;
  if (raw.upload === true) a.upload = true;
  if (typeof raw.open === "string" && raw.open) a.open = raw.open;
  const p = readPush(raw.push);
  if (p) a.push = p;
  if (isObject(raw.values)) {
    const values = Object.fromEntries(Object.entries(raw.values).filter(([, value]) => typeof value === "string" || isExprValue(value)));
    if (Object.keys(values).length) a.values = values as UIAction["values"];
  }
  if (isObject(raw.set) && Object.keys(raw.set).length > 0) {
    a.set = raw.set;
  }
  return a;
}

/** A push as the web keeps it: the state as text (an extension may send an object: it gets it back as JSON). */
export function readPush(raw: unknown): UIPush | undefined {
  if (raw === true) return {};
  if (!isObject(raw)) return undefined;
  const p: UIPush = {};
  if (typeof raw.state === "string") p.state = raw.state;
  else if (raw.state !== undefined && raw.state !== null) p.state = JSON.stringify(raw.state);
  if (typeof raw.title === "string" && raw.title) p.title = raw.title;
  if (typeof raw.ui === "string" && raw.ui) p.ui = raw.ui;
  if (raw.presentation === "page" || raw.presentation === "sheet") p.presentation = raw.presentation;
  return p;
}
