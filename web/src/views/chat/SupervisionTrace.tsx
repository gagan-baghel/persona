import { lazy, Suspense, type ComponentType } from "react";
import { isApprovalResult } from "../../lib/injected";
import type { ChatLine, UserMessage } from "../../lib/turns";
import type { LineProps } from "./Lines";

const SupervisionInput = lazy(() => import("./SupervisionInput"));

function renderTraceInput(user: UserMessage, mid: string, sid: string) {
  if (!user.rawInput || user.promptHidden || user.sourceInTrace || isApprovalResult(user.injected)) return null;
  return <Suspense fallback={null}><SupervisionInput items={user.rawInput} mid={mid} sid={sid} /></Suspense>;
}

export default function SupervisionTrace({ line, renderLine: Line, ...props }: LineProps & {
  line: Extract<ChatLine, { kind: "supervision" }>;
  renderLine: ComponentType<LineProps>;
}) {
  return (
    <div className="flex min-w-0 flex-col gap-3 border-l-2 border-tool-rail pl-3" data-supervision-trace>
      {line.lines.map((child) => (
        <Line key={child.id} {...props} line={child} trace renderTraceInput={renderTraceInput}
          dockTurnClock={("live" in child && child.live && props.dockTurnClock) || undefined}
          liveLabel={("live" in child && child.live && props.liveLabel) || undefined}
          streaming={child === line.lines.at(-1) || (child.kind === "segment" && child.live) ? props.streaming : undefined} />
      ))}
    </div>
  );
}
