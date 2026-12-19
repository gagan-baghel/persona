// Photo grids and thumbnails load when a chat contains pictures (src/startup-preload.ts FIRST_SCREEN_BUDGET).
import { Suspense, type ComponentProps } from "react";
import { lazyPage } from "../../lib/lazy-page";

const LoadedAttachedPhotos = lazyPage(() => import("./AttachedPhotos").then((m) => m.AttachedPhotos));
const LoadedMessagePictures = lazyPage(() => import("./InlinePhotos").then((m) => m.MessagePictures));
const LoadedThumb = lazyPage(() => import("./InlinePhotos").then((m) => m.Thumb));

export function AttachedPhotos(props: ComponentProps<typeof LoadedAttachedPhotos>) {
  return <Suspense fallback={null}><LoadedAttachedPhotos {...props} /></Suspense>;
}

export function MessagePictures(props: ComponentProps<typeof LoadedMessagePictures>) {
  return <Suspense fallback={null}><LoadedMessagePictures {...props} /></Suspense>;
}

export function Thumb(props: ComponentProps<typeof LoadedThumb>) {
  return <Suspense fallback={null}><LoadedThumb {...props} /></Suspense>;
}
