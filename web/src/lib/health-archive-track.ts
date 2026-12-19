// The built-in Health track is older than the optional tracks API. Its archive must not turn into "space not found"
// on a hub that answers 404 there. Loaded with the archive's own pages, never the first screen (#13403).
import { t } from "../i18n";
import type { Track } from "./tracks";
import { HEALTH_TRACK } from "./health-archive";

/** The built-in Health track the read-only archive draws when the hub has no tracks list. */
export function healthArchiveTrack(): Track {
  return {
    slug: HEALTH_TRACK,
    kind: "health",
    title: t("sidebar.nav_health"),
    icon: "heart",
    description: "",
    default_categories: ["health"],
    template: "health",
    builtin: true,
    archived: false,
    revision: 0,
    config: {
      schema: 1,
      template: "health",
      context: "track",
      default_categories: ["health"],
      tag_focus: [],
      rhythms: [],
      attention: { push_cap: "P0", deep_default: "quick", enter_mode: "none" },
      supervision: "none",
      usage: [],
      assembly: "track",
      capture_target: true,
      channels: [],
      sidebar: { group: "spaces" },
    },
  };
}

/** The hub's built-in Health track as the archive draws it. The hub stores it with an empty title and icon (the module's
 *  own page names it), so the archive fills them in rather than showing the slug. */
export function healthReadOnlyTrack(track?: Track): Track {
  const base = healthArchiveTrack();
  return track ? { ...track, title: track.title || base.title, icon: track.icon || base.icon } : base;
}
