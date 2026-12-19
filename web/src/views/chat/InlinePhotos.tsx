import { useState } from "react";
import { t } from "../../i18n";
import { useStore } from "../../lib/store";
import type { Item } from "../../lib/types";
import { SignedImg } from "../../ui/SignedImg";
import { imageAspectRatio, useIntrinsicImageSize } from "../../ui/use-intrinsic-image-size";
import { inlineImageSrc, useInlineImageSrc } from "./inline-image-source";
import { ChatImageViewer } from "./LazyImageViewer";
import { PhotoGrid, type GridPicture } from "./PhotoGrid";

/** A message's image items and the viewer for the picture chosen. */
export function MessagePictures({ items, mid, sid }: { items: Item[]; mid: string; sid: string }) {
  const [open, setOpen] = useState<Item | null>(null);
  const sources = useStore((state) => items.map((item) => inlineImageSrc(item, mid, sid, state)));
  const single = items.length === 1;
  const metadataRatio = single ? imageAspectRatio(items[0].image) : undefined;
  const { size, imageProps } = useIntrinsicImageSize(single && metadataRatio === undefined ? sources[0] : undefined);
  if (!items.length) return null;
  const ratio = metadataRatio ?? imageAspectRatio(size);
  const pictures = items.map((item, i): GridPicture => ({
    key: item.id,
    label: t("chat-steps.view_image"),
    ratio,
    draw: (
      <SignedImg
        key={sources[i]}
        src={sources[i]}
        alt=""
        loading="lazy"
        decoding="async"
        {...(single ? imageProps : undefined)}
        className={single ? "size-full object-contain" : "size-full object-cover"}
      />
    ),
    open: () => setOpen(item),
  }));
  return (
    <>
      <PhotoGrid pictures={pictures} />
      {open && <ChatImageViewer item={open} mid={mid} sid={sid} onClose={() => setOpen(null)} />}
    </>
  );
}

export function Thumb({ item, mid, sid, size = 132 }: { item: Item; mid: string; sid: string; size?: number }) {
  const [open, setOpen] = useState(false);
  const src = useInlineImageSrc(item, mid, sid);
  const metadataRatio = imageAspectRatio(item.image);
  const { size: naturalSize, imageProps } = useIntrinsicImageSize(metadataRatio === undefined ? src : undefined);
  // The same proportions as the single-photo box, at the smaller size used within a work step.
  const ratio = Math.min(3, Math.max(0.5, metadataRatio ?? imageAspectRatio(naturalSize) ?? 1));
  const height = ratio < 1 ? size * 1.5 : size;
  const width = Math.round(Math.min(size * 1.6, height * ratio));
  return (
    <>
      <button
        type="button"
        onClick={() => setOpen(true)}
        className="block overflow-hidden rounded-control bg-field shadow-hairline transition-transform duration-150 active:scale-[0.98]"
        style={{ width, maxWidth: "100%", aspectRatio: ratio }}
        aria-label={t("chat-steps.view_image")}
      >
        <SignedImg key={src} src={src} alt="" loading="lazy" decoding="async" {...imageProps} className="size-full object-contain" />
      </button>
      {open && <ChatImageViewer item={item} mid={mid} sid={sid} onClose={() => setOpen(false)} />}
    </>
  );
}
