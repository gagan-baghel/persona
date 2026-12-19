import { fileDownloadURL, fileThumbURL } from "../../lib/api";
import { fileName } from "../../lib/files";
import { ImageViewer } from "./LazyImageViewer";

/** Machine images opened from a chat file card, a path link or a reply's thumbnails (#25541): the viewer pages through
 *  `pictures` from `start`, and Open in Files opens the one shown. */
export function FileImagePreview({ mid, cwd, pictures, start = 0, resolveDownloadURL, onClose, onOpenFile }: {
  mid: string;
  cwd?: string;
  pictures: { path: string; name?: string }[];
  start?: number;
  resolveDownloadURL?: (path: string, options: { inline?: boolean }) => string;
  onClose: () => void;
  onOpenFile: (index: number) => void;
}) {
  const inline = { inline: true };
  const images = pictures.map(({ path, name = fileName(path) }) => ({
    id: path,
    src: resolveDownloadURL ? resolveDownloadURL(path, inline) : fileDownloadURL(mid, path, cwd, inline),
    name,
    label: name,
    previewFallback: !resolveDownloadURL && /\.(heic|heif|tiff?)$/i.test(path) ? fileThumbURL(mid, path, cwd, 1024) : undefined,
  }));
  return <ImageViewer images={images} start={Math.min(Math.max(0, start), images.length - 1)} onClose={onClose} openInFiles={onOpenFile} />;
}
