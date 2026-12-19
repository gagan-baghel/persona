// The Overview's own chart cards draw validated UIItem specs through the extension chart engine, exactly as an
// extension card's chart does (ViewBody.tsx dispatch): ExtensionChart is the lazyPage registered in
// view-sections-lazy.tsx with { idle: true }, so the 500-line SVG engine stays in its own chunk and is prefetched at
// idle; this module must never import ../extensions/ExtensionChart directly (code-views-lazy.test.ts guards the entry).
// While that chunk loads, ChartFrame draws the same header and an empty plot of the chart's height, so the section
// does not jump when the engine arrives (the same fallback ViewBody uses).
import { Suspense } from "react";
import type { UIItem } from "../../../lib/extension-ui";
import { ChartFrame, LABEL_H, plotHeight } from "../../extensions/ChartFrame";
import { ExtensionChart } from "../../extensions/view-sections-lazy";

export function OverviewChart({ item, compact }: { item: UIItem; compact?: boolean }) {
  return (
    <Suspense
      fallback={
        <ChartFrame item={item} compact={compact}>
          <div aria-hidden data-overview-chart-placeholder style={{ height: plotHeight(compact) + LABEL_H }} />
        </ChartFrame>
      }
    >
      <ExtensionChart item={item} compact={compact} />
    </Suspense>
  );
}
