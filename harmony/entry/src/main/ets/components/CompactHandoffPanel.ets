import { util } from '@kit.ArkTS';
import { Colors } from '../design/Colors';
import { ButtonStyles, SelectStyles } from '../design/Controls';
import { tr, trError } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import { HttpFailure } from '../platform/HubTransport';
import type { ClientModel } from '../models/ClientModel';
import { Wire } from '../models/Wire';
import type { JsonObject } from '../core/Domain';
import type { EngineSwitchContext } from '../core/EngineSwitch';
import { otherEngineName } from '../core/AssistantModelSwitchLogic';
import { collaborationRoleLabel } from '../core/CollaborationRoles';
import type { CollaborationRole } from '../core/CollaborationRoles';
import type { HandoffAction, HandoffSourceRange, TodoHandoff, TodoHandoffBudget } from '../core/TodoHandoff';
import {
  decodeHandoffRangePage, decodeTodoHandoff, findTodoHandoff, handoffActionBody, handoffRangePath, todoHandoffPath
} from '../core/TodoHandoff';
import { Disclosure } from './Disclosure';

interface HandoffChoice {
  id: string;
  label: string;
}

function failureText(error: Object): string {
  if (error instanceof HttpFailure) return error.userMessage || trError(error.code);
  return tr('failed');
}

@ComponentV2
export struct HandoffActions {
  @Require @Param model: ClientModel;
  @Require @Param todo: string;
  @Param machine: string = '';
  @Require @Param current: () => boolean;
  @Local private action: HandoffAction | undefined = undefined;
  @Local private engines: HandoffChoice[] = [];
  @Local private picked: HandoffChoice | undefined = undefined;
  @Local private asking: boolean = false;
  @Local private engineLoading: boolean = false;
  @Local private preview: string = '';
  @Local private receipt: TodoHandoff | undefined = undefined;
  @Local private failure: string = '';
  private operation: string = '';
  private mounted: boolean = false;

  aboutToAppear(): void { this.mounted = true; }
  aboutToDisappear(): void { this.mounted = false; }

  private choices(): HandoffChoice[] {
    if (this.action !== 'role') return this.engines;
    return (this.model.collaborationRoleCatalog?.roles ?? []).map((role: CollaborationRole): HandoffChoice => ({
      id: role.id, label: '@' + role.id,
    }));
  }

  private options(): SelectOption[] {
    return this.choices().map((choice: HandoffChoice): SelectOption => ({ value: choice.label }));
  }

  private admit(): () => boolean {
    const model = this.model, scope = model.scope(), generation = model.connectionGeneration(), target = model.target();
    const todo = this.todo, machine = this.machine;
    return (): boolean => this.mounted && this.current() && model === this.model && model.connected &&
      model.owns(generation, scope) && model.target() === target && model.chatCollaborationRolesEnabled() &&
      this.todo === todo && this.machine === machine;
  }

  private async choose(action: HandoffAction): Promise<void> {
    const valid = this.admit();
    if (!valid() || this.asking || this.engineLoading) return;
    this.action = action;
    this.setTarget(undefined);
    if (action === 'role') {
      await this.model.loadCollaborationRoles();
      return;
    }
    this.engineLoading = true;
    this.engines = [];
    try {
      const data = await this.model.repo().call('/api/v1/machines/' + encodeURIComponent(this.machine) + '/launchers?purpose=agent.new',
        'GET', {}, '', valid);
      if (!valid()) return;
      this.engines = Wire.rows(data, 'launchers').filter((row: Record<string, Object>) =>
        !!Wire.text(row, 'name') && !Object.keys(Wire.object(row, 'block')).length)
        .map((row: Record<string, Object>): HandoffChoice => ({
          id: Wire.text(row, 'name'), label: Wire.text(row, 'display_name') || Wire.text(row, 'name'),
        }));
    } catch (error) {
      if (valid()) this.failure = failureText(error as Object);
    } finally {
      if (valid()) this.engineLoading = false;
    }
  }

  private setTarget(value: HandoffChoice | undefined): void {
    this.picked = value;
    this.preview = '';
    this.receipt = undefined;
    this.operation = '';
    this.failure = '';
  }

  private async submit(): Promise<void> {
    const valid = this.admit(), action = this.action, picked = this.picked;
    if (!valid() || !action || !picked || this.asking) return;
    const preview = !this.preview;
    this.operation = this.operation || util.generateRandomUUID().toLowerCase();
    const body = handoffActionBody(action, picked.id, this.machine, this.operation, preview);
    this.asking = true;
    this.failure = '';
    try {
      const path = todoHandoffPath(this.todo);
      if (this.receipt?.deliveryStatus === 'unknown' || this.receipt?.deliveryStatus === 'pending') {
        const receiptId = this.receipt.id;
        // todoHandoffPath already returns the plural /tasks/{id}/handoffs twin (and the legacy
        // singular /todos/{id}/handoff is handled by the repository fallback); appending 's' here
        // produced /handoffss and broke pending/unknown receipt refresh (#34278 W1b).
        const records = await this.model.repo().call(path, 'GET', {}, '', valid);
        if (valid()) {
          const updated = findTodoHandoff(records as Object as JsonObject, receiptId);
          if (updated) this.receipt = updated;
          else this.failure = tr('collab_handoff_unavailable');
        }
        return;
      }
      const response = await this.model.repo().call(path, 'POST', body as Object as Record<string, Object>, '',
        valid, false, undefined, false, undefined, undefined, 110000);
      if (!valid()) return;
      const receipt = decodeTodoHandoff(response['handoff'] as Object as JsonObject);
      if (preview) {
        if (receipt?.summary) this.preview = receipt.summary;
        else this.failure = tr('collab_handoff_unavailable');
      } else if (receipt) {
        this.receipt = receipt;
      } else {
        this.failure = tr('collab_handoff_unknown');
      }
    } catch (error) {
      if (!valid()) return;
      if (error instanceof HttpFailure && !preview) {
        const response = Wire.parse(error.rawBody);
        this.receipt = decodeTodoHandoff(response['handoff'] as Object as JsonObject);
        if (this.receipt) return;
      }
      this.failure = failureText(error as Object);
    } finally {
      if (this.mounted) this.asking = false;
    }
  }

  private pickerLoading(): boolean {
    return this.action === 'role' ? this.model.collaborationRoleLoading : this.engineLoading;
  }

  private actionButton(): string {
    if (this.asking) return tr('loading');
    if (this.receipt?.deliveryStatus === 'unknown' || this.receipt?.deliveryStatus === 'pending') return tr('collab_handoff_check');
    if (this.preview) return tr(this.action === 'role' ? 'collab_handoff_rerun_confirm' : 'collab_handoff_switch_confirm');
    return tr('collab_handoff_preview');
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.receipt?.deliveryStatus !== 'accepted' && this.receipt?.deliveryStatus !== 'pending' && this.receipt?.deliveryStatus !== 'unknown') {
        Button(tr('collab_handoff_rerun'))
          .attributeModifier(ButtonStyles.secondary)
          .enabled(this.model.connected && !this.asking && !this.pickerLoading())
          .accessibilitySelected(this.action === 'role')
          .onClick(() => { void this.choose('role'); })
        if (this.machine) {
          Button(tr('collab_handoff_switch'))
            .attributeModifier(ButtonStyles.secondary)
            .enabled(this.model.connected && !this.asking && !this.pickerLoading())
            .accessibilitySelected(this.action === 'engine')
            .onClick(() => { void this.choose('engine'); })
        }
      }
      if (this.action && this.receipt?.deliveryStatus !== 'accepted') {
        if (this.pickerLoading()) {
          HandoffText({ value: tr('loading') })
        } else if (this.choices().length) {
          Select(this.options())
            .attributeModifier(SelectStyles.inline)
            .value(this.picked?.label || tr(this.action === 'role' ? 'collab_handoff_pick_role' : 'collab_handoff_pick_engine'))
            .enabled(!this.asking && this.receipt?.deliveryStatus !== 'unknown' && this.receipt?.deliveryStatus !== 'pending')
            .onSelect((index: number) => this.setTarget(this.choices()[index]))
        } else if (!this.failure) {
          HandoffText({ value: tr('collab_handoff_no_targets') })
        }
        if (this.preview && !this.receipt) {
          HandoffText({ value: this.preview, selectable: true })
        }
        if (this.picked && this.receipt?.deliveryStatus !== 'rejected') {
          Button(this.actionButton())
            .attributeModifier(ButtonStyles.primary)
            .enabled(this.model.connected && !this.asking)
            .onClick(() => { void this.submit(); })
        }
      }
      if (this.receipt) HandoffDelivery({ handoff: this.receipt })
      if (this.failure) HandoffText({ value: this.failure, tone: Colors.danger })
    }
    .alignItems(HorizontalAlign.Start)
    .width('100%')
    .id('chat.handoff.actions.' + this.todo)
  }
}

@ComponentV2
export struct HandoffText {
  @Require @Param value: string;
  @Param tone: ResourceColor = Colors.secondary;
  @Param selectable: boolean = false;

  build() {
    Text(this.value)
      .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontColor(this.tone)
      .copyOption(this.selectable ? CopyOptions.LocalDevice : CopyOptions.None)
      .wordBreak(WordBreak.BREAK_WORD)
      .width('100%')
  }
}

@ComponentV2
struct HandoffDelivery {
  @Require @Param handoff: TodoHandoff;

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.handoff.deliveryStatus) {
        HandoffText({
          value: tr('collab_handoff_' + this.handoff.deliveryStatus),
          tone: this.handoff.deliveryStatus === 'rejected' ? Colors.danger : Colors.secondary,
        })
      }
      if (this.handoff.deliveredAt) {
        HandoffText({ value: tr('collab_handoff_delivered_at').replace('{time}', new Date(this.handoff.deliveredAt).toLocaleString()) })
      }
      if (this.handoff.deliveryError) HandoffText({ value: this.handoff.deliveryError, tone: Colors.danger })
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}

@ComponentV2
struct HandoffRange {
  @Require @Param model: ClientModel;
  @Require @Param range: HandoffSourceRange;
  @Require @Param current: () => boolean;
  @Local private open: boolean = false;
  @Local private rows: string[] = [];
  @Local private next: number | undefined = undefined;
  @Local private loading: boolean = false;
  @Local private failure: string = '';
  private mounted: boolean = false;

  aboutToAppear(): void { this.mounted = true; this.next = this.range.fromSeq; }
  aboutToDisappear(): void { this.mounted = false; }

  private async load(): Promise<void> {
    const model = this.model, range = this.range, from = this.next, target = model.target();
    const generation = model.connectionGeneration(), scope = model.scope();
    const valid = (): boolean => this.mounted && this.current() && model === this.model && target === model.target() &&
      model.owns(generation, scope) && range === this.range && model.chatCollaborationRolesEnabled();
    if (!valid() || from === undefined || this.loading) return;
    this.loading = true;
    this.failure = '';
    try {
      const raw = await model.repo().call(handoffRangePath(range, from), 'GET', {}, '', valid);
      if (!valid()) return;
      const page = decodeHandoffRangePage(raw as Object as JsonObject, range, from);
      if (!page) {
        this.failure = tr('collab_handoff_unavailable');
        return;
      }
      this.rows = this.rows.concat(page.rows);
      this.next = page.next;
    } catch (error) {
      if (valid()) this.failure = failureText(error as Object);
    } finally {
      if (this.mounted) this.loading = false;
    }
  }

  private label(): string {
    const key = this.range.omitted ? 'collab_handoff_omitted_range' :
      this.range.truncated ? 'collab_handoff_shortened_range' : 'collab_handoff_range';
    return tr(key).replace('{from}', String(this.range.fromSeq)).replace('{to}', String(this.range.toSeq));
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      Disclosure({ open: this.open, label: this.label(), fullWidth: true, onToggle: () => {
        this.open = !this.open;
        if (this.open && !this.rows.length && !this.failure && this.next !== undefined) void this.load();
      } })
      if (this.open) {
        Column({ space: Tokens.spaceXs }) {
          ForEach(this.rows, (row: string) => { HandoffText({ value: row, selectable: true }) },
            (row: string, index: number) => this.range.session + ':' + String(index) + ':' + row)
          if (this.failure) HandoffText({ value: this.failure, tone: Colors.danger })
          else if (this.loading) HandoffText({ value: tr('loading') })
          else if (!this.rows.length && this.next === undefined) HandoffText({ value: tr('collab_handoff_unavailable') })
          if (!this.loading && this.next !== undefined) {
            Button(this.failure ? tr('retry') : tr('load_more'))
              .attributeModifier(ButtonStyles.quiet)
              .onClick(() => { void this.load(); })
          }
        }.padding({ left: Tokens.spaceS }).alignItems(HorizontalAlign.Start)
      }
    }.width('100%').alignItems(HorizontalAlign.Start)
  }
}

@ComponentV2
export struct CompactHandoffPanel {
  @Require @Param model: ClientModel;
  @Require @Param engineSwitch: EngineSwitchContext;
  @Require @Param current: () => boolean;
  @Param canAct: boolean = false;
  @Local private handoff: TodoHandoff | undefined = undefined;
  @Local private loading: boolean = false;
  @Local private failure: string = '';
  @Local private rangesOpen: boolean = false;
  private mounted: boolean = false;

  aboutToAppear(): void { this.mounted = true; void this.load(); }
  aboutToDisappear(): void { this.mounted = false; }

  private async load(): Promise<void> {
    const model = this.model, sw = this.engineSwitch, target = model.target();
    const generation = model.connectionGeneration(), scope = model.scope();
    const valid = (): boolean => this.mounted && this.current() && model === this.model && target === model.target() &&
      model.owns(generation, scope) && sw === this.engineSwitch && model.chatCollaborationRolesEnabled();
    if (!sw.todoId || !sw.handoffId || !valid() || this.loading) return;
    this.failure = '';
    this.loading = true;
    try {
      const data = await model.repo().call(todoHandoffPath(sw.todoId, 'GET'), 'GET', {}, '', valid);
      if (!valid()) return;
      this.handoff = findTodoHandoff(data as Object as JsonObject, sw.handoffId);
      if (!this.handoff && !sw.text) this.failure = tr('collab_handoff_unavailable');
    } catch (error) {
      if (valid()) this.failure = failureText(error as Object);
    } finally {
      if (this.mounted) this.loading = false;
    }
  }

  private endpoint(engine: string, tier: string, model: string): string {
    const label = tier ? collaborationRoleLabel(tier, '', this.model.collaborationRoleCatalog) : '';
    const name = label ? (label.startsWith('@') ? label : '@' + label) : otherEngineName(engine) || engine;
    return model ? name + ' · ' + model : name;
  }

  private budgetText(budget: TodoHandoffBudget): string {
    return tr('collab_handoff_budget').replace('{kept}', budget.keptTokens.toLocaleString())
      .replace('{limit}', budget.limitTokens.toLocaleString()).replace('{reserved}', budget.reservedTokens.toLocaleString())
      .replace('{omitted}', budget.omittedItems.toLocaleString());
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      HandoffText({ value: tr('collab_handoff_summary') })
      HandoffText({ value: tr('collab_handoff_from').replace('{value}',
        this.endpoint(this.engineSwitch.from, this.handoff?.sourceTier || this.engineSwitch.fromTier || '', this.handoff?.sourceModel || '')) })
      HandoffText({ value: tr('collab_handoff_to').replace('{value}',
        this.endpoint(this.engineSwitch.to, this.handoff?.targetTier || this.engineSwitch.toTier || '', this.handoff?.targetModel || this.engineSwitch.model)) })
      if (this.handoff?.summary || this.engineSwitch.text) {
        HandoffText({ value: this.handoff?.summary || this.engineSwitch.text, tone: Colors.ink, selectable: true })
      }
      if (this.loading) HandoffText({ value: tr('loading') })
      if (this.failure) {
        HandoffText({ value: this.failure, tone: Colors.danger })
        Button(tr('retry')).attributeModifier(ButtonStyles.quiet).onClick(() => { void this.load(); })
      }
      if (this.handoff) {
        HandoffDelivery({ handoff: this.handoff })
        if (this.handoff.budget) HandoffText({ value: this.budgetText(this.handoff.budget) })
        if (this.handoff.sourceRanges.length > 0) {
          Disclosure({ open: this.rangesOpen, label: tr('collab_handoff_ranges'), fullWidth: true,
            onToggle: () => { this.rangesOpen = !this.rangesOpen; } })
          if (this.rangesOpen) {
            ForEach(this.handoff.sourceRanges, (range: HandoffSourceRange) => {
              HandoffRange({ model: this.model, range: range, current: this.current })
            }, (range: HandoffSourceRange, index: number) => range.machine + ':' + range.session + ':' + range.history + ':' + String(index))
          }
        }
      }
      if (this.canAct && this.engineSwitch.todoId) {
        HandoffActions({ model: this.model, todo: this.engineSwitch.todoId,
          machine: this.handoff?.targetMachine || this.model.selected.machine, current: this.current })
      }
    }
    .width('100%')
    .padding(Tokens.inset)
    .backgroundColor(Colors.subtle)
    .border({ width: Tokens.divider, color: Colors.divider, radius: Tokens.radiusControl })
    .alignItems(HorizontalAlign.Start)
    .id('chat.compact_handoff.' + this.engineSwitch.handoffId)
  }
}
