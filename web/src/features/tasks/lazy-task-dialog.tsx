import { Suspense, type ComponentType } from "react";

import { useCloseOnBack } from "../../lib/back-close";
import { lazyPage } from "../../lib/lazy-page";
import { SHEET_QUERY, useEscapeClose, useMedia } from "../../ui/overlay";
import { OverlayBoundary, useOpened } from "../../views/LazyOverlay";

type DialogState = { open: boolean; onClose: () => void };

function PendingDialog({ open, onClose }: DialogState) {
  const sheet = useMedia(SHEET_QUERY);
  useCloseOnBack(open, onClose, sheet);
  useEscapeClose(open, onClose);
  // The narrow detail page leaves Escape to this dialog while its controls load.
  return open ? <div role="dialog" hidden /> : null;
}

export function lazyTaskDialog<P extends DialogState>(load: () => Promise<ComponentType<P>>) {
  const Content = lazyPage(load);
  function TaskDialog(props: P) {
    if (!useOpened(props.open)) return null;
    return (
      <OverlayBoundary open={props.open} onClose={props.onClose}>
        <Suspense fallback={<PendingDialog open={props.open} onClose={props.onClose} />}>
          <Content {...props} />
        </Suspense>
      </OverlayBoundary>
    );
  }
  return Object.assign(TaskDialog, { preload: Content.preload });
}

// New Agent owns the computer choice (#26246), so the caller need not select one before the dialog loads.
export const HandoverDialog = lazyTaskDialog(() => import("./HandoverDialog").then((m) => m.HandoverDialog));
