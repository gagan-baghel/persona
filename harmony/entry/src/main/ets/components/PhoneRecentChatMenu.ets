import { SymbolGlyphModifier } from '@kit.ArkUI';
import { afterConversationMove, CONVERSATION_ORDER_UNSUPPORTED, moveConversationIndices, sameConversationOrder } from '../core/ConversationOrder';
import {
  applyPinChangeToSidebarConfig,
  conversationPinsOrthogonal,
  conversationPinsSupported,
  isConversationPinned,
  isDirectionLeader,
  mapConversationPinErrorCode
} from '../core/ConversationPins';
import { Symbols } from '../design/Symbols';
import { tr, trError } from '../design/Strings';
import { ClientModel } from '../models/ClientModel';
import { BoundRow } from '../models/RowBinding';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { GroupOwner } from '../models/AllChatActions';
import { Haptics } from '../platform/Haptics';

export function recentSessionIds(bindings: BoundRow<ResourceRow>[]): string[] {
  return bindings.map((binding: BoundRow<ResourceRow>): string => binding.value.session || binding.value.id);
}

/** Order gestures need the same captured Hub identity, even when group editing is unavailable. */
export function captureConversationOrderOwner(model: ClientModel): GroupOwner | undefined {
  try {
    return new GroupOwner(model);
  } catch (_) {
    return undefined;
  }
}

function ownsOrder(model: ClientModel, owner: GroupOwner | undefined): boolean {
  return !!owner && owner.client === model && owner.active();
}

export function isBackgroundSupervisorChat(model: ClientModel, row: ResourceRow): boolean {
  const bg = Wire.text(Wire.parse(model.sidebarConfig), 'background_supervisor');
  return !!bg && (row.session || row.id) === bg;
}

export function canToggleOrdinaryConversationPin(model: ClientModel, row: ResourceRow): boolean {
  if (!model.connected || model.demo || (model.viewerRole !== undefined && model.viewerRole !== 'full')) return false;
  const sid = (row.session || row.id || '').trim();
  if (!sid || sid.includes('@')) return false;
  const config = Wire.parse(model.sidebarConfig);
  if (!conversationPinsSupported(config)) return false;
  const bg = Wire.text(config, 'background_supervisor');
  if (sid === bg || (sid === model.mainId && (!model.mainMachineId || model.mainMachineId === row.machine))) return false;
  if (!conversationPinsOrthogonal(config) && isDirectionLeader(config, sid)) return false;
  const data = row.readData();
  if (Wire.bool(data, 'archived') || Wire.bool(data, 'deleted') || Wire.bool(data, 'external') ||
    Wire.bool(data, 'is_subagent') || Wire.text(data, 'origin').trim() === 'aside') return false;
  return !model.conversations.some((item: ResourceRow) =>
    (item.session || item.id) === sid && item.machine !== row.machine &&
    (!item.group || item.group === model.profile.id) && (!item.manager || item.manager === model.profile.manager));
}

export async function toggleOrdinaryConversationPin(
  model: ClientModel,
  row: ResourceRow,
  owner: GroupOwner | undefined,
  current: () => boolean
): Promise<boolean> {
  if (!ownsOrder(model, owner) || !current() || !canToggleOrdinaryConversationPin(model, row)) return false;
  const sid = (row.session || row.id || '').trim();
  const config = Wire.parse(model.sidebarConfig);
  const nextPinned = !isConversationPinned(config, sid);
  const manager = owner!.manager;
  const path = '/api/v1/assistant/conversations/' + encodeURIComponent(sid) + '/pin';
  if (model.operationBlocked(path)) {
    toastCenter.error(tr('pending_action'));
    return false;
  }
  Haptics.selection();
  try {
    const repo = owner!.repo;
    const admit = (): boolean => ownsOrder(model, owner) && current();
    if (nextPinned) {
      await repo.pinConversation(sid, manager, admit);
    } else {
      await repo.unpinConversation(sid, manager, admit);
    }
    if (!ownsOrder(model, owner)) return false;
    model.sidebarConfig = JSON.stringify(applyPinChangeToSidebarConfig(Wire.parse(model.sidebarConfig), sid, row.machine, nextPinned));
    toastCenter.success(tr(nextPinned ? 'phone_chat_pinned_ordinary' : 'phone_chat_unpinned_ordinary'));
    model.refreshAssistantSettings().catch(() => {});
    model.refresh().catch(() => {});
    return true;
  } catch (err) {
    if (ownsOrder(model, owner) && current()) {
      Haptics.error();
      const data = err as Object as Record<string, Object>;
      const code = typeof data['code'] === 'string' ? String(data['code']) : (err as Error).message || 'failed';
      const status = typeof data['status'] === 'number' ? Number(data['status']) : 0;
      const key = mapConversationPinErrorCode(code, status, true);
      if (key === 'phone_chat_pins_unavailable' || code === 'configuration_conflict' || status === 409) {
        model.refreshAssistantSettings().catch(() => {});
      }
      toastCenter.error(trError(key));
    }
    return false;
  }
}

export function canReorderRecentChat(model: ClientModel, row: ResourceRow, rowCount: number): boolean {
  const sid = row.session || row.id;
  if (isBackgroundSupervisorChat(model, row) || isConversationPinned(Wire.parse(model.sidebarConfig), sid)) return false;
  return rowCount > 1 || model.conversationOrder.length > 0;
}

export function reportRecentOrderFailure(model: ClientModel): void {
  Haptics.error();
  const msg = model.error === CONVERSATION_ORDER_UNSUPPORTED
    ? tr('conversation_order_unsupported')
    : tr('conversation_order_save_failed').replace('{error}', trError(model.error || 'failed'));
  toastCenter.error(msg);
}

export interface RecentOrderSnapshot {
  readonly ids: string[];
  readonly arranged: string[];
  readonly saved: string[];
}

export async function moveRecentConversation(
  model: ClientModel,
  order: RecentOrderSnapshot,
  from: number,
  to: number,
  owner: GroupOwner,
  current: () => boolean
): Promise<boolean> {
  if (!ownsOrder(model, owner) || !current() || !sameConversationOrder(model.conversationOrder, order.saved)) return false;
  const move = moveConversationIndices(order.ids, from, to);
  const background = Wire.text(Wire.parse(model.sidebarConfig), 'background_supervisor');
  if (!move || move.from === background || move.to === background) return false;
  Haptics.selection();
  const ok = await model.saveConversationOrder(afterConversationMove(order.arranged, order.saved, move.from, move.to));
  if (!ok && ownsOrder(model, owner) && current()) reportRecentOrderFailure(model);
  return ok;
}

export async function stepRecentConversation(
  model: ClientModel,
  bindings: BoundRow<ResourceRow>[],
  row: ResourceRow,
  step: -1 | 1,
  owner: GroupOwner | undefined,
  current: () => boolean
): Promise<void> {
  if (!ownsOrder(model, owner) || !current() || isBackgroundSupervisorChat(model, row)) return;
  const id = row.session || row.id;
  Haptics.selection();
  const ok = await model.stepConversation(id, step, recentSessionIds(bindings));
  if (!ok && ownsOrder(model, owner) && current()) reportRecentOrderFailure(model);
}

export async function resetRecentConversationOrder(
  model: ClientModel,
  owner: GroupOwner | undefined,
  current: () => boolean
): Promise<void> {
  if (!ownsOrder(model, owner) || !current()) return;
  Haptics.tap();
  const before = await model.resetConversationOrder();
  if (!ownsOrder(model, owner) || !current()) return;
  if (!before) {
    reportRecentOrderFailure(model);
    return;
  }
  // Undo is valid only for the empty order produced by this Reset, under the same owner and view.
  toastCenter.success(tr('conversation_order_reset_done'), tr('undo'), () => {
    if (!ownsOrder(model, owner) || !current()) return;
    if (!sameConversationOrder(model.conversationOrder, [])) {
      toastCenter.info(tr('conversation_order_undo_stale'));
      return;
    }
    model.saveConversationOrder(before).then((restored: boolean) => {
      if (!restored && ownsOrder(model, owner) && current()) reportRecentOrderFailure(model);
    }).catch(() => {
      if (ownsOrder(model, owner) && current()) reportRecentOrderFailure(model);
    });
  });
}

@ComponentV2
export struct PhoneRecentChatMenu {
  @Param @Require @Once model: ClientModel;
  @Param @Require @Once row: ResourceRow;
  @Param @Require bindings: BoundRow<ResourceRow>[];
  @Param @Once orderOwner: GroupOwner | undefined = undefined;
  @Param @Require @Once current: () => boolean;

  private orderIndex(): number { return recentSessionIds(this.bindings).indexOf(this.row.session || this.row.id); }
  private isRowPinned(): boolean { return isConversationPinned(Wire.parse(this.model.sidebarConfig), this.row.session || this.row.id); }

  private reset(): void {
    // This predicate belongs to the sidebar. Dismissing this native menu is not a change of target.
    void resetRecentConversationOrder(this.model, this.orderOwner, this.current);
  }

  build() {
    Menu() {
      if (canToggleOrdinaryConversationPin(this.model, this.row)) {
        MenuItem({
          content: tr(this.isRowPinned() ? 'phone_chat_unpin_ordinary' : 'phone_chat_pin_ordinary'),
          symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.pin'))
        })
          .enabled(!!this.orderOwner?.active())
          .onClick(() => { void toggleOrdinaryConversationPin(this.model, this.row, this.orderOwner, this.current); })
          .id(this.isRowPinned() ? 'recent.action.unpin_ordinary' : 'recent.action.pin_ordinary')
      }
      if (!isBackgroundSupervisorChat(this.model, this.row) && !this.isRowPinned()) {
        MenuItem({ content: tr('conversation_order_move_up'), symbolStartIcon: new SymbolGlyphModifier(Symbols.up) })
          .enabled(!!this.orderOwner?.active() && this.orderIndex() > 0)
          .onClick(() => { void stepRecentConversation(this.model, this.bindings, this.row, -1, this.orderOwner, this.current); })
          .id('recent.action.move_up')
        MenuItem({ content: tr('conversation_order_move_down'), symbolStartIcon: new SymbolGlyphModifier(Symbols.down) })
          .enabled(!!this.orderOwner?.active() && this.orderIndex() >= 0 && this.orderIndex() < this.bindings.length - 1)
          .onClick(() => { void stepRecentConversation(this.model, this.bindings, this.row, 1, this.orderOwner, this.current); })
          .id('recent.action.move_down')
      }
      if (!this.isRowPinned() && this.model.conversationOrder.length > 0) {
        MenuItem({ content: tr('conversation_order_reset'), symbolStartIcon: new SymbolGlyphModifier($r('sys.symbol.clock')) })
          .enabled(!!this.orderOwner?.active())
          .onClick(() => this.reset())
          .id('recent.action.reset_order')
      }
    }
  }
}
