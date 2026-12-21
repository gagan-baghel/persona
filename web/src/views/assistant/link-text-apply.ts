// A link's prefilled text (lib/link-text.ts, docs/protocol/deep-links.md "Prefilled text") applied to the box this page
// shows: its own chunk, which the Persona page asks for only when its address carries `text=` (views/shell/overlays/PersonaAssistant.tsx
// `useLinkText`), so none of it is on the first screen.
import { stripBase } from "../../lib/base";
import { sendLinkText } from "../../lib/drafts";
import { LINK_TEXT_MAX, LINK_TEXT_PAGE, linkTextParam, readLinkText, withoutLinkText } from "../../lib/link-text";
import { navigate } from "../../lib/router";
import { toast } from "../../ui/atoms";
import { t } from "../../i18n";

/** Puts the address's `text` into the box with draft key `key`, once: it is taken off the address first (a reload or
 *  Back does not fill the box again, and a second call finds none). Only on the Persona conversation paths. */
export function applyLinkText(key: string): void {
  const raw = LINK_TEXT_PAGE.test(stripBase(location.pathname)) ? linkTextParam(location.search) : null;
  if (raw === null) return;
  navigate(withoutLinkText(stripBase(location.pathname), location.search), true);
  const link = readLinkText(raw);
  if (!link) return;
  if ("tooLong" in link) {
    toast(t("chat-composer.link_text_too_long", { max: LINK_TEXT_MAX }), "error");
    return;
  }
  if (sendLinkText(key, link.text)) toast(t("chat-composer.link_text_added"), "ok");
}
