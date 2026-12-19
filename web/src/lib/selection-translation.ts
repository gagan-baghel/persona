// A selected passage's translation (#20849, views/chat/CommentMarks.tsx): one request to the hub's translation model,
// asked for only on a click, separately from the automatic Inbox translation (lib/translate.ts) and from a reply's
// streamed one (lib/reply-translation-stream.ts, #20777). CommentMarks imports this module on that click, so it is on
// neither the first screen nor the idle tier.
import { t } from "../i18n";
import { api, credentialOwner, onCredentialChange } from "./api";
import { stampedHeaders } from "./manager-choice";

const translations = new Map<string, Promise<string>>();
const KEPT = 200;
let watching = false;

const currentOwner = () => {
  try {
    return typeof credentialOwner === "function" ? credentialOwner() : "";
  } catch {
    return "";
  }
};

/** A signed-in owner's translations are not another's: a credential change forgets them. */
function watchOwner() {
  if (watching) return;
  try {
    if (typeof onCredentialChange !== "function") return;
    watching = true;
    onCredentialChange(() => translations.clear());
  } catch {
    // partial ./api mocks in unit tests omit credential hooks
  }
}

/** Pending and successful requests share a tab-local, owner-scoped cache; a failure or an empty answer is not kept. */
export function translateSelectionText(text: string, target: string, manager: string): Promise<string> {
  watchOwner();
  const key = JSON.stringify([currentOwner(), manager, target, text]);
  const cached = translations.get(key);
  if (cached) {
    translations.delete(key);
    translations.set(key, cached);
    return cached;
  }
  const request = api<{ text: string }>("/translate/message", {
    method: "POST",
    json: { text, target },
    headers: stampedHeaders(manager),
  }).then((reply) => {
    if (!reply.text?.trim()) throw new Error(t("chat-messageactions.translation_failed"));
    return reply.text;
  }).catch((error: unknown) => {
    if (translations.get(key) === request) translations.delete(key);
    throw error;
  });
  translations.set(key, request);
  if (translations.size > KEPT) translations.delete(translations.keys().next().value!);
  return request;
}

/** Forgets every translation (tests). */
export function resetSelectionTranslationsForTests() {
  translations.clear();
}
