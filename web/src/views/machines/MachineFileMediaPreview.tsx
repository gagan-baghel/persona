// Lazy-loaded media preview body for FileBrowserPanel (images, video, audio, PDFs).
// Imported only inside FileBrowserPanel's lazy chunk so it adds zero bytes to the first screen.
import { useState } from "react";
import { t } from "../../i18n";
import { fileOpenRoutePath, onDownloadLinkClick, useSignedURL } from "../../lib/url-sign";
import { Button, Loading } from "../../ui/atoms";
import { Icon } from "../../ui/icons";
import { MediaPlayer } from "../../ui/Media";
import { SignedImg } from "../../ui/SignedImg";
import {
  isLargeImagePreview,
  isLargePdfPreview,
  LARGE_IMAGE_PREVIEW_BYTES,
  LARGE_PDF_PREVIEW_BYTES,
  type MachineFilePreviewKind,
} from "./fileMedia";

export type MachineMediaPreviewKind = Exclude<MachineFilePreviewKind, "text" | "binary">;

export interface MachineFileMediaPreviewProps {
  mid: string;
  path: string;
  name: string;
  size: number;
  mime: string;
  kind: MachineMediaPreviewKind;
  formatSize: (bytes: number) => string;
  resolveDownloadURL: (path: string, opts: { inline?: boolean }) => string;
}

const CHECKERBOARD_STYLE = {
  backgroundImage: "conic-gradient(var(--field) 25%, var(--inset) 0 50%, var(--field) 0 75%, var(--inset) 0)",
  backgroundSize: "20px 20px",
  minHeight: "16rem",
} as const;

export function MachineFileMediaPreview({
  mid,
  path,
  name,
  size,
  mime,
  kind,
  formatSize,
  resolveDownloadURL,
}: MachineFileMediaPreviewProps) {
  const [imageApproved, setImageApproved] = useState(() => !isLargeImagePreview(size));
  const [imageDims, setImageDims] = useState<[number, number] | null>(null);
  const [imageFailed, setImageFailed] = useState(false);
  const [imageAttempt, setImageAttempt] = useState(0);
  const [pdfApproved, setPdfApproved] = useState(() => !isLargePdfPreview(size));

  const inlineSrc = resolveDownloadURL(path, { inline: true });
  const downloadHref = resolveDownloadURL(path, { inline: false });
  const signedPdfSrc = useSignedURL(kind === "pdf" && pdfApproved ? inlineSrc : undefined);
  const displayMime = mime || (kind === "pdf" ? "application/pdf" : `${kind}/*`);

  return (
    <div className="flex flex-1 flex-col" data-testid={`machine-file-media-${kind}`}>
      <div className="flex flex-wrap items-center gap-2 border-b border-line bg-field px-4 py-1.5 font-mono text-xs text-ink-3 tabular-nums">
        {kind === "image" && imageDims && (
          <>
            <span>{`${imageDims[0]} × ${imageDims[1]}`}</span>
            <span>·</span>
          </>
        )}
        <span>{formatSize(size)}</span>
        <span>·</span>
        <span className="truncate">{displayMime}</span>
        {kind === "pdf" && (
          <>
            <div className="flex-1" />
            <a
              href={fileOpenRoutePath(inlineSrc, { name })}
              target="_blank"
              rel="noopener noreferrer"
              className="inline-flex items-center gap-1 whitespace-nowrap font-sans font-medium text-ink hover:opacity-90"
              data-testid="machine-file-pdf-open"
            >
              <Icon name="external" size={12} />
              {t("machines-files.media_open_in_new_tab")}
            </a>
          </>
        )}
      </div>

      {kind === "image" ? (
        !imageApproved ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center" data-testid="media-image-gate">
            <Icon name="image" size={22} className="text-ink-3" />
            <h4 className="text-sm font-semibold text-ink">
              {t("machines-files.media_large_image_title", { size: formatSize(size) })}
            </h4>
            <p className="max-w-md text-xs text-ink-2">
              {t("machines-files.media_large_image_body", { limit: formatSize(LARGE_IMAGE_PREVIEW_BYTES) })}
            </p>
            <div className="flex flex-wrap items-center justify-center gap-2">
              <Button tone="primary" onClick={() => setImageApproved(true)}>
                {t("machines-files.media_load_image")}
              </Button>
              <a
                href={fileOpenRoutePath(downloadHref, { download: true, name })}
                download={name}
                onClick={(e) => onDownloadLinkClick(e, downloadHref, name)}
                className="inline-flex h-8 items-center gap-1.5 rounded-control bg-inset px-3 text-xs font-medium whitespace-nowrap text-ink shadow-hairline transition-colors hover:bg-hover"
              >
                <Icon name="download" size={13} />
                {t("machines-files.download")}
              </a>
            </div>
          </div>
        ) : imageFailed ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center" data-testid="media-image-error">
            <Icon name="image" size={22} className="text-ink-3" />
            <h4 className="text-sm font-semibold text-ink">{t("machines-files.media_image_failed_title")}</h4>
            <p className="max-w-md text-xs text-ink-2">
              {t("machines-files.media_image_failed_body", { mime: displayMime, size: formatSize(size) })}
            </p>
            <div className="flex flex-wrap items-center justify-center gap-2">
              <Button
                tone="secondary"
                icon="retry"
                onClick={() => {
                  setImageFailed(false);
                  setImageDims(null);
                  setImageAttempt((n) => n + 1);
                }}
              >
                {t("machines-files.retry")}
              </Button>
              <a
                href={fileOpenRoutePath(downloadHref, { download: true, name })}
                download={name}
                onClick={(e) => onDownloadLinkClick(e, downloadHref, name)}
                className="inline-flex h-8 items-center gap-1.5 rounded-control bg-ink px-3 text-xs font-medium whitespace-nowrap text-surface transition-opacity hover:opacity-90"
              >
                <Icon name="download" size={13} />
                {t("machines-files.download")}
              </a>
            </div>
          </div>
        ) : (
          <div className="flex flex-1 items-center justify-center overflow-auto p-6" style={CHECKERBOARD_STYLE}>
            <SignedImg
              key={imageAttempt}
              src={inlineSrc}
              alt={name}
              decoding="async"
              data-testid="machine-file-image"
              onLoad={(e) => setImageDims([e.currentTarget.naturalWidth, e.currentTarget.naturalHeight])}
              onError={() => setImageFailed(true)}
              className="block max-w-full rounded-control shadow-hairline"
              style={{ maxHeight: "30rem" }}
            />
          </div>
        )
      ) : kind === "video" ? (
        <div className="selection-inverted flex flex-1 items-center justify-center overflow-auto bg-black/90 p-4" style={{ minHeight: "18rem" }}>
          <MediaPlayer
            mid={mid}
            path={path}
            kind="video"
            resolveDownloadURL={resolveDownloadURL}
            className="max-h-[420px] w-full"
          />
        </div>
      ) : kind === "audio" ? (
        <div className="flex flex-1 items-center justify-center overflow-auto bg-inset p-6" style={{ minHeight: "16rem" }}>
          <div className="flex w-full max-w-md flex-col items-center gap-4 rounded-card bg-surface p-6 shadow-hairline">
            <span className="flex size-16 items-center justify-center rounded-full bg-accent-tint text-accent-ink">
              <Icon name="play" size={26} />
            </span>
            <div className="max-w-full truncate font-mono text-sm font-medium text-ink">{name}</div>
            <MediaPlayer mid={mid} path={path} kind="audio" resolveDownloadURL={resolveDownloadURL} />
          </div>
        </div>
      ) : !pdfApproved ? (
        <div className="flex flex-1 flex-col items-center justify-center gap-3 p-8 text-center" data-testid="media-pdf-gate">
          <Icon name="read" size={22} className="text-ink-3" />
          <h4 className="text-sm font-semibold text-ink">
            {t("machines-files.media_large_pdf_title", { size: formatSize(size) })}
          </h4>
          <p className="max-w-md text-xs text-ink-2">
            {t("machines-files.media_large_pdf_body", { limit: formatSize(LARGE_PDF_PREVIEW_BYTES) })}
          </p>
          <div className="flex flex-wrap items-center justify-center gap-2">
            <Button tone="primary" onClick={() => setPdfApproved(true)}>
              {t("machines-files.media_load_pdf")}
            </Button>
            <a
              href={fileOpenRoutePath(downloadHref, { download: true, name })}
              download={name}
              onClick={(e) => onDownloadLinkClick(e, downloadHref, name)}
              className="inline-flex h-8 items-center gap-1.5 rounded-control bg-inset px-3 text-xs font-medium whitespace-nowrap text-ink shadow-hairline transition-colors hover:bg-hover"
            >
              <Icon name="download" size={13} />
              {t("machines-files.download")}
            </a>
          </div>
        </div>
      ) : signedPdfSrc ? (
        <iframe
          src={signedPdfSrc}
          title={name}
          data-testid="machine-file-pdf"
          className="min-h-0 w-full flex-1 border-0 bg-inset"
          style={{ minHeight: "28rem" }}
        />
      ) : (
        <div className="flex flex-1 items-center justify-center" style={{ minHeight: "28rem" }}>
          <Loading />
        </div>
      )}
    </div>
  );
}
