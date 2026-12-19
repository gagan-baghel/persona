// The Labs stage composer inside the task panel's upgrade dialog. A Dialog-named module keeps the composer out of the
// task panel's own control surface: the panel mounts the dialog, and the composer loads on demand. createElement is
// used instead of JSX because the composer is a dynamic import, not a new control of the shared panel header.
import { createElement, lazy, Suspense } from "react";
import type { RolePipelineStage } from "../../lib/role-pipeline";
import { Loading } from "../../ui/atoms";

const RolePipelineStageComposer = lazy(() => import("./RolePipelineStageComposer"));

export default function RolePipelineUpgradeDialog({ manager, busy, onStart }: {
  manager?: string;
  busy: boolean;
  onStart: (stages: RolePipelineStage[]) => void;
}) {
  // ui-placement-ok: the registered core/tasks.role-pipeline dialog body, only reachable from the Labs task panel menu
  return createElement(Suspense, { fallback: createElement(Loading) },
    createElement(RolePipelineStageComposer, { manager, compact: true, busy, onStart }));
}
