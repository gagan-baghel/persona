import { t } from "./i18n";
import { startLanguageSync } from "./lib/language-sync";
import { startCompatGuard, startNewVersion } from "./lib/new-version";
import { startBrowserTimezoneSync } from "./lib/user-timezone";
import { DEVICE_PREFS_FEATURE, devicePrefReceiver } from "./lib/settings/device-prefs";
import type { DevicePrefReady } from "./lib/settings/device-prefs-wire";
import { appSocketReady, getState, onAppSocket, onHubEvent, send } from "./lib/store";
import { toast } from "./ui/atoms";
import { setTextSize, textSize } from "./ui/look";
import { setTheme, themePreference } from "./views/theme";
import { startWhatsNew } from "./views/settings/open-whats-new";

// An open page switches to a new build or another tab's language when idle, or offers to reload.
startNewVersion((reloadNow, held) => toast(held ?? t("app.new_version"), "info", { label: t("app.new_version_reload"), run: reloadNow, sticky: true }));
startCompatGuard({
  onAppTooOld: (reloadNow, { draftSaved, held }) => {
    const text = draftSaved
      ? t("app.hub_updated_refresh_draft_saved")
      : held
        ? `${t("app.hub_updated_refresh")} (${held})`
        : t("app.hub_updated_refresh");
    toast(text, "info", { label: t("app.new_version_reload"), run: reloadNow, sticky: true });
  },
  onHubTooOld: (reloadNow, refusal) => {
    toast(refusal.message || t("app.hub_too_old"), "error", { label: t("app.new_version_reload"), run: reloadNow, sticky: true });
  },
});
startLanguageSync();
// Report the browser zone to the assistant profile so usage history and title dates use the user's zone (G16/G22).
startBrowserTimezoneSync();
// Show the what's-new card after a Hub/frontend upgrade (#26677).
startWhatsNew();

const receiveDevicePref = devicePrefReceiver({
  theme: { read: themePreference, write: setTheme },
  textSize: { read: textSize, write: setTextSize },
  followLanguage: () => location.reload(),
}, (receipt) => send({ ...receipt }));

const supportsDevicePrefs = () => appSocketReady() && getState().features.includes(DEVICE_PREFS_FEATURE);
onHubEvent("device_pref_request", (msg) => {
  if (supportsDevicePrefs()) receiveDevicePref(msg);
});
function offerDevicePrefs() {
  if (!supportsDevicePrefs()) return;
  const ready: DevicePrefReady = { type: "device_pref_ready", kind: window.personaDesktop ? "desktop" : "browser" };
  send({ ...ready });
}
onAppSocket(offerDevicePrefs);
offerDevicePrefs();
