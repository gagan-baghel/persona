// Tiny badge the launcher picker (LauncherColumn) renders next to each Antigravity launcher row. Parses the profile id
// out of the launcher's `id` ("agy" → default, "agy@work" → managed profile) without needing a Hub round trip.
// The full management panel lives in views/machines/AgyProfilesSection.tsx; this badge is read-only.
import { t } from "../../i18n";
import { cx } from "../atoms";

export interface AgyProfileIdentity {
  /** "agy" for the default account, the profile id (e.g. "work") for managed profiles. */
  profileId: string;
  /** true when this launcher is the one default AGY account the node always exposes. */
  isDefault: boolean;
}

export function parseAgyLauncher(id: string, engine?: string): AgyProfileIdentity | null {
  if (engine !== "agy" && !id.startsWith("agy")) return null;
  if (id === "agy") return { profileId: "agy", isDefault: true };
  if (id.startsWith("agy@") && id.length > 4) return { profileId: id.slice(4), isDefault: false };
  return null;
}

export function AgyProfileBadge({ id, engine }: { id: string; engine?: string }) {
  const parsed = parseAgyLauncher(id, engine);
  if (!parsed) return null;
  const label = parsed.isDefault ? t("agy-profiles.default_badge") : t("agy-profiles.profile_badge", { id: parsed.profileId });
  return (
    <span
      data-agy-profile-badge=""
      data-profile-id={parsed.profileId}
      aria-label={label}
      className={cx(
        "inline-flex items-center rounded-full px-1.5 py-0.5 text-submeta font-medium leading-none",
        parsed.isDefault ? "bg-ai-tint text-ai" : "bg-accent-tint text-accent-ink",
      )}
      title={parsed.isDefault ? t("agy-profiles.default_badge_tooltip") : t("agy-profiles.profile_badge_tooltip", { id: parsed.profileId })}
    >
      {label}
    </span>
  );
}
