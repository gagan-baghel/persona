import { util } from '@kit.ArkTS';
import type { ClientModel } from './ClientModel';
import { segment } from './HubRepository';
import { ResourceRow, Wire } from './Wire';

const MAX_DOCUMENT_BYTES: number = 32 * 1024 * 1024;
const MAX_TEXT_DECODE_BYTES: number = 4 * 1024 * 1024;

export class RemoteDocument {
  data: ArrayBuffer = new ArrayBuffer(0);
  mime: string = '';
  name: string = '';
  text: string = '';
}

function isDecodableTextDocument(name: string, mime: string): boolean {
  if (/\.(md|markdown|txt|json|csv|tsv|tab|ipynb|html|htm|xhtml|log|xml)$/i.test(name)) return true;
  return /^(text\/(plain|markdown|csv|tab-separated-values|html)|application\/(xhtml\+xml|x-ipynb\+json))$/i.test(mime);
}

export function isShareableReviewDocument(doc: RemoteDocument | undefined | null): boolean {
  if (!doc || !doc.text || !doc.text.trim()) return false;
  return /\.(md|markdown|txt)$/i.test(doc.name) || /^text\/(markdown|plain)$/i.test(doc.mime);
}

export function remoteDocumentShareTitle(doc: RemoteDocument | undefined | null, row: ResourceRow): string {
  const leaf = (doc?.name || '').trim() || (row.path.split('/').pop() || '').trim();
  const stripped = leaf.replace(/\.[^.]+$/, '').trim();
  return stripped || (row.title || '').trim() || 'Document Review';
}

function decodeBase64ToBytes(raw: string): Uint8Array {
  const clean = raw.replace(/[\r\n\s]+/g, '');
  if (!clean) return new Uint8Array(0);
  const alphabet = 'ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789+/';
  const lookup = new Int16Array(128).fill(-1);
  for (let i = 0; i < alphabet.length; i++) lookup[alphabet.charCodeAt(i)] = i;
  let padding = 0;
  if (clean.endsWith('==')) padding = 2;
  else if (clean.endsWith('=')) padding = 1;
  const outLen = Math.max(0, Math.floor((clean.length * 3) / 4) - padding);
  const out = new Uint8Array(outLen);
  let pos = 0;
  for (let i = 0; i + 3 < clean.length; i += 4) {
    const c0 = clean.charCodeAt(i);
    const c1 = clean.charCodeAt(i + 1);
    const c2 = clean.charCodeAt(i + 2);
    const c3 = clean.charCodeAt(i + 3);
    const v0 = c0 < 128 ? lookup[c0] : -1;
    const v1 = c1 < 128 ? lookup[c1] : -1;
    const v2 = c2 === 61 ? 0 : c2 < 128 ? lookup[c2] : -1;
    const v3 = c3 === 61 ? 0 : c3 < 128 ? lookup[c3] : -1;
    if (v0 < 0 || v1 < 0 || v2 < 0 || v3 < 0) return new Uint8Array(0);
    const triplet = (v0 << 18) | (v1 << 12) | (v2 << 6) | v3;
    if (pos < outLen) out[pos++] = (triplet >> 16) & 0xff;
    if (pos < outLen) out[pos++] = (triplet >> 8) & 0xff;
    if (pos < outLen) out[pos++] = triplet & 0xff;
  }
  return out;
}

function encodeUtf8Bytes(text: string): Uint8Array {
  const bytes: number[] = [];
  for (let i = 0; i < text.length; i++) {
    let cp = text.charCodeAt(i);
    if (cp >= 0xd800 && cp <= 0xdbff && i + 1 < text.length) {
      const next = text.charCodeAt(i + 1);
      if (next >= 0xdc00 && next <= 0xdfff) {
        cp = 0x10000 + ((cp - 0xd800) << 10) + (next - 0xdc00);
        i++;
      }
    }
    if (cp < 0x80) bytes.push(cp);
    else if (cp < 0x800) { bytes.push(0xc0 | (cp >> 6), 0x80 | (cp & 0x3f)); }
    else if (cp < 0x10000) { bytes.push(0xe0 | (cp >> 12), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f)); }
    else { bytes.push(0xf0 | (cp >> 18), 0x80 | ((cp >> 12) & 0x3f), 0x80 | ((cp >> 6) & 0x3f), 0x80 | (cp & 0x3f)); }
  }
  return new Uint8Array(bytes);
}

/** Capture the authenticated file owner; a document path never becomes a web URL with credentials. */
export async function loadRemoteDocument(model: ClientModel, row: ResourceRow, valid: () => boolean): Promise<RemoteDocument> {
  if (!row.machine || !row.path || row.manager !== model.profile.manager || !valid()) throw new Error('request_updated');
  const repo = model.repo(), generation = model.connectionGeneration(), scope = model.scope();
  const isDemo = (model as Object as Record<string, Object>)['demo'] === true;

  if (isDemo) {
    const result = await repo.call('/api/v1/machines/' + segment(row.machine) + '/file?path=' + segment(row.path));
    if (!valid() || !model.owns(generation, scope) || model.repo() !== repo) throw new Error('request_updated');
    const document = new RemoteDocument();
    document.name = Wire.text(result, 'name', row.path.split('/').pop() || row.title);
    document.mime = Wire.text(result, 'mime').split(';')[0].trim();
    const textValue = result['text'];
    const dataValue = result['data'];
    if (typeof textValue === 'string') {
      document.text = textValue as string;
      const encoded = encodeUtf8Bytes(document.text);
      document.data = encoded.buffer.slice(encoded.byteOffset, encoded.byteOffset + encoded.byteLength) as ArrayBuffer;
    } else if (typeof dataValue === 'string' && (dataValue as string).length > 0) {
      const decoded = decodeBase64ToBytes(dataValue as string);
      document.data = decoded.buffer.slice(decoded.byteOffset, decoded.byteOffset + decoded.byteLength) as ArrayBuffer;
    }
    if (document.data.byteLength > MAX_DOCUMENT_BYTES) throw new Error('chat_attachment_file_too_large');
    return document;
  }

  const response = await repo.transport.requestBytes('/api/v1/machines/' + segment(row.machine) + '/file/download?path=' + segment(row.path));
  if (!valid() || !model.owns(generation, scope) || model.repo() !== repo) throw new Error('request_updated');
  if (response.data.byteLength > MAX_DOCUMENT_BYTES) throw new Error('chat_attachment_file_too_large');
  const document = new RemoteDocument();
  document.data = response.data;
  document.mime = response.contentType.split(';')[0].trim();
  document.name = row.path.split('/').pop() || row.title;
  if (response.data.byteLength <= MAX_TEXT_DECODE_BYTES && isDecodableTextDocument(document.name, document.mime)) {
    document.text = util.TextDecoder.create('utf-8', { fatal: true }).decodeToString(new Uint8Array(document.data));
  }
  return document;
}
