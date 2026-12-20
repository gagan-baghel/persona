// The local browser's tab title for the live screen (#34991): the computer's name and what this page is, so several open
// screens (and the app's own tabs) can be told apart, and the connection's state while it is not live.
import { t } from "../../i18n";

export type TitlePhase = "checking" | "blocked" | "connecting" | "signin" | "live" | "closed";

/** "Studio Desktop · Screen (VNC)", or with the state after it while not live: "… · Connecting", "… · Disconnected". */
export function screenTabTitle(name: string, phase: TitlePhase, picture: "vnc" | "video"): string {
  const kind = picture === "video" ? t("screen-share-screenview.tab_video") : t("screen-share-screenview.tab_vnc");
  const state =
    phase === "live" ? ""
    : phase === "signin" ? t("screen-share-screenview.phase_signin")
    : phase === "closed" ? t("screen-share-screenview.tab_disconnected")
    : phase === "blocked" ? t("screen-share-screenview.phase_failed")
    : t("screen-share-screenview.phase_connecting");
  return state ? t("screen-share-screenview.tab_title_state", { name, kind, state }) : t("screen-share-screenview.tab_title", { name, kind });
}
