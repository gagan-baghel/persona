import { KeyCode } from '@kit.InputKit';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill, PersonaStatusTone } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { savedPromptsFor, SavedPromptsStore } from '../models/SavedPromptsStore';
import { quickCommandSavedPrompts, savedPromptPlacementProjection } from '../core/SavedPromptPlacements';
import type { UIPlacementFormFactor } from '../core/UIPlacementProjection';
import type { SavedPrompt } from '../core/SavedPrompts';
import { starredStore } from '../models/StarredStore';
import { ResourceRow, Wire } from '../models/Wire';
import { herdrTabName } from '../core/SessionNaming';
import {
  activePaletteCategory,
  clampPaletteHighlightIndex,
  flattenPaletteEntries,
  jumpPaletteSectionIndex,
  resolvePaletteKeyAction,
  stepPaletteHighlight
} from '../core/KeyboardShortcuts';
import {
  buildQuickCommandGroups,
  QuickCommandCategory,
  QuickCommandEntry,
  QuickCommandGroup,
  QuickCommandLabels,
  QuickCommandTone,
  QuickSessionInput
} from '../core/QuickCommandPalette';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Haptics } from '../platform/Haptics';
import { SavedPromptsSheet } from './SavedPromptsSheet';
import { NeedsYouPulseDot, WorkingArcSpinner } from './StatusMotionMarks';

/**
 * ArkUI V2 Quick Command Palette modal/sheet for jumping across active agents,
 * workspaces, Live Workbench tabs, XiaoYi, LiveView preview, and Light/Dark theme.
 */
@ComponentV2
export struct QuickCommandSheet {
  @Require @Param model: ClientModel;
  @Param showWorkbench: boolean = false;
  @Param showLiveView: boolean = false;
  @Param showExportChat: boolean = false;
  @Param showSavedPrompts: boolean = true;
  @Param placementFormFactor: UIPlacementFormFactor = 'compact';
  @Param promptDraftVisible: boolean = true;
  @Param showShortcuts: boolean = false;
  @Param autoFocus: boolean = false;
  @Event onSelectEntry: (entry: QuickCommandEntry) => void = () => {};
  @Event onClose: () => void = () => {};
  @Local private query: string = '';
  @Local private pressedEntryId: string = '';
  @Local private highlightedIndex: number = 0;
  @Local private searchComposing: boolean = false;
  @Local private savedPromptsOpen: boolean = false;
  private get savedPromptsStore(): SavedPromptsStore { return savedPromptsFor(this.model); }
  @Local private env: NativeEnvironment = nativeEnvironment;
  private searchFieldController: TextInputController = new TextInputController();
  private resultsScroller: Scroller = new Scroller();
  private searchInputFocused: boolean = false;

  aboutToAppear(): void {
    if (this.showSavedPrompts) {
      this.savedPromptsStore.configure(this.model);
    }
  }

  aboutToDisappear(): void {
    this.setSearchInputFocused(false);
  }

  private setSearchInputFocused(focused: boolean): void {
    if (this.searchInputFocused === focused) return;
    this.searchInputFocused = focused;
    if (focused) this.env.enterTextInput();
    else this.env.leaveTextInput();
  }

  @Monitor('model', 'model.connected', 'model.demo', 'model.profile')
  onModelChanged(): void {
    if (this.showSavedPrompts) {
      this.savedPromptsStore.configure(this.model);
    }
  }

  private sessionInputs(): QuickSessionInput[] {
    const rows = this.model.directoryReady && this.model.directorySessions.length
      ? this.model.directorySessions
      : this.model.sessions;
    const inputs: QuickSessionInput[] = [];
    for (const row of rows) {
      if (row.kind !== 'session') continue;
      const data = row.data();
      if (Wire.bool(data, 'archived') || Wire.bool(data, 'assistant') || Wire.bool(data, 'hidden_by_directory')) continue;
      const rawState = row.state || Wire.text(data, 'status');
      const state = Wire.bool(data, 'needs_you') || rawState === 'needs_you' || rawState === 'blocked'
        ? 'needs_you'
        : Wire.bool(data, 'working') || rawState === 'working' || rawState === 'running'
          ? 'working'
          : rawState === 'done' || rawState === 'unread' || Wire.bool(data, 'unread')
            ? 'unread'
            : 'idle';
      const machineName = this.model.machineName(row.machine) || row.machine;
      const branch = Wire.text(data, 'git_branch') || Wire.text(data, 'branch');
      const cwd = Wire.text(data, 'cwd');
      const subtitleParts = [machineName, branch].filter((part: string) => !!part);
      const preferHerdr = this.model.directoryOwnerFor(row)?.useHerdrTabName ?? this.model.useHerdrTabName;
      inputs.push({
        id: row.id,
        key: row.key(),
        title: row.title || tr('agent_untitled'),
        herdrTabName: herdrTabName(data),
        preferHerdrTabName: preferHerdr,
        subtitle: subtitleParts.join(' · '),
        machineName: machineName,
        state: state,
        keywords: [row.machine, branch, cwd, Wire.text(data, 'launcher'), Wire.text(data, 'model')]
          .filter((part: string) => !!part),
        data: data
      });
    }
    return inputs;
  }

  private paletteLabels(): QuickCommandLabels {
    return {
      mainConversation: tr('main_chat'),
      agents: tr('agents'),
      inbox: tr('inbox'),
      todos: tr('todos'),
      knowledge: tr('knowledge'),
      health: tr('phone_drawer_health'),
      machines: tr('machines'),
      resources: tr('resources'),
      settings: tr('settings'),
      toggleWorkbench: tr('quick_palette_toggle_workbench'),
      workbenchCode: tr('quick_palette_code_tab'),
      workbenchMachines: tr('quick_palette_machines_tab'),
      openXiaoYi: tr('phone_xiaoyi'),
      openTokenUsage: tr('token_usage_title'),
      toggleTheme: tr('quick_palette_toggle_theme'),
      liveViewPreview: tr('quick_palette_liveview_preview'),
      starredMessages: tr('starred_messages'),
      archivedChats: tr('archived_chats'),
      exportChat: tr('export_chat'),
      standingAuth: tr('standing_auth_title'),
      fullSearch: tr('assistant_full_search_title'),
      allChats: tr('flow_all_chats'),
      openSpaces: tr('spaces_title'),
      openDirections: tr('directions_title'),
      openNotifications: tr('inbox_history_palette_title'),
      openPushIntercepts: tr('push_intercepts_title'),
      openOwnerApproval: tr('owner_approval_title'),
      openStorageMap: tr('storage_map_title'),
      openSavedPrompts: tr('saved_prompts_title'),
      needsYou: tr('needs_you'),
      working: tr('working'),
      unread: tr('agent_group_unread'),
      idle: tr('idle'),
      untitledAgent: tr('agent_untitled')
    };
  }

  @Computed get groups(): QuickCommandGroup[] {
    return buildQuickCommandGroups(this.query, this.sessionInputs(), {
      useHerdrTabName: this.model.useHerdrTabName,
      inboxVisible: this.model.inboxPageVisible(),
      todosVisible: this.model.todosPageVisible(),
      knowledgeVisible: this.model.knowledgePageVisible(),
      showWorkbench: this.showWorkbench,
      showLiveView: this.showLiveView,
      showStarred: starredStore.isOffered(this.model),
      showArchived: this.model.connected,
      showExportChat: this.showExportChat,
      showStandingAuth: this.model.connected,
      showFullSearch: this.model.connected,
      showAllChats: this.model.connected,
      showSpaces: this.model.connected,
      showDirections: this.model.connected,
      showNotifications: this.model.connected || this.model.demo,
      showPushIntercepts: this.model.connected,
      showOwnerApproval: this.model.connected,
      showStorageMap: this.model.connected || this.model.machines.length > 0,
      showSavedPrompts: this.showSavedPrompts,
      savedPrompts: this.visiblePrompts,
      showShortcuts: this.showShortcuts,
      isDark: this.env.dark,
      labels: this.paletteLabels()
    });
  }

  private categoryTitle(category: QuickCommandCategory): string {
    if (category === 'agents') return tr('quick_palette_agents');
    if (category === 'workspaces') return tr('quick_palette_workspaces');
    if (category === 'prompts') return tr('quick_palette_prompts');
    return tr('quick_palette_actions');
  }

  private toneColor(tone: QuickCommandTone): ResourceColor {
    if (tone === 'needs_you') return Colors.needs;
    if (tone === 'working') return Colors.working;
    if (tone === 'unread') return Colors.unread;
    if (tone === 'accent') return Colors.link;
    return Colors.secondary;
  }

  private toneWash(tone: QuickCommandTone): ResourceColor {
    if (tone === 'needs_you') return Colors.needsWash;
    if (tone === 'accent') return Colors.selection;
    if (tone === 'working') return Colors.workingWash;
    if (tone === 'unread') return Colors.unreadWash;
    return Colors.sheetControl;
  }

  private pillTone(tone: QuickCommandTone): PersonaStatusTone {
    if (tone === 'needs_you') return 'needs';
    if (tone === 'working') return 'working';
    if (tone === 'unread') return 'unread';
    return 'neutral';
  }

  private entrySymbol(entry: QuickCommandEntry): Resource {
    if (entry.iconKey === 'persona') return $r('sys.symbol.house');
    if (entry.iconKey === 'agents') return Symbols.agents;
    if (entry.iconKey === 'inbox') return $r('sys.symbol.inbox');
    if (entry.iconKey === 'todos') return $r('sys.symbol.list_checkmark');
    if (entry.iconKey === 'knowledge') return $r('sys.symbol.books_vertical_fill');
    if (entry.iconKey === 'health') return $r('sys.symbol.heart');
    if (entry.iconKey === 'machines') return $r('sys.symbol.matebook_and_phone_fill');
    if (entry.iconKey === 'settings') return Symbols.gear;
    if (entry.iconKey === 'workbench') return Symbols.apps;
    if (entry.iconKey === 'code') return $r('sys.symbol.code');
    if (entry.iconKey === 'xiaoyi') return $r('sys.symbol.wand_and_stars');
    if (entry.iconKey === 'token_usage') return Symbols.health;
    if (entry.iconKey === 'sun') return $r('sys.symbol.sun_max');
    if (entry.iconKey === 'moon') return $r('sys.symbol.moon');
    if (entry.iconKey === 'liveview') return $r('sys.symbol.bell');
    if (entry.iconKey === 'star') return $r('sys.symbol.star_fill');
    if (entry.iconKey === 'archive') return $r('sys.symbol.archivebox');
    if (entry.iconKey === 'export') return $r('sys.symbol.share');
    if (entry.iconKey === 'standing_auth') return $r('sys.symbol.checkmark_shield');
    if (entry.iconKey === 'search') return Symbols.search;
    if (entry.iconKey === 'all_chats') return Symbols.persona;
    if (entry.iconKey === 'spaces') return Symbols.spaces;
    if (entry.iconKey === 'directions') return $r('sys.symbol.pin');
    if (entry.iconKey === 'notifications') return $r('sys.symbol.bell');
    if (entry.iconKey === 'push_intercepts') return $r('sys.symbol.bell_slash');
    if (entry.iconKey === 'owner_approval') return $r('sys.symbol.checkmark_shield');
    if (entry.iconKey === 'storage_map') return $r('sys.symbol.externaldrive');
    if (entry.iconKey === 'prompt') return $r('sys.symbol.doc_text_on_doc_text');
    if (entry.iconKey === 'saved_prompts') return $r('sys.symbol.doc_plaintext');
    return Symbols.agent;
  }

  @Computed get visiblePrompts(): SavedPrompt[] {
    return this.showSavedPrompts ? quickCommandSavedPrompts(
      savedPromptPlacementProjection(this.model.activePrivatePlacements(), this.placementFormFactor),
      this.savedPromptsStore.promptsFor(this.model)) : [];
  }

  private triggerEntry(entry: QuickCommandEntry, draftTarget: string): void {
    if (entry.category === 'prompts') {
      const prompt = this.visiblePrompts.find((item: SavedPrompt) => item.id === entry.promptId);
      if (!prompt || draftTarget !== this.model.composerPlacementTarget()) return;
      if (!this.promptDraftVisible || !this.model.isChat()) {
        if (this.savedPromptsStore.copyPromptText(prompt.text)) this.onClose();
      } else if (!this.model.draftLoading && this.model.canCompose() &&
        this.savedPromptsStore.insertIntoDraft(this.model, prompt.text)) {
        this.onClose();
      }
      return;
    }
    Haptics.selection();
    if (entry.actionId === 'open_saved_prompts') {
      this.searchFieldController.stopEditing();
      Motion.run(this.getUIContext(), Motion.sharedElement(this.env.reduceMotion), () => {
        this.savedPromptsOpen = true;
      });
      return;
    }
    this.onSelectEntry(entry);
    this.onClose();
  }

  @Computed get flatEntries(): QuickCommandEntry[] {
    return flattenPaletteEntries(this.groups);
  }

  private effectiveHighlightIndex(): number {
    return clampPaletteHighlightIndex(this.highlightedIndex, this.flatEntries.length);
  }

  private highlightedEntryId(): string {
    const idx = this.effectiveHighlightIndex();
    return idx >= 0 && idx < this.flatEntries.length ? this.flatEntries[idx].id : '';
  }

  private activeSectionCategory(): QuickCommandCategory | null {
    return activePaletteCategory(this.groups, this.effectiveHighlightIndex());
  }

  private scrollHighlightedIntoView(index: number): void {
    if (index < 0) return;
    const estimatedY = Math.max(0, index * 56 - 96);
    try {
      this.resultsScroller.scrollTo({ xOffset: 0, yOffset: estimatedY, animation: !this.env.reduceMotion });
    } catch (_) {}
  }

  private paletteKeyName(event: KeyEvent): string {
    if (event.keyCode === KeyCode.KEYCODE_DPAD_DOWN) return 'arrowdown';
    if (event.keyCode === KeyCode.KEYCODE_DPAD_UP) return 'arrowup';
    if (event.keyCode === KeyCode.KEYCODE_TAB) return 'tab';
    if (event.keyCode === KeyCode.KEYCODE_ENTER || event.keyCode === KeyCode.KEYCODE_NUMPAD_ENTER) return 'enter';
    if (event.keyCode === KeyCode.KEYCODE_ESCAPE) return 'escape';
    return '';
  }

  private handlePaletteKeyEvent(event: KeyEvent): boolean {
    if (event.type !== KeyType.Down) return false;
    const keyName = this.paletteKeyName(event);
    if (!keyName) return false;
    let shift = false;
    try {
      shift = event.getModifierKeyState ? (event.getModifierKeyState(['Shift']) === true) : false;
    } catch (_) {
      shift = false;
    }
    const action = resolvePaletteKeyAction(keyName, shift);
    if (action === 'none') return false;
    const total = this.flatEntries.length;
    if (action === 'move_down' || action === 'move_up') {
      if (total > 0) {
        const next = stepPaletteHighlight(this.effectiveHighlightIndex(), total, action === 'move_down' ? 1 : -1);
        this.highlightedIndex = next;
        Haptics.tick();
        this.scrollHighlightedIntoView(next);
      }
      event.stopPropagation();
      return true;
    }
    if (action === 'next_section' || action === 'prev_section') {
      if (this.groups.length > 0) {
        const next = jumpPaletteSectionIndex(
          this.groups,
          this.effectiveHighlightIndex(),
          undefined,
          action === 'next_section' ? 1 : -1
        );
        if (next >= 0) {
          this.highlightedIndex = next;
          Haptics.selection();
          this.scrollHighlightedIntoView(next);
        }
      }
      event.stopPropagation();
      return true;
    }
    if (action === 'execute') {
      if (this.searchComposing) return false;
      this.executeHighlightedMatch();
      event.stopPropagation();
      return true;
    }
    if (action === 'close') {
      Haptics.tap();
      this.onClose();
      event.stopPropagation();
      return true;
    }
    return false;
  }

  private executeHighlightedMatch(): void {
    const idx = this.effectiveHighlightIndex();
    const target = idx >= 0 && idx < this.flatEntries.length ? this.flatEntries[idx] : this.flatEntries[0];
    if (target) {
      this.triggerEntry(target, this.model.composerPlacementTarget());
    }
  }

  private executeTopMatch(): void {
    this.executeHighlightedMatch();
  }

  @Builder entryLeadingIcon(entry: QuickCommandEntry) {
    Stack({ alignContent: Alignment.Center }) {
      if (entry.category === 'agents') {
        if (entry.tone === 'working') {
          WorkingArcSpinner({ diameter: 16, tint: Colors.working, surface: Color.Transparent, showCoreDot: true })
        } else if (entry.tone === 'needs_you') {
          NeedsYouPulseDot({ dotSize: 9, tint: Colors.needs, surface: Colors.sheetCard, bordered: false })
        } else {
          SymbolGlyph(this.entrySymbol(entry))
            .fontSize('15vp')
            .fontColor([this.toneColor(entry.tone)])
        }
      } else {
        SymbolGlyph(this.entrySymbol(entry))
          .fontSize('15vp')
          .fontColor([entry.iconKey === 'xiaoyi' ? Colors.ai : this.toneColor(entry.tone)])
          .symbolEffect(new PulseSymbolEffect(), !this.env.reduceMotion && entry.iconKey === 'xiaoyi')
      }
    }
    .width(32)
    .height(32)
    .borderRadius(Tokens.radiusControl)
    .backgroundColor(entry.iconKey === 'xiaoyi' ? Colors.aiWash : this.toneWash(entry.tone))
    .flexShrink(0)
  }

  @Builder sectionJumpBar() {
    if (this.groups.length > 1) {
      Scroll() {
        Row({ space: Tokens.spaceSm }) {
          ForEach(this.groups, (group: QuickCommandGroup) => {
            Button({ type: ButtonType.Capsule }) {
              Row({ space: Tokens.spaceXs }) {
                Text(this.categoryTitle(group.category))
                  .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('label'))
                  .maxFontScale(Tokens.typeMaxScale('label'))
                  .fontWeight(this.activeSectionCategory() === group.category ? 600 : FontWeight.Medium)
                  .fontColor(this.activeSectionCategory() === group.category ? Colors.link : Colors.secondary)
                  .maxLines(1)
                Text(String(group.entries.length))
                  .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('badge'))
                  .maxFontScale(Tokens.typeMaxScale('badge'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(this.activeSectionCategory() === group.category ? Colors.link : Colors.tertiary)
                  .maxLines(1)
              }
              .alignItems(VerticalAlign.Center)
            }
            .constraintSize({ minHeight: 30 })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .responseRegion(ButtonStyles.barTouchRegion(30))
            .backgroundColor(this.activeSectionCategory() === group.category ? Colors.selection : Colors.sheetControl)
            .border({
              width: PhoneStyle.surfaceEdgeWidth(0.5),
              color: this.activeSectionCategory() === group.category ? Colors.link : Colors.hairlineGlass,
              radius: Tokens.radiusCapsule
            })
            .accessibilitySelected(this.activeSectionCategory() === group.category)
            .onClick(() => {
              const targetIdx = jumpPaletteSectionIndex(this.groups, this.effectiveHighlightIndex(), group.category);
              if (targetIdx >= 0) {
                this.highlightedIndex = targetIdx;
                Haptics.tick();
                this.scrollHighlightedIntoView(targetIdx);
              }
            })
            .id('quick.palette.section.' + group.category)
          }, (group: QuickCommandGroup) => group.category + ':' + String(group.entries.length) + ':' + (this.activeSectionCategory() === group.category ? '1' : '0'))
        }
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
      .id('quick.palette.sections')
    }
  }

  @Builder entryRow(entry: QuickCommandEntry, draftTarget: string) {
    Button({ type: ButtonType.Normal }) {
      Row({ space: Tokens.spaceM }) {
        if (this.highlightedEntryId() === entry.id) {
          Row()
            .width(3)
            .height(24)
            .borderRadius(2)
            .backgroundColor(Colors.link)
            .flexShrink(0)
        }
        this.entryLeadingIcon(entry)
        Column({ space: Tokens.spaceXxs }) {
          Text(entry.title)
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontWeight(entry.tone === 'needs_you' || this.highlightedEntryId() === entry.id ? 600 : FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          if (entry.subtitle) {
            Text(entry.subtitle)
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.secondary)
              .maxLines(1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
          }
        }.layoutWeight(1).alignItems(HorizontalAlign.Start)

        if (entry.badge) {
          PersonaStatusPill({ tone: this.pillTone(entry.tone), label: entry.badge })
        }
        if (this.highlightedEntryId() === entry.id && this.showShortcuts) {
          Text('↵')
            .fontSize(Tokens.cappedFontVp('label', this.env.fontScale, this.env.isCompactSlab))
            .fontFamily('monospace')
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .padding({ left: 6, right: 6, top: 2, bottom: 2 })
            .backgroundColor(Colors.sheetControl)
            .borderRadius(Tokens.radiusBadge)
            .flexShrink(0)
            .id('quick.palette.enter_hint')
        } else if (entry.category !== 'actions' && entry.category !== 'prompts') {
          SymbolGlyph(Symbols.expand)
            .fontSize(Tokens.cappedFontVp('label', this.env.fontScale, this.env.isCompactSlab))
            .fontColor([Colors.tertiary])
            .flexShrink(0)
        }
      }
      .width('100%')
      .constraintSize({ minHeight: entry.subtitle ? 54 : 46 })
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(0)
    .backgroundColor(
      this.pressedEntryId === entry.id
        ? Colors.pressOverlay
        : this.highlightedEntryId() === entry.id
          ? Colors.selection
          : Color.Transparent
    )
    .accessibilitySelected(this.highlightedEntryId() === entry.id)
    .onTouch((event: TouchEvent) => {
      if (event.type === TouchType.Down) this.pressedEntryId = entry.id;
      else if (event.type === TouchType.Up || event.type === TouchType.Cancel) {
        if (this.pressedEntryId === entry.id) this.pressedEntryId = '';
      }
    })
    .onClick(() => this.triggerEntry(entry, draftTarget))
    .id('quick.palette.item.' + entry.id)
  }

  build() {
    if (this.savedPromptsOpen) {
      Column() {
        SavedPromptsSheet({
          model: this.model,
          leadingMark: 'navigationBack',
          canInsertToChat: this.model.isChat(),
          onInsertPrompt: () => {
            this.savedPromptsOpen = false;
            this.onClose();
          },
          onClose: () => {
            Motion.run(this.getUIContext(), Motion.sharedElement(this.env.reduceMotion), () => {
              this.savedPromptsOpen = false;
            });
          }
        })
      }
      .width('100%')
      .height('100%')
      .geometryTransition(Motion.geometryId('quick.saved_prompts', 'surface', this.env.reduceMotion))
    } else {
      Column({ space: Tokens.spaceM }) {
      PersonaSheetHeader({
        title: tr('quick_palette_title'),
        trailingShortcut: this.showShortcuts ? '⌘K' : '',
        closeIdentity: 'quick.palette.close',
        onClose: () => this.onClose()
      })

      Row({ space: Tokens.spaceS }) {
        SymbolGlyph(Symbols.search)
          .fontSize(Tokens.cappedFontVp('bodyUi', this.env.fontScale, this.env.isCompactSlab))
          .fontColor([Colors.secondary])
          .flexShrink(0)
        TextInput({ text: this.query, controller: this.searchFieldController, placeholder: tr('quick_palette_placeholder') })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar - Tokens.spaceSm })
          .fontSize(Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .placeholderFont({ size: Tokens.cappedFontVp('secondary', this.env.fontScale, this.env.isCompactSlab) })
          .fontColor(Colors.ink)
          .placeholderColor(Colors.secondary)
          .backgroundColor(Color.Transparent)
          .padding({ left: 0, right: 0, top: 6, bottom: 6 })
          .enterKeyType(EnterKeyType.Go)
          .defaultFocus(this.autoFocus)
          .onFocus(() => { this.setSearchInputFocused(true); })
          .onBlur(() => { this.searchComposing = false; this.setSearchInputFocused(false); })
          .onWillChange((change: EditableTextChangeValue): boolean => {
            this.searchComposing = !!change.previewText?.value;
            return true;
          })
          .onChange((value: string, preview?: PreviewText) => {
            this.searchComposing = !!preview?.value;
            this.query = value;
            this.highlightedIndex = 0;
            try { this.resultsScroller.scrollEdge(Edge.Top); } catch (_) {}
          })
          .onKeyPreIme((event: KeyEvent): boolean => this.handlePaletteKeyEvent(event))
          .onSubmit(() => { if (!this.searchComposing) this.executeHighlightedMatch(); })
          .id('quick.palette.search')
        if (this.query.length > 0) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph($r('sys.symbol.xmark')).fontSize(Tokens.cappedFontVp('badge', this.env.fontScale, this.env.isCompactSlab)).fontColor([Colors.secondary])
          }
          .width(26)
          .height(26)
          .padding(0)
          .responseRegion({ x: -9, y: -9, width: Tokens.controlBar, height: Tokens.controlBar })
          .backgroundColor(Colors.sheetControl)
          .accessibilityText(tr('clear'))
          .onClick(() => {
            Haptics.tap();
            this.query = '';
            this.highlightedIndex = 0;
          })
          .id('quick.palette.clear')
        }
      }
      .width('calc(100% - 32vp)')
      .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .backgroundColor(Colors.sheetCard)
      .borderRadius(Tokens.radiusSheetCard)
      .border({
        width: PhoneStyle.surfaceEdgeWidth(0.5),
        color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
        radius: Tokens.radiusSheetCard
      })
      .shadow(PhoneStyle.cardElevation(this.env.dark))

      this.sectionJumpBar()

      if (this.groups.length === 0) {
        Column({ space: Tokens.spaceS }) {
          SymbolGlyph(Symbols.search).fontSize('26vp').fontColor([Colors.tertiary])
          Text(tr('quick_palette_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .id('quick.palette.empty')
      } else {
        Scroll(this.resultsScroller) {
          Column({ space: Tokens.spaceM }) {
            ForEach(this.groups, (group: QuickCommandGroup) => {
              Column({ space: Tokens.spaceSm }) {
                PersonaSectionLabel({ text: this.categoryTitle(group.category), trailing: String(group.entries.length) })

                Column() {
                  ForEach(group.entries.slice(), (entry: QuickCommandEntry, index: number) => {
                    if (index > 0) {
                      Divider().strokeWidth(Tokens.divider).color(Colors.divider).margin({ left: 56 })
                    }
                    this.entryRow(entry, this.model.composerPlacementTarget())
                  }, (entry: QuickCommandEntry) => entry.id + ':' + entry.title + ':' + entry.subtitle + ':' + entry.badge + ':' +
                    entry.iconKey + ':' + (this.highlightedEntryId() === entry.id ? '1' : '0') + ':' +
                    (entry.category === 'prompts' ? this.model.composerPlacementTarget() : ''))
                }
                .width('100%')
                .backgroundColor(Colors.sheetCard)
                .borderRadius(PhoneStyle.cardRadius)
                .border({
                  width: PhoneStyle.surfaceEdgeWidth(0.5),
                  color: this.env.dark ? Colors.hairlineGlass : PhoneStyle.cardBorder(this.env.dark),
                  radius: PhoneStyle.cardRadius
                })
                .shadow(PhoneStyle.cardElevation(this.env.dark))
                .clip(true)
              }.width('100%').alignItems(HorizontalAlign.Start)
            }, (group: QuickCommandGroup) => group.category + ':' + this.highlightedEntryId() + ':' + group.entries.map((entry: QuickCommandEntry) => entry.id + '|' + entry.title + '|' + entry.badge).join(','))
          }
          .width('100%')
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: 40 })
        }
        .width('100%')
        .layoutWeight(1)
        .align(Alignment.TopStart)
        .scrollBar(BarState.Off)
        .onScrollStart(() => this.searchFieldController.stopEditing())
        .animation(Motion.state(this.env.reduceMotion))
      }

      if (this.showShortcuts) {
        Text(tr('workstation_palette_hint'))
          .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('badge'))
          .maxFontScale(Tokens.typeMaxScale('badge'))
          .fontColor(Colors.secondary)
          .padding({ left: Tokens.spaceL, right: Tokens.spaceL, bottom: Tokens.spaceM })
          .maxLines(1)
          .id('quick.palette.hint')
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .onKeyEvent((event: KeyEvent) => { this.handlePaletteKeyEvent(event); })
    .geometryTransition(Motion.geometryId('quick.saved_prompts', 'surface', this.env.reduceMotion))
    .id('quick.palette.sheet')
    }
  }
}
