import type { Want, common } from '@kit.AbilityKit';
import type {
  LiveFormCardState,
  LiveFormSceneControl
} from '../core/LockScreenLiveFormState';
import { parseLiveFormCardState } from '../core/LockScreenLiveFormState';
import { buildXiaoYiRouteUri, createXiaoYiRoute } from '../core/XiaoYiRoutes';
import { Colors } from '../design/Colors';
import { Strings, tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Wire } from '../models/Wire';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Interactive LiveForm widget scene page rendered inside `PersonaLiveFormExtensionAbility`.
 * Provides quick scene controls (`Check Status`, `Open Quick Ask`, `View Watches`) via `startAbilityByLiveForm`.
 */
@Entry
@ComponentV2
struct LiveFormCardPage {
  @Local state: LiveFormCardState = parseLiveFormCardState();
  @Local private env: NativeEnvironment = nativeEnvironment;

  aboutToAppear(): void {
    try {
      const host = this.getUIContext().getHostContext() as common.Context | undefined;
      if (host?.resourceManager) {
        Strings.bind(host.resourceManager);
      }
    } catch (_) {}
    try {
      const storage = this.getUIContext().getSharedLocalStorage();
      const raw = storage ? storage.get<string>('liveFormParamsJson') : '';
      if (raw) {
        this.state = parseLiveFormCardState(Wire.parse(raw));
      }
    } catch (_) {
      this.state = parseLiveFormCardState();
    }
  }

  private launchSceneDestination(dest: 'agents' | 'assistant' | 'watches'): void {
    const host = this.getUIContext().getHostContext() as common.LiveFormExtensionContext | undefined;
    if (!host) return;
    const bundleName: string = host.applicationInfo ? host.applicationInfo.name : '';
    const uri = buildXiaoYiRouteUri(createXiaoYiRoute(dest));
    const want: Want = {
      bundleName: bundleName || undefined,
      abilityName: 'EntryAbility',
      action: 'ohos.want.action.viewData',
      uri: uri
    };
    host.startAbilityByLiveForm(want).catch(() => {});
  }

  @Builder statusBadge(label: string, tint: ResourceColor, bg: ResourceColor) {
    Text(label)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontFeature(Tokens.tabularNumerals)
      .fontWeight(FontWeight.Medium)
      .fontColor(tint)
      .maxLines(1)
      .textOverflow({ overflow: TextOverflow.Ellipsis })
      .padding({ left: Tokens.gap, right: Tokens.gap, top: Tokens.fine, bottom: Tokens.fine })
      .backgroundColor(bg)
      .borderRadius(Tokens.radiusControl)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceS }) {
        Text(tr('xy2_liveform_title'))
          .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .layoutWeight(1)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }.width('100%')

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        Column() {
          this.statusBadge(
            tr('xy2_lockscreen_working').replace('{count}', String(this.state.workingCount)),
            Colors.working,
            Colors.workingWash
          )
        }.margin({ right: Tokens.spaceS, bottom: Tokens.fine })
        Column() {
          this.statusBadge(
            tr('xy2_lockscreen_pending').replace('{count}', String(this.state.pendingCount)),
            this.state.pendingCount > 0 ? Colors.needs : Colors.secondary,
            this.state.pendingCount > 0 ? Colors.needsWash : Colors.control
          )
        }.margin({ right: Tokens.spaceS, bottom: Tokens.fine })
        if (this.state.watchesCount > 0) {
          Column() {
            this.statusBadge(
              tr('xy2_liveform_watches_count').replace('{count}', String(this.state.watchesCount)),
              Colors.teal,
              Colors.tealWash
            )
          }.margin({ bottom: Tokens.fine })
        }
      }.width('100%')

      Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
        ForEach(this.state.controls.slice(), (control: LiveFormSceneControl) => {
          Button(tr(control.titleKey), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .labelStyle({ maxLines: 1, overflow: TextOverflow.Ellipsis })
            .backgroundColor(control.id === 'quick_ask' ? Colors.action : Colors.control)
            .fontColor(control.id === 'quick_ask' ? Colors.onAction : Colors.ink)
            .margin({ right: Tokens.spaceS, bottom: Tokens.spaceS })
            .onClick(() => {
              this.launchSceneDestination(control.dest);
            })
            .id('liveform.action.' + control.id)
        }, (control: LiveFormSceneControl) => control.id)
      }.width('100%')
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(this.state.borderRadius)
    .alignItems(HorizontalAlign.Start)
    .id('liveform.root')
  }
}
