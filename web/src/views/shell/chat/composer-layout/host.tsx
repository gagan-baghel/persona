import { createContext, useContext, useMemo, type ReactNode } from "react";
import { usePublicUIPlacements } from "../../../../lib/ui-placements-client";
import { PHONE, useMedia } from "../../../../lib/viewport";
import { resolveComposerLayout, type ComposerEntry, type ComposerLayoutPlan, type ComposerScene } from "../../../chat/composer-layout/resolve";

export const ComposerLayout = createContext<ComposerLayoutPlan | null>(null);
export const ComposerStatus = createContext<(entry: ComposerEntry) => ReactNode>(() => null);

export function StatusControl({ entry }: { entry: ComposerEntry }) {
  return useContext(ComposerStatus)(entry);
}

export function StandaloneLayout({ children, scene = "standalone" }: { children: ReactNode; scene?: ComposerScene }) {
  const snapshot = usePublicUIPlacements();
  const phone = useMedia(PHONE);
  const plan = useMemo(() => resolveComposerLayout(snapshot, phone ? "compact" : "regular", scene), [snapshot, phone, scene]);
  return <ComposerLayout.Provider value={plan}>{children}</ComposerLayout.Provider>;
}
