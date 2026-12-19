// Lazy-loaded toolbar shortcut button for promoted (`pinned`) Composer `+`-menu entries (#28869 Phase 3-a2).
// Kept in a lazy chunk so `chat-composerpanel` i18n keys never enter the first-screen `client-early` catalog.
import { t } from "../../../i18n";
import { permissionModeLook } from "../../../lib/header-mode";
import { modeTitle } from "../../../lib/session-actions";
import { cx } from "../../../ui/atoms";
import { Icon, type IconName } from "../../../ui/icons";
import type { ComposerPlusMenuEntryID } from "../../chat/composer-actions-placements";
import type { PlanMode } from "../../chat/PermissionPicker";

export interface ComposerPinnedToolProps {
  id: ComposerPlusMenuEntryID;
  className: string;
  disabled?: boolean;
  editor?: boolean;
  machineId?: string;
  planMode?: PlanMode;
  hasMention?: boolean;
  hasSessions?: boolean;
  hasSkills?: boolean;
  onAttachLocal: () => void;
  onOpenPanel: () => void;
}

export function ComposerPinnedTool({
  id,
  className,
  disabled,
  editor,
  machineId,
  planMode,
  hasMention,
  hasSessions,
  hasSkills,
  onAttachLocal,
  onOpenPanel,
}: ComposerPinnedToolProps) {
  let icon: IconName;
  let label: string;
  let pressed: boolean | undefined;
  let onClick: () => void;

  switch (id) {
    case "core/composer.attach-local":
      if (editor) return null;
      icon = "clip";
      label = t(machineId ? "chat-composerpanel.add_files" : "chat-composerpanel.add_images");
      onClick = onAttachLocal;
      break;
    case "core/composer.attach-plan":
      if (!planMode) return null;
      icon = permissionModeLook("plan").icon;
      label = modeTitle("plan");
      pressed = planMode.on;
      onClick = () => planMode.toggle();
      break;
    case "core/composer.reference-file":
      if (!hasMention) return null;
      icon = "file";
      label = t("chat-composerpanel.files");
      onClick = onOpenPanel;
      break;
    case "core/composer.reference-session":
      if (!hasMention || !hasSessions) return null;
      icon = "chat";
      label = t("chat-composerpanel.sessions");
      onClick = onOpenPanel;
      break;
    case "core/composer.reference-skill":
      if (!hasSkills) return null;
      icon = "bolt";
      label = t("chat-composerpanel.skills");
      onClick = onOpenPanel;
      break;
  }

  return (
    // renders the projected composer shortcut
    <button
      type="button"
      data-ui-placement={id}
      aria-label={label}
      title={label}
      aria-pressed={pressed}
      disabled={disabled}
      onMouseDown={(e) => e.preventDefault()}
      onClick={onClick}
      className={cx(
        className,
        pressed ? "border-line-strong bg-hover text-accent-ink" : "text-ink-2",
        "disabled:opacity-50",
      )}
    >
      <Icon name={icon} size={15} stroke={2} />
    </button>
  );
}
