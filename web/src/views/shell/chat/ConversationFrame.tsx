import { lazy, Suspense, type ReactNode } from "react";
import { useSidebarDerivedNav } from "../../../lib/labs";
import type { AssistantInfo, Item, Session } from "../../../lib/types";
import type { ProjectedConversationChrome } from "../../chat/conversation-chrome-placements";
import { ConversationTopicsSlot, type ConversationTopicsSlotProps } from "../../chat/ConversationTopicsSlot";
import type { LeaderTimelineBarProps } from "./LeaderTimelineBar";

const SessionRelationBar = lazy(() => import("../../chat/SessionRelationBar").then((m) => ({ default: m.SessionRelationBar })));
const LeaderTimelineBar = lazy(() => import("./LeaderTimelineBar"));

export interface LeaderView extends Pick<LeaderTimelineBarProps, "expanded" | "collapse" | "expand"> {
  barHidden: boolean;
  dismiss: () => void;
  restore: () => void;
}

/** The header and the embedded chat share the same projected view. Only the header can restore a dismissed bar. */
export function ConversationFrame({
  chromePlacements, session, assistantInfo, embedded, isMain, notFound, topics, leaderView, lines, displayItems, children,
}: {
  chromePlacements: ProjectedConversationChrome;
  session?: Session;
  assistantInfo: AssistantInfo | null;
  embedded?: boolean;
  isMain: boolean;
  notFound: boolean;
  topics: ConversationTopicsSlotProps | false;
  leaderView?: LeaderView;
  lines: LeaderTimelineBarProps["lines"];
  displayItems: readonly Item[];
  children: ReactNode;
}) {
  const derivedNav = useSidebarDerivedNav();
  const relation = chromePlacements.showRelationBar && derivedNav && !embedded && !isMain && !notFound && session && (
    <Suspense fallback={null}>
      <SessionRelationBar session={session} assistant={assistantInfo} />
    </Suspense>
  );
  return (
    <>
      {relation}
      {children}
      {topics && (!topics.layout || chromePlacements.showTopicsBar) && (
        <ConversationTopicsSlot key={`${topics.mid}/${topics.sid}`} {...topics} />
      )}
      {leaderView && (embedded || !leaderView.barHidden) && displayItems.some((it) => !it.withdrawn) && (
        <Suspense fallback={null}>
          <LeaderTimelineBar
            lines={lines}
            expanded={leaderView.expanded}
            collapse={leaderView.collapse}
            expand={leaderView.expand}
            onDismiss={embedded ? undefined : leaderView.dismiss}
          />
        </Suspense>
      )}
    </>
  );
}
