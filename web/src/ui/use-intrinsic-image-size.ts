import { useCallback, useState, type SyntheticEvent } from "react";

type ImageSize = { width: number; height: number };

export function imageAspectRatio(size?: { width?: number; height?: number }): number | undefined {
  const { width = 0, height = 0 } = size ?? {};
  if (!Number.isFinite(width) || !Number.isFinite(height) || width <= 0 || height <= 0) return undefined;
  return width / height;
}

/** Read the rendered image, including a cached one. A measurement belongs to its original source URL. */
export function useIntrinsicImageSize(src: string | undefined) {
  const [measured, setMeasured] = useState<(ImageSize & { src: string })>();
  const read = useCallback((img: HTMLImageElement) => {
    const { naturalWidth: width, naturalHeight: height } = img;
    if (!src || !width || !height) return;
    setMeasured((last) => last?.src === src && last.width === width && last.height === height ? last : { src, width, height });
  }, [src]);
  const ref = useCallback((img: HTMLImageElement | null) => {
    if (img?.complete) read(img);
  }, [read]);
  const onLoad = (event: SyntheticEvent<HTMLImageElement>) => read(event.currentTarget);
  return { size: measured?.src === src ? measured : undefined, imageProps: { ref, onLoad } };
}
