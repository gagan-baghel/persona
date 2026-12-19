import { Suspense, useState, type ComponentProps } from "react";
import { t } from "../i18n";
import { lazyPage } from "../lib/lazy-page";
import { AttachmentTray } from "./AttachmentTray";

// The chat's full-size viewer, in its own chunk: loaded on the first click on a picture
const ImageViewer = lazyPage(() => import("../views/chat/ImageViewer").then((m) => m.ImageViewer));

type ViewableAttachmentTrayProps = Omit<ComponentProps<typeof AttachmentTray>, "attachments" | "onOpen" | "openLabel" | "activeId"> & {
  attachments: { id: string; name: string; url?: string; mime?: string; preparing?: boolean }[];
};

/** Attachments about to be sent (New Agent, New to-do, a work session, a starting agent; #26852, #26878) whose pictures
 *  open full size: the chat's viewer at the one clicked, ← / → through the others, zoom, Download and the original in a
 *  new tab. No Edit: what the tray shows is what is sent. Files and pictures still being prepared are left out. */
export function ViewableAttachmentTray(props: ViewableAttachmentTrayProps) {
  const [open, setOpen] = useState<string>();
  const pictures = props.attachments.flatMap((a) => a.url && !a.preparing ? [{ id: a.id, src: a.url, mime: a.mime, label: a.name, name: a.name }] : []);
  const start = open === undefined ? -1 : pictures.findIndex((p) => p.id === open);
  return (
    <>
      <AttachmentTray {...props} onOpen={setOpen} openLabel={(name) => t("ui-viewableattachmenttray.open", { name })} />
      {start >= 0 && <Suspense fallback={null}><ImageViewer images={pictures} start={start} onClose={() => setOpen(undefined)} /></Suspense>}
    </>
  );
}
