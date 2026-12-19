// Photos that came with a message as `<attached_images>` paths. A single preview takes its shape from the loaded image.
// The machine's thumbnail falls back to the file itself, and a click opens the full image in the viewer.
import { useState } from "react";
import { fileDownloadURL, fileThumbURL } from "../../lib/api";
import { getSession } from "../../lib/store";
import { Icon } from "../../ui/icons";
import { SignedImg } from "../../ui/SignedImg";
import { imageAspectRatio, useIntrinsicImageSize } from "../../ui/use-intrinsic-image-size";
import { ImageViewer } from "./LazyImageViewer";
import { PhotoGrid } from "./PhotoGrid";
import { t } from "../../i18n";

const THUMB_SIZE = 512;

export interface AttachedPhotosProps {
  paths: string[];
  mid: string;
  sid: string;
  /** An explicit directory skips the default panel's session lookup. */
  cwd?: string;
  /** A panel with its own file resources supplies both resolvers and needs no session lookup. */
  resolveThumbURL?: (path: string, size: number) => string;
  resolveDownloadURL?: (path: string, options: { inline?: boolean }) => string;
}

export function AttachedPhotos({ paths, mid, sid, cwd: controlledCWD, resolveThumbURL, resolveDownloadURL }: AttachedPhotosProps) {
  const [open, setOpen] = useState<number | null>(null);
  // per photo: 0 its thumbnail, 1 the file itself (the machine could not draw a thumbnail), 2 neither
  const [failed, setFailed] = useState<Record<string, number>>({});
  const single = paths.length === 1;
  const cwd = controlledCWD ?? (resolveThumbURL && resolveDownloadURL ? undefined : getSession(mid, sid)?.cwd);
  const thumbURL = (path: string) => resolveThumbURL ? resolveThumbURL(path, THUMB_SIZE) : fileThumbURL(mid, path, cwd, THUMB_SIZE);
  const downloadURL = (path: string) => resolveDownloadURL ? resolveDownloadURL(path, { inline: true }) : fileDownloadURL(mid, path, cwd, { inline: true });
  const sources = paths.map((path) => {
    const tries = failed[path] ?? 0;
    return tries === 0 ? thumbURL(path) : tries === 1 ? downloadURL(path) : undefined;
  });
  const { size, imageProps } = useIntrinsicImageSize(single ? sources[0] : undefined);
  if (!paths.length) return null;
  return (
    <div className="flex w-full flex-col" data-attached-photos>
      <PhotoGrid
        pictures={paths.map((path, i) => {
          const src = sources[i];
          return {
            key: path,
            title: path,
            label: t("chat-attachedphotos.photo", { n: i + 1 }),
            open: () => setOpen(i),
            ratio: imageAspectRatio(size),
            draw: src === undefined ? (
              <span className="flex size-full items-center justify-center text-ink-3">
                <Icon name="image" size={18} />
              </span>
            ) : (
              <SignedImg
                key={src}
                {...(single ? imageProps : undefined)}
                src={src}
                alt=""
                loading="lazy"
                decoding="async"
                onError={() => setFailed((f) => ({ ...f, [path]: (f[path] ?? 0) + 1 }))}
                className={single ? "size-full object-contain" : "size-full object-cover"}
              />
            ),
          };
        })}
      />
      {open !== null && (
        <ImageViewer images={paths.map((path) => ({ id: path, src: downloadURL(path) }))} start={open} onClose={() => setOpen(null)} />
      )}
    </div>
  );
}
