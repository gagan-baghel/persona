// The call bar's three-way switch for the avatar (docs/design/DESIGN_SYSTEM.md "Live talking-head avatar in web voice
// calls"): Full screen / Side by side / Voice only, named as the iPhone names them, kept on this device. A radio group
// on the design system's segmented track, one keyboard stop, its glyphs drawn here (the first screen's icon set stays
// as it is).
import { t } from "../../../i18n";
import { cx } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { onSegmentKey, SegmentedTrack } from "../../../ui/Segmented";
import { AVATAR_DISPLAY_MODES, type AvatarDisplayMode } from "../avatar-layout";

/** Each mode's words (the segment's name and tooltip, the ⋯ menu's row). */
export function avatarModeLabel(mode: AvatarDisplayMode): string {
  switch (mode) {
    case "full":
      return t("voice.avatar_mode_full");
    case "side":
      return t("voice.avatar_mode_side");
    case "voice":
      return t("voice.avatar_mode_voice");
  }
}

/** The mode's glyph: the picture filling a portrait screen, a column beside lines of talk, the voice alone. */
export function AvatarModeGlyph({ mode, size = 16 }: { mode: AvatarDisplayMode; size?: number }) {
  return <Icon name={mode === "full" ? "avatar-full" : mode === "side" ? "panel-right-text" : "audio-lines"} size={size} />;
}

export function AvatarModeSwitch({ mode, onChange, className }: {
  mode: AvatarDisplayMode;
  onChange: (mode: AvatarDisplayMode) => void;
  className?: string;
}) {
  const n = AVATAR_DISPLAY_MODES.length;
  return (
    <SegmentedTrack
      role="radiogroup"
      label={t("voice.avatar_mode")}
      data-testid="voice-avatar-mode"
      className={cx("inline-flex shrink-0 items-center gap-px rounded-full p-0.5", className)}
      thumbClassName="rounded-full"
    >
      {AVATAR_DISPLAY_MODES.map((m, i) => {
        const on = m === mode;
        return (
          <button
            key={m}
            type="button"
            role="radio"
            aria-checked={on}
            aria-label={avatarModeLabel(m)}
            title={avatarModeLabel(m)}
            data-selected={on}
            data-avatar-mode={m}
            tabIndex={on ? 0 : -1}
            onClick={() => { if (!on) onChange(m); }}
            onKeyDown={(e) => onSegmentKey(e, i, n, (j) => onChange(AVATAR_DISPLAY_MODES[j]!))}
            className={cx(
              "touch-hit relative z-[1] flex size-7 items-center justify-center rounded-full transition-colors duration-150",
              on ? "text-ink" : "text-ink-3 hover:text-ink",
            )}
          >
            <AvatarModeGlyph mode={m} />
          </button>
        );
      })}
    </SegmentedTrack>
  );
}
