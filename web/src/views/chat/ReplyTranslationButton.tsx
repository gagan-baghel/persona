import { lazy, Suspense } from "react";
import type { ReplyTranslation } from "../../lib/reply-translation";
import { cx } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { loadTranslationView } from "./reply-translation-view";

// How a shown translation draws (Bilingual or Translation only), beside the button while it shows.
const ModeMenu = lazy(() => loadTranslationView().then((m) => ({ default: m.ReplyTranslationModeMenu })));

export function ReplyTranslationButton({ translation, touch }: { translation: ReplyTranslation; touch?: boolean }) {
  const on = translation.shown;
  return (
    <>
      {/* renders the reply translation placement */}
      <button
        type="button"
        data-testid="reply-translate"
        aria-label={translation.label}
        title={translation.label}
        aria-pressed={on}
        aria-busy={translation.pending || translation.streaming}
        disabled={translation.pending}
        onClick={() => {
          if (!translation.entry) void loadTranslationView();
          translation.toggle();
        }}
        className={cx("flex size-6 shrink-0 items-center justify-center rounded-full transition-colors hover:bg-hover-2 hover:text-ink disabled:opacity-50", touch && "touch-hit", on ? "text-accent" : touch && "text-ink-3")}
      >
        <Icon name={translation.streaming ? "stop" : "translate"} size={14} />
      </button>
      {on && translation.entry?.blocks?.length ? (
        <Suspense fallback={null}>
          <ModeMenu entry={translation.entry} touch={touch} />
        </Suspense>
      ) : null}
    </>
  );
}
