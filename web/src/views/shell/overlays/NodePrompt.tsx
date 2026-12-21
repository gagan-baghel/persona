// The small dialogs commands and safety checks ask with: a name for a rename, a yes for a close, or two safe
// destinations. Mounted once by the app shell, independent of whether the sidebar is full, folded or absent: only this
// watch of lib/node-ask.ts is on every first screen; the dialogs (views/NodeAskDialog.tsx) load when a command first asks
// (#17142).
import { useSyncExternalStore } from "react";
import { answerAsk, getAsk, subscribeAsk, type NodeAsk } from "../../../lib/node-ask";
import { lazyOverlay } from "../../LazyOverlay";

const NodeAskDialog = lazyOverlay(() => import("../../NodeAskDialog").then((m) => m.NodeAskDialog));

/** A question whose dialog could not load (offline, a redeploy) is answered as cancelled, so its command goes on. */
function cancel(ask: NodeAsk) {
  answerAsk();
  if (ask.kind === "text") ask.resolve(null);
  else if (ask.kind === "confirm") ask.resolve(false);
  else ask.resolve(null);
}

export function NodePrompt() {
  const ask = useSyncExternalStore(subscribeAsk, getAsk, getAsk);
  if (!ask) return null;
  return <NodeAskDialog ask={ask} onClose={() => cancel(ask)} />;
}
