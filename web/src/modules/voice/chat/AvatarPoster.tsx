// The avatar's picture in a call (docs/assistant/voice.md 5.13): its poster, the video's canvas over it in one box of the
// picture's shape, the orb without either, and the tap that interrupts the voice; shared by the stage in the chat page
// (VoiceAvatarStage.tsx) and the Picture-in-Picture window (PipCall.tsx).
import { useCallback, useLayoutEffect, useState, type CSSProperties } from "react";
import { t } from "../../../i18n";
import { cx } from "../../../ui/atoms";
import { avatarAspect, type PictureBox } from "../avatar-layout";
import type { OrbPhase } from "../bar-line";
import type { VoiceConversation, VoiceSnapshot } from "../conversation";
import { avatarFallbackBackdrop, VoiceOrb } from "./VoiceBar";

/** The poster as an <img> fitted as the video is (aspect-fit, centred). It fades in once, when its first picture has
 *  painted (or at once when that picture was ready before it mounted); a later picture, a new portrait mid-call, takes
 *  its place without fading: the browser keeps the old one on screen until the new one, decoded beforehand, is in. A
 *  picture that does not load is reported (`onBroken`), and the call shows its own avatar instead. */
export function AvatarPoster({ url, hidden, testID, onBroken }: {
  url: string;
  hidden: boolean;
  testID: string;
  onBroken?: (url: string) => void;
}) {
  const [shown, setShown] = useState(false);
  const painted = useCallback((el: HTMLImageElement | null) => {
    if (el && el.complete && el.naturalWidth > 0) setShown(true);
  }, []);
  return (
    <img
      ref={painted}
      data-testid={testID}
      src={url}
      alt={t("voice.avatar_label")}
      aria-hidden={hidden || undefined}
      draggable={false}
      decoding="async"
      onLoad={() => setShown(true)}
      onError={() => onBroken?.(url)}
      className={cx(
        "pointer-events-none absolute inset-0 size-full object-contain select-none transition-opacity duration-200 ease-out motion-reduce:transition-none",
        shown ? "opacity-100" : "opacity-0",
      )}
    />
  );
}

/** An element's content size, followed as it changes (0 × 0 until measured, or where nothing can measure). */
export function useElementSize(el: Element | null | undefined): { w: number; h: number } {
  const [size, setSize] = useState({ w: 0, h: 0 });
  useLayoutEffect(() => {
    if (!el) return;
    const read = () => {
      const r = el.getBoundingClientRect();
      setSize((s) => (Math.abs(s.w - r.width) < 0.5 && Math.abs(s.h - r.height) < 0.5 ? s : { w: r.width, h: r.height }));
    };
    read();
    if (typeof ResizeObserver === "undefined") return;
    const ro = new ResizeObserver(read);
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return size;
}

/** The picture in its area: the area's backdrop is the picture's own edge colour (or the orb's ambient light while there
 *  is no picture), the poster and the canvas share one box of the picture's shape, and while the voice speaks the
 *  whole area is the Interrupt button. */
export function AvatarPicture({ call, snap, phase, posterURL, fit, orbClass, canvasRef, testID }: {
  call: VoiceConversation;
  snap: VoiceSnapshot;
  phase: OrbPhase;
  posterURL: string | null;
  fit: (w: number, h: number, aspect: number) => PictureBox;
  orbClass: string;
  canvasRef: (el: HTMLCanvasElement | null) => void;
  /** Its parts' test ids start with this ("voice-avatar", "voice-pip-avatar"). */
  testID: string;
}) {
  const [area, setArea] = useState<HTMLDivElement | null>(null);
  const size = useElementSize(area);
  const showing = snap.avatarShowing;
  const posterState = snap.avatarPosterState ?? "none";
  const dim = phase === "muted" || phase === "paused" || phase === "ended";
  // The orb is the call's own avatar: only without a poster (none, or one that did not load).
  const orbShown = !showing && (posterState === "none" || posterState === "failed");
  const backdrop = orbShown ? null : (snap.avatarBackdrop ?? null);
  const aspect = avatarAspect(snap.avatarFrameSize, snap.avatarVideoSize);
  const measured = size.w > 0 && size.h > 0;
  const b = measured ? fit(size.w, size.h, aspect) : null;
  const boxStyle: CSSProperties = b
    ? { left: b.left, top: b.top, width: b.width, height: b.height }
    : { inset: 0 };
  const speaking = phase === "speaking";
  return (
    <div
      ref={setArea}
      data-testid={`${testID}-area`}
      data-avatar-aspect={aspect.toFixed(3)}
      className={cx("absolute inset-0 overflow-clip", backdrop ? null : "bg-inset")}
      style={backdrop ? { backgroundColor: backdrop } : undefined}
    >
      {/* Fallback orb layer fills the same area so switching never jumps the layout. */}
      <div
        data-testid={`${testID}-fallback`}
        aria-hidden={!orbShown || undefined}
        className={cx(
          "absolute inset-0 flex items-center justify-center transition-opacity duration-200 ease-out motion-reduce:transition-none",
          orbShown ? "opacity-100" : "pointer-events-none opacity-0",
        )}
        style={{ background: avatarFallbackBackdrop(dim) }}
      >
        <div className={orbClass}>
          <VoiceOrb call={call} phase={phase} variant="stage" decorative />
        </div>
      </div>
      {/* The poster and the video in one box of the picture's shape: the video fades in over it and out to it. */}
      <div data-testid={`${testID}-frame`} className="absolute" style={boxStyle}>
        {posterURL && (
          <AvatarPoster url={posterURL} hidden={showing} testID={`${testID}-poster`} onBroken={(u) => call.avatarPosterBroken?.(u)} />
        )}
        <canvas
          ref={canvasRef}
          role="img"
          data-testid={`${testID}-canvas`}
          aria-label={t("voice.avatar_label")}
          aria-hidden={!showing || undefined}
          className={cx(
            "absolute inset-0 size-full transition-opacity duration-200 ease-out motion-reduce:transition-none",
            showing ? "opacity-100" : "pointer-events-none opacity-0",
          )}
        />
      </div>
      {/* A tap on the picture while the voice speaks interrupts it, as on the iPhone. A pointer's shortcut: the bar's orb
          stays the one Interrupt control for the keyboard and screen readers. */}
      {speaking && (
        <button
          type="button"
          tabIndex={-1}
          aria-hidden="true"
          data-testid={`${testID}-interrupt`}
          title={t("voice.interrupt")}
          onClick={() => call.interruptSpeech()}
          className="absolute inset-0 cursor-pointer outline-none"
        />
      )}
    </div>
  );
}
