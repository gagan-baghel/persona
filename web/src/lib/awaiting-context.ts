import { createContext } from "react";

/** Session/segment-scoped authoritative set of ToolStep ids that should render the waiting-for-approval state.
 *  Provided once over the full intended scope (a whole session in ChatView, or one segment/subtree in tests); nested
 *  WorkGroups and WorkNodes consume it instead of resolving command-only cards independently. Null means "no shared
 *  assignment": a row falls back to its own per-call matcher (standalone use, other surfaces). */
export const AwaitingMapContext = createContext<ReadonlySet<string> | null>(null);
