import { common } from '@kit.AbilityKit';
import { LengthMetrics } from '@kit.ArkUI';
import { pasteboard } from '@kit.BasicServicesKit';
import { image } from '@kit.ImageKit';
import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { DisclosureChevron } from './Disclosure';
import { disclosureAccessibilityStateKey } from '../core/DisclosureModel';
import {
  formatReplyFilesFoldLabel,
  hasFileThumbFeature,
  replyFileLeafName,
  replyFileThumbPath,
  REPLY_THUMB_SIZE_PX,
  showsReplyFiles,
  splitReplyFiles
} from '../core/ReplyFileSplit';
import type { ReplyFileSplitResult } from '../core/ReplyFileSplit';
import { Haptics } from '../platform/Haptics';
import {
  readDisplayThumbnail,
  thumbnailByteLimit,
  thumbnailCachePath,
  writeThumbnail
} from '../platform/MessageThumbnailCache';
import { Motion } from '../design/Motion';

@ComponentV2
export struct ReplyFileRows {
  @Require @Param model: ClientModel;
  @Require @Param messageId: string;
  @Require @Param filePaths: string[];
  @Param machineId: string = '';
  @Param cwd: string = '~';
  @Param bubbleMaximum: number = Tokens.readingMax;
  @Param foldLabelTemplate: string = '';
  @Param reduceMotion: boolean = false;
  @Event onOpenFile: (path: string) => void = () => {};

  @Local private unfolded: boolean = false;
  @Local private failedPaths: string[] = [];
  @Local private thumbVersion: number = 0;

  private mounted: boolean = false;
  private thumbPixels: Map<string, image.PixelMap> = new Map();
  private loadingPaths: Set<string> = new Set();
  private lastScopeKey: string = '';

  private scopeKey(): string {
    return this.model.profile.hubId + '|' + this.model.profile.id + '|' + this.machineId + '|' + this.messageId;
  }

  private canUseThumbCache(): boolean {
    return hasFileThumbFeature(this.model.features) && !!this.machineId.trim();
  }

  private thumbSupported(): boolean {
    return this.canUseThumbCache() && this.model.connected;
  }

  private currentSplit(): ReplyFileSplitResult {
    const failedSet: Set<string> = new Set(this.failedPaths);
    return splitReplyFiles(this.filePaths, failedSet, this.canUseThumbCache());
  }

  aboutToAppear(): void {
    this.mounted = true;
    this.lastScopeKey = this.scopeKey();
    this.ensureThumbnails();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.releaseAllThumbnails();
  }

  @Monitor('messageId', 'machineId', 'filePaths', 'model.features', 'model.connected')
  inputsChanged(): void {
    const nextScope = this.scopeKey();
    if (nextScope !== this.lastScopeKey) {
      this.lastScopeKey = nextScope;
      this.unfolded = false;
      this.failedPaths = [];
      this.loadingPaths.clear();
      this.releaseAllThumbnails();
    } else if (this.model.connected && this.failedPaths.length > 0) {
      this.failedPaths = [];
    }
    this.ensureThumbnails();
  }

  private releaseAllThumbnails(): void {
    this.thumbPixels.forEach((pixel: image.PixelMap) => {
      try { pixel.release().catch(() => {}); } catch (_) {}
    });
    this.thumbPixels.clear();
    this.thumbVersion++;
  }

  private ensureThumbnails(): void {
    if (!this.canUseThumbCache()) return;
    const split = this.currentSplit();
    for (let i = 0; i < split.pictures.length; i++) {
      const path = split.pictures[i];
      if (!this.thumbPixels.has(path) && !this.loadingPaths.has(path) && !this.failedPaths.includes(path)) {
        void this.loadThumbnail(path);
      }
    }
  }

  private markFailed(path: string): void {
    if (!this.mounted || this.failedPaths.includes(path)) return;
    this.failedPaths = this.failedPaths.concat([path]);
  }

  private cacheFileFor(path: string): string {
    const host = this.getUIContext().getHostContext();
    if (!host) return '';
    const hub = this.model.profile.hubId || this.model.profile.id || 'default';
    return thumbnailCachePath(host as common.UIAbilityContext, hub, 'reply-file-thumb:' + this.machineId + ':' + path);
  }

  private async decodeThumbnail(bytes: ArrayBuffer): Promise<image.PixelMap | undefined> {
    if (bytes.byteLength <= 0) return undefined;
    let source: image.ImageSource | undefined;
    try {
      source = image.createImageSource(bytes);
      const info = await source.getImageInfo();
      const maxEdge = Math.max(info.size.width, info.size.height, 1);
      const scale = maxEdge > REPLY_THUMB_SIZE_PX ? REPLY_THUMB_SIZE_PX / maxEdge : 1;
      const desiredWidth = Math.max(1, Math.round(info.size.width * scale));
      const desiredHeight = Math.max(1, Math.round(info.size.height * scale));
      return await source.createPixelMap({ desiredSize: { width: desiredWidth, height: desiredHeight } });
    } catch (_) {
      return undefined;
    } finally {
      if (source) {
        try { await source.release(); } catch (_) {}
      }
    }
  }

  private async loadThumbnail(path: string): Promise<void> {
    const expectedScope = this.scopeKey();
    this.loadingPaths.add(path);
    try {
      const cachePath = this.cacheFileFor(path);
      if (cachePath) {
        const cachedBytes = await readDisplayThumbnail(cachePath);
        if (!this.mounted || this.scopeKey() !== expectedScope) return;
        if (cachedBytes) {
          const cachedPixel = await this.decodeThumbnail(cachedBytes);
          if (!this.mounted || this.scopeKey() !== expectedScope) {
            if (cachedPixel) { try { cachedPixel.release().catch(() => {}); } catch (_) {} }
            return;
          }
          if (cachedPixel) {
            this.thumbPixels.set(path, cachedPixel);
            this.thumbVersion++;
            return;
          }
        }
      }

      if (!this.thumbSupported()) {
        this.markFailed(path);
        return;
      }

      const route = replyFileThumbPath(this.machineId, path, this.cwd || '~', REPLY_THUMB_SIZE_PX);
      if (!route) {
        this.markFailed(path);
        return;
      }
      const response = await this.model.repo().transport.requestBytes(route);
      if (!this.mounted || this.scopeKey() !== expectedScope) return;
      const pixel = await this.decodeThumbnail(response.data);
      if (!this.mounted || this.scopeKey() !== expectedScope) {
        if (pixel) { try { pixel.release().catch(() => {}); } catch (_) {} }
        return;
      }
      if (!pixel) {
        this.markFailed(path);
        return;
      }
      this.thumbPixels.set(path, pixel);
      this.thumbVersion++;
      if (cachePath && response.data.byteLength <= thumbnailByteLimit) {
        await writeThumbnail(cachePath, response.data, (): boolean => this.mounted && this.scopeKey() === expectedScope);
      }
    } catch (_) {
      if (this.mounted && this.scopeKey() === expectedScope) {
        this.markFailed(path);
      }
    } finally {
      this.loadingPaths.delete(path);
    }
  }

  private toggleFiles(): void {
    Haptics.tap();
    Motion.run(this.getUIContext(), Motion.state(this.reduceMotion), () => {
      this.unfolded = !this.unfolded;
    });
  }

  private async copyPath(path: string): Promise<void> {
    Haptics.tap();
    try {
      await pasteboard.getSystemPasteboard().setData(pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, path));
      toastCenter.success(tr('copied'));
    } catch (_) {
      toastCenter.error(tr('failed'));
    }
  }

  private pixelFor(path: string): image.PixelMap | undefined {
    const _ver = this.thumbVersion;
    void _ver;
    return this.thumbPixels.get(path);
  }

  @Builder pictureContextMenu(path: string) {
    Column({ space: Tokens.spaceS }) {
      if (this.pixelFor(path)) {
        Image(this.pixelFor(path)!)
          .width(200)
          .height(200)
          .objectFit(ImageFit.Contain)
          .borderRadius(Tokens.radiusControl)
          .backgroundColor(Colors.control)
      }
      Text(replyFileLeafName(path))
        .fontSize(Tokens.typeSize('caption', false))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontColor(Colors.secondary)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
        .constraintSize({ maxWidth: 220 })
      Menu() {
        MenuItem({ content: tr('project_copy_path') })
          .onClick(() => { void this.copyPath(path); })
      }
    }
    .padding(Tokens.spaceM)
    .alignItems(HorizontalAlign.Start)
  }

  @Builder pictureTile(path: string) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Stack() {
        if (this.pixelFor(path)) {
          Image(this.pixelFor(path)!)
            .width(Tokens.avatarChoice)
            .height(Tokens.avatarChoice)
            .objectFit(ImageFit.Cover)
        } else {
          SymbolGlyph($r('sys.symbol.picture'))
            .fontSize('18vp')
            .fontColor([Colors.tertiary])
        }
      }
      .width(Tokens.avatarChoice)
      .height(Tokens.avatarChoice)
      .borderRadius(Tokens.radiusControl)
      .backgroundColor(Colors.control)
      .border({ width: Tokens.hairline, color: Colors.divider })
      .clip(true)
    }
    .width(Tokens.avatarChoice)
    .height(Tokens.avatarChoice)
    .padding(0)
    .backgroundColor(Color.Transparent)
    .accessibilityText(replyFileLeafName(path))
    .bindContextMenu(this.pictureContextMenu(path), ResponseType.LongPress)
    .onClick(() => {
      Haptics.tap();
      this.onOpenFile(path);
    })
    .id('chat.reply.picture.' + this.messageId + '.' + replyFileLeafName(path))
  }

  @Builder fileCapsule(path: string) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Row({ space: Tokens.gap }) {
        SymbolGlyph(Symbols.document).fontSize(String(Tokens.meta) + 'vp').fontColor([Colors.activity])
        Text(replyFileLeafName(path))
          .fontSize(Tokens.meta)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.meta))
          .maxFontScale(Tokens.interfaceScaleFor(Tokens.meta))
          .fontColor(Colors.link)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .ellipsisMode(EllipsisMode.CENTER)
          .flexShrink(1)
      }
    }
    .constraintSize({ maxWidth: this.bubbleMaximum, minHeight: Tokens.touch })
    .padding({ left: Tokens.gap, right: Tokens.gap })
    .backgroundColor(Color.Transparent)
    .accessibilityText(replyFileLeafName(path))
    .onClick(() => this.onOpenFile(path))
  }

  build() {
    Column({ space: Tokens.spaceSm }) {
      if (this.currentSplit().pictures.length > 0) {
        Flex({
          wrap: FlexWrap.Wrap,
          space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) }
        }) {
          ForEach(this.currentSplit().pictures.slice(), (path: string) => {
            this.pictureTile(path)
          }, (path: string, index: number) => 'pic:' + String(index) + ':' + path)
        }
        .width('100%')
        .id('chat.reply.pictures.' + this.messageId)
      }

      if (this.currentSplit().folds) {
        Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
          Row({ space: Tokens.spaceSm }) {
            SymbolGlyph(Symbols.document)
              .fontSize(String(Tokens.meta) + 'vp')
              .fontColor([Colors.secondary])
            Text(formatReplyFilesFoldLabel(this.foldLabelTemplate || tr('chat_reply_files_count'), this.currentSplit().count))
              .fontSize(Tokens.typeSize('caption', false))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            DisclosureChevron({ open: this.unfolded, tint: Colors.secondary })
          }
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
          .borderRadius(Tokens.radiusCapsule)
          .backgroundColor(Colors.control)
        }
        .constraintSize({ maxWidth: this.bubbleMaximum, minHeight: Tokens.touch })
        .padding(0)
        .backgroundColor(Color.Transparent)
        .accessibilityText(
          formatReplyFilesFoldLabel(this.foldLabelTemplate || tr('chat_reply_files_count'), this.currentSplit().count) +
          ', ' + tr(disclosureAccessibilityStateKey(this.unfolded))
        )
        .onClick(() => this.toggleFiles())
        .id('chat.reply.files_fold.' + this.messageId)
      }

      if (showsReplyFiles(this.currentSplit(), this.unfolded)) {
        ForEach(this.currentSplit().files.slice(), (path: string) => {
          this.fileCapsule(path)
        }, (path: string, index: number) => 'file:' + String(index) + ':' + path)
      }
    }
    .alignItems(HorizontalAlign.Start)
    .width('100%')
  }
}
