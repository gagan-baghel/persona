import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

export interface BatchActionDescriptor {
  readonly id: string;
  readonly label: string;
  readonly symbol: Resource;
  readonly enabled: boolean;
  readonly primary?: boolean;
  readonly destructive?: boolean;
}

/**
 * Unified frosted-glass floating capsule batch selection dock shared across
 * Inbox, To-Dos, Agents, and All Chats.
 */
@ComponentV2
export struct BatchSelectionBar {
  @Param selectedCount: number = 0;
  @Param totalCount: number = 0;
  @Param busy: boolean = false;
  @Param actions: BatchActionDescriptor[] = [];
  @Param barIdentity: string = 'batch.selection.bar';
  @Event onSelectAll: () => void = () => {};
  @Event onClearAll: () => void = () => {};
  @Event onCancel: () => void = () => {};
  @Event onAction: (actionId: string) => void = () => {};
  @Local private env: NativeEnvironment = nativeEnvironment;

  @Computed get allSelected(): boolean {
    return this.totalCount > 0 && this.selectedCount >= this.totalCount;
  }

  private actionBackground(action: BatchActionDescriptor): ResourceColor {
    if (!action.enabled || this.busy) return Colors.control;
    if (action.primary) return Colors.action;
    if (action.destructive) return Colors.dangerWash;
    return Colors.sheetControl;
  }

  private actionForeground(action: BatchActionDescriptor): ResourceColor {
    if (!action.enabled || this.busy) return Colors.tertiary;
    if (action.primary) return Colors.onAction;
    if (action.destructive) return Colors.danger;
    return Colors.ink;
  }

  @Builder actionPill(action: BatchActionDescriptor) {
    Button({ type: ButtonType.Capsule }) {
      Row({ space: Tokens.spaceSm }) {
        SymbolGlyph(action.symbol)
          .fontSize('15vp')
          .fontColor([this.actionForeground(action)])
        Text(action.label)
          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontWeight(action.primary ? 600 : FontWeight.Medium)
          .fontColor(this.actionForeground(action))
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      .alignItems(VerticalAlign.Center)
    }
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
    .backgroundColor(this.actionBackground(action))
    .border({
      width: action.primary ? 0 : PhoneStyle.surfaceEdgeWidth(0.5),
      color: action.destructive && action.enabled ? Colors.danger : PhoneStyle.cardBorder(this.env.dark),
      radius: Tokens.radiusCapsule
    })
    .enabled(action.enabled && !this.busy)
    .accessibilityText(action.label)
    .onClick(() => {
      if (action.destructive) Haptics.warning();
      else Haptics.tap();
      this.onAction(action.id);
    })
    .id(this.barIdentity + '.action.' + action.id)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        PersonaStatusPill({
          tone: this.selectedCount > 0 ? 'needs' : 'neutral',
          label: tr('batch_selected_count').replace('{count}', String(this.selectedCount)),
          identity: this.barIdentity + '.count'
        })

        Row({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Capsule }) {
            Text(tr(this.allSelected ? 'batch_deselect_all' : 'batch_select_all'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.link)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
          .constraintSize({ minHeight: Tokens.controlBar, minWidth: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .backgroundColor(Color.Transparent)
          .enabled(!this.busy && (this.totalCount > 0 || this.selectedCount > 0))
          .accessibilityText(tr(this.allSelected ? 'batch_deselect_all' : 'batch_select_all'))
          .onClick(() => {
            Haptics.selection();
            if (this.allSelected) this.onClearAll();
            else this.onSelectAll();
          })
          .id(this.barIdentity + '.select_all')

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.xmark'))
              .fontSize('15vp')
              .fontColor([Colors.secondary])
          }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .padding(0)
          .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
          .backgroundColor(Colors.control)
          .accessibilityText(tr('cancel'))
          .bindTips(tr('cancel'))
          .onClick(() => {
            Haptics.tap();
            this.onCancel();
          })
          .id(this.barIdentity + '.cancel')
        }
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')

      if (this.actions.length > 0) {
        Scroll() {
          Row({ space: Tokens.spaceS }) {
            ForEach(this.actions, (action: BatchActionDescriptor) => {
              this.actionPill(action)
            }, (action: BatchActionDescriptor) =>
              action.id + ':' + action.label + ':' + (action.enabled ? '1' : '0') + ':' + (this.busy ? 'b' : 'i')
            )
          }
          .alignItems(VerticalAlign.Center)
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Off)
        .width('100%')
      }
    }
    .width('100%')
    .constraintSize({ maxWidth: 640 })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceM })
    .backgroundColor(Colors.elevatedGlass)
    .backgroundBlurStyle(BlurStyle.COMPONENT_THICK)
    .borderRadius(Tokens.radiusPanel)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.floatingBorder(this.env.dark),
      radius: Tokens.radiusPanel
    })
    .shadow(PhoneStyle.floatingElevation(this.env.dark))
    .transition(Motion.slideFade(this.env.reduceMotion, 24))
    .id(this.barIdentity)
  }
}
