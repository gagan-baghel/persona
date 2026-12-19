import { imageURL } from "../../lib/api";
import { useStore, type State } from "../../lib/store";
import type { Item } from "../../lib/types";

export function imageSrc(item: Item, mid: string, sid: string) {
  if (item.image?.data) return `data:${item.image.mime};base64,${item.image.data}`;
  return imageURL(mid, sid, item.id);
}

const CHAT_IMAGE_PREVIEW = 800;

export function inlineImageSrc(item: Item, mid: string, sid: string, state: State): string | undefined {
  if (item.image?.data) return imageSrc(item, mid, sid);
  // Logical item URLs keep their public session identity. Capability follows the physical source.
  const source = item.image?.source_machine ?? (item.id.startsWith("segment:") ? undefined : mid);
  const machine = state.machines.find((m) => m.id === source);
  if (!machine && source && !state.loaded) return undefined; // avoid fetching the original while capabilities load
  // The original route can still serve stored history when the source is offline.
  return machine?.online && machine.session_image_preview
    ? imageURL(mid, sid, item.id, { preview: CHAT_IMAGE_PREVIEW, version: item.image?.version })
    : imageSrc(item, mid, sid);
}

export function useInlineImageSrc(item: Item | undefined, mid: string, sid: string) {
  return useStore((state) => item && inlineImageSrc(item, mid, sid, state));
}
