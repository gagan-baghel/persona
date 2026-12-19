// The recording module's descriptor (#13407, web half; #13430; docs/web/web.md "Modules", docs/assistant/meeting-minutes.md,
// docs/assistant/day-recap.md): the meeting recording, minutes and day-recap parts of a recording's knowledge page, through
// the `kb.detail` slot. Its code and its strings (recording.json, recording-*.json) load when a recording opens.
//
// Its hub flag is `module.recording` (the rule on #13844, core/module-host.ts): off only on a hub that publishes module
// flags without it, so an older hub keeps it on as before. Its integration detail can hide it in this browser. While off, existing recordings stay listed, searchable and readable through the default Knowledge
// panel's Core read-only detail; this module's code, strings, write controls and live views stay absent.
//
// Meetings (docs/web/web.md "Meetings"): the sidebar's Meetings entry (under More until the user moves it, as every
// module's page) opens /meetings, where a meeting is recorded in this browser and transcribed on the hub; while one
// records away from that page, the shell's live panel says so (`shell.live`).
import { byLanguage, t, type CatalogModule } from "../../i18n";
import { moduleFeature } from "../../core/module-flags";
import type { ModuleDescriptor } from "../../core/module-host";

export const recording: ModuleDescriptor = {
  id: "recording",
  feature: moduleFeature("recording"),
  title: () => t("sidebar.module_recording"),
  description: () => t("sidebar.module_recording_hint"),
  kbKinds: ["recordings"],
  routes: [{ base: "meetings", title: () => t("sidebar.nav_meetings") }],
  navItems: [{ key: "meetings", path: "/meetings", icon: "users", label: () => t("sidebar.nav_meetings"), color: "red", after: "kb" }],
  shellSlots: ["shell.live"],
  i18nNamespaces: ["recording"],
  locales: byLanguage(import.meta.glob<CatalogModule>("../../i18n/locales/*/_meta.json", { query: "?catalog=module-recording" })),
  load: () =>
    Promise.all([import("./RecordingDetail"), import("./meetings/MeetingsPage"), import("./meetings/LiveRecording")]).then(([detail, page, live]) => ({
      KBDetail: detail.RecordingDetail,
      Page: page.MeetingsPage,
      shell: { "shell.live": live.LiveRecording },
    })),
};
