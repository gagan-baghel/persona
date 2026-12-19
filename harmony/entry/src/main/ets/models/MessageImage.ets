import type { ClientModel } from './ClientModel';
import { segment } from './HubRepository';
import type { ResourceRow } from './Wire';

export const SESSION_IMAGE_PREVIEW_MIN: number = 32;
export const SESSION_IMAGE_PREVIEW_MAX: number = 1024;
export const DEFAULT_SESSION_IMAGE_PREVIEW_WIDTH: number = 384;

export class MessageImageData {
  data: ArrayBuffer = new ArrayBuffer(0);
  mime: string = '';
  original: boolean = true;
}

export function clampSessionImagePreviewWidth(edge: number): number {
  if (!Number.isFinite(edge) || edge <= 0) return DEFAULT_SESSION_IMAGE_PREVIEW_WIDTH;
  const whole = Math.floor(edge);
  if (whole < SESSION_IMAGE_PREVIEW_MIN) return SESSION_IMAGE_PREVIEW_MIN;
  if (whole > SESSION_IMAGE_PREVIEW_MAX) return SESSION_IMAGE_PREVIEW_MAX;
  return whole;
}

export function sessionItemImageRoute(
  machine: string,
  session: string,
  itemId: string,
  previewWidth?: number,
  version: string = ''
): string {
  let route = '/api/v1/sessions/' + segment(machine) + '/' + segment(session) + '/items/' + segment(itemId) + '/image';
  if (previewWidth !== undefined && Number.isFinite(previewWidth) && previewWidth > 0) {
    route += '?preview=' + String(clampSessionImagePreviewWidth(previewWidth));
    const cleanVersion = version.trim();
    if (cleanVersion) route += '&v=' + segment(cleanVersion);
  }
  return route;
}

function readRowData(row: ResourceRow | undefined): Record<string, Object> | undefined {
  if (!row || typeof row.data !== 'function') return undefined;
  try {
    const value = row.data();
    if (value && typeof value === 'object' && !Array.isArray(value)) {
      return value;
    }
  } catch (_) { /* Keep fallback path when mock rows lack data(). */ }
  return undefined;
}

function recordAdvertisesSessionPreview(data: Record<string, Object>): boolean {
  if (data['online'] === false) return false;
  if (data['session_image_preview'] === true) return true;
  const caps = data['capabilities'];
  if (Array.isArray(caps)) {
    for (let i = 0; i < (caps as Object[]).length; i++) {
      const cap = (caps as Object[])[i];
      if (cap === 'session_image_preview_v1' || cap === 'session_image_preview') return true;
    }
  }
  return false;
}

function machineRowAdvertisesSessionPreview(row: ResourceRow | undefined): boolean {
  if (!row || row.state === 'offline') return false;
  const data = readRowData(row);
  return data ? recordAdvertisesSessionPreview(data) : false;
}

export function supportsSessionImagePreview(
  model: ClientModel,
  row: ResourceRow | undefined,
  itemId: string,
  explicitSourceMachine: string = ''
): boolean {
  const rowData = readRowData(row);
  const rowSource = rowData && typeof rowData['source_machine'] === 'string'
    ? (rowData['source_machine'] as string).trim() : '';
  const selectedMachine = row && row.machine ? row.machine.trim() : '';
  const sourceMachine = explicitSourceMachine.trim() || rowSource ||
    (itemId.startsWith('segment:') ? '' : selectedMachine);
  if (!sourceMachine) return false;

  const profileId = model && model.profile && model.profile.id ? model.profile.id : '';
  const directory = model && Array.isArray(model.directoryMachines) ? model.directoryMachines : [];
  for (let i = 0; i < directory.length; i++) {
    const candidate = directory[i];
    if (candidate && candidate.id === sourceMachine &&
      (!profileId || !candidate.group || candidate.group === profileId)) {
      return machineRowAdvertisesSessionPreview(candidate);
    }
  }

  const machines = model && Array.isArray(model.machines) ? model.machines : [];
  for (let i = 0; i < machines.length; i++) {
    const candidate = machines[i];
    if (candidate && candidate.id === sourceMachine) {
      return machineRowAdvertisesSessionPreview(candidate);
    }
  }

  if (sourceMachine === selectedMachine && row && row.state !== 'offline' && rowData) {
    return recordAdvertisesSessionPreview(rowData);
  }
  return false;
}

/** Both lazy transcript images and mobile photo-note paths use the captured authenticated session owner. */
export async function loadMessageImage(
  model: ClientModel,
  itemId: string,
  path: string,
  thumbnail: boolean = false,
  edge: number = DEFAULT_SESSION_IMAGE_PREVIEW_WIDTH,
  sourceMachine: string = '',
  imageVersion: string = ''
): Promise<MessageImageData> {
  const repository = model.repo(), generation = model.connectionGeneration(), scope = model.scope(), target = model.target(), row = model.selected;
  const current = (): boolean => model.connected && model.owns(generation, scope) && model.target() === target && model.repo() === repository;
  if (thumbnail && path) {
    try {
      const thumb = await repository.transport.requestBytes('/api/v1/machines/' + segment(row.machine) +
        '/file/thumb?path=' + segment(path) + '&cwd=' + segment(row.path || '~') + '&size=' + (edge === 1024 ? '1024' : '384'));
      if (!current()) throw new Error('request_updated');
      const data = imageResponse(thumb.data, thumb.contentType);
      data.original = false;
      return data;
    } catch (_) {
      if (!current()) throw new Error('request_updated');
      // Older nodes and formats without a thumbnail can still serve the original.
    }
  }
  const sessionId = row.session || row.id;
  if (thumbnail && !path && itemId && supportsSessionImagePreview(model, row, itemId, sourceMachine)) {
    try {
      const previewRoute = sessionItemImageRoute(row.machine, sessionId, itemId, clampSessionImagePreviewWidth(edge), imageVersion);
      const preview = await repository.transport.requestBytes(previewRoute);
      if (!current()) throw new Error('request_updated');
      const data = imageResponse(preview.data, preview.contentType);
      data.original = false;
      return data;
    } catch (_) {
      if (!current()) throw new Error('request_updated');
      // Fall back to the full session item image when preview generation is unsupported or fails.
    }
  }
  const route = path ? '/api/v1/machines/' + segment(row.machine) + '/file/download?path=' + segment(path) + '&cwd=' + segment(row.path || '~') :
    sessionItemImageRoute(row.machine, sessionId, itemId);
  const response = await repository.transport.requestBytes(route);
  if (!current()) throw new Error('request_updated');
  return imageResponse(response.data, response.contentType);
}
function imageResponse(bytes: ArrayBuffer, contentType: string): MessageImageData {
  let mime = contentType.split(';')[0].trim().toLowerCase();
  if (!mime || mime === 'application/octet-stream') {
    const b = new Uint8Array(bytes, 0, Math.min(bytes.byteLength, 12));
    if (b[0] === 0x89 && b[1] === 0x50 && b[2] === 0x4e && b[3] === 0x47 && b[4] === 13 && b[5] === 10 && b[6] === 26 && b[7] === 10) mime = 'image/png';
    else if (b[0] === 0x47 && b[1] === 0x49 && b[2] === 0x46 && b[3] === 0x38 && (b[4] === 0x37 || b[4] === 0x39) && b[5] === 0x61) mime = 'image/gif';
    else if (b[0] === 0xff && b[1] === 0xd8 && b[2] === 0xff) mime = 'image/jpeg';
  }
  if (!['image/jpeg', 'image/png', 'image/webp', 'image/gif', 'image/heif', 'image/heic'].includes(mime) || !bytes.byteLength || bytes.byteLength > 32 * 1024 * 1024) throw new Error('preview_unavailable');
  const result = new MessageImageData(); result.data = bytes; result.mime = mime; return result;
}
