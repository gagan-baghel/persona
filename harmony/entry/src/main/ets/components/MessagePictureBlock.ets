import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import type {
  ConversationPhotoRequest,
  LoadedMessageImage,
  MessageImageGalleryEntry
} from '../core/MessageImageGallery';
import {
  computeMessagePictureBlock,
  MESSAGE_PICTURE_INNER_RADIUS,
  MESSAGE_PICTURE_MOST_SHOWN,
  MESSAGE_PICTURE_SEAM,
  PictureBlockPlan,
  PictureTileRect
} from '../core/MessagePictureLayout';
import type { ClientModel } from '../models/ClientModel';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { TranscriptImage } from './TranscriptImage';

/**
 * Grouped message pictures block (`f1eec2101f` / iOS `MessagePictures.swift`).
 * Renders 1 aspect-preserving picture <=240vp, 2..9 fuller-row rectangular grids with 3vp seams
 * and 3vp inner tile radii, and a dark translucent `+N` overlay on the 9th tile past 9 images.
 */
@ComponentV2
export struct MessagePictureBlock {
  @Require @Param model: ClientModel;
  @Require @Param sources: MessageImageGalleryEntry[];
  @Param active: boolean = true;
  @Param alignEnd: boolean = false;
  @Param maxWidth: number = 280;
  @Param messageId: string = '';
  @Param galleryEntries: MessageImageGalleryEntry[] = [];
  @Param galleryIndices: Map<string, number> = new Map();
  @Event onPreview: (request: ConversationPhotoRequest) => void = (_request: ConversationPhotoRequest): void => {};
  @Event onEdit: (image: LoadedMessageImage) => void = (_image: LoadedMessageImage): void => {};
  @Event onAskPersonaText: (text: string) => void = (_text: string): void => {};
  @Event onQuoteText: (text: string) => void = (_text: string): void => {};
  @Event onCreateTodoText: (text: string) => Promise<void> = async (_text: string): Promise<void> => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loneAspect: number | undefined = undefined;

  @Monitor('sources') sourcesChanged(): void {
    this.loneAspect = undefined;
  }

  private visibleSources(): MessageImageGalleryEntry[] {
    return this.sources.slice(0, MESSAGE_PICTURE_MOST_SHOWN);
  }

  private blockPlan(): PictureBlockPlan {
    return computeMessagePictureBlock(this.sources.length, this.loneAspect, this.maxWidth > 0 ? this.maxWidth : undefined);
  }

  private rowIndices(rowCount: number, plan: PictureBlockPlan): number[] {
    let start = 0;
    for (let r = 0; r < rowCount; r++) {
      start += plan.rows[r];
    }
    const count = plan.rows[rowCount] || 0;
    const indices: number[] = [];
    for (let i = 0; i < count; i++) {
      indices.push(start + i);
    }
    return indices;
  }

  private tileA11yLabel(index: number, moreCount: number): string {
    if (moreCount > 0) {
      return tr('pictures_more_overlay')
        .replace('{count}', String(moreCount))
        .replace('{total}', String(this.sources.length));
    }
    return tr('pictures_tile_label')
      .replace('{index}', String(index + 1))
      .replace('{total}', String(this.sources.length));
  }

  @Builder private tileView(source: MessageImageGalleryEntry, tile: PictureTileRect, moreCount: number, single: boolean) {
    TranscriptImage({
      model: this.model,
      remotePath: source.remotePath,
      itemId: source.itemId,
      sourceKey: source.key,
      active: this.active,
      galleryEntries: this.galleryEntries,
      galleryIndex: this.galleryIndices.get(source.key) ?? -1,
      maximumThumbnailWidth: Math.max(1, Math.round(tile.width)),
      maximumThumbnailHeight: Math.max(1, Math.round(tile.height)),
      sourceMachine: source.sourceMachine || '',
      imageVersion: source.imageVersion || '',
      fillTile: true,
      tileRadius: single ? Tokens.bubble : MESSAGE_PICTURE_INNER_RADIUS,
      moreOverlayCount: moreCount,
      hideCornerBadge: single && moreCount === 0 ? false : true,
      label: this.tileA11yLabel(tile.index, moreCount),
      onAspectKnown: (ratio: number): void => {
        if (this.sources.length === 1 && Number.isFinite(ratio) && ratio > 0 && this.loneAspect !== ratio) {
          this.loneAspect = ratio;
        }
      },
      onPreview: (request: ConversationPhotoRequest): void => this.onPreview(request),
      onEdit: (loaded: LoadedMessageImage): void => this.onEdit(loaded),
      onAskPersonaText: (text: string): void => this.onAskPersonaText(text),
      onQuoteText: (text: string): void => this.onQuoteText(text),
      onCreateTodoText: (text: string): Promise<void> => this.onCreateTodoText(text)
    })
  }

  build() {
    if (this.sources.length > 0) {
      Row() {
        Column({ space: MESSAGE_PICTURE_SEAM }) {
          ForEach(this.blockPlan().rows.slice(), (_rowLen: number, rowIdx: number) => {
            Row({ space: MESSAGE_PICTURE_SEAM }) {
              ForEach(this.rowIndices(rowIdx, this.blockPlan()), (tileIdx: number) => {
                if (tileIdx < this.visibleSources().length && tileIdx < this.blockPlan().tiles.length) {
                  this.tileView(
                    this.visibleSources()[tileIdx],
                    this.blockPlan().tiles[tileIdx],
                    tileIdx === MESSAGE_PICTURE_MOST_SHOWN - 1 ? this.blockPlan().more : 0,
                    this.sources.length === 1
                  )
                }
              }, (tileIdx: number) => {
                const entry = this.visibleSources()[tileIdx];
                return (entry ? entry.key : String(tileIdx)) + ':' + String(this.sources.length) + ':' +
                  String(tileIdx === MESSAGE_PICTURE_MOST_SHOWN - 1 ? this.blockPlan().more : 0);
              })
            }
          }, (rowLen: number, rowIdx: number) => String(rowIdx) + ':' + String(rowLen) + ':' + String(this.sources.length))
        }
        .borderRadius(Tokens.bubble)
        .clip(true)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: Tokens.bubble
        })
        .id(this.messageId ? 'chat.attachments.images.' + this.messageId : 'chat.attachments.images')
      }
      .width('100%')
      .justifyContent(this.alignEnd ? FlexAlign.End : FlexAlign.Start)
    }
  }
}
