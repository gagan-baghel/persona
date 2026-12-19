// The hub's speech setup offer (#23457, docs/extensions/volcengine-speech.md "Recommending it"), where meetings or calls
// are started without a speech service: the service it recommends, its few steps (links to the provider's console
// pages) and one button. The words, the steps and what the button does all come from the hub; the button asks for the
// key here when the offer asks for one and posts it, and the hub turns the service on and uses it.
import { useEffect, useId, useRef, useState } from "react";
import { t } from "../i18n";
import { errorText, isAbort } from "../lib/api";
import type { SpeechSetup, SpeechSetupOffer as Offer } from "../lib/speech-setup";
import { Button, cx, Dialog, IconButton, SECRET_INPUT, toast } from "../ui/atoms";
import { Icon } from "../ui/icons";

/** The offer as the hub words it; `post` is the capability's setup route (setUpMeetingsSpeech, setUpCallsSpeech);
 *  `titleId` names its heading for a dialog that has no title of its own. */
export function SpeechSetupOffer({ offer, post, onDone, titleId }: { offer: Offer; post: (key?: string) => Promise<SpeechSetup>; onDone: (s: SpeechSetup) => void; titleId?: string }) {
  const [asking, setAsking] = useState(false);
  const [busy, setBusy] = useState(false);
  const steps = offer.steps ?? [];
  const run = async (key?: string) => {
    setBusy(true);
    try {
      const after = await post(key);
      toast(t("speech-setup.done", { name: offer.name }), "ok");
      onDone(after);
      return "";
    } catch (e) {
      if (isAbort(e)) return "";
      const why = errorText(e);
      if (!key) toast(why, "error");
      return why;
    } finally {
      setBusy(false);
    }
  };
  const button = (wide: boolean) => (
    <Button tone="primary" icon={offer.asks_key ? "key" : "voice"} busy={busy && !asking} disabled={busy} testId="speech-setup-action"
      onClick={() => (offer.asks_key ? setAsking(true) : void run())} className={cx("whitespace-nowrap", wide && "h-10 w-full")}>
      {offer.action}
    </Button>
  );
  return (
    <div data-testid="speech-setup-offer" className="flex flex-col gap-3">
      <div className="flex items-start gap-3">
        <span className="flex size-9 shrink-0 items-center justify-center rounded-control bg-accent/10 text-accent">
          <Icon name="voice" size={18} />
        </span>
        <div className="min-w-0 flex-1">
          <h3 id={titleId} className="text-card-title font-semibold text-ink">{offer.title}</h3>
          <p className="mt-0.5 text-meta leading-relaxed text-ink-2">{offer.summary}</p>
        </div>
      </div>
      {steps.length > 0 && (
        <ol className="flex flex-col">
          {steps.map((s, i) => {
            const last = i === steps.length - 1;
            return (
              <li key={i} className="flex items-center gap-2.5 border-t border-line py-2.5">
                <span className="flex size-5 shrink-0 items-center justify-center self-start rounded-full bg-accent/10 text-submeta font-semibold text-accent tabular-nums">
                  {i + 1}
                </span>
                <span className="min-w-0 flex-1 text-meta leading-relaxed">
                  <span className="block font-semibold text-ink">{s.title}</span>
                  {s.description && <span className="block text-ink-2">{s.description}</span>}
                  {/* a phone keeps the words full width: the link goes under them */}
                  {s.url && <span className="sm:hidden">{link(s.url, s.link_label)}</span>}
                </span>
                {s.url ? (
                  <span className="shrink-0 self-start max-sm:hidden">{link(s.url, s.link_label)}</span>
                ) : last ? (
                  <span className="max-sm:hidden">{button(false)}</span>
                ) : null}
              </li>
            );
          })}
        </ol>
      )}
      {steps.length > 0 ? <div className="sm:hidden">{button(true)}</div> : (
        <>
          {offer.note && <p className="text-label leading-relaxed text-ink-3">{offer.note}</p>}
          <div>{button(false)}</div>
        </>
      )}
      {asking && <KeyDialog offer={offer} onClose={() => !busy && setAsking(false)} save={async (key) => {
        const why = await run(key);
        if (!why) setAsking(false);
        return why;
      }} busy={busy} />}
    </div>
  );
}

/** A step's page on the provider's console, in a new tab. */
function link(url: string, label?: string) {
  return (
    <a href={url} target="_blank" rel="noopener noreferrer" className="inline-flex items-center gap-0.5 text-label whitespace-nowrap text-accent-ink hover:underline">
      {label || t("speech-setup.open")}
      <Icon name="arrowUpRight" size={13} />
    </a>
  );
}

/** The key, typed here and sent to the hub, never kept on the page. */
function KeyDialog({ offer, onClose, save, busy }: { offer: Offer; onClose: () => void; save: (key: string) => Promise<string>; busy: boolean }) {
  const [value, setValue] = useState("");
  const [shown, setShown] = useState(false);
  const [error, setError] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const errorId = useId();
  useEffect(() => {
    if (!busy && error) input.current?.focus();
  }, [busy, error]);
  const submit = async () => {
    const v = value.trim();
    if (!v || busy) return;
    setError("");
    const why = await save(v);
    if (why) setError(why);
    else setValue("");
  };
  return (
    <Dialog
      open
      onClose={onClose}
      width={440}
      title={offer.key_title || offer.name}
      footer={
        <>
          <Button tone="quiet" onClick={onClose} disabled={busy}>{t("common.cancel")}</Button>
          <Button tone="primary" busy={busy} disabled={!value.trim() || busy} testId="speech-setup-save" onClick={() => void submit()}>
            {t("common.save")}
          </Button>
        </>
      }
    >
      <form className="flex flex-col gap-2" onSubmit={(e) => (e.preventDefault(), void submit())}>
        <div className="flex items-center gap-1.5">
          <input
            ref={input}
            {...SECRET_INPUT}
            type={shown ? "text" : "password"}
            value={value}
            onChange={(e) => (setValue(e.target.value), setError(""))}
            autoFocus
            autoComplete="new-password"
            placeholder={t("speech-setup.key_placeholder")}
            aria-label={offer.key_title || offer.name}
            aria-invalid={!!error || undefined}
            aria-describedby={error ? errorId : undefined}
            disabled={busy}
            data-testid="speech-setup-key"
            className="h-9 min-w-0 flex-1 rounded-control bg-field px-3 font-mono text-meta text-ink shadow-inset-field outline-none placeholder:text-ink-3"
          />
          <IconButton icon={shown ? "eyeOff" : "eye"} label={shown ? t("speech-setup.hide") : t("speech-setup.show")} onClick={() => setShown((x) => !x)} disabled={busy} />
        </div>
        {error && (
          <p id={errorId} role="alert" className="rounded-control bg-red-tint px-2.5 py-1.5 text-label break-words text-red select-text">{error}</p>
        )}
        {offer.note && <p className="text-label leading-relaxed text-ink-3">{offer.note}</p>}
      </form>
    </Dialog>
  );
}
