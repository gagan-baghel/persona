// A computer's live screen, as the pages that offer it ask (docs/extensions/computer-use.md "Live view"): whether the
// machine has one and the address of the screen-share module's page. No strings: a chat's header reads it on the first
// screen (views/shell/chat/ChatView.tsx), lib/computer.ts re-exports it for the machine pages.
import { BASE } from "./base";
import { showsDesktop, type MachineDesktop } from "./desktop";

/** What a machine says about its live screen: the extension cua (computer) and ego (browser) each carry it. */
interface ScreenStatus {
  enabled: boolean;
  screen_sharing?: boolean;
}

/**
 * Whether the machine page offers the live screen (screenPath; docs/extensions/computer-use.md "Live view"). The screen is
 * macOS's Screen Sharing on port 5900 through the hub's relay, which the hub opens while cua or ego is on for the Mac
 * (extmgr portAllowed); Cua Driver plays no part, so its install, permissions and daemon do not matter. The same checks,
 * in the same order, as the screen page makes before it connects (ScreenView), plus online.
 */
export function showsScreen(m: { online: boolean; computer?: ScreenStatus; browser?: ScreenStatus; desktop?: MachineDesktop }): boolean {
  if (!m.online) return false;
  if (showsDesktop(m)) return true; // a Linux computer's own VNC (#18142)
  const on = m.computer?.enabled ? m.computer : m.browser?.enabled ? m.browser : undefined;
  return !!on?.screen_sharing;
}

/** The live screen's address segment: the screen-share module's page of its own (web/src/modules/screen-share). */
export const SCREEN_PAGE = "screen";

/** The web's live screen of the machine: a signed-in browser opens it with its own token. Shown only while a module
 *  draws it (core/module-host.ts standaloneOn(SCREEN_PAGE)). */
export function screenPath(mid: string): string {
  return `${BASE}/${SCREEN_PAGE}/${encodeURIComponent(mid)}`;
}
