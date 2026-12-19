import type {
  ShellNeedsYouInputItem,
  ShellNeedsYouSummary
} from '../core/OnboardingReadiness';
import { resolveQuestionHeading } from '../core/CardActions';
import { selectShellNeedsYouItems } from '../core/OnboardingReadiness';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { Motion } from '../design/Motion';
import { CraftDualShadowUnderlay, CraftSpecularTopRim, PhoneStyle } from '../design/PhoneStyle';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { inboxTier } from '../models/InboxWorkspace';
import { ResourceRow, Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { NeedsYouPulseDot } from './StatusMotionMarks';
import { QuestionContextCard } from './QuestionContextCard';

interface ResolvedNeedsItem {
  readonly input: ShellNeedsYouInputItem;
  readonly row: ResourceRow;
  readonly evidence?: Record<string, Object>;
}

interface ShellNeedsYouBundle {
  readonly entries: Map<string, ResolvedNeedsItem>;
  readonly summary: ShellNeedsYouSummary;
}

function parseTimestampMs(raw: string): number {
  if (!raw) return 0;
  const parsed = Date.parse(raw);
  return Number.isFinite(parsed) ? parsed : 0;
}

function cleanSingleLine(value: string): string {
  return value.replace(/\s+/g, ' ').trim();
}

/**
 * Compact home triage dock matching iOS `ShellNeedsYou`:
 * surfaces Assistant questions with evidence, waiting agents and urgent Inbox items within AssistantWelcome
 * with 1-tap navigation to the item or overflow list.
 */
@ComponentV2
export struct ShellNeedsYou {
  @Require @Param model: ClientModel;
  @Param maxVisible: number = 3;
  @Event onOpenRow: (row: ResourceRow) => void = (_row: ResourceRow) => {};
  @Event onOpenPlace: (place: string) => void = (_place: string) => {};
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private pressedId: string = '';

  private collectEntries(): Map<string, ResolvedNeedsItem> {
    const map = new Map<string, ResolvedNeedsItem>();
    for (const entry of this.model.needsYouQuestionEvidence()) {
      const id = 'question:' + entry.card.id;
      const rowData = entry.row.data();
      const qHeading = resolveQuestionHeading({
        kind: 'question',
        agent: Wire.text(rowData, 'agent') || Wire.text(rowData, 'engine') || Wire.text(rowData, 'agent_engine'),
        agentLabel: Wire.text(rowData, 'agent_name'),
        toolName: Wire.text(rowData, 'tool_name'),
        sessionLauncher: Wire.text(rowData, 'launcher')
      });
      map.set(id, {
        input: {
          id: id,
          kind: 'assistant',
          title: entry.row.title || (qHeading.isClaude ? tr('card_action_claude_question') : tr('assistant')),
          summary: cleanSingleLine(entry.card.contextQuestion),
          updatedAtMs: entry.card.contextCreatedAt,
          requestKind: 'question'
        },
        row: entry.row,
        evidence: entry.card.contextView
      });
    }
    for (const session of this.model.sessions) {
      const data = session.data();
      if (Wire.bool(data, 'archived') || Wire.bool(data, 'deleted') || Wire.bool(data, 'assistant')) continue;
      const status = Wire.text(data, 'status');
      const state = Wire.text(data, 'state');
      const pending = Wire.number(data, 'pending_interactions');
      const needs = status === 'blocked' || status === 'waiting_for_user' || state === 'needs_you' || pending > 0;
      if (!needs) continue;
      const id = 'ag:' + session.key();
      const summary = cleanSingleLine(
        Wire.text(data, 'attention_reason') ||
        Wire.text(data, 'last_text') ||
        session.detail ||
        tr('needs_you')
      );
      const stamp = parseTimestampMs(
        Wire.text(data, 'updated_at') || Wire.text(data, 'last_activity_at') || Wire.text(data, 'created_at')
      );
      const reqKind = Wire.text(data, 'inbox_request_kind');
      const agentQHeading = reqKind === 'question' ? resolveQuestionHeading({
        kind: 'question',
        agent: Wire.text(data, 'agent') || Wire.text(data, 'engine') || Wire.text(data, 'agent_engine'),
        agentLabel: Wire.text(data, 'agent_name'),
        toolName: Wire.text(data, 'tool_name'),
        sessionLauncher: Wire.text(data, 'launcher')
      }) : undefined;
      map.set(id, {
        input: {
          id,
          kind: 'agent',
          title: session.title || (agentQHeading?.isClaude ? tr('card_action_claude_question') : (this.model.machineName(session.machine) || tr('agent'))),
          summary,
          updatedAtMs: stamp,
          muted: Wire.bool(data, 'muted'),
          requestKind: reqKind
        },
        row: session
      });
    }

    if (this.model.inboxPageVisible()) {
      for (const item of this.model.inbox) {
        const data = item.data();
        const tier = inboxTier(data);
        const done = Wire.bool(data, 'done') || Wire.text(data, 'status') === 'done' || Wire.text(data, 'status') === 'dismissed';
        if (done || tier !== 'action') continue;
        const id = 'in:' + item.key();
        const summary = cleanSingleLine(
          Wire.text(data, 'summary') || item.detail || Wire.text(data, 'preview') || Wire.text(data, 'last_text')
        );
        const stamp = parseTimestampMs(
          Wire.text(data, 'updated_at') || Wire.text(data, 'at') || Wire.text(data, 'created_at')
        );
        map.set(id, {
          input: {
            id,
            kind: 'inbox',
            title: item.title || tr('inbox'),
            summary,
            updatedAtMs: stamp,
            done: false,
            triage: 'action',
            source: Wire.text(data, 'source')
          },
          row: item
        });
      }
    }
    return map;
  }

  private buildSummary(entries: Map<string, ResolvedNeedsItem>): ShellNeedsYouSummary {
    const questions: ShellNeedsYouInputItem[] = [];
    const agents: ShellNeedsYouInputItem[] = [];
    const inbox: ShellNeedsYouInputItem[] = [];
    entries.forEach((entry: ResolvedNeedsItem) => {
      if (entry.input.kind === 'assistant') questions.push(entry.input);
      else if (entry.input.kind === 'agent') agents.push(entry.input);
      else inbox.push(entry.input);
    });
    return selectShellNeedsYouItems(agents, inbox, this.maxVisible, !this.model.inboxPageVisible(), questions, {
      questions: this.model.personaCardsTotal(),
      agents: this.model.agentsNeedsYouTotal((row: ResourceRow): boolean => Wire.bool(row.data(), 'muted'))
    });
  }

  private itemSymbol(item: ShellNeedsYouInputItem): Resource {
    if (item.kind === 'assistant') return $r('sys.symbol.questionmark_circle');
    if (item.kind === 'agent') {
      if (item.requestKind === 'plan') return Symbols.document;
      if (item.requestKind === 'question') return $r('sys.symbol.questionmark_circle');
      return Symbols.agent;
    }
    if (item.source === 'lark' || item.source === 'feishu') return Symbols.persona;
    return Symbols.inbox;
  }

  @Builder needsRow(item: ShellNeedsYouInputItem, row: ResourceRow | undefined, last: boolean) {
    Column({ space: 0 }) {
      Button({ type: ButtonType.Normal }) {
        Row({ space: Tokens.spaceM }) {
          Stack({ alignContent: Alignment.Center }) {
            SymbolGlyph(this.itemSymbol(item))
              .fontSize('15vp')
              .fontColor([item.kind === 'agent' ? Colors.needsMark : Colors.link])
              .accessibilityLevel('no')
          }
          .width(30)
          .height(30)
          .borderRadius(Tokens.radiusBadge + 2)
          .backgroundColor(item.kind === 'agent' ? Colors.needsWash : Colors.control)
          .flexShrink(0)

          Column({ space: Tokens.spaceXxs }) {
            Text(item.title)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontWeight(600)
              .fontColor(Colors.ink)
              .maxLines(this.env.fontScale >= 1.75 ? 2 : 1)
              .textOverflow({ overflow: TextOverflow.Ellipsis })
            if (item.summary) {
              Text(item.summary)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
                .maxLines(1)
                .textOverflow({ overflow: TextOverflow.Ellipsis })
            }
          }
          .layoutWeight(1)
          .alignItems(HorizontalAlign.Start)

          SymbolGlyph(Symbols.expand)
            .fontSize('12vp')
            .fontColor([Colors.tertiary])
            .accessibilityLevel('no')
        }
        .width('100%')
        .constraintSize({ minHeight: Tokens.controlTouch })
        .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
      }
      .width('100%')
      .padding(0)
      .backgroundColor(this.pressedId === item.id ? Colors.pressOverlay : Color.Transparent)
      .scale(ButtonStyles.springScale(this.pressedId === item.id))
      .animation(Motion.release(this.env.reduceMotion))
      .onTouch((event: TouchEvent) => {
        ButtonStyles.handlePressTouch(event, (pressed: boolean) => {
          this.pressedId = pressed ? item.id : '';
        });
      })
      .accessibilityGroup(true)
      .accessibilityText(item.title + (item.summary ? ' · ' + item.summary : ''))
      .accessibilityDescription(tr(item.kind === 'assistant' ? 'open' :
        item.kind === 'agent' ? 'craft_needs_dock_open_agent' : 'craft_needs_dock_open_inbox'))
      .onClick(() => {
        Haptics.tap();
        if (row) this.onOpenRow(row);
      })
      .id('welcome.needs_you.' + item.kind + '.' + item.id)

      if (item.kind === 'assistant') {
        Column() {
          QuestionContextCard({
            evidence: this.bundle.entries.get(item.id)?.evidence,
            identity: item.id,
            density: this.model.visualAnswersDensity
          })
        }.width('100%').padding({ left: Tokens.spaceM, right: Tokens.spaceM, bottom: Tokens.spaceS })
      }

      if (!last) {
        Divider().color(Colors.divider).strokeWidth(0.5).margin({ left: 54, right: Tokens.spaceM })
      }
    }
    .width('100%')
  }

  build() {
    if (this.model.connected) {
      Column({ space: Tokens.spaceS }) {
        this.dockContent()
      }
      .width('100%')
    }
  }

  @Computed get bundle(): ShellNeedsYouBundle {
    const entries = this.collectEntries();
    return { entries, summary: this.buildSummary(entries) };
  }

  @Builder dockDualShadowUnderlay() {
    CraftDualShadowUnderlay({
      radius: Tokens.radiusCard,
      fillColor: Colors.surface,
      tier: 'card'
    })
  }

  @Builder dockSpecularTopRim() {
    CraftSpecularTopRim({ radius: Tokens.radiusCard })
  }

  @Builder dockContent() {
    if (this.bundle.summary.totalCount > 0) {
      Column({ space: Tokens.spaceSm }) {
        Row({ space: Tokens.spaceS }) {
          NeedsYouPulseDot({ dotSize: 8, tint: Colors.needsMark, surface: Colors.canvas, bordered: false })
          Text(tr('craft_needs_dock_title'))
            .fontSize(Tokens.typeSize('sectionHeader', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('sectionHeader'))
            .maxFontScale(Tokens.typeMaxScale('sectionHeader'))
            .fontWeight(600)
            .fontColor(Colors.ink)
          Text(String(this.bundle.summary.totalCount))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontFeature(Tokens.tabularNumerals)
            .fontWeight(600)
            .fontColor(Colors.needsMark)
            .padding({ left: 7, right: 7, top: 2, bottom: 2 })
            .backgroundColor(Colors.needsWash)
            .borderRadius(Tokens.radiusCapsule)
          Blank().layoutWeight(1)
        }
        .width('100%')
        .padding({ left: 2, right: 2 })

        Column({ space: 0 }) {
          ForEach(
            this.bundle.summary.visible.slice(),
            (item: ShellNeedsYouInputItem, index: number) => {
              this.needsRow(
                item,
                this.bundle.entries.get(item.id)?.row,
                index === this.bundle.summary.visible.length - 1 && this.bundle.summary.hiddenCount === 0
              )
            },
            (item: ShellNeedsYouInputItem, index: number) =>
              item.id + ':' + item.title + ':' + item.summary + ':' + (item.requestKind || '') + ':' +
              (item.source || '') + ':' + String(item.updatedAtMs) + ':' +
              String(index === this.bundle.summary.visible.length - 1 && this.bundle.summary.hiddenCount === 0)
          )
          if (this.bundle.summary.hiddenCount > 0) {
            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.spaceM }) {
                Stack({ alignContent: Alignment.Center }) {
                  SymbolGlyph(this.bundle.summary.overflowTarget === 'chats' ? Symbols.persona :
                    this.bundle.summary.overflowTarget === 'agents' ? Symbols.agents : Symbols.inbox)
                    .fontSize('15vp')
                    .fontColor([Colors.secondary])
                    .accessibilityLevel('no')
                }
                .width(30)
                .height(30)
                .borderRadius(Tokens.radiusBadge + 2)
                .backgroundColor(Colors.control)
                .flexShrink(0)

                Text(tr(this.bundle.summary.overflowUsesNeedsYouCopy
                  ? 'craft_needs_dock_more_needs'
                  : 'craft_needs_dock_more_inbox')
                  .replace('{count}', String(this.bundle.summary.hiddenCount)))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.secondary)
                  .layoutWeight(1)
                  .maxLines(2)
                  .textOverflow({ overflow: TextOverflow.Ellipsis })

                SymbolGlyph(Symbols.expand)
                  .fontSize('12vp')
                  .fontColor([Colors.tertiary])
                  .accessibilityLevel('no')
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
            }
            .width('100%')
            .padding(0)
            .backgroundColor(this.pressedId === '__more__' ? Colors.pressOverlay : Color.Transparent)
            .onTouch((event: TouchEvent) => {
              ButtonStyles.handlePressTouch(event, (pressed: boolean) => {
                this.pressedId = pressed ? '__more__' : '';
              });
            })
            .onClick(() => {
              Haptics.tap();
              this.onOpenPlace(this.bundle.summary.overflowTarget);
            })
            .id('welcome.needs_you.more')
          }
        }
        .width('100%')
        .backgroundColor(Colors.surface)
        .background(this.dockDualShadowUnderlay)
        .overlay(this.dockSpecularTopRim(), { align: Alignment.Top })
        .borderRadius(Tokens.radiusCard)
        .clip(true)
        .border({
          width: PhoneStyle.surfaceEdgeWidth(0.5),
          color: PhoneStyle.cardBorder(this.env.dark),
          radius: Tokens.radiusCard
        })
        .shadow(PhoneStyle.cardElevation(this.env.dark))
      }
      .width('100%')
      .id('shell.needs_you')
    }
  }
}
