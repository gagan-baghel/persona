import { i18n, intl } from '@kit.LocalizationKit';
import { pasteboard } from '@kit.BasicServicesKit';
import {
  clipMarkdownPreview,
  filterStarredSnapshots,
  isVerifiedStarSource,
  starSpeakerLabel,
  StarredSnapshot
} from '../core/StarredMessages';
import { Colors } from '../design/Colors';
import { IconActions } from '../design/IconActions';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { starredStore, StarredStore } from '../models/StarredStore';
import { toastCenter } from '../models/ToastCenter';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { MarkdownText } from './MarkdownText';

/**
 * Secondary sheet showing all starred message snapshots across Assistant & Agent chats,
 * matching iOS `StarredMessagesPage.swift`.
 */
@ComponentV2
export struct StarredMessagesSheet {
  @Require @Param model: ClientModel;
  @Event onOpenOriginal: (star: StarredSnapshot) => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private store: StarredStore = starredStore;
  @Local private query: string = '';
  @Local private expandedIds: string[] = [];
  @Local private checkingId: string = '';
  @Local private unavailableIds: string[] = [];
  @Local private failedCheckIds: string[] = [];
  @Local private env: NativeEnvironment = nativeEnvironment;

  aboutToAppear(): void {
    this.store.startReading(this.model);
  }

  aboutToDisappear(): void {
    this.store.stopReading();
  }

  @Computed get matches(): StarredSnapshot[] {
    return filterStarredSnapshots(
      this.store.snapshots,
      this.query,
      tr('chat_lift_me'),
      tr('assistant')
    );
  }

  private isLongText(text: string): boolean {
    return clipMarkdownPreview(text).truncated;
  }

  private displayText(star: StarredSnapshot): string {
    if (this.expandedIds.includes(star.id)) {
      return star.text;
    }
    return clipMarkdownPreview(star.text).preview;
  }

  private toggleExpanded(id: string): void {
    Haptics.tap();
    if (this.expandedIds.includes(id)) {
      this.expandedIds = this.expandedIds.filter((entry: string) => entry !== id);
    } else {
      this.expandedIds = this.expandedIds.concat([id]);
    }
  }

  private formatTime(star: StarredSnapshot): string {
    const raw = star.written_at || star.starred_at || '';
    if (!raw) return '';
    const ms = Date.parse(raw);
    if (!Number.isFinite(ms)) return raw;
    try {
      const locale = this.model.language === 'default' ? i18n.System.getSystemLanguage() : this.model.language;
      return new intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(ms));
    } catch (_) {
      return raw;
    }
  }

  private copyStar(star: StarredSnapshot): void {
    try {
      pasteboard.getSystemPasteboard().setDataSync(
        pasteboard.createData(pasteboard.MIMETYPE_TEXT_PLAIN, star.text)
      );
      Haptics.selection();
      toastCenter.show(tr('copied'));
    } catch (_) {
      Haptics.error();
      toastCenter.error(tr('failed'));
    }
  }

  private async openOriginal(star: StarredSnapshot): Promise<void> {
    if (this.checkingId === star.id) return;
    this.checkingId = star.id;
    this.failedCheckIds = this.failedCheckIds.filter((id: string) => id !== star.id);
    try {
      const result = await this.store.verifyOriginal(this.model, star);
      if (result === 'verified') {
        Haptics.tap();
        this.onOpenOriginal(star);
      } else if (result === 'unavailable') {
        if (!this.unavailableIds.includes(star.id)) {
          this.unavailableIds = this.unavailableIds.concat([star.id]);
        }
      } else {
        if (!this.failedCheckIds.includes(star.id)) {
          this.failedCheckIds = this.failedCheckIds.concat([star.id]);
        }
      }
    } finally {
      if (this.checkingId === star.id) this.checkingId = '';
    }
  }

  @Builder searchBar() {
    Row({ space: Tokens.spaceS }) {
      SymbolGlyph(Symbols.search)
        .fontSize(Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab))
        .fontColor([Colors.secondary])
      TextInput({ text: this.query, placeholder: tr('starred_search_placeholder') })
        .layoutWeight(1)
        .constraintSize({ minHeight: Tokens.controlCompact })
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.ink)
        .placeholderColor(Colors.secondary)
        .backgroundColor(Color.Transparent)
        .padding({ left: 0, right: 0 })
        .onChange((value: string) => {
          this.query = value;
        })
        .id('starred.search')
      if (this.query.length > 0) {
        Button({ type: ButtonType.Circle }) {
          SymbolGlyph(IconActions.symbol('close'))
            .fontSize('13vp')
            .fontColor([Colors.secondary])
        }
        .width(28)
        .height(28)
        .padding(0)
        .backgroundColor(Color.Transparent)
        .responseRegion({ x: -8, y: -8, width: Tokens.controlBar, height: Tokens.controlBar })
        .accessibilityText(tr('clear'))
        .onClick(() => {
          this.query = '';
        })
        .id('starred.search.clear')
      }
    }
    .width('100%')
    .padding({ left: Tokens.spaceM, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(Colors.control)
    .borderRadius(Tokens.radiusCard)
    .alignItems(VerticalAlign.Center)
  }

  @Builder emptyState(icon: Resource, title: string, subtitle: string, showRetry: boolean = false) {
    Column({ space: Tokens.spaceS }) {
      Stack({ alignContent: Alignment.Center }) {
        SymbolGlyph(icon)
          .fontSize('26vp')
          .fontColor([showRetry ? Colors.danger : Colors.working])
          .symbolEffect(new BounceSymbolEffect(EffectScope.WHOLE, EffectDirection.UP), !this.env.reduceMotion)
      }
      .width(56)
      .height(56)
      .borderRadius(Tokens.radiusPanel)
      .backgroundColor(showRetry ? Colors.dangerWash : Colors.workingWash)

      Text(title)
        .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('cardTitle'))
        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
        .fontWeight(600)
        .fontColor(Colors.ink)
        .textAlign(TextAlign.Center)

      if (subtitle) {
        Text(subtitle)
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .textAlign(TextAlign.Center)
          .constraintSize({ maxWidth: 320 })
      }

      if (showRetry) {
        Button(tr('retry'), { type: ButtonType.Capsule })
          .constraintSize({ minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .margin({ top: Tokens.spaceXs })
          .onClick(() => {
            Haptics.tap();
            void this.store.loadPage(this.model);
          })
          .id('starred.retry')
      }
    }
    .width('100%')
    .layoutWeight(1)
    .padding(Tokens.spaceXl)
    .justifyContent(FlexAlign.Center)
    .alignItems(HorizontalAlign.Center)
  }

  @Builder starCard(star: StarredSnapshot) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text(star.title || tr('conversation'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(1.80)
          .fontWeight(600)
          .fontColor(Colors.ink)
          .maxLines(this.env.fontScale >= 1.75 ? 2 : 1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
        PersonaStatusPill({
          tone: star.conversation === 'agent' ? 'ai' : 'neutral',
          label: starSpeakerLabel(star, tr('chat_lift_me'), tr('assistant')),
          symbol: $r('sys.symbol.star_fill')
        })
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (this.formatTime(star)) {
        Text(this.formatTime(star))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
          .maxLines(1)
      }

      Column() {
        MarkdownText({
          text: this.displayText(star),
          chatReply: true,
          compactHeadings: true,
          maxReadingScale: 1.85
        })
      }
      .width('100%')
      .alignItems(HorizontalAlign.Start)
      .id('starred.snapshot.text.' + star.id)

      if (this.isLongText(star.text)) {
        Button(tr(this.expandedIds.includes(star.id) ? 'bubble_show_less' : 'bubble_show_more'), { type: ButtonType.Normal })
          .buttonStyle(ButtonStyleMode.TEXTUAL)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.link)
          .backgroundColor(Color.Transparent)
          .padding(0)
          .constraintSize({ minHeight: Tokens.controlBar })
          .onClick(() => this.toggleExpanded(star.id))
      }

      if (star.omitted_chars && star.omitted_chars > 0) {
        Text(tr('starred_omitted_chars').replace('{count}', String(star.omitted_chars)))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary)
      }

      if (this.unavailableIds.includes(star.id) || !isVerifiedStarSource(star)) {
        Text(tr('starred_original_unavailable'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
      } else if (this.failedCheckIds.includes(star.id)) {
        Text(tr('starred_original_check_failed'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
      }

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        if (!this.unavailableIds.includes(star.id) && isVerifiedStarSource(star)) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              if (this.checkingId === star.id) {
                LoadingProgress().width(14).height(14).color(Colors.link)
              } else {
                SymbolGlyph($r('sys.symbol.arrow_up_right'))
                  .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                  .fontColor([Colors.link])
              }
              Text(tr('starred_open_original'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.link)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .constraintSize({ minHeight: Tokens.controlCompact })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .responseRegion({ x: 0, y: -4, width: '100%', height: Tokens.controlBar })
          .backgroundColor(Colors.needsWash)
          .margin({ right: Tokens.spaceS, top: Tokens.spaceXs })
          .enabled(this.checkingId !== star.id)
          .onClick(() => { void this.openOriginal(star); })
          .id('starred.open.' + star.id)
        }

        Button({ type: ButtonType.Capsule }) {
          Row({ space: Tokens.spaceXs }) {
            SymbolGlyph(IconActions.symbol('copy'))
              .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor([Colors.ink])
            Text(tr('copy'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }
        .constraintSize({ minHeight: Tokens.controlCompact })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .responseRegion({ x: 0, y: -4, width: '100%', height: Tokens.controlBar })
        .backgroundColor(Colors.control)
        .margin({ right: Tokens.spaceS, top: Tokens.spaceXs })
        .onClick(() => this.copyStar(star))
        .id('starred.copy.' + star.id)

        if (this.store.canWrite) {
          Button({ type: ButtonType.Capsule }) {
            Row({ space: Tokens.spaceXs }) {
              SymbolGlyph($r('sys.symbol.star_slash'))
                .fontSize(Tokens.cappedFontVp('caption', this.env.fontScale, this.env.isCompactSlab))
                .fontColor([Colors.danger])
              Text(tr('unstar_message'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.danger)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .constraintSize({ minHeight: Tokens.controlCompact })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .responseRegion({ x: 0, y: -4, width: '100%', height: Tokens.controlBar })
          .backgroundColor(Colors.dangerWash)
          .margin({ top: Tokens.spaceXs })
          .enabled(!this.store.isPending(this.model, star))
          .onClick(() => { void this.store.remove(this.model, star, star.id, true); })
          .id('starred.unstar.' + star.id)
        }
      }
      .width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(Tokens.radiusCard)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: Colors.hairlineGlass,
      radius: Tokens.radiusCard
    })
    .alignItems(HorizontalAlign.Start)
    .id('starred.card.' + star.id)
  }

  @Builder unstarSwipeEnd(star: StarredSnapshot) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph($r('sys.symbol.star_slash')).fontSize('18vp').fontColor([Color.White])
        Text(tr('unstar_message'))
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(FontWeight.Medium).fontColor(Color.White)
      }.padding({ left: Tokens.spaceL, right: Tokens.spaceL }).height('100%').alignItems(VerticalAlign.Center)
    }
    .backgroundColor(Colors.swipeDangerBg)
    .height('100%')
    .constraintSize({ minWidth: 88 })
    .borderRadius(Tokens.radiusCard)
    .enabled(!this.store.isPending(this.model, star))
    .onClick(() => {
      Haptics.success();
      void this.store.remove(this.model, star, star.id, true);
    })
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('starred_messages'),
        subtitle: this.store.snapshots.length > 0 ? tr('starred_count_subtitle').replace('{count}', String(this.store.snapshots.length)) : '',
        closeIdentity: 'starred.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      if (this.store.state === 'loading' && this.store.snapshots.length === 0) {
        Column({ space: Tokens.spaceS }) {
          LoadingProgress().width(36).height(36).color(Colors.link)
          Text(tr('loading'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
      } else if (this.store.state === 'unsupported') {
        this.emptyState(
          $r('sys.symbol.star'),
          tr('starred_unavailable_title'),
          tr('starred_unavailable_message')
        )
      } else if (this.store.state === 'failed') {
        this.emptyState(
          $r('sys.symbol.exclamationmark_triangle'),
          tr('starred_load_failed'),
          '',
          true
        )
      } else if (this.store.snapshots.length === 0) {
        this.emptyState(
          $r('sys.symbol.star'),
          tr('starred_empty_title'),
          tr('starred_empty_message')
        )
      } else {
        Column({ space: Tokens.spaceM }) {
          this.searchBar()

          if (this.matches.length === 0) {
            this.emptyState(
              Symbols.search,
              tr('starred_search_empty'),
              ''
            )
          } else {
            List({ space: Tokens.spaceM }) {
              ForEach(this.matches, (star: StarredSnapshot) => {
                ListItem() {
                  this.starCard(star)
                }.swipeAction(this.store.canWrite ? {
                  end: {
                    builder: () => this.unstarSwipeEnd(star),
                    actionAreaDistance: 56,
                    onEnterActionArea: () => Haptics.selection(),
                    onAction: () => {
                      if (!this.store.isPending(this.model, star)) {
                        Haptics.success();
                        void this.store.remove(this.model, star, star.id, true);
                      }
                    }
                  },
                  edgeEffect: SwipeEdgeEffect.Spring
                } : undefined)
              }, (star: StarredSnapshot) => star.id + ':' + star.text.length)
            }
            .width('100%')
            .layoutWeight(1)
            .scrollBar(BarState.Auto)
          }
        }
        .width('100%')
        .layoutWeight(1)
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceL })
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('starred.sheet')
  }
}
