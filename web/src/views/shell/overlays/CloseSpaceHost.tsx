import { Suspense } from "react";
import { dismissCloseSpace, useSpaceCloseRequest } from "../../../lib/close-space-request";
import { lazyPage } from "../../../lib/lazy-page";
import { Dialog, Loading } from "../../../ui/atoms";
import { OverlayBoundary } from "../../LazyOverlay";

const CloseSpaceDialog = lazyPage(() => import("../../CloseSpaceDialog").then((m) => m.CloseSpaceDialog));

export function CloseSpaceHost() {
  const request = useSpaceCloseRequest();
  if (!request) return null;
  const close = () => dismissCloseSpace(request);
  return <OverlayBoundary open onClose={close}>
    <Suspense fallback={<Dialog open onClose={close} title={request.target.name}><Loading /></Dialog>}>
      <CloseSpaceDialog request={request} onClose={close} />
    </Suspense>
  </OverlayBoundary>;
}
