// The side panel's card Details (views/chat/card-details.ts, #24195): the panel's header and the element the card draws
// its Details into. Its own chunk, loaded when a card first opens its Details on a wide screen.
import { useCallback, useEffect } from "react";
import { t } from "../../i18n";
import { PanelHeader } from "../../ui/PanelHeader";
import { setCardDetailsTarget, useCardDetails } from "./card-details";

export function CardDetailsPanel({ detailsKey, onClose }: { detailsKey: string; onClose: () => void }) {
  const shown = useCardDetails(detailsKey);
  const target = useCallback((el: HTMLDivElement | null) => setCardDetailsTarget(detailsKey, el), [detailsKey]);
  // the card went (answered, or its chat closed): nothing is left to show
  const gone = !shown;
  useEffect(() => {
    if (gone) onClose();
  }, [gone, onClose]);
  return (
    <div className="flex h-full min-h-0 flex-col">
      <PanelHeader icon="info" title={shown?.title || t("ui-disclosure.details")} onClose={onClose} />
      <div ref={target} className="min-h-0 flex-1 overflow-y-auto px-4 py-3" data-card-details-panel={detailsKey} />
    </div>
  );
}
