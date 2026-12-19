// A message Persona passed to an Agent that holds another conversation's task (the hub's side conversation,
// server/internal/prompts/assistant/side_conversation.md; #24254). The bubble holds only the message; a label over it,
// where "From a card" goes, says it is a separate request. What the label opens says in plain words what that means, then
// the note as the Agent got it. From 640 px up it is a card over the page, shown as an ⓘ shows its words (ui/InfoTip.tsx):
// the pointer resting on the label, keyboard focus or a click; a click keeps it until a press elsewhere, Escape, a scroll or
// another click. On a phone the label opens and folds the card under the bubble, in the chat's flow (the shared fold,
// DESIGN_SYSTEM 3.10.1). The card's words load on first use.
import { lazy, Suspense, useCallback, useEffect, useId, useRef, useState, type ReactNode } from "react";
import { t } from "../../i18n";
import { PHONE, useMedia } from "../../lib/viewport";
import { DisclosureBody } from "../../ui/DisclosureSection";
import { Icon } from "../../ui/icons";

const loadPanel = () => import("./SideRequestPanel");
const SideRequestPanel = lazy(loadPanel);
const SideRequestNote = lazy(() => loadPanel().then((m) => ({ default: m.SideRequestNote })));

/** How long the pointer rests on the label before the card shows, so a pointer passing over the chat doesn't flash it. */
const HOVER_MS = 250;

const LABEL = "touch-hit flex items-center gap-1 rounded-control px-1 text-submeta font-medium whitespace-nowrap text-accent transition-colors hover:bg-hover data-pinned:bg-hover";

/** The label over `children` (the bubble) and, on a phone, the card it opens under them; one fragment in the bubble's
 *  column. */
export function SideRequestFrame({ note, children }: { note: string; children: ReactNode }) {
  const phone = useMedia(PHONE);
  const [open, setOpen] = useState(false);
  const id = useId();
  return (
    <>
      {phone ? (
        <button type="button" data-side-request data-pinned={open || undefined} aria-expanded={open} aria-controls={id} onClick={() => setOpen((o) => !o)} className={LABEL}>
          <Icon name="chat" size={11} className="shrink-0" />
          {t("chat-messages.side_request")}
        </button>
      ) : (
        <SideRequestLabel note={note} />
      )}
      {children}
      {phone && (
        <div className="w-full">
          <DisclosureBody open={open} lazy id={id}>
            <div data-side-request-card className="mt-1 rounded-card bg-surface p-3 text-meta leading-[1.6] text-ink shadow-raised">
              <Suspense fallback={null}><SideRequestNote note={note} /></Suspense>
            </div>
          </DisclosureBody>
        </div>
      )}
    </>
  );
}

/** The label from 640 px up: its card is drawn over the page (SideRequestPanel). */
export function SideRequestLabel({ note }: { note: string }) {
  const [hover, setHover] = useState(false);
  const [pinned, setPinned] = useState(false);
  const button = useRef<HTMLButtonElement>(null);
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const id = useId();
  const open = hover || pinned;
  useEffect(() => () => clearTimeout(timer.current), []);
  const close = useCallback(() => {
    setPinned(false);
    setHover(false);
  }, []);
  const rest = (on: boolean) => {
    clearTimeout(timer.current);
    if (!on) return setHover(false);
    void loadPanel();
    timer.current = setTimeout(() => setHover(true), HOVER_MS);
  };
  return (
    <>
      <button
        ref={button}
        type="button"
        data-side-request
        data-pinned={pinned || undefined}
        aria-describedby={open ? id : undefined}
        onPointerEnter={(e) => e.pointerType === "mouse" && rest(true)}
        onPointerLeave={(e) => e.pointerType === "mouse" && rest(false)}
        onFocus={(e) => e.currentTarget.matches(":focus-visible") && setHover(true)}
        onBlur={() => rest(false)}
        onClick={() => {
          clearTimeout(timer.current);
          setPinned((p) => !p);
          setHover(false);
        }}
        className={LABEL}
      >
        <Icon name="chat" size={11} className="shrink-0" />
        {t("chat-messages.side_request")}
      </button>
      {open && (
        <Suspense fallback={null}>
          <SideRequestPanel id={id} anchor={button} note={note} onClose={close} />
        </Suspense>
      )}
    </>
  );
}
