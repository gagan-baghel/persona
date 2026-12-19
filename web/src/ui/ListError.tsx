// A list whose read failed (docs/design/DESIGN_SYSTEM.md 3.10): a red line saying what could not be read and why, and
// Retry under it, in place of the rows. The paged session lists and the sidebar's complete Agents list draw it, so a
// failed read never leaves a list blank or loading for good. While it reads, ListLoading is its one "Loading…" line
// (no list writes its own, src/ui/ListLoading.guard.test.ts).
// The red line is plain words. The error as it came (an HTTP status, an id, the hub's English) is `original`: folded
// beside Retry under the shared fold's "Original", with Copy, the second layer of 3.10.1 (#24360).
import { useState } from "react";
import { Button, cx } from "./atoms";
import { DisclosureButton, DisclosurePanel } from "./Disclosure";
import { ErrorDetailsText } from "./ErrorNotice";
import { t } from "../i18n";

/** A list still being read: the "Loading…" line in its rows' place, where and as large as ListError draws. */
export function ListLoading({ className }: { className?: string }) {
  return <p role="status" className={cx("px-2 py-2 text-xs text-ink-3", className)}>{t("sidebar.loading")}</p>;
}

export function ListError({ text, onRetry, action, original }: {
  text: string;
  onRetry: () => void;
  action?: string;
  /** The error as it came, folded under "Original" beside Retry; without it the list says only `text`. */
  original?: string;
}) {
  const [open, setOpen] = useState(false);
  const retry = <Button onClick={onRetry}>{action ?? t("sidebar.retry")}</Button>;
  if (!original) return <div className="px-2 py-2"><p role="alert" className="text-xs text-red">{text}</p>{retry}</div>;
  return (
    <div className="px-2 py-2">
      <p role="alert" className="text-xs text-red">{text}</p>
      <div className="flex flex-wrap items-center gap-2">
        {retry}
        <DisclosureButton kind="raw" open={open} onToggle={() => setOpen((o) => !o)} />
      </div>
      <DisclosurePanel open={open}>
        <ErrorDetailsText text={original} />
      </DisclosurePanel>
    </div>
  );
}
