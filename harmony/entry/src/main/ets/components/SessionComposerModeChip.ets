import { catalogModelName, explicitEffort } from '../core/ModelDisplay';
import { ClientModel } from '../models/ClientModel';
import { SessionComposerModes, validComposerModelID } from '../models/SessionComposerModes';
import { SessionLauncher, Wire } from '../models/Wire';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Haptics } from '../platform/Haptics';
import { SpeedOption } from '../core/ModelSpeed';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import { AssistantModelSheet } from './AssistantModelSheet';
import { ComposerModelLabel } from './ComposerModelLabel';

@ComponentV2
export struct SessionComposerModeChip {
  @Require @Param model: ClientModel;
  @Param active: boolean = false;
  @Param showButton: boolean = true;
  @Param compact: boolean = false;
  @Param openMenuRequest: number = 0;
  @Event onMenu: (open: boolean) => void = () => {};
  @Local modes: SessionComposerModes = new SessionComposerModes();
  @Local opened: boolean = false;
  @Local custom: boolean = false;
  @Local assistantSheet: boolean = false;
  @Local typed: string = '';
  private owner: string = '';
  private handledOpenMenuRequest: number = 0;

  private stamp(): string {
    return JSON.stringify([this.model.scope(), this.model.connectionGeneration(), this.model.target()]);
  }

  private eligible(): boolean {
    return this.active && !this.model.decision && this.modes.visible(this.model);
  }

  private update(): void {
    if ((this.opened || this.custom || this.assistantSheet) && (!this.eligible() || this.owner !== this.stamp())) {
      this.custom = false;
      this.assistantSheet = false;
      this.typed = '';
      this.close();
    }
    if (this.eligible()) void this.modes.load(this.model);
    else this.modes.clear();
  }

  aboutToAppear(): void { this.update(); }
  aboutToDisappear(): void {
    this.assistantSheet = false;
    this.custom = false;
    this.close();
    this.modes.clear();
  }

  @Monitor('model.selected','model.sessions','model.conversations','model.connected','model.profile','active')
  changed(): void { this.update(); }

  @Monitor('openMenuRequest')
  openMenuRequested(): void {
    if (this.openMenuRequest > this.handledOpenMenuRequest) {
      this.handledOpenMenuRequest = this.openMenuRequest;
      this.begin();
    }
  }

  private close(): void {
    if (this.opened) {
      this.opened = false;
      if (!this.custom && !this.assistantSheet) this.onMenu(false);
    }
  }

  private level(key: string): string {
    return ['auto', 'low', 'medium', 'high', 'xhigh', 'max'].includes(key) ? tr(key) : key;
  }

  private ultracodeLine(): string {
    const sw = this.modes.ultracodeSwitch(this.model);
    if (!sw.lineKey) return sw.note;
    return sw.pending && sw.note ? tr(sw.lineKey) + ' · ' + sw.note : tr(sw.lineKey);
  }

  private modelLabel(): string {
    return this.modes.modelName(this.model) ||
      (this.modes.usesAssistantPicker(this.model) || this.modes.usesLauncherDefault(this.model) ? tr('rm_default_row') : '');
  }

  private description(): string {
    const pendingSw = this.modes.pendingSwitch(this.model);
    if (pendingSw) {
      return tr('engine_switch_agent_pending_note').replace('{target}', pendingSw.launcher);
    }
    return [
      this.compact ? tr('model') : '',
      this.modelLabel(),
      this.level(this.modes.currentEffort(this.model)),
      this.modes.pendingEffort(this.model) ? tr('pending') + ' ' + this.level(this.modes.pendingEffort(this.model)) : ''
    ].filter((v: string) => !!v).join(' ');
  }

  private begin(): void {
    if (!this.eligible() || this.modes.saving) return;
    Haptics.selection();
    this.owner = this.stamp();
    if (this.modes.usesAssistantPicker(this.model)) {
      this.assistantSheet = true;
      this.onMenu(true);
      return;
    }
    this.opened = true;
    this.onMenu(true);
    void this.modes.load(this.model, !!this.modes.error);
  }

  private change(field: string, value: string): void {
    const key = this.owner;
    if (!key || key !== this.stamp()) return;
    const lost = field === 'model' ? this.modes.unsupportedEffort(this.model, value) : '';
    void this.modes.change(this.model, field, value, () => this.eligible() && key === this.stamp()).then((saved: boolean) => {
      if (saved && lost && key === this.stamp()) {
        const name = value === 'default' ? tr('rm_default_row') : catalogModelName(value, '');
        this.getUIContext().getPromptAction().showToast({ message: tr('rm_effort_not_kept')
          .replace('{model}', () => name).replace('{effort}', () => this.level(lost)) });
      }
      if (saved && key === this.stamp() && field === 'custom_model') {
        this.custom = false;
        this.typed = '';
        this.onMenu(false);
      }
      if (!saved && key === this.stamp() && this.modes.error) {
        this.getUIContext().getPromptAction().showToast({ message: tr(this.modes.error) });
      }
    });
  }

  private cancelLauncherSwitch(): void {
    const key = this.owner;
    if (!key || key !== this.stamp()) return;
    void this.modes.cancelPendingSwitch(this.model).then((ok: boolean) => {
      if (!ok && key === this.stamp() && this.modes.error) {
        this.getUIContext().getPromptAction().showToast({ message: tr(this.modes.error) });
      }
    });
  }

  private pickLauncherSwitch(target: SessionLauncher): void {
    const key = this.owner;
    if (!key || key !== this.stamp()) return;
    if (target.name === this.modes.currentLauncher(this.model) && this.modes.hasPendingSwitch(this.model)) {
      this.cancelLauncherSwitch();
      return;
    }
    const isCross = this.modes.isCrossEngineSwitchTarget(this.model, target);
    const execute = (): void => {
      void this.modes.stageLauncherSwitch(this.model, target).then((ok: boolean) => {
        if (!ok && key === this.stamp() && this.modes.error) {
          this.getUIContext().getPromptAction().showToast({ message: tr(this.modes.error) });
        } else if (ok && key === this.stamp()) {
          this.getUIContext().getPromptAction().showToast({
            message: tr('engine_switch_agent_pending_note').replace('{target}', target.label || target.name)
          });
        }
      });
    };
    if (!isCross) {
      execute();
      return;
    }
    const fromName = this.modes.engineDisplayName(this.modes.currentEngine(this.model));
    const toName = this.modes.engineDisplayName(target.agent || target.name);
    this.getUIContext().showAlertDialog({
      title: tr('engine_switch_agent_title'),
      message: tr('engine_switch_agent_body').replace('{from}', fromName).replace('{to}', toName),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('engine_switch_agent_confirm'),
        action: () => {
          if (this.eligible() && key === this.stamp()) execute();
        }
      }
    });
  }

  private modeLabel(value: string): string {
    if (value === 'default') return tr('default');
    if (value === 'plan') return tr('plan');
    if (value === 'auto') return tr('auto');
    if (value === 'acceptEdits') return tr('session_task_auto_edits');
    return value;
  }

  @Builder menu() {
    Menu() {
      if (this.modes.allowsTypedModel(this.model)) MenuItem({ content: tr('flow_other_model') })
        .id('chat.mode.other').onClick(() => { if (this.owner === this.stamp()) { this.typed = ''; this.custom = true; this.onMenu(true); } })
      if (this.modes.catalog.length) MenuItemGroup({ header: tr('model') }) {
        ForEach(this.modes.catalog, (m: Record<string, Object>) => {
          MenuItem({ content: Wire.text(m, 'id') === 'default' ? tr('rm_default_row') :
            catalogModelName(Wire.text(m, 'id'), Wire.text(m, 'name')), labelInfo: Wire.text(m, 'id') === 'default' ? '' : Wire.text(m, 'id') }).selectIcon(true).selected(this.modes.chosenModel(this.model) === Wire.text(m, 'id'))
            .enabled(!this.modes.saving && this.modes.acceptsModel(this.model)).id('chat.mode.model.' + Wire.text(m, 'id')).onClick(() => this.change('model', Wire.text(m, 'id')))
        }, (m: Record<string, Object>) => Wire.text(m, 'id'))
      }
      if (this.modes.loading) MenuItem({ content: tr('loading') }).enabled(false)
      if (this.modes.error) MenuItem({ content: tr(this.modes.error) }).enabled(false)
      if (this.modes.efforts(this.model).length) MenuItemGroup({ header: tr('effort') }) {
        ForEach(this.modes.efforts(this.model), (e: string) => {
          MenuItem({ content: explicitEffort(e) ? this.level(e) : tr('rm_effort_default') }).selectIcon(true).selected(this.modes.currentEffort(this.model) === explicitEffort(e))
            .enabled(!this.modes.saving).id('chat.mode.effort.' + e).onClick(() => this.change('effort', e))
        }, (e: string) => e)
      }
      if (this.modes.speedOptions(this.model).length) MenuItemGroup({ header: tr('session_speed') }) {
        ForEach(this.modes.speedOptions(this.model), (opt: SpeedOption) => {
          MenuItem({
            content: opt.id === 'priority' ? `${tr(opt.titleKey)} · ${tr(opt.detailKey)}` : tr(opt.titleKey)
          })
            .selectIcon(true)
            .selected(this.modes.currentServiceTier(this.model) === opt.id)
            .enabled(!this.modes.saving && !this.modes.speedUnavailable(this.model))
            .id('chat.mode.speed.' + opt.id)
            .onClick(() => this.change('service_tier', opt.id))
        }, (opt: SpeedOption) => opt.id)
        MenuItem({
          content: this.modes.speedUnavailable(this.model)
            ? tr(this.modes.speedUnavailable(this.model))
            : tr('session_speed_applies_next_turn')
        }).enabled(false)
      }
      if (this.modes.canSwitchLauncher(this.model) && (this.modes.switchableLaunchers(this.model).length > 1 || this.modes.hasPendingSwitch(this.model))) MenuItemGroup({ header: tr('assistant_model_switch_action') }) {
        ForEach(this.modes.switchableLaunchers(this.model), (l: SessionLauncher) => {
          MenuItem({ content: l.label || l.name })
            .selectIcon(true)
            .selected(this.modes.pendingSwitch(this.model)?.launcher === l.name || (!this.modes.pendingSwitch(this.model) && this.modes.currentLauncher(this.model) === l.name))
            .enabled(!this.modes.saving && (l.name !== this.modes.currentLauncher(this.model) || this.modes.hasPendingSwitch(this.model)))
            .id('chat.mode.launcher.' + l.name)
            .onClick(() => this.pickLauncherSwitch(l))
        }, (l: SessionLauncher) => 'launcher:' + l.name + ':' + (this.modes.pendingSwitch(this.model)?.launcher || '') + ':' + this.modes.currentLauncher(this.model))
        if (this.modes.hasPendingSwitch(this.model)) {
          MenuItem({ content: tr('engine_switch_cancel_pending') })
            .enabled(!this.modes.saving)
            .id('chat.mode.launcher.cancel_pending')
            .onClick(() => this.cancelLauncherSwitch())
        }
      }
      if (this.modes.modeValues(this.model).length) MenuItem({ content: tr('permission_mode'), builder: this.permissions }).id('chat.mode.permissions')
      if (this.modes.ultracodeOffered(this.model)) MenuItemGroup({ header: 'ultracode' }) {
        MenuItem({ content: 'ultracode' }).selectIcon(true).selected(this.modes.ultracodeSwitch(this.model).on)
          .enabled(!this.modes.saving).id('chat.mode.ultracode')
          .onClick(() => this.change('ultracode', this.modes.ultracodeSwitch(this.model).on ? 'off' : 'on'))
        MenuItem({ content: this.ultracodeLine() }).enabled(false).id('chat.mode.ultracode.line')
      }
    }
  }

  @Builder permissions() {
    Menu() {
      ForEach(this.modes.modeValues(this.model), (m: string) => {
        MenuItem({ content: this.modeLabel(m) }).selectIcon(true).selected(Wire.text(this.modes.data(this.model), 'permission_mode') === m)
          .enabled(!this.modes.saving).id('chat.mode.permission.' + m).onClick(() => this.change('permission_mode', m))
      }, (m: string) => m)
    }
  }

  @Builder customModel() {
    Column({ space: 12 }) {
      TextInput({ text: this.typed, placeholder: tr('model_id') }).maxLength(257).id('chat.mode.other.input')
        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab)).minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi')).constraintSize({ minHeight: Tokens.controlBar })
        .onChange((value: string) => this.typed = value)
      Button(tr('apply')).fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab)).minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary')).constraintSize({ minHeight: Tokens.controlBar })
        .enabled(!this.modes.saving && validComposerModelID(this.typed)).id('chat.mode.other.apply')
        .onClick(() => this.change('custom_model', this.typed))
    }.padding(16).width('100%')
  }

  @Builder assistantModelSheetBuilder() {
    AssistantModelSheet({
      model: this.model,
      conversationRow: this.model.selected,
      onClose: () => {
        this.assistantSheet = false;
        this.onMenu(false);
      }
    })
  }

  build() {
    Row() {
      if (this.eligible() && this.showButton) Button({ type: ButtonType.Normal }) {
        Row({ space: 4 }) {
          if (this.modes.pendingSwitch(this.model)) {
            SymbolGlyph($r('sys.symbol.clock')).fontSize('12vp').fontColor([Colors.link])
            Text(this.modes.pendingSwitch(this.model)!.launcher)
              .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.link)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
              .flexShrink(1)
          } else {
            ComposerModelLabel({ compact: this.compact, name: this.modelLabel(), effort: this.level(this.modes.currentEffort(this.model)) })
              .flexShrink(1)
            if (this.modes.pendingEffort(this.model)) SymbolGlyph($r('sys.symbol.clock')).fontSize('12vp').fontColor([Colors.secondary])
          }
        }.constraintSize({ maxWidth: '100%' }).justifyContent(FlexAlign.End)
      }.constraintSize({ minHeight: 44, minWidth: this.compact ? Tokens.touch : undefined, maxWidth: '100%' })
        .padding({ left: 3, right: 3 }).backgroundColor(Color.Transparent)
        .accessibilityText(this.description()).id('chat.composer.mode').onClick(() => this.begin())
        .bindMenu(this.opened, this.menu, { placement: Placement.TopRight, onDisappear: () => this.close() })
      else if (this.eligible()) Column().width(Tokens.divider).height(Tokens.divider)
        .bindMenu(this.opened, this.menu, { placement: Placement.TopRight, onDisappear: () => this.close() })

      Column().width(0).height(0).bindSheet($$this.custom, this.customModel(), {
        title: { title: tr('flow_other_model') },
        height: SheetSize.MEDIUM,
        showClose: true,
        onDisappear: () => { this.typed = ''; this.onMenu(false); }
      })
      Column().width(0).height(0).bindSheet($$this.assistantSheet, this.assistantModelSheetBuilder(), {
        height: SheetSize.LARGE,
        detents: ['60%', SheetSize.LARGE],
        showClose: false,
        dragBar: true,
        backgroundColor: Colors.sheetBackground,
        onDisappear: () => { this.assistantSheet = false; this.onMenu(false); }
      })
    }.width('100%').alignItems(VerticalAlign.Center).justifyContent(FlexAlign.End)
  }
}
