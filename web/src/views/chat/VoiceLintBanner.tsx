import { useId } from "react";
import { t } from "../../i18n";
import type { VoiceAutoFixCode, VoiceLintReport } from "../../lib/voice-lint-wire";
import { DisclosureSection } from "../../ui/DisclosureSection";

export interface VoiceLintBannerProps {
  report?: VoiceLintReport;
  acked: boolean;
  onAckChange: (next: boolean) => void;
  edited: boolean;
  disabled?: boolean;
}

const AUTO_FIX_LABELS: Record<VoiceAutoFixCode, string> = {
  cjk_latin_space: "chat-interactions.voice_lint_auto_fix_cjk_latin_space",
  trailing_period: "chat-interactions.voice_lint_auto_fix_trailing_period",
};

function autoFixLabel(code: VoiceAutoFixCode): string {
  const key = AUTO_FIX_LABELS[code];
  return key ? t(key) : code;
}

/** Deterministic outbound voice-gate diagnostics on an approval card: prominent top red alert for
 *  hard_blocks (with side-by-side source vs draft clauses and explicit acknowledgement checkbox),
 *  plus a collapsed secondary DisclosureSection for non-blocking style notes and pre-card auto-fixes. */
export function VoiceLintBanner({ report, acked, onAckChange, edited, disabled = false }: VoiceLintBannerProps) {
  const ackId = useId();
  const softBodyId = useId();
  if (!report) return null;
  const hardBlocks = report.hard_blocks ?? [];
  const softHints = report.soft_hints ?? [];
  const autoFixes = report.auto_fixes ?? [];
  if (hardBlocks.length === 0 && softHints.length === 0 && autoFixes.length === 0) return null;

  const softHeader = softHints.length > 0
    ? t("chat-interactions.voice_lint_soft_hints_title", { count: softHints.length })
    : t("chat-interactions.voice_lint_auto_fixes_title");

  return (
    <div className="mb-2 flex min-w-0 flex-col gap-2" data-voice-lint-banner>
      {hardBlocks.length > 0 && (
        <div
          role="alert"
          data-voice-lint-hard-blocks
          className="flex min-w-0 flex-col gap-2 rounded-control bg-danger-wash px-3 py-2.5 text-red shadow-hairline"
        >
          <p className="text-xs font-semibold leading-snug text-red">
            {t("chat-interactions.voice_lint_hard_block_title", { count: hardBlocks.length })}
          </p>
          <ul className="flex flex-col gap-2">
            {hardBlocks.map((hb, idx) => (
              <li key={`${hb.code}-${idx}`} data-voice-lint-hard-block={hb.code} className="flex flex-col gap-1">
                <p className="text-xs leading-snug text-ink">{hb.msg || hb.code}</p>
                {(hb.source_clause || hb.out_clause) && (
                  <div className="grid grid-cols-1 gap-1.5 sm:grid-cols-2" data-voice-lint-clauses>
                    {hb.source_clause && (
                      <div className="rounded-sm bg-surface px-2 py-1 text-label leading-snug text-ink-2 shadow-hairline">
                        <span className="block font-medium text-ink-3">{t("chat-interactions.voice_lint_source_label")}</span>
                        <span data-voice-lint-source-clause className="break-words text-ink">{hb.source_clause}</span>
                      </div>
                    )}
                    {hb.out_clause && (
                      <div className="rounded-sm bg-surface px-2 py-1 text-label leading-snug text-ink-2 shadow-hairline">
                        <span className="block font-medium text-red">{t("chat-interactions.voice_lint_draft_label")}</span>
                        <span data-voice-lint-out-clause className="break-words text-ink">{hb.out_clause}</span>
                      </div>
                    )}
                  </div>
                )}
              </li>
            ))}
          </ul>
          <label
            htmlFor={ackId}
            className="flex cursor-pointer items-start gap-2 rounded-sm bg-surface/80 px-2 py-1.5 text-xs font-medium leading-snug text-ink"
          >
            <input
              id={ackId}
              type="checkbox"
              data-voice-lint-ack
              checked={acked}
              disabled={disabled}
              onChange={(e) => onAckChange(e.target.checked)}
              className="mt-0.5 h-3.5 w-3.5 shrink-0 accent-red"
            />
            <span>{t("chat-interactions.voice_lint_ack_checkbox")}</span>
          </label>
          {edited && (
            <p className="text-label leading-snug text-ink-3" data-voice-lint-edit-note>
              {t("chat-interactions.voice_lint_edit_unlocks_note")}
            </p>
          )}
        </div>
      )}
      {(softHints.length > 0 || autoFixes.length > 0) && (
        <DisclosureSection
          defaultOpen={false}
          lazy
          bodyId={softBodyId}
          data-voice-lint-soft-hints
          className="rounded-control bg-inset px-2.5 py-1.5 shadow-hairline"
          headerClassName="flex w-full min-w-0 items-center gap-1.5 text-label font-medium text-ink-3 hover:text-ink"
          bodyClassName="pt-1.5"
          header={<span className="min-w-0 truncate">{softHeader}</span>}
        >
          <div className="flex flex-col gap-1.5 text-label leading-snug text-ink-2">
            {softHints.length > 0 && (
              <ul className="flex flex-col gap-1">
                {softHints.map((sh, idx) => (
                  <li key={`${sh.code}-${idx}`} data-voice-lint-soft-hint={sh.code} className="break-words">
                    • {sh.msg || sh.code}
                  </li>
                ))}
              </ul>
            )}
            {autoFixes.length > 0 && (
              <div className="flex flex-col gap-0.5" data-voice-lint-auto-fixes>
                <span className="font-medium text-ink-3">{t("chat-interactions.voice_lint_auto_fixes_title")}</span>
                <ul className="flex flex-col gap-0.5">
                  {autoFixes.map((fix, idx) => (
                    <li key={`${fix}-${idx}`} className="break-words">
                      • {autoFixLabel(fix)}
                    </li>
                  ))}
                </ul>
              </div>
            )}
          </div>
        </DisclosureSection>
      )}
    </div>
  );
}
