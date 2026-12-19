import type { JsonObject, JsonValue, ToolTurnProjection, TranscriptItem } from './Domain';

export interface ViewedImagesLine {
  id: string;
  image_ids: string[];
  is_input: boolean;
  type: 'viewed';
}

export interface ViewedImagesCoreHooks {
  projectViewedImages?: (input: string) => string;
}

let viewedImagesCoreHooks: ViewedImagesCoreHooks = {};

/** Binds optional native Rust projection hook (`coreProjectViewedImages`) into `MessageImageGallery`. */
export function bindViewedImagesCoreHooks(hooks: ViewedImagesCoreHooks): void {
  const next: ViewedImagesCoreHooks = {};
  if (hooks.projectViewedImages) next.projectViewedImages = hooks.projectViewedImages;
  viewedImagesCoreHooks = next;
}

function viewedObject(value: JsonValue | undefined): JsonObject | undefined {
  return value !== null && typeof value === 'object' && !Array.isArray(value) ? value as JsonObject : undefined;
}

function viewedPicturePath(path: string): boolean {
  const dot = path.lastIndexOf('.');
  if (dot < 0 || dot + 1 >= path.length) return false;
  const ext = path.slice(dot + 1).toLowerCase();
  return ['png', 'jpg', 'jpeg', 'gif', 'webp', 'heic', 'heif', 'bmp', 'tif', 'tiff'].includes(ext);
}

function viewedSizeKey(mime: string, size: number | undefined, width: number | undefined, height: number | undefined): string | undefined {
  if (typeof size === 'number' && typeof width === 'number' && typeof height === 'number' &&
      size > 0 && width > 0 && height > 0) {
    return 's:' + mime + ':' + String(Math.floor(size)) + ':' + String(Math.floor(width)) + 'x' + String(Math.floor(height));
  }
  return undefined;
}

function viewedImagePayloadKey(filePath: string | undefined, image: JsonObject): string | undefined {
  if (filePath) return 'p:' + filePath;
  const data = typeof image['data'] === 'string' ? (image['data'] as string) : '';
  const mime = typeof image['mime'] === 'string' ? (image['mime'] as string) : '';
  const refVal = typeof image['ref'] === 'string' ? (image['ref'] as string) : undefined;
  const rawSize = typeof image['size'] === 'number' ? (image['size'] as number) : undefined;
  const width = typeof image['width'] === 'number' ? (image['width'] as number) : undefined;
  const height = typeof image['height'] === 'number' ? (image['height'] as number) : undefined;
  const size = rawSize !== undefined ? rawSize : data.length > 0 ? Math.floor(Array.from(data).length * 3 / 4) : undefined;
  const sized = viewedSizeKey(mime, size, width, height);
  if (sized) return sized;
  if (refVal !== undefined) return 'd:' + refVal;
  const chars = Array.from(data);
  return 'd:' + chars.slice(0, 64).join('') + String(chars.length);
}

function viewedFoldImageKey(image: JsonObject): string {
  const path = typeof image['path'] === 'string' ? (image['path'] as string) : undefined;
  if (path) return 'p:' + path;
  const mime = typeof image['mime'] === 'string' ? (image['mime'] as string) : '';
  const size = typeof image['size'] === 'number' ? (image['size'] as number) : undefined;
  const width = typeof image['width'] === 'number' ? (image['width'] as number) : undefined;
  const height = typeof image['height'] === 'number' ? (image['height'] as number) : undefined;
  const sized = viewedSizeKey(mime, size, width, height);
  if (sized) return sized;
  const itemId = typeof image['item_id'] === 'string' ? (image['item_id'] as string) : '';
  const toolUseId = typeof image['tool_use_id'] === 'string' ? (image['tool_use_id'] as string) : '';
  return 'i:' + (itemId || toolUseId);
}

function projectViewedImagesFallback(items: readonly TranscriptItem[], lineId?: string): ViewedImagesLine | undefined {
  if (!items.length) return undefined;
  // Locate the first turn that contains a tool/fold group and capture its owning turn id.
  let owner = lineId || '';
  let currentTurnOwner = '';
  let currentEntry = '';
  let firstWorkIdx = -1;
  let sawUserInTurn = false;
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    const isUser = item.role === 'user' && (item.kind === 'text' || item.kind === 'image') && !item.tool_use_id;
    if (isUser) {
      if (firstWorkIdx >= 0 && sawUserInTurn) break;
      const entry = item.id.split('#', 1)[0];
      if (!currentTurnOwner || (entry !== currentEntry && item.queued !== true)) {
        currentTurnOwner = item.id;
      }
      currentEntry = entry;
      sawUserInTurn = true;
      continue;
    }
    if (item.kind === 'recap' || (item.kind === 'notice' && item.wake === true)) {
      if (firstWorkIdx >= 0) break;
      currentTurnOwner = item.kind === 'notice' ? item.id : '';
      currentEntry = '';
      sawUserInTurn = false;
      continue;
    }
    if (firstWorkIdx < 0 && (item.kind === 'tool_use' || item.kind === 'fold')) {
      firstWorkIdx = i;
      if (!owner) owner = currentTurnOwner || item.id;
    }
  }
  if (firstWorkIdx < 0 || !owner) return undefined;

  const results = new Map<string, TranscriptItem[]>();
  const images = new Map<string, JsonObject[]>();
  for (let i = 0; i < items.length; i++) {
    const item = items[i];
    const callId = item.tool_use_id;
    if (!callId) continue;
    if (item.kind === 'tool_result') {
      const list = results.get(callId) || [];
      list.push(item);
      results.set(callId, list);
    } else if (item.kind === 'image') {
      const payload = viewedObject(item['image']);
      if (payload) {
        const list = images.get(callId) || [];
        list.push(payload);
        images.set(callId, list);
      }
    }
  }

  const imageIds: string[] = [];
  const seen = new Set<string>();
  const add = (id: string): void => {
    if (id && !seen.has(id)) {
      seen.add(id);
      imageIds.push(id);
    }
  };

  for (let i = firstWorkIdx; i < items.length; i++) {
    const item = items[i];
    if (item.kind === 'thinking' || item.kind === 'tool_result' || (item.kind === 'image' && !!item.tool_use_id)) {
      continue;
    }
    if (item.kind === 'fold') {
      const fold = item.fold;
      const foldImages = fold && Array.isArray(fold['images']) ? (fold['images'] as readonly JsonValue[]) : [];
      for (let j = 0; j < foldImages.length; j++) {
        const rec = viewedObject(foldImages[j]);
        if (rec) add(viewedFoldImageKey(rec));
      }
      continue;
    }
    if (item.kind !== 'tool_use') break;
    const callId = item.tool_use_id;
    if (!callId) continue;
    const toolName = typeof item['tool_name'] === 'string' ? (item['tool_name'] as string) : '';
    const toolInput = viewedObject(item['tool_input']);
    const rawPath = toolName === 'Read' && typeof toolInput?.['file_path'] === 'string' && (toolInput['file_path'] as string).length > 0
      ? (toolInput['file_path'] as string)
      : undefined;
    const callImages = images.get(callId) || [];
    const callResults = results.get(callId) || [];
    const lastResult = callResults.length > 0 ? callResults[callResults.length - 1] : undefined;
    let agentStatus: string | undefined;
    for (let r = callResults.length - 1; r >= 0; r--) {
      const task = viewedObject(callResults[r]['task']);
      if (task?.['kind'] === 'agent') {
        agentStatus = typeof task['status'] === 'string' ? (task['status'] as string) : '';
        break;
      }
    }
    const running = agentStatus !== undefined
      ? !['completed', 'failed', 'error', 'killed', 'stopped'].includes(agentStatus)
      : lastResult === undefined;
    const failed = lastResult?.['is_error'] === true || agentStatus === 'failed' || agentStatus === 'error';
    if (callImages.length > 0) {
      const file = callImages.length === 1 ? rawPath : undefined;
      for (let k = 0; k < callImages.length; k++) {
        const key = viewedImagePayloadKey(file, callImages[k]);
        if (key) add(key);
      }
    } else if (!running && !failed && rawPath && viewedPicturePath(rawPath)) {
      add('p:' + rawPath);
    }
  }

  if (imageIds.length === 0) return undefined;
  return { id: 'vi-' + owner, image_ids: imageIds, is_input: false, type: 'viewed' };
}

/**
 * Projects the deduplicated viewed-image strip matching `persona_core::viewed_images::project`.
 * Delegates to `libpersona_core_ohos.so` (`coreProjectViewedImages`) when registered.
 */
export function projectViewedImagesLine(items: readonly TranscriptItem[], lineId?: string): ViewedImagesLine | undefined {
  const hook = viewedImagesCoreHooks.projectViewedImages;
  if (hook) {
    try {
      const payload: Record<string, Object> = { items: Array.from(items) as Object };
      if (lineId !== undefined) payload['line_id'] = lineId;
      const raw = hook(JSON.stringify(payload));
      if (raw === 'null') return undefined;
      if (raw) {
        const parsed = JSON.parse(raw) as Object | null;
        if (parsed === null) return undefined;
        if (typeof parsed === 'object' && !Array.isArray(parsed)) {
          const rec = parsed as Record<string, Object>;
          if (typeof rec['id'] === 'string' && Array.isArray(rec['image_ids']) && rec['type'] === 'viewed') {
            return {
              id: rec['id'] as string,
              image_ids: (rec['image_ids'] as Object[]).map((v: Object): string => String(v)),
              is_input: rec['is_input'] === true,
              type: 'viewed'
            };
          }
        }
      }
    } catch (error) {
      const msg = error instanceof Error ? error.message : String(error);
      if (msg.includes('no viewed line')) return undefined;
    }
  }
  return projectViewedImagesFallback(items, lineId);
}

export const MAX_MESSAGE_IMAGE_GALLERY_COUNT: number = 16;
export const MAX_MESSAGE_IMAGE_GALLERY_BYTES: number = 64 * 1024 * 1024;

/** An authenticated image source in the current conversation transcript. */
export interface MessageImageGalleryEntry {
  key: string;
  itemId: string;
  remotePath: string;
  target: string;
  sourceMachine?: string;
  imageVersion?: string;
}

export function transcriptItemSourceMachine(item: JsonObject | undefined): string {
  if (!item) return '';
  const raw = item['source_machine'];
  return typeof raw === 'string' ? raw.trim() : '';
}

export function transcriptItemImageVersion(item: JsonObject | undefined): string {
  if (!item) return '';
  const img = viewedObject(item['image']);
  const imgVer = img && typeof img['version'] === 'string' ? (img['version'] as string).trim() : '';
  if (imgVer) return imgVer;
  const topVer = item['version'];
  return typeof topVer === 'string' ? topVer.trim() : '';
}

/** A loaded image keeps its exact transcript source and authenticated chat target. */
export interface LoadedMessageImage {
  source: MessageImageGalleryEntry;
  target: string;
  scope: string;
  generation: number;
  hub: string;
  data: ArrayBuffer;
  mime: string;
}

export interface MessageImageGalleryWindow {
  entries: MessageImageGalleryEntry[];
  selectedIndex: number;
  signature: string;
}

export interface ConversationPhotoRequest {
  gallery: MessageImageGalleryWindow;
  scope: string;
  hub: string;
  thumbnail?: ArrayBuffer;
  original?: LoadedMessageImage;
}

/** Keep the selected source in a bounded native gallery, centered where possible. */
export function messageImageGalleryWindow(entries: MessageImageGalleryEntry[], selectedIndex: number): MessageImageGalleryWindow | undefined {
  if (!Number.isSafeInteger(selectedIndex) || selectedIndex < 0 || selectedIndex >= entries.length) return undefined;
  const count = Math.min(entries.length, MAX_MESSAGE_IMAGE_GALLERY_COUNT);
  const start = Math.max(0, Math.min(selectedIndex - Math.floor(count / 2), entries.length - count));
  const selected: MessageImageGalleryEntry[] = [];
  const keys = new Set<string>();
  for (let index = start; index < start + count; index++) {
    const entry = entries[index];
    if (!entry || !entry.key || (!entry.itemId && !entry.remotePath) || !entry.target || keys.has(entry.key)) return undefined;
    keys.add(entry.key);
    selected.push({ key: entry.key, itemId: entry.itemId, remotePath: entry.remotePath, target: entry.target });
  }
  const localIndex = selectedIndex - start;
  const signature = JSON.stringify([selected.map((entry: MessageImageGalleryEntry): Object =>
    [entry.key, entry.itemId, entry.remotePath, entry.target]), localIndex]);
  return { entries: selected, selectedIndex: localIndex, signature: signature };
}

export function sameMessageImageSource(left: MessageImageGalleryEntry, right: MessageImageGalleryEntry): boolean {
  return left.key === right.key && left.itemId === right.itemId && left.remotePath === right.remotePath && left.target === right.target;
}

interface UserImagePart {
  role: string;
  ownerTarget: string;
  itemId: string;
  imageId: string;
  imageIds: string[];
  sourceMachine?: string;
  imageVersion?: string;
  imageMeta?: Record<string, Record<string, string>>;
}

/** The provider writes a single prompt as entry#0, entry#1, etc. Keep its pictures above its first text block. */
export function groupUserImages<T extends UserImagePart>(messages: T[]): T[] {
  const result: T[] = [];
  for (let i = 0; i < messages.length;) {
    const first = messages[i];
    const part = first.role === 'user' ? /^(.*)#\d+$/.exec(first.itemId) : null;
    let end = i + 1;
    if (part) {
      const prefix = part[1] + '#';
      while (end < messages.length && messages[end].role === 'user' && messages[end].ownerTarget === first.ownerTarget &&
        messages[end].itemId.startsWith(prefix) && /^\d+$/.test(messages[end].itemId.slice(prefix.length))) end++;
    }
    if (end === i + 1) { result.push(first); i = end; continue; }
    const siblings = messages.slice(i, end);
    const pictures = siblings.filter(message => !!message.imageId);
    if (pictures.length) {
      const anchor = siblings.find(message => !message.imageId) || first;
      anchor.imageIds = pictures.map(message => message.imageId);
      if (!anchor.imageMeta) anchor.imageMeta = {};
      for (const pic of pictures) {
        const meta: Record<string, string> = {};
        const sm = pic.imageMeta?.[pic.imageId]?.['sourceMachine'] || pic.sourceMachine || '';
        const ver = pic.imageMeta?.[pic.imageId]?.['imageVersion'] || pic.imageVersion || '';
        if (sm) meta['sourceMachine'] = sm;
        if (ver) meta['imageVersion'] = ver;
        if (sm || ver) anchor.imageMeta[pic.imageId] = meta;
      }
      for (const message of siblings) if (message === anchor || !message.imageId) result.push(message);
    } else result.push(...siblings);
    i = end;
  }
  return result;
}

export interface ConversationImageMessage {
  work?: ToolTurnProjection;
  id: string;
  ownerTarget: string;
  imageId: string;
  imageIds?: readonly string[];
  imagePaths: string[];
  sourceMachine?: string;
  imageVersion?: string;
  imageMeta?: Record<string, Record<string, string>>;
}
export function conversationImageKey(target: string, messageId: string, kind: string, source: string, index: number = 0): string {
  return JSON.stringify([target, messageId, kind, source, index]);
}
/** Paths are local to the session machine. Inline images use their original transcript item IDs. */
export function messageAttachmentImages(message: ConversationImageMessage, target: string): MessageImageGalleryEntry[] {
  const entries: MessageImageGalleryEntry[] = [];
  if (!target || message.ownerTarget !== target) return entries;
  for (let index = 0; index < message.imagePaths.length; index++) {
    const path = message.imagePaths[index];
    if (path) entries.push({key: conversationImageKey(target, message.id, 'path', path, index), itemId:'', remotePath:path, target});
  }
  for (const itemId of message.imageIds?.length ? message.imageIds : message.imageId ? [message.imageId] : []) {
    const entry: MessageImageGalleryEntry = {key: conversationImageKey(target, message.id, 'item', itemId), itemId, remotePath:'', target};
    const meta = message.imageMeta?.[itemId];
    const sourceMachine = (meta?.['sourceMachine'] || message.sourceMachine || '').trim();
    const imageVersion = (meta?.['imageVersion'] || message.imageVersion || '').trim();
    if (sourceMachine) entry.sourceMachine = sourceMachine;
    if (imageVersion) entry.imageVersion = imageVersion;
    entries.push(entry);
  }
  return entries;
}

/** The original fits inside its compact slot, including portrait screenshots and unusually wide panoramas. */
export function fittedThumbnail(ratio: number, maxWidth: number, maxHeight: number): number[] {
  const aspect = Number.isFinite(ratio) && ratio > 0 ? ratio : 1;
  const width = Math.min(Math.max(1, maxWidth), Math.max(1, maxHeight) * aspect);
  return [width, width / aspect];
}

export function attachmentFileName(path: string): string {
  const clean = path.replace(/[\\/]+$/, '');
  return clean.split(/[\\/]/).pop() || clean;
}

/** Preserve transcript order while excluding messages belonging to a retired chat owner. */
export function conversationImageEntries(messages: ConversationImageMessage[], target: string): MessageImageGalleryEntry[] {
  const entries: MessageImageGalleryEntry[] = [];
  for (const message of messages) {
    if (!target || message.ownerTarget !== target) continue;
    const attachments = messageAttachmentImages(message, target);
    if (!message.work) { entries.push(...attachments); continue; }
    entries.push(...attachments.filter(entry => !!entry.remotePath));
    for (const step of message.work.inspectionSteps) {
      if (step.kind !== 'tool') continue;
      for (const item of step.images) entries.push({ key: conversationImageKey(target, message.id, 'tool', item.id), itemId: item.id, remotePath: '', target });
    }
    entries.push(...attachments.filter(entry => !!entry.itemId));
  }
  return entries;
}
