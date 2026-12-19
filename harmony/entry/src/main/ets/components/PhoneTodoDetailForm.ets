import { LengthMetrics } from '@kit.ArkUI';
import { AgentCommunicationScopesCard } from './AgentCommunicationScopesCard';
import type { ClientModel } from '../models/ClientModel';
import { PhoneTodoStartSection } from './PhoneTodoStartSection';
import { TodoWorkspace, TodoWorkspaceItem } from '../models/TodoWorkspace';
import { PhoneTodoDetailEditor } from '../models/PhoneTodoDetailEditor';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { PhoneStyle } from '../design/PhoneStyle';
import { Colors } from '../design/Colors';
import { Motion } from '../design/Motion';
import { Haptics } from '../platform/Haptics';
import { nativeEnvironment } from '../platform/NativeEnvironment';
import { phoneWhenText } from '../core/PhoneDate';
import type { CardDeliverableLink } from '../core/CardLinks';
import { extractTodoDetailDeliverables } from '../core/CardLinks';
import { CardLinksView } from './CardLinksView';
import { MarkdownText } from './MarkdownText';
import { NeedsYouPulseDot, WorkingArcSpinner } from './StatusMotionMarks';
import type { AutoReviewProjection, AutoReviewSemanticTone } from '../core/CrossModelReview';
import { projectAutoReviewView } from '../core/CrossModelReview';
import type { ExternalEntityDisplayInfo } from '../core/InboxSuggestionErrors';

@ComponentV2
export struct PhoneTodoDetailForm {
  @Require @Param workspace: TodoWorkspace;
  @Require @Param editor: PhoneTodoDetailEditor;
  @Param locale: string = '';
  @Param now: number = 0;
  @Param status: string = '';
  @Param tone: ResourceColor = Colors.link;
  @Param statusLine:string = '';
  @BuilderParam statusMenu: () => void;
  @Event onOpenSubtask: (subtask: TodoWorkspaceItem) => void = () => {};
  @Event onLink: (address: string) => void = (_address: string) => {};
  @Local private autoReviewExpanded: boolean = false;
  @Local private autoReviewExpandedKey: string = '';

  @Computed get communicationOwner(): ClientModel | undefined {
    if (!this.workspace.selected.id || this.workspace.targetGone) return undefined;
    return this.workspace.captureBatchOwner()?.client;
  }

  private autoReviewScopeKey(): string {
    return [this.workspace.selected.manager, this.workspace.selected.id, this.workspace.selected.autoReview?.id || ''].join('|');
  }

  private isAutoReviewExpanded(): boolean {
    return this.autoReviewExpanded && this.autoReviewExpandedKey === this.autoReviewScopeKey();
  }

  private toggleAutoReviewExpanded(): void {
    Haptics.tap();
    const key = this.autoReviewScopeKey();
    const next = !this.isAutoReviewExpanded();
    Motion.run(this.getUIContext(), Motion.state(nativeEnvironment.reduceMotion), () => {
      this.autoReviewExpandedKey = key;
      this.autoReviewExpanded = next;
    });
  }

  private autoReviewProjection(): AutoReviewProjection | undefined {
    return projectAutoReviewView(this.workspace.selected.autoReview, this.workspace.selected.isAutoReviewRunning());
  }

  private autoReviewToneInk(tone: AutoReviewSemanticTone): ResourceColor {
    if (tone === 'positive') return Colors.positive;
    if (tone === 'danger') return Colors.danger;
    if (tone === 'caution') return Colors.working;
    return Colors.secondary;
  }

  private autoReviewToneWash(tone: AutoReviewSemanticTone): ResourceColor {
    if (tone === 'positive') return Colors.positiveWash;
    if (tone === 'danger') return Colors.dangerWash;
    if (tone === 'caution') return Colors.workingWash;
    return Colors.control;
  }

  private autoReviewOutcomeLabel(view: AutoReviewProjection): string {
    if (view.outcomeLabelKey) return tr(view.outcomeLabelKey);
    return view.outcome;
  }

  private autoReviewMetadataLine(view: AutoReviewProjection): string {
    const parts: string[] = [];
    if (view.showFindingsCount && view.count !== undefined) {
      parts.push(tr('auto_review_findings_count').replace('{count}', String(view.count)));
    }
    if (view.blocking !== undefined && view.blocking > 0) {
      parts.push(tr('session_review_blocking').replace('{count}', String(view.blocking)));
    }
    if (view.reworkRound !== undefined && view.reworkRound > 0) {
      parts.push(tr('auto_review_rework_round').replace('{round}', String(view.reworkRound)));
    }
    if (view.turns !== undefined && view.turns > 0) {
      parts.push(tr('auto_review_turns').replace('{count}', String(view.turns)));
    }
    if (view.toolCalls !== undefined && view.toolCalls > 0) {
      parts.push(tr('auto_review_tool_calls').replace('{count}', String(view.toolCalls)));
    }
    if (view.reviewerLabel) {
      parts.push(view.reviewerLabel);
    }
    return parts.join(' · ');
  }

  private metric(normal: number, largest: number): number { return PhoneStyle.formSize(normal,largest,nativeEnvironment.fontScale); }
  private deliverableLinks(): CardDeliverableLink[] {
    return extractTodoDetailDeliverables(Wire.parse(this.workspace.selected.raw), this.workspace.selected.ask);
  }
  private canChange(field: string): boolean {
    return this.workspace.detailEditable() && !this.workspace.saving && !this.editor.unavailable.includes(field) &&
      !(field === 'title' && this.workspace.selected.scheduleOnly);
  }
  private created(): string {
    const formatted = phoneWhenText(this.workspace.selected.createdAt, this.now, this.locale);
    return formatted ? tr('todo_detail_created').replace('{text}', formatted) : '';
  }
  private activeCount(): string {
    const count = this.workspace.selected.agents.filter(a => !a.releasedAt).length;
    return count === 1 ? tr('project_agent_count_one') : tr('todo_detail_agents').replace('{n}', String(count));
  }
  private flag(field:string):boolean {
    return field==='due' ? this.editor.plan.hasDue : field==='allDay' ? this.editor.plan.allDay : this.editor.plan.hasReminder;
  }
  private moment(field:string):number { return field==='due' ? this.editor.plan.due : this.editor.plan.reminder; }
  private timed(field:string):boolean { return field==='remind' || !this.editor.plan.allDay; }
  private toggle(field: string, value: boolean): void {
    Haptics.selection();
    const plan=this.editor.plan.copy();
    if (field==='due') plan.hasDue=value;
    if (field==='allDay') plan.allDay=value;
    if (field==='remind') plan.hasReminder=value;
    Motion.run(this.getUIContext(), Motion.layout(nativeEnvironment.reduceMotion), () => {
      this.editor.change(this.workspace,plan,field==='allDay' ? 'due' : field);
    });
  }
  private dateLabel(value: number): string {
    return new Date(value).toLocaleDateString(this.locale || undefined,{year:'numeric',month:'short',day:'numeric'});
  }
  private clockLabel(value: number): string {
    return new Date(value).toLocaleTimeString(this.locale || undefined,{hour:'numeric',minute:'2-digit'});
  }
  private pick(field: string, time: boolean): void {
    if (!this.canChange(field)) return;
    Haptics.tap();
    const selected=this.workspace.selected;
    const current=new Date(field==='due' ? this.editor.plan.due : this.editor.plan.reminder);
    const apply=(choice:Date):void => {
      if (!this.canChange(field) || this.workspace.selected.id!==selected.id || this.workspace.selected.manager!==selected.manager) return;
      const p=this.editor.plan.copy(), value=new Date(field==='due' ? p.due : p.reminder);
      if (time) value.setHours(choice.getHours(),choice.getMinutes(),0,0); else value.setFullYear(choice.getFullYear(),choice.getMonth(),choice.getDate());
      if (field==='due') p.due=value.getTime(); else p.reminder=Math.max(value.getTime(),Math.min(current.getTime(),Date.now()));
      this.editor.change(this.workspace,p,field);
    };
    if (time) this.getUIContext().showTimePickerDialog({selected:current,onAccept:(v:TimePickerResult):void => {
      const date=new Date(current); date.setHours(v.hour ?? current.getHours(),v.minute ?? current.getMinutes()); apply(date);
    }});
    else this.getUIContext().showDatePickerDialog({selected:current,start:field==='remind' ? new Date(Math.min(current.getTime(),Date.now())) : new Date(1900,0,1),
      end:new Date(2100,11,31),onDateAccept:(value:Date):void => apply(value)});
  }
  private projectRows(): ResourceRow[] {
    const rows=this.workspace.detailProjects.length ? this.workspace.detailProjects.slice() : this.workspace.projects.slice();
    rows.sort((a:ResourceRow,b:ResourceRow) => Number(Wire.text(b.data(),'extra').startsWith('long'))-Number(Wire.text(a.data(),'extra').startsWith('long')) ||
      (a.title||a.id).localeCompare(b.title||b.id));
    const current=this.editor.plan.project;
    if (current && !rows.some((row:ResourceRow)=>row.id===current)) rows.unshift(new ResourceRow(current,current,'knowledge'));
    return rows;
  }
  private projectName(): string {
    const id=this.editor.plan.project;
    const row=this.projectRows().find((r:ResourceRow) => r.id===id);
    return id ? row?.title || id : tr('todo_detail_none');
  }
  private choose(field: string, value: string): void {
    Haptics.selection();
    const plan=this.editor.plan.copy(); if (field==='project') plan.project=value; else plan.priority=value;
    this.editor.change(this.workspace,plan,field);
  }

  private isNeedsYou(): boolean { return this.status === tr('needs_you'); }

  private subtaskState(child: TodoWorkspaceItem): string {
    if (this.workspace.subtaskWaiting(child)) return 'waiting';
    return this.workspace.state(child);
  }

  private subtaskStatusLabel(child: TodoWorkspaceItem): string {
    const st = this.subtaskState(child);
    if (st === 'waiting') return tr('todo_subtask_waiting');
    return tr(['needs_you', 'working'].includes(st) ? st : 'todo_state_' + st);
  }

  private subtaskStatusTint(child: TodoWorkspaceItem): ResourceColor {
    const st = this.subtaskState(child);
    if (st === 'needs_you') return Colors.needs;
    if (st === 'working' || st === 'waiting') return Colors.working;
    if (st === 'checking') return Colors.unread;
    return Colors.secondary;
  }

  private async toggleSubtaskDone(child: TodoWorkspaceItem): Promise<void> {
    if (!this.workspace.detailEditable() || this.workspace.saving || child.startError) return;
    const nextDone = !child.isDone();
    if (nextDone) Haptics.success(); else Haptics.tap();
    const ok = await this.workspace.setDone(child, nextDone, true);
    if (!ok) return;
    const msg = tr(nextDone ? 'todo_toggled_done_toast' : 'todo_toggled_open_toast').replace('{title}', child.title);
    toastCenter.success(msg, tr('ks_undo'), () => {
      const latest = this.workspace.items.find((item: TodoWorkspaceItem) => item.id === child.id && item.manager === child.manager) || child;
      void this.workspace.setDone(latest, !nextDone, true);
    });
  }

  @Builder subtasksSection() {
    Column({ space: Tokens.spaceS }) {
      Text(tr('todo_detail_subtasks').replace('{n}', String(this.workspace.subtasksFor(this.workspace.selected).length)))
        .fontSize(Tokens.typeSize('sectionHeader', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('sectionHeader'))
        .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
        .fontWeight(600)
        .fontColor(Colors.secondary)
        .padding({ left: Tokens.spaceXs })
        .id('todo.detail.subtasks.header')

      Column({ space: 0 }) {
        ForEach(this.workspace.subtasksFor(this.workspace.selected), (child: TodoWorkspaceItem, idx: number) => {
          if (idx > 0) this.rule(Tokens.controlBar + Tokens.spaceM)
          Row({ space: Tokens.spaceS }) {
            Button({ type: ButtonType.Normal }) {
              Stack() {
                if (child.isDone() && !child.startError) {
                  SymbolGlyph(Symbols.check).fontSize('12vp').fontColor([Colors.onAction])
                }
              }
                .width(20)
                .height(20)
                .borderRadius(Tokens.radiusCapsule)
                .border({
                  width: 1.4,
                  color: child.isDone() && !child.startError ? Colors.positive : Colors.secondary,
                  radius: Tokens.radiusCapsule
                })
                .backgroundColor(child.isDone() && !child.startError ? Colors.positive : Color.Transparent)
            }
              .width(Tokens.controlBar)
              .height(Tokens.controlBar)
              .padding(0)
              .backgroundColor(Color.Transparent)
              .enabled(this.workspace.detailEditable() && !this.workspace.saving && !child.startError)
              .accessibilityText(tr(child.isDone() ? 'reopen' : 'todo_complete') + ' · ' + child.title)
              .onClick(() => { void this.toggleSubtaskDone(child); })
              .id('todo.detail.subtask.tick.' + child.id)

            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.spaceS }) {
                Column({ space: Tokens.spaceXxs }) {
                  Text(child.title)
                    .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('cardTitle'))
                    .maxFontScale(Tokens.typeMaxScale('cardTitle'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(child.isDone() ? Colors.secondary : Colors.ink)
                    .decoration({ type: child.isDone() ? TextDecorationType.LineThrough : TextDecorationType.None })
                    .maxLines(2)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  Row({ space: Tokens.spaceXs }) {
                    if (this.subtaskState(child) === 'working') {
                      WorkingArcSpinner({ diameter: 10, tint: Colors.workingMark, surface: Color.Transparent, showCoreDot: true })
                    } else if (this.subtaskState(child) === 'needs_you') {
                      NeedsYouPulseDot({ dotSize: 6, tint: Colors.needsMark, surface: Colors.surface, bordered: false })
                    } else {
                      Circle().width(6).height(6).fill(this.subtaskStatusTint(child))
                    }
                    Text(this.subtaskStatusLabel(child))
                      .fontSize(Tokens.typeSize('label', nativeEnvironment.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontColor(this.subtaskStatusTint(child))
                  }
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                SymbolGlyph(Symbols.expand).fontSize('12vp').fontColor([Colors.tertiary]).accessibilityLevel('no')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .padding({ top: Tokens.spaceXs, bottom: Tokens.spaceXs, right: Tokens.spaceL })
            }
              .layoutWeight(1)
              .padding(0)
              .backgroundColor(Color.Transparent)
              .onClick(() => {
                Haptics.selection();
                this.onOpenSubtask(child);
              })
              .id('todo.detail.subtask.open.' + child.id)
          }
          .width('100%')
          .padding({ left: Tokens.spaceXs })
        }, (child: TodoWorkspaceItem, idx: number) => [
          child.id,
          idx > 0 ? 'd' : 'f',
          child.title,
          String(child.isDone()),
          child.startError,
          this.subtaskState(child),
          this.workspace.detailEditable() ? 'e' : 'r',
          child.updatedAt
        ].join('|'))
      }
      .width('100%')
      .backgroundColor(Colors.surface)
      .borderRadius(PhoneStyle.cardRadius)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(nativeEnvironment.dark), radius: PhoneStyle.cardRadius })
      .shadow(PhoneStyle.cardElevation(nativeEnvironment.dark))
      .clip(true)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .id('todo.detail.subtasks')
  }
  @Builder statusPill() {
    Text(this.status).fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontWeight(600)
      .fontColor(this.isNeedsYou() ? Colors.needs : this.tone)
      .padding({left:Tokens.spaceS,right:Tokens.spaceS,top:Tokens.spaceXxs+1,bottom:Tokens.spaceXxs+1})
      .backgroundColor(this.isNeedsYou() ? Colors.needsWash : Colors.control).borderRadius(Tokens.radiusCapsule)
      .bindContextMenu(this.statusMenu,ResponseType.LongPress)
  }

  @Builder autoReviewRunningChip() {
    Row({ space: Tokens.spaceXxs + 2 }) {
      WorkingArcSpinner({ diameter: 10, tint: Colors.workingMark, surface: Color.Transparent, showCoreDot: true })
      Text(tr('auto_review_running'))
        .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('caption'))
        .maxFontScale(Tokens.typeMaxScale('caption'))
        .fontWeight(FontWeight.Medium)
        .fontColor(Colors.secondary)
    }
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs + 1, bottom: Tokens.spaceXxs + 1 })
      .backgroundColor(Colors.control)
      .borderRadius(Tokens.radiusCapsule)
      .id('todo.detail.auto_review.running_chip')
  }

  @Builder summary() {
    Column({space:6}) {
      TextArea({text:this.editor.title,placeholder:tr('todo_detail_title')})
        .width('100%').constraintSize({minHeight:this.metric(28,35.3)}).padding(0).borderRadius(0).backgroundColor(Color.Transparent)
        .fontSize(Tokens.typeSize('pageTitle', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('pageTitle')).maxFontScale(Tokens.typeMaxScale('pageTitle'))
        .lineHeight(Tokens.typeLineHeightVp('pageTitle', nativeEnvironment.fontScale, nativeEnvironment.isCompactSlab))
        .fontWeight(600).fontColor(Colors.ink)
        .enabled(this.canChange('title')).enterKeyType(EnterKeyType.Done).onFocus(() => this.editor.focus(this.workspace))
        .onChange((v:string) => {
          if (v.includes('\n') || v.includes('\r')) {
            const cleaned = v.replace(/[\r\n]+/g, '');
            this.editor.type(cleaned);
            this.editor.commitTitle(this.workspace);
            try { this.getUIContext().getFocusController().clearFocus(); } catch (_) {}
            return;
          }
          this.editor.type(v);
        })
        .onSubmit(() => this.editor.commitTitle(this.workspace))
        .onBlur(() => this.editor.commitTitle(this.workspace)).id('todo.detail.title')
      if (nativeEnvironment.fontScale >= 1.25) {
        Column({space:Tokens.spaceXs}) {
          this.statusPill()
          if (this.workspace.selected.isAutoReviewRunning()) {
            this.autoReviewRunningChip()
          }
          Text(this.activeCount()).fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
          if (this.created()) {
            Text(this.created()).fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
          }
        }.width('100%').alignItems(HorizontalAlign.Start)
      } else {
        Flex({wrap:FlexWrap.Wrap,alignItems:ItemAlign.Center,alignContent:FlexAlign.Center,space:{main:LengthMetrics.vp(6),cross:LengthMetrics.vp(4)}}) {
          this.statusPill()
          if (this.workspace.selected.isAutoReviewRunning()) {
            this.autoReviewRunningChip()
          }
          Text('·').fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
          Text(this.activeCount()).fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
          if (this.created()) {
            Text('·').fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontColor(Colors.secondary)
            Text(this.created()).fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption')).fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary)
          }
        }.width('100%')
      }
      if (this.statusLine) Text(this.statusLine).fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary)
      if (this.workspace.selected.doneReason) Text(this.workspace.selected.doneReason).fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary')).fontColor(Colors.secondary)
    }.alignItems(HorizontalAlign.Start).width('100%').constraintSize({minHeight:this.metric(94.3,109)}).padding({left:20,right:20,top:19,bottom:15})
      .backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(nativeEnvironment.dark),radius:PhoneStyle.cardRadius})
      .shadow(PhoneStyle.cardElevation(nativeEnvironment.dark)).id('todo.detail')
  }
  @Builder words(value: string) {
    Text(value).fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle')).fontColor(Colors.ink).layoutWeight(1)
  }
  @Builder mark(symbol: Resource) {
    SymbolGlyph(symbol).fontSize(Tokens.cappedFontVp('pageTitle', nativeEnvironment.fontScale, nativeEnvironment.isCompactSlab)).fontColor([Colors.link]).width(28)
  }
  @Builder rule(inset: number) { Divider().strokeWidth(0.5).color(Colors.divider).margin({left:inset}) }
  @Builder toggleRow(field: string, label: string) {
    Row({space:12}) {
      if (field!=='allDay') this.mark(field==='due' ? $r('sys.symbol.calendar') : $r('sys.symbol.bell'))
      this.words(tr(label))
      Toggle({type:ToggleType.Switch,isOn:this.flag(field)}).selectedColor(Colors.positive).width(63).height(28)
        .hitTestBehavior(HitTestMode.None).accessibilityLevel('no')
    }.padding({left:20,right:20}).width('100%').constraintSize({minHeight:this.metric(51.8,58.8)})
      .accessibilityGroup(true).accessibilityRole(AccessibilityRoleType.SWITCH).accessibilityText(tr(label)).accessibilityChecked(this.flag(field))
      .enabled(this.canChange(field==='allDay'?'due':field)).onClick(() => this.toggle(field,!this.flag(field))).id('todo.plan.'+field)
  }
  @Builder dateButtons(field: string) {
    Row({space:6}) {
      Button({type:ButtonType.Normal}) {
        Text(this.dateLabel(this.moment(field)))
          .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary')).fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.ink)
      }.backgroundColor(Colors.control).borderRadius(9).padding({left:8,right:8}).constraintSize({minHeight:this.metric(36,43)})
        .enabled(this.canChange(field)).onClick(() => this.pick(field,false)).id(field==='due'?'todo.plan.dueDate':'todo.plan.remindAt')
      if (this.timed(field)) Button({type:ButtonType.Normal}) {
        Text(this.clockLabel(this.moment(field)))
          .fontSize(Tokens.typeSize('buttonPrimary', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary')).fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.ink)
      }.backgroundColor(Colors.control).borderRadius(9).padding({left:8,right:8}).constraintSize({minHeight:this.metric(36,43)})
        .enabled(this.canChange(field)).onClick(() => this.pick(field,true)).id('todo.plan.'+field+'.time')
    }
  }
  @Builder dateRow(field: string) {
    if (nativeEnvironment.fontScale>1.25 && this.timed(field)) {
      Column({space:6}) {
        Text(tr(field==='due'?'todo_detail_due_value':'todo_detail_remind_at'))
          .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle')).fontColor(Colors.ink)
        this.dateButtons(field)
      }.width('100%').alignItems(HorizontalAlign.Start).constraintSize({minHeight:104.5}).padding({left:20,right:20,top:10,bottom:10})
    } else {
      Row({space:6}) {
        this.words(tr(field==='due'?'todo_detail_due_value':'todo_detail_remind_at')); this.dateButtons(field)
      }.padding({left:20,right:20}).width('100%').constraintSize({minHeight:this.metric(66.2,76)})
    }
  }
  @Builder choices(field: string) {
    Menu() {
      if (field==='priority') {
        ForEach(['high','','low'],(value:string) => {
          MenuItem({content:tr('todo_detail_'+(value || 'normal'))}).selected(this.editor.plan.priority===value).selectIcon(true)
            .onClick(() => this.choose(field,value)).id('todo.plan.priority.'+(value||'normal'))
        },(value:string) => value || 'normal')
      } else {
        MenuItem({content:tr('todo_detail_none')}).selected(!this.editor.plan.project).selectIcon(true)
          .onClick(() => this.choose(field,'')).id('todo.plan.project.none')
        ForEach(this.projectRows(),(row:ResourceRow) => {
          MenuItem({content:row.title || row.id}).selected(this.editor.plan.project===row.id).selectIcon(true)
            .onClick(() => this.choose(field,row.id)).id('todo.plan.project.'+row.id)
        },(row:ResourceRow)=>row.id)
      }
    }
  }
  @Builder choiceRow(field: string) {
    Row({space:12}) {
      this.mark(field==='priority' ? $r('sys.symbol.flag') : $r('sys.symbol.folder'))
      this.words(tr('todo_detail_'+field))
      Text(field==='project' ? this.projectName() : tr('todo_detail_'+(this.editor.plan.priority || 'normal')))
        .fontSize(Tokens.typeSize('bodyUi', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
        .fontColor(Colors.secondary).maxLines(1).textOverflow({overflow:TextOverflow.Ellipsis}).flexShrink(1)
      SymbolGlyph($r('sys.symbol.chevron_down')).fontSize('12vp').fontColor([Colors.secondary])
    }.width('100%').constraintSize({minHeight:this.metric(51.8,58.8)}).padding({left:20,right:20})
      .enabled(this.canChange(field)).bindMenu(this.choices(field)).id('todo.plan.'+field)
  }

  @Builder conclusionSection() {
    Column({ space: Tokens.spaceXs }) {
      Text(tr(this.editor.askVerdict || this.editor.askSummary || this.editor.askRecommend ? 'todo_conclusion_section_title' : 'deliverable_links_section_title'))
        .fontSize(Tokens.typeSize('sectionHeader', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('sectionHeader'))
        .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
        .fontWeight(600)
        .fontColor(Colors.secondary)
        .width('100%')

      if (this.editor.askVerdict) {
        Text(this.editor.askVerdict)
          .fontSize(Tokens.typeSize('cardTitle', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('cardTitle'))
          .maxFontScale(Tokens.typeMaxScale('cardTitle'))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .width('100%')
      }

      if (this.editor.askSummary && this.editor.askSummary !== this.workspace.selected.doneReason) {
        Text(this.editor.askSummary)
          .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.editor.askRecommend) {
        Text(tr('todo_conclusion_recommended').replace('{value}', this.editor.askRecommend))
          .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .width('100%')
      }

      if (this.deliverableLinks().length > 0) {
        CardLinksView({
          links: this.deliverableLinks(),
          todoId: this.workspace.selected.id,
          idPrefix: 'todo.detail.link',
          onLink: (address: string) => this.onLink(address)
        })
      }
    }
    .alignItems(HorizontalAlign.Start)
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(nativeEnvironment.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(nativeEnvironment.dark))
    .id('todo.detail.conclusion')
  }

  private externalEntitySymbol(iconKey: string): Resource {
    if (iconKey === 'mail') return Symbols.inbox;
    if (iconKey === 'doc') return $r('sys.symbol.doc_plaintext');
    if (iconKey === 'repo' || iconKey === 'pull_request' || iconKey === 'merge') return $r('sys.symbol.link');
    if (iconKey === 'chat') return $r('sys.symbol.ellipsis_bubble');
    return $r('sys.symbol.link');
  }

  @Builder followedSourcesSection(entities: ExternalEntityDisplayInfo[]) {
    Column({ space: Tokens.spaceS }) {
      Text(tr('inbox_entity_sources_title'))
        .fontSize(Tokens.typeSize('sectionHeader', nativeEnvironment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('sectionHeader'))
        .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
        .fontWeight(600)
        .fontColor(Colors.secondary)
        .width('100%')

      ForEach(entities, (entity: ExternalEntityDisplayInfo, idx: number) => {
        Column({ space: Tokens.spaceXxs }) {
          Row({ space: Tokens.spaceS }) {
            SymbolGlyph(this.externalEntitySymbol(entity.iconKey))
              .fontSize('15vp')
              .fontColor([Colors.link])
              .accessibilityLevel('no')
            Text(entity.name)
              .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ink)
              .layoutWeight(1)
              .maxLines(2)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (entity.label) {
              Text(entity.label)
                .fontSize(Tokens.typeSize('badge', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('badge'))
                .maxFontScale(Tokens.typeMaxScale('badge'))
                .fontColor(Colors.secondary)
                .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: 2, bottom: 2 })
                .backgroundColor(Colors.control)
                .borderRadius(Tokens.radiusCapsule)
            }
          }
          .width('100%')
          .alignItems(VerticalAlign.Center)

          if (entity.detail) {
            Text(entity.detail)
              .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
              .padding({ left: 23 })
          }
          if (entity.isMailThread && entity.groupingHintKey) {
            Text(tr(entity.groupingHintKey))
              .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.tertiary)
              .width('100%')
              .padding({ left: 23 })
          }
        }
        .width('100%')
        .padding({ top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
        .id('todo.detail.entity.' + String(idx))
      }, (entity: ExternalEntityDisplayInfo, idx: number) => String(idx) + '|' + entity.iconKey + '|' + entity.name + '|' + (entity.detail || ''))
    }
    .alignItems(HorizontalAlign.Start)
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(nativeEnvironment.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(nativeEnvironment.dark))
    .id('todo.detail.sources')
  }

  @Builder autoReviewSection(view: AutoReviewProjection) {
    Column({ space: Tokens.spaceS }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceS }) {
          Column({ space: Tokens.spaceXxs + 2 }) {
            Flex({
              wrap: FlexWrap.Wrap,
              alignItems: ItemAlign.Center,
              alignContent: FlexAlign.Center,
              space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXxs) }
            }) {
              if (view.running) {
                WorkingArcSpinner({ diameter: 12, tint: Colors.workingMark, surface: Color.Transparent, showCoreDot: true })
              }
              Text(tr('auto_review_title'))
                .fontSize(Tokens.typeSize('sectionHeader', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('sectionHeader'))
                .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
                .fontWeight(600)
                .fontColor(Colors.ink)
              if (this.autoReviewOutcomeLabel(view)) {
                Text(this.autoReviewOutcomeLabel(view))
                  .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(this.autoReviewToneInk(view.tone))
                  .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
                  .backgroundColor(this.autoReviewToneWash(view.tone))
                  .borderRadius(Tokens.radiusCapsule)
                  .id('todo.detail.auto_review.outcome')
              }
              if (view.dedupJoined) {
                Text(tr('auto_review_dedup_joined'))
                  .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontColor(Colors.secondary)
                  .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
                  .backgroundColor(Colors.control)
                  .borderRadius(Tokens.radiusCapsule)
                  .id('todo.detail.auto_review.dedup')
              }
            }.width('100%')

            if (this.autoReviewMetadataLine(view)) {
              Text(this.autoReviewMetadataLine(view))
                .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
                .width('100%')
                .id('todo.detail.auto_review.meta')
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          SymbolGlyph(this.isAutoReviewExpanded() ? Symbols.up : Symbols.down)
            .fontSize('12vp')
            .fontColor([Colors.secondary])
            .accessibilityLevel('no')
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)
      }
        .width('100%')
        .padding(0)
        .backgroundColor(Color.Transparent)
        .accessibilityText(tr('auto_review_title'))
        .accessibilityDescription(tr(this.isAutoReviewExpanded() ? 'control_expanded' : 'control_collapsed'))
        .onClick(() => this.toggleAutoReviewExpanded())
        .id('todo.detail.auto_review.toggle')

      if (this.isAutoReviewExpanded()) {
        Divider().strokeWidth(0.5).color(Colors.divider)
        if (view.findings) {
          Column() {
            MarkdownText({
              text: view.findings,
              chatReply: true,
              onLink: (address: string) => this.onLink(address)
            })
          }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .id('todo.detail.auto_review.findings')
        }
        if (view.error) {
          Text(view.error)
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.working)
            .width('100%')
            .padding(Tokens.spaceS)
            .backgroundColor(Colors.workingWash)
            .borderRadius(Tokens.radiusControl)
            .id('todo.detail.auto_review.error')
        }
        if (!view.findings && !view.error) {
          Text(tr(view.running ? 'auto_review_running_detail' : 'auto_review_no_notes'))
            .fontSize(Tokens.typeSize('secondary', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
            .id('todo.detail.auto_review.empty')
        }
      }
    }
    .alignItems(HorizontalAlign.Start)
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(nativeEnvironment.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(nativeEnvironment.dark))
    .id('todo.detail.auto_review')
  }

  build() {
    Column({space:Tokens.spaceL}) {
      this.summary()
      if (this.communicationOwner) {
        AgentCommunicationScopesCard({
          model: this.communicationOwner!, showSwitch: false, collapsible: true, todoId: this.workspace.selected.id,
          managerOverride: this.workspace.selected.manager || this.workspace.ownerManagerId()
        })
      }
      if (this.editor.askVerdict || this.editor.askSummary || this.editor.askRecommend || this.deliverableLinks().length > 0) {
        this.conclusionSection()
      }
      if (this.workspace.selected.externalEntityDisplays().length > 0) {
        this.followedSourcesSection(this.workspace.selected.externalEntityDisplays())
      }
      if (this.autoReviewProjection()) {
        this.autoReviewSection(this.autoReviewProjection()!)
      }
      Column() {
        this.toggleRow('due','todo_detail_due')
        if (this.editor.plan.hasDue) {
          this.rule(60);this.toggleRow('allDay','todo_detail_all_day')
          this.rule(60);this.dateRow('due')
        }
        this.rule(60);this.toggleRow('remind','todo_detail_remind')
        if (this.editor.plan.hasReminder) {
          this.rule(60);this.dateRow('remind')
          if (Wire.text(this.workspace.selected.data(),'reminded_at')) Text(tr('todo_detail_reminded').replace('{text}',this.dateLabel(Date.parse(Wire.text(this.workspace.selected.data(),'reminded_at')))))
            .fontSize(Tokens.typeSize('caption', nativeEnvironment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals).fontColor(Colors.secondary).padding({left:20,right:20,bottom:8})
        }
        this.rule(60);this.choiceRow('priority')
        if (!this.workspace.usesPersonalTodos()) { this.rule(60);this.choiceRow('project') }
      }.width('100%').backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(nativeEnvironment.dark),radius:PhoneStyle.cardRadius})
        .shadow(PhoneStyle.cardElevation(nativeEnvironment.dark)).clip(true)
        .animation(Motion.layout(nativeEnvironment.reduceMotion))
      if (this.workspace.selected.startError || this.workspace.selected.origin && !this.workspace.selected.agents.length)
        PhoneTodoStartSection({workspace:this.workspace})
      if (this.workspace.subtasksFor(this.workspace.selected).length > 0)
        this.subtasksSection()
    }.width('100%').alignItems(HorizontalAlign.Start).padding({top:0})
  }
}
