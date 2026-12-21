// What a voice call draws in the conversation's page besides the composer's entry (docs/assistant/voice.md 6.2,
// docs/web/web.md "Voice chat"): the bar (VoiceBar.tsx), its captions as the thread's last rows, the row that stays after a
// call ended by itself, and the dialog that says why a call cannot start here. A chunk of its own, off the first screen:
// VoiceParts.tsx loads it with the call's code when the page's first call starts (so the bar takes the composer's place
// at once), or once the composer's button explains instead of starting. Each part reads the call itself, so ChatView
// (the hot path) only learns whether a call is on.
import { useId, useState } from "react";
import { t } from "../../../i18n";
import { navigate } from "../../../lib/router";
import { CAPTIONS_SHOWN } from "../captions";
import { useVoiceCall, useVoiceSnapshot, voiceCalls, type VoiceOwner } from "../calls";
import { endNote, extensionSettings, unavailableNote } from "../notes";
import { refreshVoiceNow } from "../support";
import { SpeechSetupOffer } from "../../../components/SpeechSetupOffer";
import { setUpCallsSpeech } from "../../../lib/speech-setup";
import { Button, Dialog } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { CaptionRow } from "./VoiceBar";
import type { VoiceUnavailableWhy } from "./VoiceParts";

export { VoiceBar } from "./VoiceBar";

/** Why the composer's voice button cannot start a call here, what its click opens: `why` is the availability it explains
 *  and the hub's HTTPS address for this page (null when it advertises none). */
export function VoiceUnavailableDialog({ open, why, onClose }: { open: boolean; why: VoiceUnavailableWhy | null; onClose: () => void }) {
  const note = why ? unavailableNote(why.availability, why.https) : null;
  // The hub recommends a speech service for calls (#23457): its steps and its button, set up right here.
  const offer = why?.availability.kind === "needsSetup" ? why.availability.offer : undefined;
  const titleId = useId();
  if (offer) {
    return (
      <Dialog
        open={open}
        onClose={onClose}
        width={480}
        labelledBy={titleId}
        footer={
          <>
            <Button
              tone="quiet"
              testId="speech-setup-other-service"
              onClick={() => {
                onClose();
                navigate(extensionSettings());
              }}
            >
              {t("speech-setup.other_service")}
            </Button>
            <Button tone="quiet" onClick={onClose}>{t("voice.close")}</Button>
          </>
        }
      >
        <SpeechSetupOffer offer={offer} titleId={titleId} post={setUpCallsSpeech} onDone={() => {
          void refreshVoiceNow();
          onClose();
        }} />
      </Dialog>
    );
  }
  return (
    <Dialog
      open={open}
      onClose={onClose}
      title={note?.title}
      width={420}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>{t("voice.close")}</Button>
          {note?.settings && (
            <Button
              tone="primary"
              onClick={() => {
                onClose();
                navigate(note.settings!);
              }}
            >
              {t("voice.open_settings")}
            </Button>
          )}
          {note?.https && (
            <Button tone="primary" icon="external" href={note.https}>
              {t("voice.open_https")}
            </Button>
          )}
        </>
      }
    >
      <p data-testid="voice-unavailable" className="text-[13px] leading-relaxed whitespace-pre-line text-ink-2">{note?.message}</p>
      {note?.https && <p className="mt-2 rounded-control bg-inset px-2.5 py-1.5 font-mono text-[12px] break-all text-ink shadow-hairline">{new URL(note.https).origin}</p>}
    </Dialog>
  );
}

/** A call is live with another conversation, or on another of the owner's devices (`elsewhere`: other is the device),
 *  and this one's call button was clicked: end that one and call here, or not (the iPhone's question). The confirm
 *  starts the call inside its own click. */
export function VoiceReplaceDialog({ open, other, name, elsewhere, onConfirm, onClose }: { open: boolean; other: string; name: string; elsewhere?: boolean; onConfirm: () => void; onClose: () => void }) {
  return (
    <Dialog
      open={open}
      onClose={onClose}
      width={400}
      footer={
        <>
          <Button tone="quiet" onClick={onClose}>{t("voice.cancel")}</Button>
          <Button tone="primary" onClick={onConfirm}>{t("voice.replace_confirm")}</Button>
        </>
      }
    >
      <p data-testid="voice-replace" className="text-meta leading-relaxed text-ink">
        {elsewhere ? t("voice.elsewhere_question", { device: other }) : t("voice.replace_question", { other, name })}
      </p>
    </Dialog>
  );
}

/** The call's captions at the end of the thread: temporary rows, in this tab only, not saved (docs/assistant/voice.md 1.2
 *  C): the last few, in the order they were said; ⋯ › All captions has them all. Not a live region: a screen reader
 *  would read them over the voice itself. */
export function VoiceTail({ owner, persona }: { owner: VoiceOwner; persona: string }) {
  const call = useVoiceCall(owner);
  const snap = useVoiceSnapshot(call);
  const captions = snap?.captions.slice(-CAPTIONS_SHOWN) ?? [];
  if (!captions.length) return null;
  return (
    <div data-testid="voice-tail" aria-label={t("voice.tail_title")} className="flex flex-col gap-1.5 border-l-2 border-ai/40 pl-3" style={{ animation: "fade-up 200ms ease-out both" }}>
      <div className="flex items-center gap-1.5 text-[11.5px] font-medium text-ink-3">
        <Icon name="voice" size={12} stroke={2.2} />
        <span className="truncate">{t("voice.tail_title")}</span>
      </div>
      {captions.map((c) => (
        <div key={c.id} data-voice-caption={c.role} data-final={c.final || undefined}>
          <CaptionRow who={c.role === "user" ? t("voice.you") : persona} user={c.role === "user"} text={c.text} final={c.final} />
        </div>
      ))}
    </div>
  );
}

/** Over the composer after a call ended by itself, until the page leaves the conversation: "Voice ended · <why>", with
 *  Continue (an ending that may just pass) or Retry (a failure), Open settings and Details (the extension's own words). */
export function VoiceEnded({ owner }: { owner: VoiceOwner }) {
  const call = useVoiceCall(owner);
  const snap = useVoiceSnapshot(call);
  const [details, setDetails] = useState(false);
  if (!call || !snap || snap.phase.kind !== "ended") return null;
  const note = endNote(snap.phase.end, call.extensionID, call.manager);
  if (!note) return null;
  return (
    <div role="status" data-testid="voice-ended" className="flex flex-wrap items-center gap-x-2 gap-y-1.5 rounded-[12px] bg-inset px-3 py-2 text-[12.5px] shadow-hairline" style={{ animation: "fade-up 200ms ease-out both" }}>
      <span className="flex min-w-[12rem] flex-1 items-center gap-2">
        <Icon name="voice" size={13} stroke={2.2} className="shrink-0 text-ink-3" />
        <span className="min-w-0 text-ink-2">{t("voice.ended", { why: note.text })}</span>
      </span>
      <span className="ml-auto flex flex-wrap items-center gap-1.5">
        {note.again && (
          <Button tone="secondary" className="h-7 px-2.5 text-[12px]" onClick={() => voiceCalls.resume(owner)}>
            {note.again === "resume" ? t("voice.continue") : t("voice.retry")}
          </Button>
        )}
        {note.settings && (
          <Button tone="quiet" className="h-7 px-2.5 text-[12px]" onClick={() => navigate(note.settings!)}>
            {t("voice.open_settings")}
          </Button>
        )}
        {note.details && (
          <Button tone="quiet" className="h-7 px-2.5 text-[12px]" onClick={() => setDetails(true)}>
            {t("voice.details")}
          </Button>
        )}
        <button
          type="button"
          aria-label={t("voice.close")}
          title={t("voice.close")}
          onClick={() => voiceCalls.leave(owner)}
          className="touch-hit flex size-7 shrink-0 items-center justify-center rounded-[8px] text-ink-3 transition-colors hover:bg-hover hover:text-ink"
        >
          <Icon name="x" size={13} stroke={2.2} />
        </button>
      </span>
      <Dialog open={details} onClose={() => setDetails(false)} title={t("voice.details")} width={460}>
        <pre className="max-h-60 overflow-auto rounded-[8px] bg-inset px-2.5 py-2 font-mono text-[12px] whitespace-pre-wrap text-ink shadow-hairline">{note.details}</pre>
      </Dialog>
    </div>
  );
}
