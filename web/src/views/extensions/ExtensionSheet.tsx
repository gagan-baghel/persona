// UI v18 Side Sheet (desktop) / Bottom Sheet (mobile) overlay for Push.presentation: "sheet".
// Keeps the underlying extension view mounted so form drafts, local model state and scroll position survive.
import { useId, useRef, type ReactNode } from "react";
import { createPortal } from "react-dom";
import { t } from "../../i18n";
import { useCloseOnBack } from "../../lib/back-close";
import { IconButton } from "../../ui/atoms";
import { SHEET_QUERY, useEscapeClose, useMedia, useModalFocus } from "../../ui/overlay";
import "./ExtensionSheet.css";

export interface ExtensionSheetProps {
  open: boolean;
  title?: string;
  onClose: () => void;
  children: ReactNode;
}

export function ExtensionSheet({ open, title, onClose, children }: ExtensionSheetProps) {
  const panelRef = useRef<HTMLDivElement>(null);
  const titleId = useId();
  const isPhone = useMedia(SHEET_QUERY);

  useCloseOnBack(open, onClose, isPhone);
  useEscapeClose(open, onClose);
  useModalFocus(panelRef, open);

  if (!open) return null;

  const heading = title?.trim() || t("settings-extensionview.sheet_default_title");

  return createPortal(
    <div
      data-testid="extension-sheet-backdrop"
      className="ext-sheet-backdrop"
      onMouseDown={(e) => {
        if (e.target !== e.currentTarget) return;
        e.preventDefault();
        onClose();
      }}
    >
      <div
        ref={panelRef}
        role="dialog"
        aria-modal="true"
        aria-labelledby={titleId}
        tabIndex={-1}
        data-testid="extension-sheet"
        className="ext-sheet-panel"
      >
        <div className="bg-surface">
          <div className="ext-sheet-grabber" aria-hidden="true" />
          <header className="ext-sheet-header">
            <h2 id={titleId} className="min-w-0 flex-1 truncate text-sm font-semibold text-ink">
              {heading}
            </h2>
            <IconButton
              icon="x"
              label={t("ui-atoms.close")}
              onClick={onClose}
              size={28}
              iconSize={14}
            />
          </header>
        </div>
        <div className="ext-sheet-body" data-extension-sheet-body="">
          {children}
        </div>
      </div>
    </div>,
    document.body,
  );
}
