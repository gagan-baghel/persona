import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { toastCenter } from '../models/ToastCenter';
import { TodoWorkspace, TodoWorkspaceItem, todoWorkspaceStatus } from '../models/TodoWorkspace';
import type { TodoDirectionNode } from '../models/TodoWorkspace';
import { TODO_BOARD_SECTION_KEYS } from '../models/TodoBoardWire';
import { Wire } from '../models/Wire';
import {
  buildKanbanBoardData,
  kanbanStatusLabelKey,
  normalizeKanbanStatusKey
} from '../core/TodoKanban';
import type {
  KanbanBoardData,
  KanbanBoardMode,
  KanbanCard,
  KanbanColumn,
  KanbanDirectionOption,
  KanbanTodoLookup
} from '../core/TodoKanban';

/**
 * Task Workspace v2 Kanban Board with dual projection views:
 *   - Status Board: read-only server projection columns (needs_you .. done)
 *   - Directions Board: movable direction columns backed by POST /api/v1/modules/task-workspace/reorganize
 *     with optimistic update, rollback on error, and Undo toast bar.
 */
@ComponentV2
export struct TodoKanbanBoard {
  @Require @Param workspace: TodoWorkspace;
  @Event onOpenTodo: (todo: TodoWorkspaceItem) => void = (_todo: TodoWorkspaceItem): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private paneWidth: number = 360;
  @Local private moveCardTarget: KanbanCard | undefined = undefined;
  @Local private moveSheetOpen: boolean = false;

  @Computed get isCompact(): boolean {
    return this.env.isCompactSlab || Tokens.isCompactWidth(this.paneWidth);
  }

  private columnWidthVp(): number {
    return this.paneWidth >= 700 ? 292 : 264;
  }

  @Computed get cachedBoardData(): KanbanBoardData {
    const visibleOrder = TODO_BOARD_SECTION_KEYS.slice(0, 8);
    const dirLabels = new Map<string, string>();
    for (const d of this.workspace.directions as TodoDirectionNode[]) {
      if (d.id) dirLabels.set(d.id, d.name || d.id);
    }
    const scoped = this.workspace.scopedItems();
    const allowedIds = this.workspace.scopeFilter === 'all' ? undefined : this.workspace.scopedTodoIdSet();
    const lookups: KanbanTodoLookup[] = scoped.map((item: TodoWorkspaceItem): KanbanTodoLookup => {
      const rawStatus = item.hubView?.section || todoWorkspaceStatus(item, this.workspace.sessions);
      return {
        id: item.id,
        title: item.title,
        notes: item.notes,
        done: item.isDone(),
        statusKey: normalizeKanbanStatusKey(rawStatus, visibleOrder),
        directionId: item.effectiveDirectionId || item.directionId || '',
        directionName: item.effectiveDirectionName || '',
        partOf: item.partOf || '',
        priority: item.priority || '',
        dueLabel: item.dueDate || (item.dueAt ? item.dueAt.slice(0, 10) : ''),
        updatedAt: item.updatedAt || '',
        hasPendingDecision: !item.isDone() && !!Wire.text(item.ask, 'verdict') && !!Wire.text(item.ask, 'asked_at')
      };
    });
    return buildKanbanBoardData(
      this.workspace.boardProjection as Object | undefined,
      visibleOrder,
      lookups,
      dirLabels,
      this.workspace.boardOptimisticMoves,
      tr('kanban_unassigned'),
      (key: string): string => tr(kanbanStatusLabelKey(key)),
      allowedIds
    );
  }

  private cardRenderKey(card: KanbanCard): string {
    return card.id + ':' + card.statusKey + ':' + card.directionId + ':' + card.title + ':' +
      (card.hasPendingDecision ? '1' : '0') + ':' + String(card.childDone) + '/' + String(card.childTotal) + ':' +
      card.dueLabel + ':' + card.notesPreview;
  }

  private columnRenderKey(col: KanbanColumn): string {
    const digest = col.cards.map((c: KanbanCard) => this.cardRenderKey(c)).join('|');
    return col.key + ':' + String(col.visibleCount) + ':' + String(col.doneCount) + ':' +
      (col.isStatus ? 's' : 'd') + ':' + digest;
  }

  private statusDotColor(key: string): ResourceColor {
    if (key === TODO_BOARD_SECTION_KEYS[0]) return Colors.needsMark;
    if (key === TODO_BOARD_SECTION_KEYS[3]) return Colors.ai;
    if (key === TODO_BOARD_SECTION_KEYS[2] || key === TODO_BOARD_SECTION_KEYS[7]) return Colors.positive;
    if (key === TODO_BOARD_SECTION_KEYS[4] || key === TODO_BOARD_SECTION_KEYS[1]) return Colors.workingMark;
    return Colors.secondary;
  }

  private openCard(card: KanbanCard): void {
    const item = this.workspace.items.find((t: TodoWorkspaceItem) => t.id === card.id);
    if (!item) return;
    Haptics.selection();
    this.onOpenTodo(item);
  }

  private async applyMove(card: KanbanCard, option: KanbanDirectionOption): Promise<void> {
    this.moveSheetOpen = false;
    this.moveCardTarget = undefined;
    if (card.directionId === option.directionId) return;
    Haptics.selection();
    const ok = await this.workspace.reorganizeTodoDirection(card.id, option.directionId, option.label, true);
    if (ok) {
      Haptics.success();
      toastCenter.success(
        tr('kanban_moved_toast')
          .replace('{title}', card.title)
          .replace('{direction}', option.label)
      );
    } else {
      Haptics.error();
      toastCenter.error(tr('kanban_move_failed'));
    }
  }

  private async handleUndoMove(): Promise<void> {
    Haptics.selection();
    const ok = await this.workspace.undoReorganizeDirection(tr('kanban_unassigned'));
    if (ok) {
      toastCenter.success(tr('kanban_undone_toast'));
    } else {
      toastCenter.error(tr('kanban_move_failed'));
    }
  }

  @Builder boardToolbar() {
    Column({ space: Tokens.spaceXs }) {
      Flex({
        wrap: FlexWrap.Wrap,
        justifyContent: FlexAlign.SpaceBetween,
        alignItems: ItemAlign.Center,
        alignContent: FlexAlign.Center,
        space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) }
      }) {
        Row({ space: 2 }) {
          ForEach(['status', 'directions'], (mode: KanbanBoardMode) => {
            Button({ type: ButtonType.Capsule }) {
              Text(tr(mode === 'status' ? 'kanban_submode_status' : 'kanban_submode_directions'))
                .fontSize(Tokens.typeSize('caption', this.isCompact))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontWeight(this.workspace.boardSubMode === mode ? FontWeight.Bold : FontWeight.Medium)
                .fontColor(this.workspace.boardSubMode === mode ? Colors.ink : Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .backgroundColor(this.workspace.boardSubMode === mode ? Colors.surface : Color.Transparent)
            .accessibilitySelected(this.workspace.boardSubMode === mode)
            .onClick(() => {
              Haptics.selection();
              this.workspace.setBoardSubMode(mode);
            })
            .id('kanban.submode.' + mode)
          }, (mode: KanbanBoardMode) => mode)
        }
        .padding(2)
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusCapsule)

        Row({ space: Tokens.spaceS }) {
          Button(tr('kanban_stale_filter'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(this.workspace.boardStaleOnly ? FontWeight.Bold : FontWeight.Medium)
            .fontColor(this.workspace.boardStaleOnly ? Colors.working : Colors.secondary)
            .backgroundColor(this.workspace.boardStaleOnly ? Colors.workingWash : Colors.control)
            .onClick(() => {
              Haptics.selection();
              this.workspace.setBoardStaleOnly(!this.workspace.boardStaleOnly);
            })
            .id('kanban.filter.stale')

          Button({ type: ButtonType.Circle }) {
            if (this.workspace.boardLoading) {
              LoadingProgress().width(16).height(16).color(Colors.link)
            } else {
              SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink])
            }
          }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .backgroundColor(Colors.control)
          .accessibilityText(tr('refresh'))
          .onClick(() => {
            Haptics.tap();
            this.workspace.refreshBoard().catch(() => undefined);
          })
          .id('kanban.refresh')
        }
        .alignItems(VerticalAlign.Center)
      }
      .width('100%')

      Text(tr(this.workspace.boardSubMode === 'status' ? 'kanban_status_readonly_hint' : 'kanban_directions_move_hint'))
        .fontSize(Tokens.typeSize('label', this.isCompact))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .width('100%')
    }
    .width('100%')
    .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceS, bottom: Tokens.spaceS })
  }

  @Builder cardView(card: KanbanCard, allowMove: boolean) {
    Column({ space: Tokens.spaceXs }) {
      Row({ space: Tokens.spaceXs }) {
        Circle()
          .width(8)
          .height(8)
          .fill(this.statusDotColor(card.statusKey))
          .flexShrink(0)
        Text(card.title)
          .fontSize(Tokens.typeSize('secondary', this.isCompact))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
      }
      .width('100%')
      .alignItems(VerticalAlign.Top)

      if (card.notesPreview) {
        Text(card.notesPreview)
          .fontSize(Tokens.typeSize('label', this.isCompact))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .width('100%')
      }

      Row({ space: Tokens.spaceXs }) {
        Flex({
          wrap: FlexWrap.Wrap,
          alignItems: ItemAlign.Center,
          alignContent: FlexAlign.Center,
          space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) }
        }) {
          if (card.hasPendingDecision) {
            PersonaStatusPill({ tone: 'needs', label: tr('kanban_pending_decision_badge') })
          }
          if (card.childTotal > 0) {
            Text(
              tr('kanban_subtasks_progress')
                .replace('{done}', String(card.childDone))
                .replace('{total}', String(card.childTotal))
            )
              .fontSize(Tokens.typeSize('label', this.isCompact))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .fontFeature(Tokens.tabularNumerals)
          }
          if (card.dueLabel) {
            Text(card.dueLabel)
              .fontSize(Tokens.typeSize('label', this.isCompact))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
              .fontFeature(Tokens.tabularNumerals)
          }
        }
        .layoutWeight(1)

        if (allowMove) {
          Button(tr('kanban_move_action'), { type: ButtonType.Capsule })
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .padding({ left: Tokens.spaceS, right: Tokens.spaceS })
            .fontSize(Tokens.typeSize('label', this.isCompact))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.link)
            .backgroundColor(Colors.needsWash)
            .flexShrink(0)
            .enabled(!this.workspace.boardReorganizingId)
            .onClick(() => {
              Haptics.selection();
              this.moveCardTarget = card;
              this.moveSheetOpen = true;
            })
            .id('kanban.card.move.' + card.id)
        }
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .shadow(PhoneStyle.cardElevation(this.env.dark))
    .onClick(() => this.openCard(card))
    .id('kanban.card.' + card.id)
  }

  @Builder columnView(col: KanbanColumn, allowMove: boolean) {
    Column({ space: Tokens.spaceS }) {
      Row({ space: Tokens.spaceXs }) {
        if (col.isStatus) {
          Circle().width(9).height(9).fill(this.statusDotColor(col.statusKey))
        } else {
          SymbolGlyph(col.isUnassigned ? Symbols.inbox : Symbols.spaces)
            .fontSize('14vp')
            .fontColor([col.isUnassigned ? Colors.secondary : Colors.link])
        }
        Text(col.title)
          .fontSize(Tokens.typeSize('cardTitle', this.isCompact))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
        Text(String(col.visibleCount))
          .fontSize(Tokens.typeSize('label', this.isCompact))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.secondary)
          .fontFeature(Tokens.tabularNumerals)
          .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: 2, bottom: 2 })
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCapsule)
      }
      .width('100%')
      .alignItems(VerticalAlign.Center)

      if (!col.isStatus && col.doneCount > 0) {
        Text(tr('kanban_done_count').replace('{count}', String(col.doneCount)))
          .fontSize(Tokens.typeSize('label', this.isCompact))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .fontFeature(Tokens.tabularNumerals)
          .width('100%')
      }

      if (col.cards.length === 0) {
        Column() {
          Text(tr('kanban_empty_column'))
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .padding({ top: Tokens.spaceXl, bottom: Tokens.spaceXl })
        .alignItems(HorizontalAlign.Center)
      } else {
        List({ space: Tokens.spaceS }) {
          ForEach(col.cards, (card: KanbanCard) => {
            ListItem() {
              this.cardView(card, allowMove)
            }
          }, (card: KanbanCard) => this.cardRenderKey(card))
        }
        .width('100%')
        .layoutWeight(1)
        .scrollBar(BarState.Off)
      }
    }
    .width(this.columnWidthVp())
    .height('100%')
    .padding(Tokens.spaceM)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .id('kanban.column.' + col.key)
  }

  @Builder moveDirectionSheet() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('kanban_move_sheet_title'),
        subtitle: this.moveCardTarget?.title || '',
        closeIdentity: 'kanban.move.close',
        showDivider: true,
        onClose: () => {
          this.moveSheetOpen = false;
          this.moveCardTarget = undefined;
        }
      })
      Scroll() {
        Column({ space: Tokens.spaceS }) {
          ForEach(this.cachedBoardData.directionOptions, (opt: KanbanDirectionOption) => {
            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.spaceM }) {
                SymbolGlyph(opt.isUnassigned ? Symbols.inbox : Symbols.spaces)
                  .fontSize('18vp')
                  .fontColor([opt.isUnassigned ? Colors.secondary : Colors.link])
                Text(opt.label)
                  .fontSize(Tokens.typeSize('bodyUi', this.isCompact))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(this.moveCardTarget?.directionId === opt.directionId ? FontWeight.Bold : FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                if (this.moveCardTarget?.directionId === opt.directionId) {
                  SymbolGlyph(Symbols.check).fontSize('16vp').fontColor([Colors.link])
                }
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceL, right: Tokens.spaceL })
              .alignItems(VerticalAlign.Center)
            }
            .width('100%')
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
            .onClick(() => {
              if (this.moveCardTarget) {
                void this.applyMove(this.moveCardTarget, opt);
              }
            })
            .id('kanban.move.option.' + (opt.directionId || 'unassigned'))
          }, (opt: KanbanDirectionOption) => opt.directionId || '__unassigned__')
        }
        .width('100%')
        .padding(Tokens.spaceL)
      }
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
  }

  build() {
    Stack({ alignContent: Alignment.Bottom }) {
      Column({ space: 0 }) {
        this.boardToolbar()

        Scroll() {
          Row({ space: Tokens.spaceM }) {
            ForEach(
              this.workspace.boardSubMode === 'status'
                ? this.cachedBoardData.statusColumns
                : this.cachedBoardData.directionColumns,
              (col: KanbanColumn) => {
                this.columnView(col, this.workspace.boardSubMode === 'directions')
              },
              (col: KanbanColumn) => this.columnRenderKey(col)
            )
          }
          .height('100%')
          .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.spaceXl })
          .alignItems(VerticalAlign.Top)
        }
        .scrollable(ScrollDirection.Horizontal)
        .scrollBar(BarState.Auto)
        .width('100%')
        .layoutWeight(1)
        .id('kanban.columns.scroll')
      }
      .width('100%')
      .height('100%')

      if (this.workspace.boardUndoMove) {
        Row({ space: Tokens.spaceS }) {
          SymbolGlyph(Symbols.check).fontSize('16vp').fontColor([Colors.positive])
          Text(
            tr('kanban_moved_toast')
              .replace('{title}', this.workspace.boardUndoMove!.todoTitle)
              .replace('{direction}', this.workspace.boardUndoMove!.toDirectionLabel)
          )
            .fontSize(Tokens.typeSize('caption', this.isCompact))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.ink)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Button(tr('kanban_undo_action'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
            .constraintSize({ minWidth: Tokens.controlBar, minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('buttonSecondary', this.isCompact))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.link)
            .onClick(() => { void this.handleUndoMove(); })
            .id('kanban.undo.move')
        }
        .width('92%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceS })
        .margin({ bottom: Tokens.spaceM })
        .backgroundColor(Colors.toastSurface)
        .borderRadius(Tokens.radiusSheetCard)
        .shadow(PhoneStyle.cardElevation(this.env.dark))
        .alignItems(VerticalAlign.Center)
        .id('kanban.undo.bar')
      }

      Column().width(0).height(0)
        .bindSheet($$this.moveSheetOpen, this.moveDirectionSheet(), {
          detents: [SheetSize.MEDIUM, SheetSize.LARGE],
          dragBar: true,
          showClose: false,
          backgroundColor: Colors.sheetBackground,
          onDisappear: () => {
            this.moveSheetOpen = false;
            this.moveCardTarget = undefined;
          }
        })
    }
    .width('100%')
    .height('100%')
    .onAreaChange((_old: Area, area: Area) => {
      const w = Number(area.width);
      if (Number.isFinite(w) && w > 0 && Math.abs(w - this.paneWidth) > 0.5) {
        this.paneWidth = w;
      }
    })
    .id('kanban.board.root')
  }
}
