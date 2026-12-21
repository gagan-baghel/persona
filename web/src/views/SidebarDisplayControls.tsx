// The ⌄ menu button beside the Web sidebar's Persona chats (#27527, #32810): what each conversation row shows.
// Lightweight at rest: its menu and copy load lazily on intent via SidebarDisplayMenus. Which pages the sidebar and
// More show is chosen in Settings › Appearance (settings/SidebarNavVisibility.tsx), not here.
import { memo, Suspense, useState } from "react";
import { t } from "../i18n";
import { lazyPage } from "../lib/lazy-page";
import { cx } from "../ui/atoms";
import { Icon } from "../ui/icons";

const LazyRowDisplayMenu = lazyPage(() => import("./SidebarDisplayMenus").then((m) => m.SidebarRowDisplayMenu));

const preloadRowMenu = () => void LazyRowDisplayMenu.preload().catch(() => {});

const TRIGGER_BASE =
  "touch-hit relative z-10 flex shrink-0 items-center justify-center transition-[background-color,color,transform] duration-150 active:scale-[0.94]";

/** The Persona chats menu's button: a ⌄ on a filled square, so it reads as a menu and never as the heading's fold
 *  chevron. */
export const SidebarRowDisplayButton = memo(function SidebarRowDisplayButton({
  className,
  placementId,
}: {
  className?: string;
  placementId?: string;
}) {
  const [anchor, setAnchor] = useState<HTMLElement | null>(null);
  const open = anchor !== null;
  const label = t("sidebar.conversation_menu");

  return (
    <>
      {/* renders the projected conversation display action */}
      <button
        type="button"
        data-sidebar-row-display-btn=""
        data-ui-placement={placementId}
        aria-label={label}
        aria-haspopup="menu"
        aria-expanded={open}
        title={label}
        onPointerEnter={preloadRowMenu}
        onFocus={preloadRowMenu}
        onClick={(e) => {
          e.stopPropagation();
          const el = e.currentTarget;
          setAnchor((cur) => (cur ? null : el));
        }}
        className={cx(
          TRIGGER_BASE,
          "size-6 pointer-coarse:size-7 rounded-chip",
          open ? "bg-hover-2 text-ink" : "bg-field text-ink-2 hover:bg-hover-2 hover:text-ink",
          className,
        )}
      >
        <Icon name="chevron" size={13} stroke={2.2} />
      </button>
      {anchor && (
        <Suspense fallback={null}>
          <LazyRowDisplayMenu anchor={anchor} onClose={() => setAnchor(null)} />
        </Suspense>
      )}
    </>
  );
});
