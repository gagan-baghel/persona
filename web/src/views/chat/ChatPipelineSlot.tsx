// The outer command plane beside a chat: the direction leader's concurrent pipeline strip, or the full role rail on a
// standalone Agent page. ChatView mounts this chunk only while collaboration_roles is on; it makes no request itself.
import { lazy, Suspense } from "react";
import { useStore } from "../../lib/store";

const DirectionPipelineStrip = lazy(() => import("../assistant/DirectionPipelineStrip"));
const RolePipelineRail = lazy(() => import("../assistant/RolePipelineRail"));

export default function ChatPipelineSlot({ mid, sid, assistant, main, chrome, direction, manager }: {
  mid: string;
  sid: string;
  assistant: boolean;
  main: boolean;
  chrome: boolean;
  direction?: string;
  manager?: string;
}) {
  const on = useStore((s) => s.assistant?.collaboration_roles === true);
  if (!on) return null;
  if (assistant) {
    if (main || !direction) return null;
    return <Suspense fallback={null}><DirectionPipelineStrip sid={sid} name={direction} manager={manager} /></Suspense>;
  }
  if (chrome) return null;
  return <Suspense fallback={null}><RolePipelineRail mid={mid} sid={sid} /></Suspense>;
}
