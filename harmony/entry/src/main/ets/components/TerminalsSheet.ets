import { LengthMetrics } from '@kit.ArkUI';
import type {
  PaneHost,
  PaneSpace,
  TabRenameTarget,
  TerminalDirectoryRow
} from '../core/FleetTerminals';
import {
  PANE_NEW_SPACE_FEATURE,
  buildCloseFinishedConfirmBody,
  buildCloseFinishedPreviewBody,
  buildClosePaneBody,
  buildNewTerminalBody,
  buildTabRenameBody,
  canSaveTabName,
  cleanTabName,
  hasFinishedTerminals,
  listTerminalRows,
  listTerminalSpaces,
  machinePaneCloseFinishedPath,
  machinePaneClosePath,
  machinePanesPath,
  machineTabRenamePath,
  parseCloseFinishedResponse,
  parsePanesResponse
} from '../core/FleetTerminals';
import {
  mapHomeTerminalHttpFailure,
  parseHomeTerminalSpace,
  supportsHomeTerminal
} from '../core/HomeTerminal';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr, trError } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

/**
 * Fleet Terminals Directory (`GET /api/v1/machines/{mid}/panes`,
 * `POST /panes`, `POST /panes/close`, `POST /panes/close_finished`, `POST /tabs/rename`).
 */
@ComponentV2
export struct TerminalsSheet {
  @Require @Param model: ClientModel;
  @Require @Param machineId: string;
  @Param machineTitle: string = '';
  @Event onOpenSession: (row: ResourceRow) => void = (_row: ResourceRow) => {};
  @Event onOpenHomeSpace: () => void = () => {};
  @Event onClose: () => void = () => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 0;
  @Local private hosts: PaneHost[] = [];
  @Local private rows: TerminalDirectoryRow[] = [];
  @Local private spaces: PaneSpace[] = [];
  @Local private homeWorkspaceIds: string[] = [];
  @Local private hasHomeSpace: boolean = false;
  @Local private homeShellCount: number = 0;
  @Local private filterKind: 'all' | 'agent' | 'plain' | 'finished' = 'all';
  @Local private loading: boolean = false;
  @Local private busy: boolean = false;
  @Local private errorText: string = '';
  @Local private renameTabOpen: boolean = false;
  @Local private renameTarget: TabRenameTarget | undefined = undefined;
  @Local private renameTabDraft: string = '';
  @Local private renameErrorText: string = '';
  private pollTimer: number = -1;
  private mounted: boolean = true;
  private loadSeq: number = 0;

  @Computed get isCompact(): boolean { return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth); }
  @Computed get canCreateTerminal(): boolean {
    return this.spaces.length > 0 || this.model.features.includes(PANE_NEW_SPACE_FEATURE);
  }
  @Computed get visibleRows(): TerminalDirectoryRow[] {
    if (this.filterKind === 'all') return this.rows;
    return this.rows.filter((r: TerminalDirectoryRow) => r.kind === this.filterKind);
  }
  @Computed get anyFinished(): boolean { return hasFinishedTerminals({ hosts: this.hosts }); }

  aboutToAppear(): void {
    this.mounted = true;
    void this.loadPanes(true);
    this.schedulePoll();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    if (this.pollTimer !== -1) clearTimeout(this.pollTimer);
    this.pollTimer = -1;
  }

  private schedulePoll(): void {
    if (!this.mounted) return;
    if (this.pollTimer !== -1) clearTimeout(this.pollTimer);
    this.pollTimer = setTimeout(() => {
      if (!this.mounted) return;
      if (this.model.connected && this.model.isAppInForeground()) {
        void this.loadPanes(false);
      }
      this.schedulePoll();
    }, 5000);
  }

  private spaceLabelFor(row: TerminalDirectoryRow): string {
    if (!row.pane.workspace_id) return '';
    if (this.homeWorkspaceIds.includes(row.pane.workspace_id)) {
      return tr('home_terminal_my_terminals');
    }
    const found = this.spaces.find((s: PaneSpace) => s.id === row.pane.workspace_id && s.kind === row.host);
    if (!found) return row.pane.workspace_id;
    return found.label === 'Persona ~/' ? tr('home_terminal_my_terminals') : (found.label || found.cwd);
  }

  private rowDisplayTitle(row: TerminalDirectoryRow): string {
    return row.pane.title || row.pane.foreground || row.tabLabel || row.pane.pane;
  }

  private async loadPanes(showSpinner: boolean): Promise<void> {
    if (!this.model.connected || !this.machineId) return;
    const seq = ++this.loadSeq;
    const gen = this.model.connectionGeneration(), scope = this.model.scope();
    if (showSpinner) this.loading = true;
    try {
      const raw = await this.model.repo().call(machinePanesPath(this.machineId));
      if (!this.mounted || seq !== this.loadSeq || !this.model.owns(gen, scope)) return;
      const parsed = parsePanesResponse(raw);
      const homeSpace = parseHomeTerminalSpace(raw);
      const nextHomeIds: string[] = [];
      for (const host of Wire.rows(raw, 'hosts')) {
        for (const ws of Wire.rows(host, 'workspaces')) {
          if (Wire.text(ws, 'role') === 'home') {
            const wsId = Wire.text(ws, 'id');
            if (wsId && !nextHomeIds.includes(wsId)) nextHomeIds.push(wsId);
          }
        }
      }
      this.homeWorkspaceIds = nextHomeIds;
      this.hasHomeSpace = homeSpace.available;
      this.homeShellCount = homeSpace.shells.length;
      this.hosts = parsed.hosts;
      this.rows = listTerminalRows(parsed);
      this.spaces = listTerminalSpaces(parsed, this.model.features.includes(PANE_NEW_SPACE_FEATURE) || this.model.demo);
      this.errorText = '';
    } catch (err) {
      if (this.mounted && seq === this.loadSeq) {
        const mapped = mapHomeTerminalHttpFailure(err as Object);
        this.errorText = mapped === 'home_terminal_node_outdated'
          ? tr(mapped)
          : trError(err instanceof Error ? err.message : 'failed');
      }
    } finally {
      if (this.mounted && seq === this.loadSeq) this.loading = false;
    }
  }

  private openTerminalRow(row: TerminalDirectoryRow): void {
    Haptics.tap();
    if (row.pane.session_id || row.pane.agent_session) {
      const targetSid = row.pane.agent_session || row.pane.session_id;
      const existing = this.model.sessions.find((s: ResourceRow) =>
        s.machine === this.machineId && (s.session || s.id) === targetSid
      );
      if (existing) {
        this.onClose();
        this.onOpenSession(existing);
        return;
      }
    }
    const termId = row.openSessionId || row.pane.terminal || ('pane:' + row.pane.pane);
    const title = this.rowDisplayTitle(row) || termId;
    const data = Wire.payload(
      ['id', 'session_id', 'machine_id', 'manager', 'title', 'cwd', 'pane_id', 'slot_name', 'status', 'state'],
      [termId, termId, this.machineId, this.model.profile.manager, title, row.pane.cwd || '~', row.pane.pane, row.tabLabel, row.pane.status || 'idle', row.pane.status || 'idle']
    );
    const synthetic = ResourceRow.from(data, 'session');
    synthetic.id = termId;
    synthetic.session = termId;
    synthetic.machine = this.machineId;
    synthetic.manager = this.model.profile.manager;
    synthetic.group = this.model.profile.id;
    synthetic.path = row.pane.cwd || '~';
    this.onClose();
    this.onOpenSession(synthetic);
  }

  private async createNewTerminal(space?: PaneSpace): Promise<void> {
    if (this.busy || !this.model.connected || !this.machineId || !this.canCreateTerminal) return;
    this.busy = true;
    this.errorText = '';
    try {
      const targetSpace: PaneSpace = space || this.spaces[0] || { id: '', label: '~', number: 1, cwd: '~', branch: '', kind: '' };
      const body = buildNewTerminalBody(targetSpace);
      await this.model.repo().call(machinePanesPath(this.machineId), 'POST', body);
      Haptics.success();
      await this.loadPanes(false);
    } catch (err) {
      this.errorText = trError(err instanceof Error ? err.message : 'failed');
    } finally {
      this.busy = false;
    }
  }

  private confirmClosePane(row: TerminalDirectoryRow): void {
    this.getUIContext().showAlertDialog({
      title: tr('terminals_close_confirm_title').replace('{title}', this.rowDisplayTitle(row)),
      message: tr('terminals_close_confirm_message'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('terminals_close'),
        action: () => { void this.executeClosePane(row.pane.pane); }
      }
    });
  }

  private async executeClosePane(paneId: string): Promise<void> {
    if (this.busy || !paneId) return;
    this.busy = true;
    this.errorText = '';
    try {
      await this.model.repo().call(machinePaneClosePath(this.machineId), 'POST', buildClosePaneBody(paneId));
      Haptics.success();
      await this.loadPanes(false);
    } catch (err) {
      this.errorText = trError(err instanceof Error ? err.message : 'failed');
    } finally {
      this.busy = false;
    }
  }

  private async previewCloseFinished(): Promise<void> {
    if (this.busy || !this.model.connected) return;
    this.busy = true;
    this.errorText = '';
    try {
      const raw = await this.model.repo().call(machinePaneCloseFinishedPath(this.machineId), 'POST', buildCloseFinishedPreviewBody());
      const preview = parseCloseFinishedResponse(raw);
      if (!preview.closed.length) {
        toastCenter.info(tr('terminals_close_finished_none'));
        return;
      }
      const paneList = preview.closed.map((c) => c.pane).filter((p: string) => !!p);
      const count = paneList.length;
      const msg = tr('terminals_close_finished_title')
        .replace('{count}', String(count))
        .replace('{name}', this.machineTitle || this.machineId);
      this.getUIContext().showAlertDialog({
        title: tr('terminals_close_finished'),
        message: msg + '\n' + paneList.join(', '),
        primaryButton: { value: tr('cancel'), action: () => {} },
        secondaryButton: {
          value: tr('terminals_close'),
          action: () => { void this.executeCloseFinished(paneList); }
        }
      });
    } catch (err) {
      this.errorText = trError(err instanceof Error ? err.message : 'failed');
    } finally {
      this.busy = false;
    }
  }

  private async executeCloseFinished(panes: string[]): Promise<void> {
    if (this.busy || !panes.length) return;
    this.busy = true;
    this.errorText = '';
    try {
      const raw = await this.model.repo().call(machinePaneCloseFinishedPath(this.machineId), 'POST', buildCloseFinishedConfirmBody(panes));
      const parsed = parseCloseFinishedResponse(raw);
      Haptics.success();
      toastCenter.success(tr('terminals_closed_count').replace('{count}', String(parsed.closed.length)));
      await this.loadPanes(false);
    } catch (err) {
      this.errorText = trError(err instanceof Error ? err.message : 'failed');
    } finally {
      this.busy = false;
    }
  }

  private openRenameTab(row: TerminalDirectoryRow): void {
    const tabId = row.pane.tab_id;
    if (!tabId) return;
    this.renameTarget = {
      machineId: this.machineId,
      host: row.host,
      tabId,
      currentName: row.tabLabel || ''
    };
    this.renameTabDraft = row.tabLabel || '';
    this.renameErrorText = '';
    this.renameTabOpen = true;
  }

  private async submitRenameTab(): Promise<void> {
    const target = this.renameTarget;
    if (!target || !canSaveTabName(this.renameTabDraft, target.currentName) || this.busy) return;
    const clean = cleanTabName(this.renameTabDraft);
    this.busy = true;
    this.renameErrorText = '';
    try {
      await this.model.repo().call(machineTabRenamePath(this.machineId), 'POST', buildTabRenameBody(target, clean));
      this.renameTabOpen = false;
      this.renameErrorText = '';
      Haptics.success();
      await this.loadPanes(false);
    } catch (err) {
      this.renameErrorText = trError(err instanceof Error ? err.message : 'failed');
    } finally {
      this.busy = false;
    }
  }

  @Builder renameTabBuilder() {
    Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('terminals_rename_tab'),
        closeIdentity: 'terminals.rename.close',
        trailingLabel: tr('save'),
        trailingIdentity: 'terminals.rename.save',
        showDivider: true,
        onClose: () => { this.renameErrorText = ''; this.renameTabOpen = false; },
        onTrailing: () => { void this.submitRenameTab(); }
      })
      TextInput({ text: this.renameTabDraft, placeholder: tr('name') })
        .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
        .minFontScale(Tokens.typeMinScale('bodyUi'))
        .maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.ink)
        .backgroundColor(Colors.sheetCard)
        .borderRadius(Tokens.radiusControl)
        .constraintSize({ minHeight: Tokens.controlTouch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
        .margin({ left: Tokens.spaceL, right: Tokens.spaceL })
        .onChange((val: string) => { this.renameTabDraft = val; this.renameErrorText = ''; })
        .id('terminals.rename.input')
      if (this.renameErrorText) {
        Text(this.renameErrorText)
          .fontSize(Tokens.typeSize('secondary', this.isCompact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.danger)
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
          .width('100%')
          .id('terminals.rename.error')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }

  @Builder filterChip(kind: 'all' | 'agent' | 'plain' | 'finished', labelKey: string) {
    Button({ type: ButtonType.Capsule }) {
      Text(tr(labelKey))
        .fontSize(Tokens.typeSize('caption', this.isCompact))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(this.filterKind === kind ? FontWeight.Medium : FontWeight.Normal)
        .fontColor(this.filterKind === kind ? Colors.onAction : Colors.ink)
        .maxLines(1)
    }
    .constraintSize({ minHeight: Tokens.controlBar })
    .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
    .backgroundColor(this.filterKind === kind ? Colors.action : Colors.control)
    .onClick(() => { Haptics.selection(); this.filterKind = kind; })
    .id('terminals.filter.' + kind)
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('terminals_title'),
        subtitle: this.machineTitle || this.machineId,
        closeIdentity: 'terminals.close',
        trailingLabel: this.canCreateTerminal ? tr('terminals_new') : '',
        trailingIdentity: 'terminals.new',
        showDivider: true,
        onClose: () => this.onClose(),
        onTrailing: () => { if (this.canCreateTerminal) void this.createNewTerminal(); }
      })

      Column({ space: Tokens.spaceS }) {
        Scroll() {
          Row({ space: Tokens.spaceS }) {
            this.filterChip('all', 'all')
            this.filterChip('agent', 'agent')
            this.filterChip('plain', 'terminal')
            this.filterChip('finished', 'done')
            if (supportsHomeTerminal(this.model.features, this.model.demo) && this.hasHomeSpace) {
              Button(tr('home_terminal_my_terminals') + (this.homeShellCount > 0 ? ' (' + String(this.homeShellCount) + ')' : ''), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.controlBar })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .backgroundColor(Colors.control)
                .fontColor(Colors.link)
                .fontSize(Tokens.typeSize('caption', this.isCompact))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .onClick(() => {
                  Haptics.tap();
                  this.onClose();
                  this.onOpenHomeSpace();
                })
                .id('terminals.my_terminals')
            }
            if (this.anyFinished) {
              Button(tr('terminals_close_finished')).attributeModifier(ButtonStyles.secondary)
                .enabled(!this.busy)
                .onClick(() => { void this.previewCloseFinished(); })
                .id('terminals.close_finished')
            }
          }
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceS, bottom: Tokens.spaceXs })
        }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).width('100%')

        if (this.errorText) {
          Text(this.errorText)
            .fontSize(Tokens.typeSize('secondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.danger)
            .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
            .width('100%')
            .id('terminals.error')
        }

        if (this.loading && !this.rows.length) {
          LoadingProgress().width(Tokens.controlBar).height(Tokens.controlBar).margin(Tokens.spaceL)
        } else if (!this.visibleRows.length) {
          Column({ space: Tokens.spaceS }) {
            PersonaSectionLabel({ text: tr('terminals_empty_title') })
            Text(tr('terminals_empty_hint'))
              .fontSize(Tokens.typeSize('secondary', this.isCompact))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.secondary)
              .width('100%')
          }.width('100%').padding(Tokens.spaceL).alignItems(HorizontalAlign.Start).id('terminals.empty')
        } else {
          List({ space: Tokens.spaceS }) {
            ForEach(this.visibleRows, (row: TerminalDirectoryRow) => {
              ListItem() {
                Column({ space: Tokens.spaceXs }) {
                  Row({ space: Tokens.spaceS }) {
                    Column({ space: Tokens.spaceXxs }) {
                      Text(this.rowDisplayTitle(row))
                        .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('cardTitle'))
                        .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                        .fontWeight(FontWeight.Medium)
                        .fontColor(Colors.ink)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                      Text([this.spaceLabelFor(row), row.tabLabel, row.pane.cwd].filter((v: string) => !!v).join(' · '))
                        .fontSize(Tokens.typeSize('caption', this.isCompact))
                        .minFontScale(Tokens.typeMinScale('caption'))
                        .maxFontScale(Tokens.typeMaxScale('caption'))
                        .fontColor(Colors.secondary)
                        .maxLines(1)
                        .textOverflow({ overflow: TextOverflow.Ellipsis })
                    }.layoutWeight(1).alignItems(HorizontalAlign.Start)
                    PersonaStatusPill({
                      tone: row.kind === 'finished' ? 'neutral' : row.kind === 'agent' ? 'working' : 'teal',
                      label: row.pane.status || row.kind
                    })
                  }.width('100%')

                  Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceS) } }) {
                    Button(tr('terminals_open')).attributeModifier(ButtonStyles.secondary)
                      .onClick(() => this.openTerminalRow(row))
                      .id('terminals.open.' + row.pane.pane)
                    if (row.canRenameTab) {
                      Button(tr('terminals_rename_tab')).attributeModifier(ButtonStyles.quiet)
                        .onClick(() => this.openRenameTab(row))
                        .id('terminals.rename.' + row.pane.pane)
                    }
                    if (row.canClose) {
                      Button(tr('terminals_close')).attributeModifier(ButtonStyles.quiet)
                        .enabled(!this.busy)
                        .onClick(() => this.confirmClosePane(row))
                        .id('terminals.close.' + row.pane.pane)
                    }
                  }.width('100%')
                }
                .width('100%')
                .padding(Tokens.spaceM)
                .backgroundColor(Colors.sheetCard)
                .borderRadius(PhoneStyle.cardRadius)
                .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: Colors.hairlineGlass, radius: PhoneStyle.cardRadius })
                .id('terminals.row.' + row.pane.pane)
              }
            }, (row: TerminalDirectoryRow) => row.id + ':' + (row.pane.title || row.pane.foreground) + ':' + row.tabLabel + ':' + row.pane.status + ':' + row.pane.cwd + ':' + (row.canRenameTab ? '1' : '0') + ':' + (row.canClose ? '1' : '0'))
          }
          .cachedCount(5)
          .width('100%')
          .layoutWeight(1)
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceL })
          .id('terminals.list')
        }
      }.layoutWeight(1).width('100%')

      Column() {}
        .width(0)
        .height(0)
        .bindSheet($$this.renameTabOpen, this.renameTabBuilder(), {
          height: SheetSize.MEDIUM,
          showClose: false,
          backgroundColor: Colors.sheetBackground
        })
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) this.paneWidth = w;
    })
    .id('terminals.sheet')
  }
}
