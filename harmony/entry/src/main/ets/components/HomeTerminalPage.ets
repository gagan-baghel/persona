import { secondaryAction, secondaryActionKey, secondaryActions, secondaryPlacementLayout } from '../core/SecondaryPlacements';
import type { SecondaryAction } from '../core/SecondaryPlacements';
import type { NativePlacementActions, UIPlacementFormFactor } from '../core/UIPlacementProjection';
import { SecondaryMore } from './SecondaryPlacementActions';
import { LengthMetrics } from '@kit.ArkUI';
import type { TabRenameTarget } from '../core/FleetTerminals';
import {
  buildTabRenameBody,
  canSaveTabName,
  cleanTabName,
  machinePaneClosePath,
  machinePanesPath,
  machineTabRenamePath
} from '../core/FleetTerminals';
import type {
  HomeTerminalMachine,
  HomeTerminalResolution,
  HomeTerminalSavedCommand,
  HomeTerminalShell
} from '../core/HomeTerminal';
import {
  buildHomeShellOpenRequest,
  buildHomeTabCloseBody,
  buildSavedCommandKeysBody,
  DEFAULT_HOME_SAVED_COMMANDS,
  homeShellPostPath,
  homeTabClosePath,
  isPlainShellRunning,
  mapHomeTerminalHttpFailure,
  nextShellAfterClosing,
  parseSavedCommands,
  resolveHomeTerminal,
  sessionKeysInputPath
} from '../core/HomeTerminal';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { PersonaEmptyState } from './PersonaEmptyState';

const SAVED_COMMANDS_VIEW_KEY = 'home-terminal-saved-commands';

/**
 * Native Home Terminal Page (`home-terminal-space`, `pane_home_space`, #25055 / #25161 / #24764).
 * Resolves computer + home workspace (`role === 'home'`), reopens last home shell (`reuse: true`),
 * supports `+` new shell (`reuse: false`), rename/close tabs with running-process confirmation,
 * and browser/device-local saved commands.
 */
@ComponentV2
export struct HomeTerminalPage {
  @Require @Param model: ClientModel;
  @Param placementFormFactor: UIPlacementFormFactor = 'compact';
  @Local private shortcutsRevealed: boolean = false;
  @Param initialMachineId: string = '';
  @Event onOpenSession: (row: ResourceRow) => void = (_row: ResourceRow) => {};
  @Event onOpenAllTerminals: (machine?: ResourceRow) => void = (_machine?: ResourceRow) => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private selectedMachineId: string = '';
  @Local private selectedShellId: string = '';
  @Local private resolution: HomeTerminalResolution | undefined = undefined;
  @Local private savedCommands: HomeTerminalSavedCommand[] = DEFAULT_HOME_SAVED_COMMANDS.slice();
  @Local private loading: boolean = false;
  @Local private busy: boolean = false;
  @Local private errorText: string = '';
  @Local private renameShell: HomeTerminalShell | undefined = undefined;
  @Local private renameDraft: string = '';
  @Local private newCommandOpen: boolean = false;
  @Local private newCommandTitle: string = '';
  @Local private newCommandText: string = '';
  @Local private stagedCommand: string = '';
  private mounted: boolean = false;
  private loadSeq: number = 0;
  private focusedInputCount: number = 0;

  private updateTextFocus(focused: boolean): void {
    if (focused) {
      this.focusedInputCount++;
      nativeEnvironment.enterTextInput();
    } else if (this.focusedInputCount > 0) {
      this.focusedInputCount--;
      nativeEnvironment.leaveTextInput();
    }
  }

  private releaseTextFocus(): void {
    while (this.focusedInputCount > 0) {
      this.focusedInputCount--;
      nativeEnvironment.leaveTextInput();
    }
  }

  aboutToAppear(): void {
    this.mounted = true;
    this.selectedMachineId = this.initialMachineId || '';
    void this.loadSavedCommands();
    void this.loadTerminal(true);
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.loadSeq++;
    this.releaseTextFocus();
  }

  private computers(): HomeTerminalMachine[] {
    return this.model.machines.map((m: ResourceRow): HomeTerminalMachine => {
      const data = m.data();
      return {
        id: m.id,
        name: m.title || Wire.text(data, 'name') || m.id,
        online: Wire.bool(data, 'online', false),
        kind: Wire.text(data, 'kind'),
        os: Wire.text(data, 'os'),
        group: m.group,
        manager: m.manager,
        engine: Wire.text(data, 'engine')
      };
    });
  }

  private async loadSavedCommands(): Promise<void> {
    try {
      const raw = await this.model.loadView(SAVED_COMMANDS_VIEW_KEY);
      if (!raw || !this.mounted) return;
      const parsed = parseSavedCommands(JSON.parse(raw) as Object);
      if (parsed.length > 0) this.savedCommands = parsed;
    } catch (_) {
      this.savedCommands = DEFAULT_HOME_SAVED_COMMANDS.slice();
    }
  }

  private async persistSavedCommands(next: HomeTerminalSavedCommand[]): Promise<void> {
    this.savedCommands = next;
    try {
      const epoch = this.model.viewRevision(SAVED_COMMANDS_VIEW_KEY);
      await this.model.saveView(SAVED_COMMANDS_VIEW_KEY, JSON.stringify(next), epoch);
    } catch (_) {
      // Optional view persistence.
    }
  }

  private async loadTerminal(autoReopenLast: boolean = false): Promise<void> {
    const owner = this.model;
    const seq = ++this.loadSeq;
    const gen = owner.connectionGeneration();
    const scope = owner.scope();
    const list = this.computers();
    const picked = resolveHomeTerminal(list, this.selectedMachineId, undefined, {
      features: owner.features,
      isDemo: owner.demo,
      savedCommands: this.savedCommands
    });
    const computer = picked.computer;
    if (computer && this.selectedMachineId !== computer.id) {
      this.selectedMachineId = computer.id;
    }
    if (!computer || !computer.online || (!owner.connected && !owner.demo)) {
      this.resolution = picked;
      this.errorText = '';
      return;
    }

    this.loading = true;
    this.errorText = '';
    try {
      const raw = await owner.repo().call(machinePanesPath(computer.id));
      if (!this.mounted || seq !== this.loadSeq || !owner.owns(gen, scope)) return;
      const resolved = resolveHomeTerminal(list, computer.id, raw, {
        features: owner.features,
        isDemo: owner.demo,
        savedCommands: this.savedCommands
      });
      this.resolution = resolved;
      if (resolved.space.shells.length > 0) {
        const keep = resolved.space.shells.find((s: HomeTerminalShell) => s.id === this.selectedShellId);
        this.selectedShellId = keep ? keep.id : resolved.space.shells[0].id;
      } else {
        this.selectedShellId = '';
      }
      if (autoReopenLast && resolved.availability.kind === 'available' && resolved.space.available &&
        resolved.space.shells.length === 0 && !owner.demo) {
        await this.openHomeShell(true);
      }
    } catch (err) {
      if (!this.mounted || seq !== this.loadSeq || !owner.owns(gen, scope)) return;
      const reasonKey = mapHomeTerminalHttpFailure(err as Object);
      this.resolution = resolveHomeTerminal(list, computer.id, undefined, {
        features: owner.features,
        isDemo: owner.demo,
        nodeOutdated: reasonKey === 'home_terminal_node_outdated',
        engineOnline: reasonKey !== 'home_terminal_no_engine',
        savedCommands: this.savedCommands
      });
      this.errorText = tr(reasonKey);
    } finally {
      if (this.mounted && seq === this.loadSeq) this.loading = false;
    }
  }

  private openShellRow(shell: HomeTerminalShell): void {
    const machineId = this.resolution?.computer?.id || this.selectedMachineId;
    if (!machineId || !shell.id) return;
    Haptics.tap();
    this.selectedShellId = shell.id;
    const data = Wire.payload(
      ['id', 'session_id', 'machine_id', 'manager', 'title', 'cwd', 'pane_id', 'status', 'state', 'space_role'],
      [shell.id, shell.id, machineId, this.model.profile.manager, shell.title || tr('home_terminal_title'), shell.workingDir || '~', shell.paneId, shell.status || 'running', shell.status || 'running', 'home']
    );
    const synthetic = ResourceRow.from(data, 'session');
    synthetic.id = shell.id;
    synthetic.session = shell.id;
    synthetic.machine = machineId;
    synthetic.manager = this.model.profile.manager;
    synthetic.group = this.model.profile.id;
    synthetic.path = shell.workingDir || '~';
    this.onClose();
    this.onOpenSession(synthetic);
  }

  private async openHomeShell(reuse: boolean, navigateOnSuccess: boolean = true): Promise<string> {
    const computer = this.resolution?.computer;
    if (!computer || this.busy || (!this.model.connected && !this.model.demo)) return '';
    this.busy = true;
    this.errorText = '';
    try {
      const payload = buildHomeShellOpenRequest(reuse);
      const body = payload.cwd
        ? Wire.payload(['home', 'reuse', 'cwd'], [payload.home, payload.reuse, payload.cwd])
        : Wire.payload(['home', 'reuse'], [payload.home, payload.reuse]);
      const res = await this.model.repo().call(homeShellPostPath(computer.id), 'POST', body);
      Haptics.success();
      const paneId = Wire.text(res, 'pane', Wire.text(res, 'terminal', Wire.text(res, 'session_id')));
      await this.loadTerminal(false);
      if (paneId) {
        const hit = this.resolution?.space.shells.find((s: HomeTerminalShell) => s.id === paneId || s.paneId === paneId);
        if (hit) {
          this.selectedShellId = hit.id;
          if (navigateOnSuccess) this.openShellRow(hit);
          return hit.id;
        }
      }
      return paneId;
    } catch (err) {
      Haptics.error();
      const key = mapHomeTerminalHttpFailure(err as Object);
      this.errorText = tr(key);
      toastCenter.error(this.errorText);
      return '';
    } finally {
      this.busy = false;
    }
  }

  private async sendSavedCommand(cmd: HomeTerminalSavedCommand): Promise<void> {
    this.stagedCommand = cmd.command;
    Haptics.selection();
    const computer = this.resolution?.computer;
    if (!computer || !computer.online || (!this.model.connected && !this.model.demo)) return;
    let target = (this.resolution?.space.shells || []).find((s: HomeTerminalShell) => s.id === this.selectedShellId) ||
      this.resolution?.space.shells[0];
    if (!target && this.resolution?.space.canNewTab) {
      const openedId = await this.openHomeShell(false, false);
      if (openedId) {
        target = (this.resolution?.space.shells || []).find((s: HomeTerminalShell) => s.id === openedId || s.paneId === openedId) ||
          this.resolution?.space.shells[0];
      }
    }
    if (!target || !target.id) return;
    try {
      await this.model.repo().call(
        sessionKeysInputPath(computer.id, target.id),
        'POST',
        buildSavedCommandKeysBody(cmd.command)
      );
      Haptics.success();
    } catch (err) {
      Haptics.error();
      toastCenter.error(tr(mapHomeTerminalHttpFailure(err as Object)));
    }
  }

  private confirmCloseShell(shell: HomeTerminalShell): void {
    const canTabClose = !!(this.resolution?.space.canCloseTab && shell.tabId);
    const canPaneClose = !!(this.resolution?.space.canClosePane && (shell.paneId || shell.id));
    const computer = this.resolution?.computer;
    if (!computer || (!canTabClose && !canPaneClose)) return;
    if (!isPlainShellRunning(shell)) {
      void this.performCloseShell(computer.id, shell);
      return;
    }
    this.getUIContext().showAlertDialog({
      title: tr('terminals_close_confirm_title'),
      message: tr('home_terminal_close_running_body').replace('{name}', shell.title || tr('home_terminal_shell_default')),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('terminals_close_confirm_action'),
        fontColor: Colors.danger,
        action: () => { void this.performCloseShell(computer.id, shell); }
      }
    });
  }

  private async performCloseShell(machineId: string, shell: HomeTerminalShell): Promise<void> {
    if (this.busy) return;
    const useTabClose = !!(this.resolution?.space.canCloseTab && shell.tabId);
    const paneTarget = shell.paneId || shell.id;
    const hostKind = shell.kind || this.resolution?.space.hostKind || 'herdr';
    this.busy = true;
    try {
      if (useTabClose) {
        await this.model.repo().call(
          homeTabClosePath(machineId),
          'POST',
          buildHomeTabCloseBody(shell.tabId, hostKind)
        );
      } else {
        await this.model.repo().call(machinePaneClosePath(machineId), 'POST', Wire.payload(['pane'], [paneTarget]));
      }
      Haptics.success();
      const currentShells = this.resolution?.space.shells || [];
      const next = nextShellAfterClosing(currentShells, shell.id, useTabClose);
      this.selectedShellId = next ? next.id : '';
      await this.loadTerminal(false);
    } catch (err) {
      Haptics.error();
      toastCenter.error(tr(mapHomeTerminalHttpFailure(err as Object)));
    } finally {
      this.busy = false;
    }
  }

  private async submitRenameShell(): Promise<void> {
    const target = this.renameShell;
    const computer = this.resolution?.computer;
    const clean = cleanTabName(this.renameDraft);
    if (!target || !computer || !target.tabId || !canSaveTabName(this.renameDraft, target.title) || this.busy) return;
    this.busy = true;
    try {
      const renameTarget: TabRenameTarget = {
        machineId: computer.id,
        host: target.kind || this.resolution?.space.hostKind || 'herdr',
        tabId: target.tabId,
        currentName: target.title
      };
      await this.model.repo().call(
        machineTabRenamePath(computer.id),
        'POST',
        buildTabRenameBody(renameTarget, clean)
      );
      Haptics.success();
      this.releaseTextFocus();
      this.renameShell = undefined;
      this.renameDraft = '';
      await this.loadTerminal(false);
    } catch (err) {
      Haptics.error();
      toastCenter.error(tr(mapHomeTerminalHttpFailure(err as Object)));
    } finally {
      this.busy = false;
    }
  }

  private addSavedCommand(): void {
    const cmd = this.newCommandText.trim();
    if (!cmd) return;
    const item: HomeTerminalSavedCommand = {
      id: 'cmd-' + String(Date.now()),
      title: this.newCommandTitle.trim() || cmd,
      command: cmd,
      shell: '',
      machineId: this.selectedMachineId,
      cwd: '~'
    };
    void this.persistSavedCommands(this.savedCommands.concat([item]));
    this.newCommandTitle = '';
    this.newCommandText = '';
    this.newCommandOpen = false;
    Haptics.success();
  }

  private removeSavedCommand(cmdId: string): void {
    const next = this.savedCommands.filter((c: HomeTerminalSavedCommand) => c.id !== cmdId);
    void this.persistSavedCommands(next);
    Haptics.selection();
  }

  @Computed get terminalLayout(): NativePlacementActions {
    return secondaryPlacementLayout(this.model.publicPlacementRead, this.placementFormFactor, 'terminal');
  }

  @Computed get terminalMore(): SecondaryAction[] {
    const items: SecondaryAction[] = [
      secondaryAction('core/terminal.history', tr('home_terminal_all_terminals')),
      secondaryAction('core/terminal.shortcuts', tr('home_terminal_saved_commands'), true, '', this.shortcutsRevealed),
    ];
    if (this.resolution?.space.canNewTab) items.unshift(secondaryAction('core/terminal.new', tr('home_terminal_new_shell'), !this.busy));
    return secondaryActions(this.terminalLayout, 'more', items);
  }

  private openTerminalHistory(): void {
    const chosen = this.model.machines.find((m: ResourceRow) => m.id === this.selectedMachineId);
    this.onClose();
    this.onOpenAllTerminals(chosen);
  }

  private runTerminalAction(item: SecondaryAction): void {
    if (!this.terminalMore.some((current: SecondaryAction) => current.id === item.id && current.enabled)) return;
    if (item.id === 'core/terminal.new') void this.openHomeShell(false);
    else if (item.id === 'core/terminal.history') this.openTerminalHistory();
    else this.shortcutsRevealed = !this.shortcutsRevealed;
  }

  private shellPlacementTarget(shell: HomeTerminalShell): string {
    return this.model.scope() + ':' + String(this.model.connectionGeneration()) + ':' + this.selectedMachineId +
      ':' + shell.id + ':' + shell.tabId + ':' + shell.paneId;
  }

  private shellActions(shell: HomeTerminalShell, position: 'pinned' | 'more'): SecondaryAction[] {
    const items: SecondaryAction[] = [];
    if (this.resolution?.space.canRenameTab && shell.tabId) {
      items.push(secondaryAction('core/terminal.rename-tab', tr('terminals_rename_tab'), !this.busy, this.shellPlacementTarget(shell)));
    }
    if ((this.resolution?.space.canCloseTab && shell.tabId) ||
      (this.resolution?.space.canClosePane && (shell.paneId || shell.id))) {
      items.push(secondaryAction('core/terminal.close-tab', tr('terminals_close_tab'), !this.busy, this.shellPlacementTarget(shell), undefined, true));
    }
    return secondaryActions(this.terminalLayout, position, items);
  }

  private runShellAction(item: SecondaryAction, position: 'pinned' | 'more'): void {
    const shell = this.resolution?.space.shells.find((entry: HomeTerminalShell) => this.shellPlacementTarget(entry) === item.identity);
    if (!shell || this.busy || !this.shellActions(shell, position).some((entry: SecondaryAction) => entry.id === item.id)) return;
    if (item.id === 'core/terminal.rename-tab') {
      this.renameShell = shell;
      this.renameDraft = shell.title;
    } else this.confirmCloseShell(shell);
  }

  @Builder shellActionButtons(shell: HomeTerminalShell) {
    ForEach(this.shellActions(shell, 'pinned'), (item: SecondaryAction) => {
      Button({ type: ButtonType.Circle }) {
        if (item.danger) SymbolGlyph($r('sys.symbol.xmark')).fontSize('14vp').fontColor([Colors.danger]).accessibilityLevel('no')
        else SymbolGlyph(Symbols.edit).fontSize('15vp').fontColor([Colors.ink]).accessibilityLevel('no')
      }
      .attributeModifier(ButtonStyles.icon)
      .width(Tokens.touch).height(Tokens.touch)
      .accessibilityText(item.label).enabled(item.enabled)
      .onClick(() => this.runShellAction(item, 'pinned'))
      .id((item.danger ? 'home_terminal.close_shell.' : 'home_terminal.rename.') + shell.id)
    }, (item: SecondaryAction) => secondaryActionKey(item))
    SecondaryMore({ items: this.shellActions(shell, 'more'), run: (item: SecondaryAction) => this.runShellAction(item, 'more') })
  }

  build() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('home_terminal_title'),
        closeIdentity: 'home_terminal.close',
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          if (this.computers().length > 0) {
            Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              ForEach(this.computers(), (comp: HomeTerminalMachine) => {
                Button(comp.name, { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(this.selectedMachineId === comp.id ? Colors.action : Colors.control)
                  .fontColor(this.selectedMachineId === comp.id ? Colors.onAction : (comp.online ? Colors.ink : Colors.secondary))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .onClick(() => {
                    Haptics.selection();
                    this.selectedMachineId = comp.id;
                    void this.loadTerminal(false);
                  })
                  .id('home_terminal.machine.' + comp.id)
              }, (comp: HomeTerminalMachine) => comp.id + ':' + (comp.online ? '1' : '0'))
            }
            .width('100%')
          }

          if (this.errorText) {
            Text(this.errorText)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.danger)
              .width('100%')
              .id('home_terminal.error')
          }

          if (this.loading && !this.resolution) {
            Row() { LoadingProgress().width(28).height(28) }.width('100%').justifyContent(FlexAlign.Center).padding(Tokens.spaceL)
          } else if (this.resolution && (this.resolution.availability.kind !== 'available' || !this.resolution.space.available)) {
            PersonaEmptyState({
              symbol: $r('sys.symbol.code'),
              title: tr(this.resolution.availability.kind !== 'available'
                ? (this.resolution.availability.reasonKey || 'home_terminal_unsupported')
                : (this.resolution.space.reasonKey || 'home_terminal_unsupported')),
              message: this.resolution.availability.kind !== 'available'
                ? (this.resolution.availability.detail || tr('home_terminal_unavailable_detail'))
                : tr('home_terminal_unavailable_detail'),
              identity: 'home_terminal.unavailable',
              actionLabel: tr('retry'),
              onAction: () => { void this.loadTerminal(false); }
            })
          } else {
            Column({ space: Tokens.spaceS }) {
              Row({ space: Tokens.spaceS }) {
                PersonaSectionLabel({ text: tr('home_terminal_my_terminals') }).layoutWeight(1)
                if (this.resolution?.space.canNewTab && this.terminalLayout.visibility.get('core/terminal.new') === 'pinned') {
                  Button(tr('home_terminal_new_shell'), { type: ButtonType.Capsule })
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                    .backgroundColor(Colors.action)
                    .fontColor(Colors.onAction)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .enabled(!this.busy)
                    .onClick(() => { void this.openHomeShell(false); })
                    .id('home_terminal.new_shell')
                }
                Button(tr('home_terminal_reopen_last'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.link)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .enabled(!this.busy)
                  .onClick(() => { void this.openHomeShell(true); })
                  .id('home_terminal.reopen_last')
                SecondaryMore({ items: this.terminalMore, run: (item: SecondaryAction) => this.runTerminalAction(item) })
              }.width('100%')

              if ((this.resolution?.space.shells || []).length === 0) {
                PersonaEmptyState({
                  symbol: $r('sys.symbol.code'),
                  title: tr('home_terminal_empty_title'),
                  message: tr('home_terminal_empty_body'),
                  identity: 'home_terminal.empty',
                  actionLabel: this.resolution?.space.canNewTab && this.terminalLayout.visibility.get('core/terminal.new') === 'pinned' ? tr('home_terminal_new_shell') : '',
                  onAction: () => { if (this.resolution?.space.canNewTab && this.terminalLayout.visibility.get('core/terminal.new') === 'pinned') void this.openHomeShell(false); }
                })
              } else {
                ForEach((this.resolution?.space.shells || []).slice(), (shell: HomeTerminalShell) => {
                  Row({ space: Tokens.spaceS }) {
                    Button({ type: ButtonType.Normal }) {
                      Column({ space: 2 }) {
                        Row({ space: Tokens.spaceXs }) {
                          Text(shell.title || tr('home_terminal_shell_default'))
                            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                            .minFontScale(Tokens.typeMinScale('bodyUi'))
                            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                            .fontWeight(FontWeight.Medium)
                            .fontColor(Colors.ink)
                            .maxLines(1)
                            .textOverflow({ overflow: TextOverflow.Ellipsis })
                            .layoutWeight(1)
                          PersonaStatusPill({
                            label: isPlainShellRunning(shell) ? tr('running') : tr('idle'),
                            tone: isPlainShellRunning(shell) ? 'working' : 'neutral'
                          })
                        }
                        Text([shell.workingDir, shell.command].filter((s: string) => !!s).join(' · '))
                          .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                          .minFontScale(Tokens.typeMinScale('caption'))
                          .maxFontScale(Tokens.typeMaxScale('caption'))
                          .fontColor(Colors.secondary)
                          .maxLines(1)
                          .textOverflow({ overflow: TextOverflow.Ellipsis })
                      }.width('100%').alignItems(HorizontalAlign.Start)
                    }
                    .layoutWeight(1)
                    .constraintSize({ minHeight: Tokens.touch })
                    .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
                    .backgroundColor(this.selectedShellId === shell.id ? Colors.selection : Color.Transparent)
                    .borderRadius(Tokens.radiusControl)
                    .onClick(() => this.openShellRow(shell))
                    .id('home_terminal.shell.' + shell.id)

                    this.shellActionButtons(shell)
                  }
                  .width('100%')
                  .padding(Tokens.spaceXs)
                  .backgroundColor(Colors.surface)
                  .borderRadius(PhoneStyle.cardRadius)
                  .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: PhoneStyle.cardRadius })
                }, (shell: HomeTerminalShell) => shell.id + ':' + shell.title + ':' + shell.status + ':' +
                  shell.workingDir + ':' + shell.command + ':' + shell.tabId + ':' + shell.paneId)
              }
            }.width('100%')

            if (this.renameShell) {
              Column({ space: Tokens.spaceXs }) {
                PersonaSectionLabel({ text: tr('terminals_rename_tab') })
                Row({ space: Tokens.spaceXs }) {
                  TextInput({ text: this.renameDraft, placeholder: tr('terminals_rename_placeholder') })
                    .layoutWeight(1)
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .backgroundColor(Colors.control)
                    .borderRadius(Tokens.radiusControl)
                    .onChange((val: string) => { this.renameDraft = val; })
                    .onFocus(() => { this.updateTextFocus(true); })
                    .onBlur(() => { this.updateTextFocus(false); })
                    .id('home_terminal.rename.input')
                  Button(tr('save'), { type: ButtonType.Capsule })
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                    .backgroundColor(Colors.action)
                    .fontColor(Colors.onAction)
                    .enabled(canSaveTabName(this.renameDraft, this.renameShell.title) && !this.busy)
                    .onClick(() => { void this.submitRenameShell(); })
                    .id('home_terminal.rename.save')
                  Button(tr('cancel'), { type: ButtonType.Capsule })
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                    .backgroundColor(Colors.control)
                    .fontColor(Colors.secondary)
                    .onClick(() => { this.releaseTextFocus(); this.renameShell = undefined; this.renameDraft = ''; })
                    .id('home_terminal.rename.cancel')
                }.width('100%')
              }
              .width('100%')
              .padding(Tokens.spaceM)
              .backgroundColor(Colors.surface)
              .borderRadius(PhoneStyle.cardRadius)
            }

            if (this.terminalLayout.visibility.get('core/terminal.shortcuts') === 'pinned' ||
              (this.terminalLayout.visibility.get('core/terminal.shortcuts') === 'more' && this.shortcutsRevealed)) Column({ space: Tokens.spaceS }) {
              Row({ space: Tokens.spaceS }) {
                PersonaSectionLabel({ text: tr('home_terminal_saved_commands') }).layoutWeight(1)
                Button(tr('add'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: Tokens.controlBar })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .backgroundColor(Colors.control)
                  .fontColor(Colors.link)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .onClick(() => { this.newCommandOpen = !this.newCommandOpen; })
                  .id('home_terminal.saved.add')
              }.width('100%')

              if (this.newCommandOpen) {
                Column({ space: Tokens.spaceXs }) {
                  TextInput({ text: this.newCommandTitle, placeholder: tr('home_terminal_command_title_hint') })
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .backgroundColor(Colors.control)
                    .borderRadius(Tokens.radiusControl)
                    .onChange((v: string) => { this.newCommandTitle = v; })
                    .onFocus(() => { this.updateTextFocus(true); })
                    .onBlur(() => { this.updateTextFocus(false); })
                    .id('home_terminal.saved.title_input')
                  TextInput({ text: this.newCommandText, placeholder: tr('home_terminal_command_text_hint') })
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .constraintSize({ minHeight: Tokens.controlBar })
                    .backgroundColor(Colors.control)
                    .borderRadius(Tokens.radiusControl)
                    .onChange((v: string) => { this.newCommandText = v; })
                    .onFocus(() => { this.updateTextFocus(true); })
                    .onBlur(() => { this.updateTextFocus(false); })
                    .id('home_terminal.saved.cmd_input')
                  Row({ space: Tokens.spaceXs }) {
                    Button(tr('save'), { type: ButtonType.Capsule })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor(Colors.action)
                      .fontColor(Colors.onAction)
                      .enabled(!!this.newCommandText.trim())
                      .onClick(() => { this.releaseTextFocus(); this.addSavedCommand(); })
                      .id('home_terminal.saved.save')
                    Button(tr('cancel'), { type: ButtonType.Capsule })
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor(Colors.control)
                      .fontColor(Colors.secondary)
                      .onClick(() => { this.releaseTextFocus(); this.newCommandOpen = false; })
                      .id('home_terminal.saved.cancel')
                  }
                }
                .width('100%')
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.surface)
                .borderRadius(PhoneStyle.cardRadius)
              }

              if (this.stagedCommand) {
                Text(tr('home_terminal_command_staged').replace('{cmd}', this.stagedCommand))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.link)
                  .width('100%')
                  .id('home_terminal.saved.staged')
              }

              Flex({ wrap: FlexWrap.Wrap, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
                ForEach(this.savedCommands, (cmd: HomeTerminalSavedCommand) => {
                  Row({ space: 4 }) {
                    Button(cmd.title, { type: ButtonType.Capsule })
                      .constraintSize({ minHeight: Tokens.controlBar })
                      .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                      .backgroundColor(Colors.control)
                      .fontColor(Colors.ink)
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .onClick(() => {
                        void this.sendSavedCommand(cmd);
                      })
                      .gesture(LongPressGesture({ repeat: false, duration: 400 }).onAction(() => { this.removeSavedCommand(cmd.id); }))
                      .id('home_terminal.saved.' + cmd.id)
                  }
                }, (cmd: HomeTerminalSavedCommand) => cmd.id + ':' + cmd.command)
              }.width('100%')
            }.width('100%')

            if (this.terminalLayout.visibility.get('core/terminal.history') === 'pinned') Button(tr('home_terminal_all_terminals'), { type: ButtonType.Capsule })
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .constraintSize({ minHeight: Tokens.touch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .backgroundColor(Colors.surface)
              .fontColor(Colors.link)
              .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.divider, radius: Tokens.radiusCapsule })
              .onClick(() => this.openTerminalHistory())
              .id('home_terminal.all_terminals')
          }
        }
        .width('100%')
        .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceXl })
      }
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('home_terminal.page')
  }
}
