// The sidebar's hub notice slot. Its status subscription and row load just after the first screen commits, and draw only
// once their chunk is ready: no Suspense boundary may hold the sidebar back. A failed chunk is reported and draws nothing;
// the slot's next mount asks again.
import { useEffect, useState } from "react";
import { reportBoundary } from "../../lib/error-hook";
import { lazyPage } from "../../lib/lazy-page";
import { isChunkError } from "../PageBoundary";

const HubNoticeBody = lazyPage(() => import("./HubNoticeBody").then((m) => m.HubNoticeBody));

export function HubNoticeLine({ onNavigate }: { onNavigate?: () => void }) {
  const [ready, setReady] = useState(HubNoticeBody.ready);
  useEffect(() => {
    if (ready) return;
    let live = true;
    HubNoticeBody.preload().then(
      () => live && setReady(true),
      (error: unknown) => reportBoundary(error, "hub_notice", isChunkError(error)),
    );
    return () => {
      live = false;
    };
  }, [ready]);
  return ready ? <HubNoticeBody onNavigate={onNavigate} /> : null;
}
