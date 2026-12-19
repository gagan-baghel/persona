// The small call window (#20700, docs/web/web.md "Voice chat"): who, what the voice does and for how long, Mute and End,
// drawn by React into the Document Picture-in-Picture window's own document (../outside.ts opens it, copies the page's
// styles into it, tries to resize when the avatar comes or goes or changes shape, and closes it when the call ends).
// With the avatar it is a portrait window: the picture (its own shape, ../avatar-layout.ts pipAvatarWindow, 240 px
// wide) over one row of the call's name and buttons, the picture the Interrupt button while the voice speaks. Adapts to
// the window's actual height, so a short window keeps the one-row strip and a tall one without the avatar a card.
import { useEffect, useState } from "react";
import { createRoot } from "react-dom/client";
import { t } from "../../../i18n";
import { useNow } from "../../../ui/atoms";
import { Icon } from "../../../ui/icons";
import { barStatus } from "../bar-line";
import { useVoiceSnapshot } from "../calls";
import { liveClock } from "../live-clock";
import type { Outside } from "../outside";
import { bannerPicture, fillPicture } from "../avatar-layout";
import { AvatarPicture } from "./AvatarPoster";
import { VoiceOrb } from "./VoiceBar";

/** Minimum PiP window height (CSS px) to stack the picture or a tall audio card above the control strip. */
export const PIP_TALL_MIN_HEIGHT = 160;

/** Draws the call into window `w`; the returned function takes it out (the window closing). */
export function mountPipCall(w: Window, o: Outside): () => void {
  const root = createRoot(w.document.body);
  root.render(<PipCall o={o} win={w} />);
  return () => root.unmount();
}

export function PipCall({ o, win }: { o: Outside; win?: Window }) {
  const snap = useVoiceSnapshot(o.call);
  const now = useNow(1000, true);
  const [canvasEl, setCanvasEl] = useState<HTMLCanvasElement | null>(null);
  const targetWin = win ?? (typeof window !== "undefined" ? window : null);

  const [reducedMotion, setReducedMotion] = useState(() =>
    typeof matchMedia === "function" ? matchMedia("(prefers-reduced-motion: reduce)").matches : false,
  );
  const [docVisible, setDocVisible] = useState(() =>
    targetWin?.document ? targetWin.document.visibilityState === "visible" : true,
  );
  const [winHeight, setWinHeight] = useState(() =>
    targetWin && typeof targetWin.innerHeight === "number" ? targetWin.innerHeight : 0,
  );

  useEffect(() => {
    if (typeof matchMedia !== "function") return;
    const mq = matchMedia("(prefers-reduced-motion: reduce)");
    const onChange = () => {
      setReducedMotion(mq.matches);
      o.call.refreshAvatarVisibility?.();
    };
    setReducedMotion(mq.matches);
    mq.addEventListener?.("change", onChange);
    return () => mq.removeEventListener?.("change", onChange);
  }, [o.call]);

  useEffect(() => {
    const doc = targetWin?.document;
    if (!doc) return;
    const onChange = () => setDocVisible(doc.visibilityState === "visible");
    onChange();
    doc.addEventListener("visibilitychange", onChange);
    return () => doc.removeEventListener("visibilitychange", onChange);
  }, [targetWin]);

  useEffect(() => {
    if (!targetWin) return;
    const onResize = () => setWinHeight(targetWin.innerHeight || 0);
    onResize();
    targetWin.addEventListener?.("resize", onResize);
    return () => targetWin.removeEventListener?.("resize", onResize);
  }, [targetWin]);

  // Keep the avatar frame mounted (showing the poster, or the orb, when avatarState goes "off") while negotiated and
  // enabled; under reduced motion only with a poster, which it shows still (docs/assistant/voice.md 5.13 "Poster").
  const posterState = snap?.avatarPosterState ?? "none";
  const posterURL = posterState === "ready" ? (snap?.avatarPoster ?? null) : null;
  const avatarActive = Boolean(snap && snap.avatarNegotiated && snap.avatarEnabled && (!reducedMotion || posterURL));
  const pipVisible = avatarActive && docVisible;

  useEffect(() => {
    o.call.setAvatarSurface?.("pip", pipVisible, pipVisible ? canvasEl : null, pipVisible ? targetWin : null);
  }, [o.call, pipVisible, canvasEl, targetWin]);

  useEffect(() => () => {
    o.call.setAvatarSurface?.("pip", false, null, null);
  }, [o.call]);

  if (!snap) return null;
  const status = barStatus({ phase: snap.phase, link: snap.link, muted: snap.muted, working: false, tool: snap.tools.at(-1)?.label });
  const showing = Boolean(snap.avatarShowing);
  const tall = winHeight >= PIP_TALL_MIN_HEIGHT;

  const muteBtn = (
    <button
      type="button"
      data-testid="voice-pip-mute"
      aria-pressed={snap.muted}
      aria-label={snap.muted ? t("voice.unmute") : t("voice.mute")}
      title={snap.muted ? t("voice.unmute") : t("voice.mute")}
      onClick={() => o.call.setMuted(!snap.muted)}
      className={snap.muted ? "flex size-9 shrink-0 items-center justify-center rounded-full bg-accent-tint text-accent-ink" : "flex size-9 shrink-0 items-center justify-center rounded-full text-ink-2 shadow-hairline hover:bg-hover hover:text-ink"}
    >
      <Icon name={snap.muted ? "micOff" : "mic"} size={17} stroke={2} />
    </button>
  );

  const endBtn = (
    <button
      type="button"
      data-testid="voice-pip-end"
      aria-label={t("voice.end")}
      title={t("voice.end_hint")}
      onClick={o.end}
      className="flex size-9 shrink-0 items-center justify-center rounded-full bg-danger-fill text-white hover:brightness-105"
    >
      <Icon name="hangUp" size={17} stroke={1.9} />
    </button>
  );

  if (!avatarActive) {
    if (tall) {
      return (
        <div
          data-testid="voice-pip"
          data-pip-layout="tall-audio"
          className="flex h-screen flex-col bg-page text-ink"
        >
          <div className="flex min-h-0 flex-1 flex-col items-center justify-center gap-2.5 px-4 py-3 text-center">
            <div className="flex size-20 items-center justify-center rounded-full bg-surface shadow-hairline">
              <VoiceOrb call={o.call} phase={status.orb} onInterrupt={() => o.call.interruptSpeech()} />
            </div>
            <div className="max-w-full truncate text-card-title font-semibold">{o.label}</div>
            <div className="max-w-full truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
          </div>
          <div className="flex shrink-0 items-center justify-center gap-3 border-t border-line bg-surface px-3 py-2.5">
            {muteBtn}
            {endBtn}
          </div>
        </div>
      );
    }
    return (
      <div
        data-testid="voice-pip"
        data-pip-layout="strip"
        className="flex h-screen items-center gap-2.5 bg-page px-3 text-ink"
      >
        <VoiceOrb call={o.call} phase={status.orb} onInterrupt={() => o.call.interruptSpeech()} />
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta font-semibold">{o.label}</div>
          <div className="truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
        </div>
        {muteBtn}
        {endBtn}
      </div>
    );
  }

  if (!tall) {
    return (
      <div
        data-testid="voice-pip"
        data-pip-avatar="true"
        data-pip-layout="avatar-strip"
        data-avatar-showing={showing ? "true" : "false"}
        className="flex h-screen items-center gap-2.5 bg-page px-2.5 text-ink"
      >
        <div className="relative aspect-square h-[min(72px,calc(100vh-16px))] shrink-0 overflow-clip rounded-stage shadow-hairline">
          <AvatarPicture call={o.call} snap={snap} phase={status.orb} posterURL={posterURL} fit={bannerPicture} orbClass="w-[68%]" canvasRef={setCanvasEl} testID="voice-pip-avatar" />
        </div>
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta font-semibold">{o.label}</div>
          <div className="truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
        </div>
        {muteBtn}
        {endBtn}
      </div>
    );
  }

  return (
    <div
      data-testid="voice-pip"
      data-pip-avatar="true"
      data-pip-layout="stacked"
      data-avatar-showing={showing ? "true" : "false"}
      className="flex h-screen flex-col bg-page text-ink"
    >
      <div className="relative min-h-0 flex-1">
        <AvatarPicture call={o.call} snap={snap} phase={status.orb} posterURL={posterURL} fit={fillPicture} orbClass="w-[56%] max-w-[144px]" canvasRef={setCanvasEl} testID="voice-pip-avatar" />
      </div>
      <div className="flex shrink-0 items-center gap-2 border-t border-line bg-surface px-3 py-2">
        <div className="min-w-0 flex-1">
          <div className="truncate text-meta font-semibold">{o.label}</div>
          <div className="truncate text-label text-ink-2 tabular-nums">{`${status.text} · ${liveClock(now - o.since)}`}</div>
        </div>
        {muteBtn}
        {endBtn}
      </div>
    </div>
  );
}
