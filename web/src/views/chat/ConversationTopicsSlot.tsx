// Lightweight first-screen gate for Conversation Topics: loads the bar and drawer chunk only when the hub
// advertises `conversation_topics` (or a non-default manager conversation is open), keeping cold startup lean.
import { lazy, memo, Suspense, useEffect, useState } from "react";
import { useConversationTopicsBarShown } from "../../lib/conversation-topics-bar";
import { otherManager } from "../../lib/manager-choice";
import { hubHas, useStore } from "../../lib/store";
import type { DisplayLayout } from "../display-placement-edits";

const CONVERSATION_TOPICS_FEATURE = "conversation_topics";
const ConversationTopicsBar = lazy(() => import("./ConversationTopicsBar"));

export interface ConversationTopicsSlotProps {
  layout?: DisplayLayout;
  sid: string;
  mid: string;
  manager?: string;
  persistentFallback?: boolean;
  onJumpToItem: (itemId: string) => void;
  onOpenTodo: (todoId: string) => void;
}

export const ConversationTopicsSlot = memo(function ConversationTopicsSlot({
  layout,
  sid,
  mid,
  manager,
  persistentFallback,
  onJumpToItem,
  onOpenTodo,
}: ConversationTopicsSlotProps) {
  const localShown = useConversationTopicsBarShown();
  const defaultFeatureOn = useStore((s) => hubHas(s.features, CONVERSATION_TOPICS_FEATURE));
  const featuresReady = useStore((s) => s.features.length > 0);
  const nonDefault = Boolean(otherManager(manager));
  const featureAvailable = nonDefault ? featuresReady : defaultFeatureOn;
  // Once activated for this conversation, keep mounted so a rolling-upgrade capability drop shows unavailable
  // rather than silently disappearing or pretending there are zero pending topics.
  const [everActive, setEverActive] = useState(featureAvailable);
  useEffect(() => {
    if (featureAvailable) setEverActive(true);
  }, [featureAvailable]);

  if ((!layout && !localShown) || (!featureAvailable && !everActive)) return null;

  return (
    <Suspense fallback={null}>
      <ConversationTopicsBar
        layout={layout}
        sid={sid}
        mid={mid}
        manager={manager}
        persistentFallback={persistentFallback}
        featureAvailable={featureAvailable}
        nonDefaultManager={nonDefault}
        onJumpToItem={onJumpToItem}
        onOpenTodo={onOpenTodo}
      />
    </Suspense>
  );
});
