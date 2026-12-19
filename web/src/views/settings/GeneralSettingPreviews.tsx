import { useState, type CSSProperties } from "react";
import { t } from "../../i18n";
import type { ReplyTranslationMode } from "../../lib/reply-translation-mode";
import { Button } from "../../ui/atoms";
import { useReplyMotion } from "../../ui/stream/motion";
import "../../ui/stream/stream.css";

const surface = "mx-4 mb-2.5 rounded-control border border-line bg-inset px-2.5 py-2 text-submeta leading-snug text-ink";

// Keep the sample's word splitting in Settings so it does not split the chat's renderer into another preload.
const segmenter = typeof Intl.Segmenter === "function" ? new Intl.Segmenter(undefined, { granularity: "word" }) : null;
const sampleStepMs = 48;

function sampleSegments(reply: string) {
  return segmenter
    ? Array.from(segmenter.segment(reply), ({ segment }) => segment)
    : reply.match(/\S+\s*|\s+/g) ?? [];
}

export function ReplyMotionPreview() {
  const animate = useReplyMotion();
  const [play, setPlay] = useState(0);
  const reply = t("settings-general.preview_reply");

  return (
    <div className={surface} data-settings-preview="reply-motion" data-preview-value={animate ? "fade" : "static"}>
      <div className="flex flex-wrap items-center justify-between gap-x-2">
        <p className="min-w-0 flex-1" key={play}>
          {animate ? sampleSegments(reply).map((word, index) => (
            <span
              key={index}
              className="stream-word"
              // Space the starts out so the fade is visible even though the example already has its full text.
              style={{ "--wf-delay": `${index * sampleStepMs}ms` } as CSSProperties}
            >
              {word}
            </span>
          )) : reply}
        </p>
        {animate && (
          <Button tone="quiet" icon="retry" className="min-h-11 shrink-0" onClick={() => setPlay((n) => n + 1)}>
            {t("settings-general.replay")}
          </Button>
        )}
      </div>
    </div>
  );
}

export function TranslationDisplayPreview({ mode }: { mode: ReplyTranslationMode }) {
  return (
    <div className={surface} data-settings-preview="translation" data-preview-value={mode}>
      {mode === "bilingual" && (
        <p lang="es" className="mb-1.5 border-b border-line pb-1.5 text-ink-2" data-preview-original="">
          {t("settings-general.translation_original")}
        </p>
      )}
      <p>{t("settings-general.translation_sample")}</p>
    </div>
  );
}
