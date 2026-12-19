import { lazy, Suspense } from "react";
import { t } from "../../i18n";
import { activityOf } from "../../lib/format";
import { stateName } from "../../lib/state-labels";
import type { Session } from "../../lib/types";
import { useStore } from "../../lib/store";

// Keep the execution query and tooltip out of the shared startup bundle.
const Badge = lazy(() => import("./MainRuntimeBadge").then((m) => ({ default: m.MainRuntimeBadge })));
const RotationNotice = lazy(() => import("./MainRotationNotice").then((m) => ({ default: m.MainRotationNotice })));

export function MainRuntimeSlot(props: { sid?: string; starting?: boolean }) {
  return <Suspense fallback={null}><Badge {...props} /></Suspense>;
}

/** The main execution report never describes a direction. Use the direction's own live row. */
function directionRuntimeSummary(session: Session): string {
  if (session.starting) return t("main-runtime.direction_starting");
  const state = activityOf(session);
  if (state === "unknown") return "";
  return t("main-runtime.direction_state", { state: state === "idle" ? t("main-runtime.ready") : stateName(state) });
}

/** Only the main chat can rotate into a separate archive. A direction keeps its previous sections in this chat. */
export function MainRotationSlot({ sid, manager, section }: { sid?: string; manager?: string; section?: number }) {
  const rotated = useStore((s) => Boolean(s.assistant?.main_rotated_from && (s.assistant.main || undefined) === sid));
  if (section) {
    return <span>{t("assistant-assistantchat.fresh_section_notice", { number: section })}</span>;
  }
  return rotated ? <Suspense fallback={null}><RotationNotice sid={sid} manager={manager} /></Suspense> : null;
}

/** Main execution has a dedicated report. Directions already receive live state on the conversation row. */
export function PersistentAssistantStatus({ sid, manager, direction, section, showRuntime }: {
  sid: string; manager?: string; direction?: Session; section?: number; showRuntime: boolean;
}) {
  if (!direction) return <MainRotationSlot sid={sid} manager={manager} />;
  if (direction.session_id !== sid) return null;
  const runtime = showRuntime && directionRuntimeSummary(direction);
  if (!runtime && !section) return null;
  return (
    <div role="status" className="flex shrink-0 flex-wrap items-center justify-end gap-x-4 px-4 py-1 text-xs text-ink-2">
      {section && <MainRotationSlot sid={sid} manager={manager} section={section} />}
      {runtime && <span data-main-runtime>{runtime}</span>}
    </div>
  );
}
