// The live meeting's photos (docs/web/web.md "Meetings", Photos): the action row's photo button (Screenshot while a tab
// or the screen is shared, else Add Image; a pasted image is added either way) and the strip of the photos taken here,
// each shown at once, a spinner while it goes up, and a retry where it didn't. Only on a hub that lists meeting_photos.
import { useEffect, useRef, useState, useSyncExternalStore } from "react";
import { t } from "../../../i18n";
import { useStore } from "../../../lib/store";
import { Button, cx, Spinner } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { MEETING_PHOTOS_FEATURE } from "../meeting-thread";
import { addPhoto, dismissUnusable, livePhotos, photosRecording, retryPhoto, subscribePhotos, unusableImages } from "./meeting-photos";
import { grabShared, type Recording } from "./recorder";

export function usePhotosOn(): boolean {
  return useStore((s) => s.features.includes(MEETING_PHOTOS_FEATURE));
}

/** The image files a paste holds. */
function pastedImages(e: ClipboardEvent): File[] {
  return Array.from(e.clipboardData?.files ?? []).filter((f) => f.type.startsWith("image/"));
}

export function PhotoButton({ rec }: { rec: Recording }) {
  const input = useRef<HTMLInputElement>(null);
  const [taking, setTaking] = useState(false);
  const off = rec.phase === "starting";
  // the clock moves ten times a second: the paste reads it when it comes
  const seconds = useRef(rec.seconds);
  seconds.current = rec.seconds;
  const id = rec.id;
  useEffect(() => {
    const onPaste = (e: ClipboardEvent) => {
      const images = pastedImages(e);
      if (!images.length) return;
      e.preventDefault();
      for (const f of images) void addPhoto(id, seconds.current, f);
    };
    document.addEventListener("paste", onPaste);
    return () => document.removeEventListener("paste", onPaste);
  }, [id]);
  if (rec.screen) {
    const grab = async () => {
      setTaking(true);
      try {
        const frame = await grabShared();
        if (frame) await addPhoto(rec.id, rec.seconds, frame);
      } finally {
        setTaking(false);
      }
    };
    return (
      <Button tone="secondary" icon="camera" testId="meeting-screenshot" onClick={() => void grab()} disabled={off || taking}>
        {t("recording.meet_screenshot")}
      </Button>
    );
  }
  return (
    <>
      <Button tone="secondary" icon="image" testId="meeting-add-image" onClick={() => input.current?.click()} disabled={off}>
        {t("recording.meet_add_image")}
      </Button>
      <input
        ref={input}
        type="file"
        accept="image/png,image/jpeg,image/webp,image/heic"
        multiple
        hidden
        onChange={(e) => {
          for (const f of Array.from(e.target.files ?? [])) void addPhoto(rec.id, rec.seconds, f);
          e.target.value = "";
        }}
      />
    </>
  );
}

/** The photos taken here, and a line for images that could not be added. Shown on the ended meeting too, so a photo
 *  whose upload failed after End can still be sent again. */
export function PhotoStrip({ rec }: { rec: Recording }) {
  const list = useSyncExternalStore(subscribePhotos, livePhotos, livePhotos);
  const unusable = useSyncExternalStore(subscribePhotos, unusableImages, unusableImages);
  if (photosRecording() !== rec.id || (!list.length && !unusable)) return null;
  return (
    <div className="flex flex-col gap-2">
      {unusable > 0 && (
        <p role="alert" data-testid="meeting-photo-unusable" className="flex items-center gap-2 text-label text-orange">
          <Icon name="warning" size={13} stroke={2.2} className="shrink-0" />
          <span className="min-w-0 flex-1">{t("recording.meet_photo_unusable", { count: unusable })}</span>
          <button type="button" onClick={dismissUnusable} aria-label={t("recording.meet_kept_dismiss")} title={t("recording.meet_kept_dismiss")} className="flex size-6 shrink-0 items-center justify-center rounded-full text-ink-3 hover:bg-hover">
            <Icon name="x" size={12} stroke={2.2} />
          </button>
        </p>
      )}
      {list.length > 0 && <PhotoThumbs list={list} />}
    </div>
  );
}

function PhotoThumbs({ list }: { list: ReturnType<typeof livePhotos> }) {
  return (
    <div data-testid="meeting-photos" className="flex flex-wrap gap-2" aria-label={t("recording.meet_photos")}>
      {list.map((p) => (
        <button
          key={p.id}
          type="button"
          data-state={p.state}
          disabled={p.state !== "failed"}
          onClick={() => void retryPhoto(p.id)}
          title={p.state === "failed" ? t("recording.meet_photo_failed") : p.state === "sending" ? t("recording.meet_photo_sending") : undefined}
          aria-label={p.state === "failed" ? t("recording.meet_photo_failed") : t("recording.meet_photo")}
          className="relative h-12 w-20 shrink-0 overflow-hidden rounded-control bg-field"
        >
          <img src={p.url} alt="" className="size-full object-cover" />
          {p.state !== "sent" && (
            <span className={cx("absolute inset-0 flex items-center justify-center bg-surface/70", p.state === "failed" ? "text-orange" : "text-ink-2")}>
              {p.state === "sending" ? <Spinner size={14} /> : <Icon name="retry" size={16} stroke={2.2} />}
            </span>
          )}
        </button>
      ))}
    </div>
  );
}
