// The line over an Agent's composer once its prompt cache has most likely expired (#18249, docs/integrations/
// claude-integration.md "Expired prompt cache"): the next message writes the whole context to the cache again, about
// so many tokens and, when the catalog prices the model, about so much more than usual. It blocks nothing: Send sends
// as always; Continue in a new chat and Compact first are the cheaper ways on, and × hides it until the cache expires
// again after a later reply (remembered in this browser only). Loaded only when it shows.

import { useState } from "react";
import { t } from "../../i18n";
import { formatTokens } from "../../lib/tokens";
import { bareModel } from "../../lib/model-change";
import { promptCacheExtraUsd } from "../../lib/prompt-cache-cost";
import type { PromptCache } from "../../lib/prompt-cache-wire";
import { formatCost, usePrices } from "../../lib/turn-cost";
import type { Session } from "../../lib/types";
import { Button, IconButton } from "../../ui/atoms";
import { useContinueInNewChat } from "../shell/chat/ContextRestartNotice";

const NO_IDS: string[] = [];

/** The first sentence by the cache's lifetime; a lifetime this app does not know reads as unreported. */
function lead(ttl: string): string {
  if (ttl === "five_minutes") return t("chat-promptcache.five_minutes");
  if (ttl === "one_hour") return t("chat-promptcache.one_hour");
  return t("chat-promptcache.unreported");
}

export function PromptCacheNotice({ session, cache, onCompact }: {
  session: Session;
  cache: PromptCache;
  /** Sends /compact as the composer would; absent while the composer cannot send. */
  onCompact?: () => Promise<boolean>;
}) {
  const key = "prompt-cache-dismissed:" + JSON.stringify([session.manager, session.machine_id, session.session_id]);
  const [dismissed, setDismissed] = useState(() => {
    try { return localStorage.getItem(key); } catch { return null; }
  });
  const [compacting, setCompacting] = useState(false);
  const dismiss = () => {
    setDismissed(cache.expires_at);
    try { localStorage.setItem(key, cache.expires_at); } catch { /* The line stays hidden while this chat is open. */ }
  };
  const { start, starting } = useContinueInNewChat(session, false, dismiss);
  const model = session.model ? bareModel(session.model) : "";
  const prices = usePrices(model ? [model] : NO_IDS);
  if (dismissed === cache.expires_at || !prices.ready) return null;

  const extra = model ? promptCacheExtraUsd(cache, prices.price(model)) : null;
  // The compaction divider's counts: "32 万" in Chinese, the language's compact form elsewhere ("320K")
  const tokens = formatTokens(cache.rewrite_tokens);
  const detail = extra !== null
    ? t("chat-promptcache.detail_cost", { tokens, cost: formatCost(extra) })
    : t("chat-promptcache.detail_tokens", { tokens });
  const compact = onCompact && (async () => {
    setCompacting(true);
    try {
      if (await onCompact()) dismiss();
    } finally {
      setCompacting(false);
    }
  });
  const busy = starting || compacting;

  return (
    <div data-prompt-cache-notice role="status" className="flex flex-wrap items-center gap-2 rounded-control bg-orange-tint px-3 py-1.5 text-xs text-ink">
      <span className="min-w-32 flex-1">{t("chat-promptcache.line", { lead: lead(cache.ttl), detail })}</span>
      <Button tone="quiet" className="touch-hit shrink-0 whitespace-nowrap" onClick={() => void start()} disabled={busy}>
        {starting ? t("chat-contextrestart.starting") : t("chat-contextrestart.continue")}
      </Button>
      {compact && (
        <Button tone="quiet" className="touch-hit shrink-0 whitespace-nowrap" onClick={() => void compact()} disabled={busy}>
          {t("chat-promptcache.compact")}
        </Button>
      )}
      <IconButton icon="x" label={t("chat-promptcache.dismiss")} onClick={dismiss} disabled={busy} />
    </div>
  );
}
