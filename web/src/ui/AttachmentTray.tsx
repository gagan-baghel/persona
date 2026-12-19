import { cx, EASE, Spinner } from "./atoms";
import { Icon } from "./icons";
import { SignedImg } from "./SignedImg";
import { t } from "../i18n";

type AttachmentTrayProps = {
  /** `parts`: a long picture cut into that many slices (#35106), one tile with a label saying so. */
  /** `openable: false`: a tile that does not open (a long picture is not marked up, #35218). */
  attachments: { id: string; name: string; url?: string; preparing?: boolean; parts?: number; openable?: boolean }[];
  onRemove?: (id: string) => void;
  /** Click a picture to open it (the composer expands it above the input and offers markup). */
  onOpen?: (id: string) => void;
  /** A read-only opener's spoken label; without it, opening retains the composer's Edit wording. */
  openLabel?: (name: string) => string;
  /** Currently expanded image tile id, highlighted with an accent ring. */
  activeId?: string;
  /** Preserve focus on the active input when clicking tiles or remove buttons with a pointer. */
  keepFocus?: boolean;
  /** A picture that did not load: the caller draws it another way (a reply's file card). */
  onError?: (id: string) => void;
};

export function AttachmentTray(props: AttachmentTrayProps) {
  if (!props.attachments.length) return null;
  return (
    <div className="flex flex-wrap gap-1.5">
      <AttachmentTiles {...props} />
    </div>
  );
}

const prevent = (e: { preventDefault(): void }) => e.preventDefault();

/** The composer places these directly beside its remote file tiles. */
export function AttachmentTiles({ attachments, onRemove, onOpen, openLabel, activeId, keepFocus, onError }: AttachmentTrayProps) {
  return attachments.map((a) => {
    const preparing = Boolean(a.preparing);
    const square = Boolean(a.url || preparing);
    const active = Boolean(!preparing && activeId && activeId === a.id);
    const preparingLabel = preparing ? t("ui-attachmenttray.preparing", { name: a.name }) : undefined;
    // A long picture's tile: its preview, then the slice count beside it; the remove button keeps the corner past it.
    const parts = !preparing && a.url && a.parts ? t("ui-attachmenttray.split_into", { count: a.parts }) : undefined;
    const still = a.url && (
      <SignedImg src={a.url} alt={a.name} onError={onError && (() => onError(a.id))} className={cx("rounded-[7px] object-cover", parts ? "size-12.5 shrink-0" : "size-full")} />
    );
    return (
      <span
        key={a.id}
        data-attachment-id={a.id}
        data-preparing={preparing ? "" : undefined}
        aria-busy={preparing || undefined}
        title={preparingLabel ?? (parts ? `${a.name} · ${parts}` : a.name)}
        data-attachment-parts={parts ? a.parts : undefined}
        className={cx(
          // the control radius: in the composer a tile sits on the card's 6 px padding, concentric with its 14
          "group/att relative rounded-control bg-field transition-shadow duration-150",
          active ? "ring-2 ring-accent" : "ring-1 ring-inset ring-line",
          parts ? "flex h-13 shrink-0 items-center gap-2 p-px pr-6" : square ? "size-[52px] shrink-0 p-px" : "flex h-[52px] max-w-full items-center gap-2 px-3 pr-7",
        )}
        style={{ animation: `pop-in 200ms ${EASE} both` }}
      >
        {preparing ? (
          <div
            role="status"
            aria-label={preparingLabel}
            className="relative block size-full overflow-hidden rounded-chip bg-field"
          >
            {a.url && (
              <SignedImg
                src={a.url}
                alt=""
                aria-hidden="true"
                className="size-full scale-105 rounded-chip object-cover opacity-50 blur-[2px]"
              />
            )}
            <span aria-hidden="true" className="attachment-shimmer pointer-events-none absolute inset-0" />
            <span aria-hidden="true" className="pointer-events-none absolute inset-0 flex items-center justify-center">
              <span className="flex size-5 items-center justify-center rounded-full bg-surface/85 shadow-hairline">
                <Spinner size={12} />
              </span>
            </span>
            <span aria-hidden="true" className="pointer-events-none absolute inset-x-1.5 bottom-1 h-0.5 overflow-hidden rounded-full bg-line/80">
              <span className="attachment-progress-fill block h-full rounded-full bg-accent" />
            </span>
          </div>
        ) : a.url ? (
          // a tile marked not openable shows its picture only (a long picture is not marked up, #35218)
          onOpen ? a.openable === false ? still : (
            <button
              type="button"
              aria-label={openLabel?.(a.name) ?? t("ui-attachmenttray.edit", { name: a.name })}
              title={openLabel?.(a.name) ?? t("ui-attachmenttray.edit_hint")}
              aria-pressed={activeId ? active : undefined}
              onMouseDown={keepFocus ? prevent : undefined}
              onClick={() => onOpen(a.id)}
              className={cx("block cursor-pointer rounded-[7px]", parts ? "size-12.5 shrink-0" : "size-full")}
            >
              <SignedImg src={a.url} alt={a.name} onError={onError && (() => onError(a.id))} className="size-full rounded-[7px] object-cover" />
            </button>
          ) : still
        ) : <><Icon name="read" size={16} className="shrink-0 text-ink-3" /><span className="min-w-0 truncate text-label text-ink-2">{a.name}</span></>}
        {parts && (
          <span data-attachment-parts-label className="rounded-full bg-accent-tint px-1.5 py-0.5 text-submeta font-medium whitespace-nowrap text-accent-ink">
            {parts}
          </span>
        )}
        {onRemove && (
          <AttachmentRemoveButton
            label={t(preparing ? "ui-attachmenttray.cancel" : "ui-attachmenttray.remove", { name: a.name })}
            onRemove={() => onRemove(a.id)}
            file={!square}
            keepFocus={keepFocus}
            visible={preparing}
          />
        )}
      </span>
    );
  });
}

export function AttachmentRemoveButton({ label, onRemove, file = false, keepFocus = false, visible = false }: {
  label: string;
  onRemove: () => void;
  file?: boolean;
  keepFocus?: boolean;
  visible?: boolean;
}) {
  // Reach down the file's reserved column. Keep the smaller photo target clear of the editor button at its center.
  return (
    <span className={cx("absolute top-0.5 z-10 flex", file ? "right-0.5" : "right-px")}>
      <button
        type="button"
        aria-label={label}
        onMouseDown={keepFocus ? prevent : undefined}
        onClick={onRemove}
        data-remove
        className={cx(
          "touch-hit-corner flex size-4.5 items-center justify-center rounded-full bg-surface text-ink shadow-btn transition-opacity",
          visible ? "opacity-100" : "opacity-0 group-hover/att:opacity-100 group-focus-within/att:opacity-100 [@media(hover:none)]:opacity-100 [@media(any-pointer:coarse)]:opacity-100",
          "focus-visible:rounded-full!",
          file && "[--hit-in-x:8px] [--hit-in-y:24px]",
        )}
      >
        <Icon name="x" size={10} stroke={2.6} />
      </button>
    </span>
  );
}
