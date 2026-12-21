// The header every side panel draws (views/shell/overlays/SidePanel.tsx). Kept out of SidePanel, which loads the panels, so a panel
// never imports the module that imports it.
import { t } from "../i18n";
import { useSidePanelHeader } from "../lib/panel";
import { cx, IconButton } from "./atoms";
import { Icon, type IconName } from "./icons";

export interface PanelHeaderTitleButton {
  onClick: () => void;
  expanded: boolean;
  controls: string;
  label: string;
  title?: string;
  testId?: string;
  buttonRef?: React.Ref<HTMLButtonElement>;
}

/** A panel title's words: the slim bar's title and, beside a Persona chat, the workspace's Agent picker (#30419). */
export const PANEL_TITLE_TEXT = "text-[13.5px] leading-tight font-semibold text-ink";

/** Shared title + subtitle slot for PanelHeader and BackHeader; renders a quiet interactive trigger when `titleButton` is provided. */
export function PanelHeaderTitle({
  title,
  subtitle,
  titleButton,
}: {
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  titleButton?: PanelHeaderTitleButton;
}) {
  const content = (
    <>
      <span className="flex max-w-full min-w-0 items-center gap-1">
        <span className={cx("min-w-0 truncate", PANEL_TITLE_TEXT)}>{title}</span>
        {titleButton && (
          <Icon
            name="chevron"
            size={12}
            stroke={2.1}
            className={cx(
              "shrink-0 text-ink-3 transition-transform duration-150 group-hover/title:text-ink-2 motion-reduce:transition-none",
              titleButton.expanded && "rotate-180 text-ink-2",
            )}
          />
        )}
      </span>
      {subtitle && <span className="block max-w-full truncate text-submeta leading-tight text-ink-3">{subtitle}</span>}
    </>
  );
  return (
    <div className="min-w-0 flex-1" data-header-title>
      {titleButton ? (
        <button
          ref={titleButton.buttonRef}
          type="button"
          onClick={titleButton.onClick}
          aria-expanded={titleButton.expanded}
          aria-haspopup="dialog"
          aria-controls={titleButton.controls}
          aria-label={titleButton.label}
          title={titleButton.title ?? titleButton.label}
          data-testid={titleButton.testId}
          className={cx(
            "group/title touch-hit -ml-1.5 flex w-fit max-w-full flex-col items-start rounded-control px-1.5 py-1 text-left transition-colors duration-150",
            titleButton.expanded ? "bg-accent-tint" : "hover:bg-hover",
          )}
        >
          {content}
        </button>
      ) : (
        content
      )}
    </div>
  );
}

// The panel's header: an optional Back button when drilled in, an icon, a title (and a quieter line under it), actions, and ×.
export function PanelHeader({
  icon,
  title,
  subtitle,
  leading,
  titleButton,
  actions,
  onBack,
  onClose,
}: {
  icon: IconName;
  title: React.ReactNode;
  subtitle?: React.ReactNode;
  leading?: React.ReactNode;
  titleButton?: PanelHeaderTitleButton;
  actions?: React.ReactNode;
  onBack?: () => void;
  onClose: () => void;
}) {
  const { back: contextBack, expandButton, compact, picker } = useSidePanelHeader();
  const back = onBack ?? contextBack;
  // under the workspace's tabs (#30419): the tab names the panel and holds ⤢ and ×, so a 40px bar keeps Back, one line
  // (what the panel shows: its subtitle, else its title; a title that opens a menu stays; beside a Persona chat, the picker
  // of the Agent the tabs show) and the panel's own actions
  if (compact) return (
    <header data-panel-header="compact" className="flex h-10 shrink-0 items-center gap-2 border-b border-line px-3">
      {back && <IconButton icon="arrowLeft" label={t("sidepanel.back")} onClick={back} />}
      {leading}
      {picker ?? <PanelHeaderTitle title={subtitle && !titleButton ? subtitle : title} titleButton={titleButton} />}
      {actions}
    </header>
  );
  return (
    <header className="flex h-14 shrink-0 items-center gap-2 border-b border-line px-3">
      {back && <IconButton icon="arrowLeft" label={t("sidepanel.back")} onClick={back} />}
      {leading}
      <span className="flex size-7 shrink-0 items-center justify-center rounded-[8px] bg-field text-ink-2">
        <Icon name={icon} size={14} />
      </span>
      <PanelHeaderTitle title={title} subtitle={subtitle} titleButton={titleButton} />
      {actions}
      {expandButton}
      <IconButton icon="x" label={t("sidepanel.close")} onClick={onClose} />
    </header>
  );
}
