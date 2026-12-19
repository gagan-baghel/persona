/**
 * Pure policy for inline empty-composer clipboard paste prompt (`9e84bb9c5d`, iOS `ComposerPastePlaceholder`).
 * Displays a muted single-line prompt inside an empty focused composer without floating chrome,
 * vanishing immediately when any character is typed or the clipboard offer is consumed.
 */

export type InlinePasteKind = 'text' | 'image';

export interface InlinePasteOfferInput {
  readonly focused: boolean;
  readonly draft: string;
  readonly changeCount: number;
  readonly consumedChangeCount: number;
  readonly detectedKind: InlinePasteKind | undefined;
  readonly supportsImagePaste: boolean;
}

export interface InlinePasteOffer {
  readonly kind: InlinePasteKind;
  readonly changeCount: number;
  readonly labelKey: string;
}

export function resolveInlinePasteOffer(input: InlinePasteOfferInput): InlinePasteOffer | null {
  if (!input.focused || input.draft.length > 0) return null;
  if (!Number.isFinite(input.changeCount) || input.changeCount < 0) return null;
  if (input.changeCount === input.consumedChangeCount) return null;
  if (input.detectedKind === 'image') {
    if (!input.supportsImagePaste) return null;
    return {
      kind: 'image',
      changeCount: input.changeCount,
      labelKey: 'composer_paste_image'
    };
  }
  if (input.detectedKind === 'text') {
    return {
      kind: 'text',
      changeCount: input.changeCount,
      labelKey: 'composer_paste_clipboard'
    };
  }
  return null;
}

export function inferInlinePasteKindFromMimeTypes(mimeTypes: readonly string[]): InlinePasteKind | undefined {
  for (let i = 0; i < mimeTypes.length; i++) {
    const mime = (mimeTypes[i] || '').toLowerCase();
    if (mime === 'pixelmap' || mime === 'app/pixelmap' || mime.startsWith('image/')) {
      return 'image';
    }
  }
  for (let i = 0; i < mimeTypes.length; i++) {
    const mime = (mimeTypes[i] || '').toLowerCase();
    if (mime.startsWith('text/') || mime === 'text/uri-list' || mime === 'uri') {
      return 'text';
    }
  }
  return undefined;
}
