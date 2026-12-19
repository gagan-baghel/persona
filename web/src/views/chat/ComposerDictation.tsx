import { lazy, Suspense, useEffect, useState, type RefObject } from "react";
import { t } from "../../i18n";
import { hubDictationAvailable, useDictationConfig, warmDictationConfig } from "../../lib/dictation-config";
import type { InlineDocument, InlineSelection } from "../../lib/inline-mentions";
import { useChosenManager, useKnownDefault } from "../../lib/manager-choice";
import { Icon } from "../../ui/icons";
import type { InlineMentionInputHandle } from "./InlineMentionInput";

const load = () => import("./DictationBar");
const Bar = lazy(() => load().then(m => ({ default: m.DictationBar })));
const desktopSupport = new WeakMap<object, boolean>();
function desktopDictationSupported(bridge: NonNullable<Window["personaDesktop"]>) {
  const cached = desktopSupport.get(bridge);
  if (cached !== undefined) return cached;
  const supported = bridge.dictationSupported?.() === true;
  desktopSupport.set(bridge, supported);
  return supported;
}
export function dictationAvailable() {
  if (typeof window === "undefined") return false;
  if (hubDictationAvailable()) return true;
  if (window.personaDesktop) return desktopDictationSupported(window.personaDesktop);
  const w = window as Window & { SpeechRecognition?: unknown; webkitSpeechRecognition?: unknown };
  return window.isSecureContext === true && !!(w.SpeechRecognition || w.webkitSpeechRecognition);
}
export interface DictationDraftBridge {
  key: string;
  keyNow: RefObject<string>;
  docNow: RefObject<InlineDocument>;
  input: RefObject<InlineMentionInputHandle | null>;
  canWrite: () => boolean;
  apply: (next: InlineDocument) => void;
}
export function ComposerDictation({ className, draft, onActive, autoStart = false }: {
  className: string;
  draft: DictationDraftBridge;
  onActive: (active: boolean) => void;
  autoStart?: boolean;
}) {
  const [session, setSession] = useState<{ doc: InlineDocument; selection: InlineSelection | null } | null>(() => {
    if (!autoStart || !dictationAvailable()) return null;
    const field = draft.input.current;
    const selection = document.activeElement === field?.element ? field.selection() : null;
    return { doc: draft.docNow.current, selection };
  });
  useDictationConfig();
  const manager = useChosenManager();
  const defaultId = useKnownDefault();
  useEffect(() => {
    if (autoStart && session) onActive(true);
    // Notify parent once on initial autoStart mount; Bar drives subsequent onPhase updates.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  useEffect(() => {
    if (!window.personaDesktop && !window.matchMedia?.("(pointer: fine)").matches) return;
    const id = setTimeout(() => void warmDictationConfig(), 0);
    return () => clearTimeout(id);
  }, [manager, defaultId]);
  useEffect(() => () => onActive(false), [onActive]);
  if (session) {
    return (
      <Suspense fallback={<div data-dictation-control className="h-[30px] flex-1" />}>
        <Bar draft={draft} doc={session.doc} selection={session.selection} onDone={() => { setSession(null); onActive(false); }} onPhase={onActive} />
      </Suspense>
    );
  }
  if (!dictationAvailable()) return null;
  return (
    <button
      data-dictation-control
      type="button"
      className={className}
      title={t("chat-composer.dictate")}
      aria-label={t("chat-composer.dictate")}
      onMouseEnter={() => void load()}
      onPointerDown={() => void load()}
      onMouseDown={e => e.preventDefault()}
      onClick={() => {
        const field = draft.input.current;
        const selection = document.activeElement === field?.element ? field.selection() : null;
        setSession({ doc: draft.docNow.current, selection });
        onActive(true);
      }}
    >
      <Icon name="mic" size={15} stroke={2} className="text-ink-2" />
    </button>
  );
}
