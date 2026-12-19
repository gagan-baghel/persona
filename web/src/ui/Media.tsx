// Video and audio from a machine (docs/web/web.md "Media", #1422): played straight from file/download, which the browser
// reads by Range, so seeking never waits for the whole file. A codec this browser lacks (HEVC outside Safari, most
// .mkv) says so and offers the download instead of a black box.
import { useEffect, useRef, useState } from "react";
import { fileDownloadURL } from "../lib/api";
import { fileOpenRoutePath, isHubApiURL, onDownloadLinkClick, signURL, useSignedURL } from "../lib/url-sign";
import { cx } from "./atoms";
import { t } from "../i18n";
import { Icon } from "./icons";

export type MediaKind = "video" | "audio";

export interface MediaPlayerProps {
  mid: string;
  path: string;
  cwd?: string;
  kind: MediaKind;
  videoRef?: React.Ref<HTMLVideoElement>;
  className?: string;
  compact?: boolean;
  /** The file's real length once the browser has read its header (seconds). */
  onDuration?: (seconds: number) => void;
  /** A panel with its own file resources supplies its download URL resolver instead of calling the default API helper. */
  resolveDownloadURL?: (path: string, options: { inline?: boolean }) => string;
}

export function MediaPlayer({
  mid,
  path,
  cwd,
  kind,
  videoRef,
  className,
  compact,
  onDuration,
  resolveDownloadURL,
}: MediaPlayerProps) {
  const [failed, setFailed] = useState(false);
  const [resigned, setResigned] = useState<{ raw: string; signed: string } | null>(null);
  const retriedRef = useRef(false);
  const resumeRef = useRef<{ time: number; play: boolean } | null>(null);
  const url = (inline: boolean) =>
    resolveDownloadURL ? resolveDownloadURL(path, { inline }) : fileDownloadURL(mid, path, cwd, inline ? { inline: true } : undefined);
  const rawInline = url(true);
  const rawDownload = url(false);
  const signedInline = useSignedURL(rawInline);
  const src = resigned?.raw === rawInline ? resigned.signed : signedInline;
  useEffect(() => {
    setFailed(false);
    setResigned(null);
    retriedRef.current = false;
    resumeRef.current = null;
  }, [mid, path, cwd, kind, resolveDownloadURL, rawInline]);
  const reportDuration = (d: number) => {
    if (Number.isFinite(d) && d > 0) onDuration?.(d);
  };
  const onLoaded = (el: HTMLMediaElement) => {
    reportDuration(el.duration);
    const resume = resumeRef.current;
    if (resume) {
      resumeRef.current = null;
      if (resume.time > 0 && Number.isFinite(el.duration) && resume.time < el.duration) el.currentTime = resume.time;
      if (resume.play) void el.play().catch(() => {});
    }
  };
  const onMediaError = (el: HTMLMediaElement) => {
    if (isHubApiURL(rawInline) && !retriedRef.current) {
      retriedRef.current = true;
      resumeRef.current = { time: el.currentTime, play: !el.paused && !el.ended };
      void signURL(rawInline, { fresh: true })
        .then((next) => {
          if (next) setResigned({ raw: rawInline, signed: next });
          else setFailed(true);
        })
        .catch(() => setFailed(true));
      return;
    }
    setFailed(true);
  };
  if (failed)
    return (
      <div className={cx("flex flex-col items-center justify-center gap-2 rounded-[10px] bg-inset px-4 py-6 text-center", className)}>
        <Icon name="info" size={18} className="text-ink-3" />
        <div className="text-[13px] text-ink">{kind === "video" ? t("ui-media.video_unplayable") : t("ui-media.audio_unplayable")}</div>
        <div className="max-w-72 text-[12px] leading-relaxed text-ink-3">{kind === "video" ? t("ui-media.video_hint") : t("ui-media.audio_hint")}</div>
        <a
          href={fileOpenRoutePath(rawDownload, { download: true })}
          download
          onClick={(e) => onDownloadLinkClick(e, rawDownload)}
          className="mt-1 inline-flex h-7 items-center gap-1 rounded-[8px] bg-surface px-2.5 text-[12px] font-medium whitespace-nowrap text-ink shadow-btn hover:bg-hover"
        >
          <Icon name="arrowDown" size={13} />
          {t("ui-media.download")}
        </a>
      </div>
    );
  if (isHubApiURL(rawInline) && !src) return null;
  return kind === "video" ? (
    <video ref={videoRef} src={src} controls preload="metadata" playsInline onError={(e) => onMediaError(e.currentTarget)} onLoadedMetadata={(e) => onLoaded(e.currentTarget)} className={cx("block rounded-[10px] bg-black", className)} />
  ) : (
    <audio src={src} controls preload="metadata" onError={(e) => onMediaError(e.currentTarget)} onLoadedMetadata={(e) => onLoaded(e.currentTarget)} className={cx(compact ? "h-9 w-full" : "w-full max-w-[560px]", className)} />
  );
}
