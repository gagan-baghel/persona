// The image viewer (ImageViewer.tsx) from a chunk of its own, for the chat's thumbnails (TurnImages, AttachedPhotos,
// InlinePhotos): the thumbnails load with their pictures. The viewer's code and words (chat-imageviewer) load on the
// first open, behind OverlayBoundary and an empty Suspense, as the other overlays a click opens (LazyOverlay.tsx).
// The extension view loads the viewer itself (extensions/ViewBody6.tsx), and the lazy inbox pages import it directly.
import { lazyOverlay } from "../LazyOverlay";

export const ImageViewer = lazyOverlay(() => import("./ImageViewer").then((m) => m.ImageViewer));
export const ChatImageViewer = lazyOverlay(() => import("./ImageViewer").then((m) => m.ChatImageViewer));
