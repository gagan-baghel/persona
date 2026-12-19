import { memo, useMemo } from "react";
import { onDemand } from "../lib/on-demand";
import { findPathRefs } from "../lib/path-refs";
import type { PathTextProps } from "./PathLinks";

const renderer = onDemand(() => import("./PathLinks"));

/** Draw the original words immediately; only messages naming a potential path load the link renderer. */
export const PathTextOnDemand = memo(function PathTextOnDemand(props: PathTextProps & { text: string }) {
  const { text, mid } = props;
  const needed = useMemo(() => Boolean(mid) && findPathRefs(text, 1).length > 0, [mid, text]);
  const ready = renderer.useModule(needed);
  return needed && ready ? <ready.PathText {...props} /> : <>{text}</>;
});
