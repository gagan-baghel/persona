import { t } from "../../i18n";
import { useStore } from "../../lib/store";
import type { Session } from "../../lib/types";
import { dismissUltracodeLost, lostShown, setUltracode, shownOn, useUltracodeAsk } from "../../lib/ultracode";
import { IconButton, Spinner, toast } from "../../ui/atoms";
import { Icon } from "../../ui/icons";

/** Over the composer after a resume turned it off (`ultracode_lost_at`): one line, "Turn back on" (one request; the
 *  node clears the line once it is on) and × to dismiss it. While the request waits for the turn: "Applies next turn". */
export function UltracodeLostNote({ session }: { session: Session }) {
  const features = useStore((s) => s.features);
  const ask = useUltracodeAsk(session);
  if (!lostShown(session, features)) return null;
  const waiting = shownOn(session, ask) && Boolean(session.ultracode_pending);
  const reopen = async () => {
    const r = await setUltracode(session, true);
    if (!r.ok) toast(t("ultracode.failed", { error: r.error }), "error");
  };
  const dismiss = async () => {
    const r = await dismissUltracodeLost(session);
    if (!r.ok) toast(t("ultracode.dismiss_failed", { error: r.error }), "error");
  };
  return (
    <div role="status" data-testid="ultracode-lost" className="flex h-9 shrink-0 items-center gap-2 rounded-xl bg-surface pr-1 pl-3 text-tree-row shadow-hairline" style={{ animation: "fade-up 200ms ease-out both" }}>
      <Icon name="layers" size={13} stroke={2.2} className="shrink-0 text-ai" />
      <span className="min-w-0 flex-1 truncate text-ink-2" title={t("ultracode.lost")}>{t("ultracode.lost")}</span>
      {waiting ? (
        <span className="shrink-0 whitespace-nowrap text-label text-ink-3">{t("ultracode.pending")}</span>
      ) : (
        <button
          type="button"
          data-testid="ultracode-reopen"
          disabled={ask?.sending}
          onClick={() => void reopen()}
          className="flex shrink-0 items-center gap-1 whitespace-nowrap font-medium text-accent enabled:hover:underline disabled:opacity-50"
        >
          {ask?.sending ? <Spinner size={11} /> : <Icon name="retry" size={12} stroke={2.2} />}
          {t("ultracode.reopen")}
        </button>
      )}
      <IconButton icon="x" label={t("ultracode.dismiss")} onClick={() => void dismiss()} size={26} iconSize={13} />
    </div>
  );
}
