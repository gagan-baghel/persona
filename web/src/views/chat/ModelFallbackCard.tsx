// Above the composer while a session runs on the model Claude Code fell back to after an upstream refusal (#2528): the
// model the refused request asked for and the one Claude Code moved to (history, as the record says), the error since
// in Claude Code's own words, and the ways back. In a Persona conversation (headless) "Switch back" closes the idle
// process so the next start uses the configured model (sends nothing) and, in the main conversation, "New main chat"
// stays offered; a terminal session gets the manual step only. While a restore waits for a newer reply the card says
// only that the next message goes back: whether it runs is for that reply to show.
// Every chat gets the same card (#23233, cards audit D3, #24276): ErrorNotice's quiet card with an orange mark, one
// plain sentence, why, the way back, and the shared Details: three "label · value" lines in plain words, then the
// record (category, the refusal's words, the error since) under Original, folded, with Copy (DESIGN_SYSTEM.md 3.10.1).
// Models by their short names only. The way back differs: a Persona conversation has "Switch back to <model>"; a
// terminal session has the /model step in words, never a button, since the node does not type /model for the user (a
// typed /model may become the default for new sessions, server/internal/node/model_restore.go). ✕ puts the card away
// in this browser until the fallback says something new; the chat's model divider keeps the record.
import { useState, type ReactNode } from "react";
import { fallbackView, refusalFacts, type FallbackView } from "../../lib/model-fallback";
import { restoreErrorText, restoreModel } from "../../lib/model-restore";
import { replyModelName } from "../../lib/model-change";
import type { Session } from "../../lib/types";
import { Button } from "../../ui/atoms";
import { Disclosure } from "../../ui/Disclosure";
import { ErrorDetailsText, ErrorNotice } from "../../ui/ErrorNotice";
import { Icon } from "../../ui/icons";
import { t } from "../../i18n";
import { tRich } from "../../i18n/rich";
import { closedIn, closeIn } from "./Lines";

const DISMISSED_FALLBACKS = "persona.dismissedFallbacks";

/** What the card says now, for ✕: dismissing the fallback does not hide the news that the model is back. */
const cardState = (v: FallbackView) => `${v.original}>${v.fallback}>${v.pending ? "pending" : v.returning ? "returning" : "on"}`;

export function ModelFallbackCard({ session, headless, onNewMain }: { session: Session; headless: boolean; onNewMain?: () => void }) {
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState("");
  const chat = `${session.machine_id}/${session.session_id}`;
  const [closed, setClosed] = useState(() => closedIn(DISMISSED_FALLBACKS, chat));
  const v = fallbackView(session);
  if (!v) return null;
  const working = session.state === "working";
  const restore = async () => {
    setBusy(true);
    setError("");
    try {
      await restoreModel(session.machine_id, session.session_id);
      // the session's next push carries model_restore; nothing is claimed before it
    } catch (e) {
      setError(restoreErrorText(e));
    } finally {
      setBusy(false);
    }
  };
  const state = cardState(v);
  if (closed === state) return null;
  const canRestore = headless && !v.pending;
  const original = v.original ? replyModelName(v.original) : "";
  const now = replyModelName(v.fallback);
  const back = v.pending ? replyModelName(v.target || v.original) : v.returning ? replyModelName(v.returning) : "";
  const r = refusalFacts(session.model_fallback!);
  const raw = [
    r.category && t("chat-refusal.refusal_category", { category: r.category }),
    r.explanation,
    r.text,
    v.error && t("chat-refusal.error_after", { text: v.error }),
  ].filter(Boolean).join("\n");
  const message = back ? (v.pending ? t("chat-refusal.card_next", { model: back }) : t("chat-refusal.card_returning", { model: back })) : t("chat-refusal.card_title", { model: now });
  const description = v.returning && !v.pending
    ? t("chat-refusal.card_next_auto", { model: back })
    : v.pending
      ? undefined
      : v.cause && original
        ? t("chat-refusal.card_reason_cause", { from: original, model: now, cause: v.cause })
        : original
          ? t("chat-refusal.card_reason", { from: original, model: now })
          : t("chat-refusal.card_reason_unknown", { model: now });
  // a terminal session's way back, while there is one to take: the step the user types in Claude Code
  const step = !headless && !v.pending && !v.returning
    ? tRich(original ? "chat-refusal.terminal_step" : "chat-refusal.terminal_step_unknown", { model: original, command: <code className="font-mono text-ink">/model</code> })
    : undefined;
  return (
    <ErrorNotice
      role="status"
      data-testid="model-fallback"
      icon={<Icon name={v.returning && !v.pending ? "check" : "warning"} size={16} className={v.returning && !v.pending ? "text-green" : "text-orange"} />}
      message={<span className="font-medium">{message}</span>}
      description={
        (description || step || error) && (
          <>
            {description && <span data-testid={v.returning ? "model-fallback-returning" : undefined}>{description}</span>}
            {step && (
              <span className="block" data-testid="model-fallback-step">
                {step}
              </span>
            )}
            {error && (
              <span role="alert" className="block text-red">
                {error}
              </span>
            )}
          </>
        )
      }
      actions={
        (canRestore || onNewMain) && (
          <>
            {canRestore && !v.returning && (
              <Button size="sm" busy={busy} disabled={working || busy} onClick={() => void restore()}>
                {original ? t("chat-refusal.switch_back", { model: original }) : t("chat-refusal.restore")}
              </Button>
            )}
            {onNewMain && (
              <Button size="sm" onClick={onNewMain}>
                {t("chat-refusal.new_main")}
              </Button>
            )}
          </>
        )
      }
      details={
        <div className="flex flex-col gap-1" data-testid="model-fallback-details">
          {original && <Fact label={t("chat-refusal.label_original")}>{original}</Fact>}
          <Fact label={t("chat-refusal.label_now")}>{now}</Fact>
          <Fact label={t("chat-refusal.label_effect")}>
            {v.pending ? t("chat-refusal.unverified") : headless ? t("chat-refusal.no_promise") : t("chat-refusal.terminal_effect", { model: now })}
          </Fact>
          {raw && (
            <Disclosure kind="raw" className="mt-1" testId="model-fallback-original">
              <ErrorDetailsText text={raw} />
            </Disclosure>
          )}
        </div>
      }
      onDismiss={() => {
        closeIn(DISMISSED_FALLBACKS, chat, state);
        setClosed(state);
      }}
      dismissLabel={t("chat-refusal.dismiss")}
    />
  );
}

/** One "label · value" line of the details, in plain words. */
function Fact({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex min-w-0 gap-3 text-label leading-5">
      <span className="w-24 shrink-0 text-ink-3">{label}</span>
      <span className="min-w-0 [overflow-wrap:anywhere] text-ink-2">{children}</span>
    </div>
  );
}
