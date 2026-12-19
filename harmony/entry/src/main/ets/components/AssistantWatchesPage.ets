import { LengthMetrics } from '@kit.ArkUI';
import { i18n } from '@kit.LocalizationKit';
import type { HarmonyAssistantWatch, HarmonyWatchTranslate } from '../core/AssistantWatches';
import {
  formatWatchActionLabel,
  formatWatchCountsLabel,
  formatWatchLastMatchedLine,
  formatWatchLifecycleLabel,
  formatWatchMatchLine,
  formatWatchSourceLabel,
  formatWatchStatusLabel
} from '../core/AssistantWatches';
import { clientLocale } from '../core/ClientLocale';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import type { PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneSectionTitle, PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { AssistantWatchesModel } from '../models/AssistantWatchesModel';
import { ClientModel } from '../models/ClientModel';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { PersonaEmptyState } from './PersonaEmptyState';

@ComponentV2
export struct AssistantWatchesPage {
  @Require @Param model: ClientModel;
  @Param active: boolean = true;
  @Param elevated: boolean = false;

  @Local private watchesModel: AssistantWatchesModel = new AssistantWatchesModel();
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pullRefreshing: boolean = false;

  private mounted: boolean = false;
  private loadedScopeKey: string = '';

  private scopeKeyOf(owner: ClientModel): string {
    return JSON.stringify([owner.profile.id, owner.profile.manager, owner.demo]);
  }

  private translateFn(): HarmonyWatchTranslate {
    return (key: string): string => tr(key);
  }

  private effectiveLocale(): string {
    if (this.model.language && this.model.language !== 'default') {
      return this.model.language;
    }
    return clientLocale(i18n.getSystemLanguage());
  }

  aboutToAppear(): void {
    this.mounted = true;
    this.loadedScopeKey = this.scopeKeyOf(this.model);
    if (this.active) {
      void this.watchesModel.load(this.model);
    }
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.watchesModel.dispose();
  }

  @Monitor('active')
  onActiveChanged(): void {
    if (!this.mounted || !this.active) return;
    const nextKey = this.scopeKeyOf(this.model);
    if (nextKey !== this.loadedScopeKey) {
      this.loadedScopeKey = nextKey;
      void this.watchesModel.restart(this.model);
    } else {
      void this.watchesModel.load(this.model, undefined, this.watchesModel.watches !== undefined);
    }
  }

  @Monitor('model', 'model.profile', 'model.connected', 'model.demo')
  onOwnerChanged(): void {
    if (!this.mounted || !this.active) return;
    const nextKey = this.scopeKeyOf(this.model);
    if (nextKey !== this.loadedScopeKey) {
      this.loadedScopeKey = nextKey;
      void this.watchesModel.restart(this.model);
      return;
    }
    if ((this.model.connected || this.model.demo) && this.watchesModel.watches === undefined && !this.watchesModel.loading) {
      void this.watchesModel.load(this.model);
    }
  }

  private sourceSymbol(source: string): Resource {
    switch (source) {
      case 'mail':
        return $r('sys.symbol.envelope');
      case 'lark':
        return $r('sys.symbol.ellipsis_bubble');
      case 'github':
        return $r('sys.symbol.arrow_triangle_merge');
      case 'subscription':
        return $r('sys.symbol.bell');
      default:
        return $r('sys.symbol.eye');
    }
  }

  private statusTone(status: string): PersonaStatusTone {
    if (status === 'active') return 'teal';
    if (status === 'completed') return 'ai';
    return 'neutral';
  }

  private iconForeground(status: string): ResourceColor {
    if (status === 'active') return Colors.ai;
    if (status === 'completed') return Colors.positive;
    return Colors.secondary;
  }

  private iconWash(status: string): ResourceColor {
    if (status === 'active') return Colors.aiWash;
    if (status === 'completed') return Colors.tealWash;
    return Colors.control;
  }

  private watchDisplayTitle(watch: HarmonyAssistantWatch): string {
    return watch.title || formatWatchSourceLabel(watch, this.translateFn()) || tr('assistant_watches_title');
  }

  private toggleAccessibilityText(watch: HarmonyAssistantWatch): string {
    const title = this.watchDisplayTitle(watch);
    if (watch.status === 'active') {
      return tr('assistant_watches_pause_label').replace('{title}', title);
    }
    if (watch.status === 'completed') {
      return tr('assistant_watches_watch_again_label').replace('{title}', title);
    }
    return tr('assistant_watches_resume_label').replace('{title}', title);
  }

  private confirmDelete(watch: HarmonyAssistantWatch): void {
    const owner = this.model;
    const scopeKey = this.scopeKeyOf(owner);
    const stickyManager = this.watchesModel.stickyManager();
    const title = this.watchDisplayTitle(watch);
    this.getUIContext().showAlertDialog({
      title: tr('assistant_watches_delete_title'),
      message: tr('assistant_watches_delete_body').replace('{title}', title),
      autoCancel: true,
      alignment: DialogAlignment.Center,
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('assistant_watches_delete_confirm'),
        fontColor: Colors.danger,
        action: () => {
          if (!this.mounted) return;
          if (this.watchesModel.stickyManager() !== stickyManager || this.scopeKeyOf(this.model) !== scopeKey) return;
          void this.watchesModel.deleteWatch(watch);
        }
      }
    });
  }

  private watchRowKey(watch: HarmonyAssistantWatch): string {
    const busyFlag = this.watchesModel.isBusy(watch.id) ? '1' : '0';
    return [
      watch.id,
      watch.status,
      watch.status_label,
      watch.title,
      watch.source,
      watch.source_label,
      watch.match_summary,
      watch.on_match,
      watch.on_match_label,
      watch.instruction,
      watch.one_shot ? '1' : '0',
      watch.lifecycle_label,
      watch.space_label,
      watch.last_triggered_at,
      watch.updated_at,
      String(watch.trigger_count),
      watch.kinds.join(','),
      watch.senders.join(','),
      watch.keywords.join(','),
      watch.mentions.join(','),
      busyFlag
    ].join('\u001f');
  }

  private cardBackground(): ResourceColor {
    return this.elevated ? Colors.sheetCard : Colors.surface;
  }

  private pageBackground(): ResourceColor {
    return Colors.listGroup(this.elevated);
  }

  @Builder
  private watchCard(watch: HarmonyAssistantWatch) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceM }) {
        Stack({ alignContent: Alignment.Center }) {
          SymbolGlyph(this.sourceSymbol(watch.source))
            .fontSize('18vp')
            .fontColor([this.iconForeground(watch.status)])
            .accessibilityLevel('no')
        }
        .width(36)
        .height(36)
        .backgroundColor(this.iconWash(watch.status))
        .borderRadius(Tokens.radiusControl)
        .flexShrink(0)
        .opacity(watch.status === 'paused' ? 0.65 : 1)

        Column({ space: Tokens.spaceXs }) {
          Text(this.watchDisplayTitle(watch))
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .lineHeight(Tokens.typeLineHeightVp('cardTitle', this.env.fontScale, this.env.isCompactSlab))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')

          Flex({
            wrap: FlexWrap.Wrap,
            space: {
              main: LengthMetrics.vp(Tokens.spaceXs),
              cross: LengthMetrics.vp(Tokens.spaceXs)
            }
          }) {
            PersonaStatusPill({
              tone: this.statusTone(watch.status),
              label: formatWatchStatusLabel(watch, this.translateFn()),
              identity: 'watch.status.' + watch.id
            })
            if (watch.space_label) {
              PersonaStatusPill({
                tone: 'neutral',
                label: watch.space_label,
                identity: 'watch.space.' + watch.id
              })
            }
          }
          .width('100%')

          Text(formatWatchMatchLine(watch, this.translateFn()))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .lineHeight(Tokens.typeLineHeightVp('secondary', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .maxLines(3)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')

          Text(
            formatWatchActionLabel(watch, this.translateFn()) +
            ' · ' +
            formatWatchLifecycleLabel(watch, this.translateFn())
          )
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontColor(Colors.secondary)
            .width('100%')

          if (watch.instruction) {
            Text(watch.instruction)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.ink)
              .maxLines(3)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .width('100%')
          }

          Text(formatWatchLastMatchedLine(watch, this.translateFn(), Date.now(), this.effectiveLocale()))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
            .width('100%')
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)
        .opacity(watch.status === 'paused' ? 0.78 : 1)

        Column({ space: Tokens.spaceS }) {
          Column() {
            ForEach([this.watchesModel.toggleRevision], (_rev: number) => {
              Toggle({ type: ToggleType.Switch, isOn: watch.status === 'active' })
                .selectedColor(Colors.positive)
                .enabled(!this.watchesModel.isBusy(watch.id))
                .accessibilityText(this.toggleAccessibilityText(watch))
                .onChange((isOn: boolean) => {
                  const currentlyActive = watch.status === 'active';
                  if (isOn !== currentlyActive) {
                    Haptics.tap();
                    void this.watchesModel.setWatching(watch, isOn);
                  }
                })
                .id('watch.toggle.' + watch.id)
            }, (rev: number) => watch.id + ':' + watch.status + ':' + String(rev))
          }

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.trash'))
              .fontSize('15vp')
              .fontColor([Colors.danger])
              .accessibilityLevel('no')
          }
          .width(34)
          .height(34)
          .padding(0)
          .backgroundColor(Colors.dangerWash)
          .responseRegion(ButtonStyles.touchRegion(34))
          .enabled(!this.watchesModel.isBusy(watch.id))
          .accessibilityText(tr('assistant_watches_delete_label').replace('{title}', this.watchDisplayTitle(watch)))
          .onClick(() => {
            Haptics.tap();
            this.confirmDelete(watch);
          })
          .id('watch.delete.' + watch.id)
        }
        .alignItems(HorizontalAlign.End)
        .flexShrink(0)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(this.cardBackground())
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .id('watch.row.' + watch.id)
  }

  build() {
    Refresh({ refreshing: $$this.pullRefreshing }) {
      List({ space: Tokens.spaceS }) {
        if (this.watchesModel.loading && this.watchesModel.watches === undefined) {
          ListItem() {
            Column() {
              LoadingProgress().width(32).height(32).color(Colors.link)
            }
            .width('100%')
            .padding({ top: 48, bottom: 48 })
            .alignItems(HorizontalAlign.Center)
          }
        } else if (this.watchesModel.failureKind === 'forbidden' && this.watchesModel.watches === undefined) {
          ListItem() {
            PersonaEmptyState({
              symbol: $r('sys.symbol.lock'),
              title: tr('assistant_watches_forbidden_title'),
              message: tr('assistant_watches_forbidden_body'),
              identity: 'watches.forbidden'
            })
              .padding({ top: 28, bottom: 28 })
          }
        } else if (this.watchesModel.failureKind === 'unsupported' && this.watchesModel.watches === undefined) {
          ListItem() {
            PersonaEmptyState({
              symbol: $r('sys.symbol.eye'),
              title: tr('assistant_watches_unsupported_title'),
              message: tr('assistant_watches_unsupported_body'),
              identity: 'watches.unsupported'
            })
              .padding({ top: 28, bottom: 28 })
          }
        } else if (this.watchesModel.failureKind === 'unavailable' && this.watchesModel.watches === undefined) {
          ListItem() {
            PersonaEmptyState({
              symbol: $r('sys.symbol.exclamationmark_circle'),
              title: tr('assistant_watches_load_failed').replace('{error}', this.watchesModel.errorMessage || tr('failed')),
              message: '',
              actionLabel: tr('assistant_watches_retry'),
              actionIdentity: 'watches.retry',
              prominentAction: true,
              identity: 'watches.failed',
              onAction: () => {
                void this.watchesModel.load(this.model);
              }
            })
              .padding({ top: 28, bottom: 28 })
          }
        } else if (this.watchesModel.watches !== undefined && this.watchesModel.watches.length === 0) {
          ListItem() {
            PersonaEmptyState({
              symbol: $r('sys.symbol.eye'),
              title: tr('assistant_watches_empty_title'),
              message: tr('assistant_watches_empty_body'),
              identity: 'watches.empty'
            })
              .padding({ top: 28, bottom: 28 })
          }
        } else if (this.watchesModel.watches !== undefined) {
          if (formatWatchCountsLabel(this.watchesModel.counts, this.translateFn())) {
            ListItem() {
              PhoneSectionTitle({
                text: tr('assistant_watches_title'),
                trailing: formatWatchCountsLabel(this.watchesModel.counts, this.translateFn())
              })
            }
            .id('watches.counts')
          }

          ForEach(
            this.watchesModel.watches,
            (watch: HarmonyAssistantWatch) => {
              ListItem() {
                this.watchCard(watch)
              }
            },
            (watch: HarmonyAssistantWatch) => this.watchRowKey(watch)
          )

          ListItem() {
            Text(tr('assistant_watches_footer'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .lineHeight(Tokens.typeLineHeightVp('caption', this.env.fontScale, this.env.isCompactSlab))
              .fontColor(Colors.secondary)
              .width('100%')
              .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: Tokens.spaceXs, bottom: Tokens.spaceL })
          }
          .id('watches.footer')
        }
      }
      .width('100%')
      .height('100%')
      .padding({ left: PhoneStyle.page, right: PhoneStyle.page, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      .backgroundColor(this.pageBackground())
      .id('watches.list')
    }
    .width('100%')
    .height('100%')
    .backgroundColor(this.pageBackground())
    .onRefreshing(() => {
      this.watchesModel.load(this.model).finally(() => {
        if (this.mounted) this.pullRefreshing = false;
      });
    })
  }
}
