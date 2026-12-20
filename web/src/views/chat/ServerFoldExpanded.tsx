import { memo, useCallback, useEffect, useMemo, useRef, useState } from "react";
import { t } from "../../i18n";
import { chatLines } from "../../lib/turns";
import type { Item } from "../../lib/types";
import { Button, Loading } from "../../ui/atoms";
import type { ServerBackgroundFoldLine } from "../assistant/Handoff";
import { useChatContext } from "./chat-context";
import { ChatLineView } from "./Lines";
import type { ExpandedBackgroundFold } from "./useTranscript";

/** Lazily loaded body for one server-side KindFold(scope="background") entry backed by session-memory cache. */
export default memo(function ServerFoldExpanded({
  line,
  cached,
  mid,
  sid,
  expandBackgroundFold,
  expandFold,
}: {
  line: ServerBackgroundFoldLine;
  cached?: ExpandedBackgroundFold;
  mid: string;
  sid: string;
  expandBackgroundFold?: (f: Item, options?: { continueFrom?: number }) => Promise<ExpandedBackgroundFold | null>;
  expandFold: (f: Item) => Promise<boolean | void>;
}) {
  const { collaborationRoles } = useChatContext();
  const [loading, setLoading] = useState(false);
  const [error, setError] = useState<string | undefined>();
  const inFlight = useRef(false);

  const load = useCallback((continueFrom?: number) => {
    if (!expandBackgroundFold || inFlight.current) return;
    inFlight.current = true;
    setLoading(true);
    setError(undefined);
    void expandBackgroundFold(line.item, continueFrom !== undefined ? { continueFrom } : undefined)
      .catch((err: unknown) => {
        setError(err instanceof Error ? err.message : "load failed");
      })
      .finally(() => {
        inFlight.current = false;
        setLoading(false);
      });
  }, [expandBackgroundFold, line.item]);

  useEffect(() => {
    if (!cached && !inFlight.current && !error && expandBackgroundFold) load();
  }, [cached, error, expandBackgroundFold, load]);

  const retry = useCallback(() => load(), [load]);
  const expand = useCallback(() => load(cached?.nextFrom), [cached?.nextFrom, load]);

  const expandedLines = useMemo(
    () => (cached?.items.length ? chatLines(cached.items, { background: false, collaborationRoles }) : []),
    [cached?.items, collaborationRoles],
  );

  if (!cached && loading) {
    return (
      <div className="py-1" data-server-fold-loading={line.id}>
        <Loading label={t("chat-leader-view.bg_fold_loading")} />
      </div>
    );
  }
  if (!cached && error) {
    return (
      <div className="flex items-center gap-2 py-1 text-xs text-ink-3" data-server-fold-error={line.id}>
        <span>{t("chat-leader-view.bg_fold_load_failed")}</span>
        <Button size="sm" tone="quiet" onClick={retry}>
          {t("chat-lines.retry")}
        </Button>
      </div>
    );
  }
  return (
    <div className="flex min-w-0 flex-col gap-1.5" data-server-fold-body={line.id}>
      {expandedLines.map((child) => (
        <div key={child.id} className="flex min-w-0 flex-col gap-2" data-background-fold-item={child.id}>
          <ChatLineView line={child} mid={mid} sid={sid} expandFold={expandFold} assistant />
        </div>
      ))}
      {cached?.more && cached.nextFrom !== undefined && (
        <div className="pt-1">
          <Button size="sm" tone="quiet" disabled={loading} onClick={expand} data-server-fold-more={line.id}>
            {loading ? t("chat-leader-view.bg_fold_loading") : t("chat-leader-view.bg_fold_load_more")}
          </Button>
        </div>
      )}
    </div>
  );
});
