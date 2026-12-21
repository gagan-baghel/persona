// The app's own confirmation (#18014, DESIGN_SYSTEM.md section 4.4 rung 2): the shared Dialog with Cancel and a
// button that repeats the verb. `askConfirm` answers true only for that button. Cancel, Esc, Back and a click outside answer false. One question
// at a time: asking again while one is open answers the open one false first. The host mounts itself on first use, so
// no page has to place it.
import { useId, useSyncExternalStore } from "react";
import { createRoot } from "react-dom/client";
import { t } from "../i18n";
import { Button, Dialog } from "./atoms";

export interface ConfirmRequest {
  /** The question, short ("Remove task?"). */
  title: string;
  /** What happens or is lost, under it. Line breaks are kept. */
  message?: string;
  /** The button that goes ahead: the verb again ("Remove"), never "OK". */
  confirmLabel: string;
  /** It loses something: the button is red. */
  destructive?: boolean;
}

type Open = ConfirmRequest & { id: number; answer: (ok: boolean) => void };

let open: Open | null = null;
let seq = 0;
let hosted = false;
const listeners = new Set<() => void>();
const changed = () => listeners.forEach((l) => l());
const subscribe = (l: () => void) => {
  listeners.add(l);
  return () => {
    listeners.delete(l);
  };
};

/** Asks in the app's dialog; resolves true when the user picks `confirmLabel`. */
export function askConfirm(request: ConfirmRequest): Promise<boolean> {
  mountHost();
  open?.answer(false);
  return new Promise<boolean>((resolve) => {
    const id = ++seq;
    open = {
      ...request,
      id,
      answer: (ok) => {
        if (open?.id !== id) return;
        open = null;
        changed();
        resolve(ok);
      },
    };
    changed();
  });
}

/** The question on screen now, for tests and the host. */
export function openConfirm(): ConfirmRequest | null {
  return open;
}

function mountHost() {
  if (hosted || typeof document === "undefined") return;
  hosted = true;
  const el = document.createElement("div");
  el.setAttribute("data-confirm-host", "");
  document.body.appendChild(el);
  createRoot(el).render(<ConfirmHost />);
}

export function ConfirmHost() {
  const req = useSyncExternalStore(subscribe, () => open, () => null);
  const messageId = useId();
  return (
    <Dialog
      open={req !== null}
      closeOnBack
      onClose={() => req?.answer(false)}
      title={req?.title}
      describedBy={req?.message ? messageId : undefined}
      footer={
        req && (
          <>
            <Button onClick={() => req.answer(false)}>{t("common.cancel")}</Button>
            <Button tone={req.destructive ? "danger" : "primary"} onClick={() => req.answer(true)}>
              {req.confirmLabel}
            </Button>
          </>
        )
      }
    >
      {req?.message && (
        <p id={messageId} data-confirm-message className="text-meta leading-relaxed whitespace-pre-line text-ink-2">
          {req.message}
        </p>
      )}
    </Dialog>
  );
}
