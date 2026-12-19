import { common } from '@kit.AbilityKit';
import { LengthMetrics } from '@kit.ArkUI';
import {
  WEEKLY_REVIEW_SOURCES,
  weeklyReviewPageScript
} from '../core/WeeklyReview';
import type {
  ReviewRhythmDay,
  ReviewSettingsState,
  ReviewSlideItem,
  ReviewSlideMeasure,
  ReviewSlidePage,
  ReviewSourceKey,
  ReviewSummaryEntry,
  WeeklyReviewEntry
} from '../core/WeeklyReview';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { IconActions } from '../design/IconActions';
import { PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { PhoneStyle } from '../design/PhoneStyle';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { WeeklyReviewModel, weeklyReviewModel } from '../models/WeeklyReviewModel';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

const WEEKDAYS: number[] = [1, 2, 3, 4, 5, 6, 7];

@ComponentV2
export struct WeeklyReviewCallSheet {
  @Require @Param model: ClientModel;
  @Param initialReviewId: string = '';
  @Param initialCallId: string = '';
  @Param autoWalk: boolean = false;
  @Event onClose: () => void = () => {};

  @Local private store: WeeklyReviewModel = weeklyReviewModel;
  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private activeTab: 'walkthrough' | 'history' | 'settings' = 'walkthrough';
  @Local private commandDraft: string = '';
  @Local private timeDraft: string = '17:00';

  private swiperController: SwiperController = new SwiperController();

  private loadForInputs(): void {
    const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    this.store.bind(this.model, host);
    this.store.loadAll(this.model, this.initialReviewId).then(() => {
      if (this.store.settings) this.timeDraft = this.store.settings.time;
      if (this.autoWalk && this.store.selected && this.store.selected.pages.length > 0) {
        this.activeTab = 'walkthrough';
        this.store.startWalkthrough(this.model, this.store.selected, this.initialCallId);
      }
    }).catch(() => {});
  }

  aboutToAppear(): void {
    this.loadForInputs();
  }

  @Monitor('initialReviewId', 'initialCallId', 'autoWalk')
  onLaunchInputsChanged(): void {
    this.loadForInputs();
  }

  aboutToDisappear(): void {
    if (this.store.walkthroughActive) {
      this.store.stopWalkthrough().catch(() => {});
    }
  }

  @Monitor('store.slideIndex')
  onSlideIndexChanged(): void {
    try {
      this.swiperController.changeIndex(this.store.slideIndex, true);
    } catch (_) {}
  }

  private maxMeasureValue(measures: ReviewSlideMeasure[]): number {
    let top = 1;
    for (const m of measures) {
      if (m.value > top) top = m.value;
    }
    return top;
  }

  private dayTotal(day: ReviewRhythmDay): number {
    let sum = 0;
    for (const h of day.hours) sum += h;
    return sum;
  }

  private formatSlotLabel(iso: string): string {
    const d = new Date(iso);
    if (!Number.isFinite(d.getTime())) return iso;
    const month = String(d.getMonth() + 1).padStart(2, '0');
    const day = String(d.getDate()).padStart(2, '0');
    const hh = String(d.getHours()).padStart(2, '0');
    const mm = String(d.getMinutes()).padStart(2, '0');
    return month + '-' + day + ' ' + hh + ':' + mm;
  }

  private weekdayLabel(day: number): string {
    return tr('weekly_review_day_' + String(day));
  }

  private sourceEnabled(settings: ReviewSettingsState, key: ReviewSourceKey): boolean {
    if (key === 'todos') return settings.sources.todos;
    if (key === 'assistant') return settings.sources.assistant;
    if (key === 'conversations') return settings.sources.conversations;
    if (key === 'agents') return settings.sources.agents;
    if (key === 'chats') return settings.sources.chats;
    return settings.sources.knowledge;
  }

  private updateSettings(patch: (cur: ReviewSettingsState) => ReviewSettingsState): void {
    const cur = this.store.settings;
    if (!cur) return;
    const next = patch(cur);
    this.store.saveSettings(this.model, next).catch(() => {});
  }

  private commitTimeDraft(): void {
    const trimmed = this.timeDraft.trim();
    if (/^([01]\d|2[0-3]):[0-5]\d$/.test(trimmed) && this.store.settings && trimmed !== this.store.settings.time) {
      this.updateSettings((cur: ReviewSettingsState): ReviewSettingsState => ({
        enabled: cur.enabled, weekday: cur.weekday, time: trimmed, sources: cur.sources, call: cur.call
      }));
    }
  }

  private toggleSource(key: ReviewSourceKey, value: boolean): void {
    this.updateSettings((cur: ReviewSettingsState): ReviewSettingsState => ({
      enabled: cur.enabled,
      weekday: cur.weekday,
      time: cur.time,
      call: cur.call,
      sources: {
        todos: key === 'todos' ? value : cur.sources.todos,
        assistant: key === 'assistant' ? value : cur.sources.assistant,
        conversations: key === 'conversations' ? value : cur.sources.conversations,
        agents: key === 'agents' ? value : cur.sources.agents,
        chats: key === 'chats' ? value : cur.sources.chats,
        knowledge: key === 'knowledge' ? value : cur.sources.knowledge
      }
    }));
  }

  private submitCommandOrQuestion(): void {
    const text = this.commandDraft.trim();
    if (!text) return;
    Haptics.tap();
    this.commandDraft = '';
    this.store.handleVoiceCommand(this.model, text).catch(() => {});
  }

  @Builder slideCard(page: ReviewSlidePage, index: number, total: number) {
    Scroll() {
      Column({ space: Tokens.spaceM }) {
        Row({ space: Tokens.spaceS }) {
          PersonaStatusPill({
            label: tr('weekly_review_kind_' + page.kind),
            tone: page.kind === 'stuck' ? 'danger' : page.kind === 'highlights' ? 'working' : 'neutral'
          })
          Blank().layoutWeight(1)
          Text(String(index + 1) + ' / ' + String(total))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontFeature(Tokens.tabularNumerals)
            .fontColor(Colors.secondary)
        }
        .width('100%')

        Text(page.title)
          .fontSize(Tokens.typeSize('pageTitle', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('pageTitle'))
          .maxFontScale(Tokens.typeMaxScale('pageTitle'))
          .fontWeight(FontWeight.Bold)
          .fontColor(Colors.ink)
          .width('100%')

        if (page.lead) {
          Text(page.lead)
            .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyReading'))
            .maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        if (page.measures.length > 0) {
          Column({ space: Tokens.spaceS }) {
            ForEach(page.measures, (m: ReviewSlideMeasure) => {
              Column({ space: 4 }) {
                Row({ space: Tokens.spaceS }) {
                  Text(m.label)
                    .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('secondary'))
                    .maxFontScale(Tokens.typeMaxScale('secondary'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .layoutWeight(1)
                  Text(String(m.value) + ' ' + tr('weekly_review_unit_' + m.unit))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.link)
                }
                .width('100%')
                Progress({ value: m.value, total: this.maxMeasureValue(page.measures), type: ProgressType.Linear })
                  .color(Colors.link)
                  .backgroundColor(Colors.control)
                  .width('100%')
                  .height(6)
              }
              .width('100%')
            }, (m: ReviewSlideMeasure) => m.label + ':' + String(m.value) + ':' + m.unit)
          }
          .width('100%')
        }

        if (page.items.length > 0) {
          Column({ space: Tokens.spaceS }) {
            ForEach(page.items, (item: ReviewSlideItem, idx: number) => {
              Column({ space: 2 }) {
                Text(item.text)
                  .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('bodyUi'))
                  .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                  .fontWeight(FontWeight.Medium)
                  .fontColor(Colors.ink)
                  .width('100%')
                if (item.detail) {
                  Text(item.detail)
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontColor(Colors.secondary)
                    .width('100%')
                }
                if (item.project) {
                  Text(item.project)
                    .fontSize(Tokens.typeSize('badge', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('badge'))
                    .maxFontScale(Tokens.typeMaxScale('badge'))
                    .fontColor(Colors.link)
                }
              }
              .width('100%')
              .padding(Tokens.inset)
              .backgroundColor(Colors.control)
              .borderRadius(Tokens.radiusControl)
            }, (item: ReviewSlideItem, idx: number) => String(idx) + ':' + item.text)
          }
          .width('100%')
        }

        if (page.days.length > 0) {
          Column({ space: Tokens.spaceXs }) {
            ForEach(page.days, (day: ReviewRhythmDay) => {
              Row({ space: Tokens.spaceS }) {
                Text(day.date)
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.secondary)
                  .width(96)
                Progress({ value: this.dayTotal(day), total: 48, type: ProgressType.Linear })
                  .color(Colors.ai)
                  .backgroundColor(Colors.control)
                  .layoutWeight(1)
                  .height(8)
                Text(String(this.dayTotal(day)))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .fontFeature(Tokens.tabularNumerals)
                  .fontColor(Colors.ink)
                  .width(28)
                  .textAlign(TextAlign.End)
              }
              .width('100%')
              .alignItems(VerticalAlign.Center)
            }, (day: ReviewRhythmDay) => day.date)
          }
          .width('100%')
        }

        if (weeklyReviewPageScript(page)) {
          Text(weeklyReviewPageScript(page))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
            .padding(Tokens.inset)
            .backgroundColor(Colors.grouped)
            .borderRadius(Tokens.radiusControl)
        }
      }
      .width('100%')
      .padding(Tokens.page)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.surface)
    .borderRadius(Tokens.radiusCard)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
  }

  @Builder meetingBar(review: WeeklyReviewEntry) {
    if (review.meeting) {
      Column({ space: Tokens.spaceS }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('weekly_review_meeting_title'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .layoutWeight(1)
          PersonaStatusPill({
            label: tr('weekly_review_meeting_' + review.meeting.state),
            tone: review.meeting.state === 'booked' ? 'teal' : 'neutral'
          })
        }
        .width('100%')

        if (review.meeting.at) {
          Text(tr('weekly_review_meeting_booked_at').replace('{time}', this.formatSlotLabel(review.meeting.at)))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
        }

        if (this.store.meetingError) {
          Text(tr(this.store.meetingError))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger)
            .width('100%')
            .id('weekly.review.meeting.error')
        }

        if (review.meeting.slots.length > 0) {
          Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            ForEach(review.meeting.slots, (slot: string) => {
              Button(this.formatSlotLabel(slot), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: 34 })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                .responseRegion(ButtonStyles.barTouchRegion(34))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(review.meeting?.at === slot ? Colors.onAction : Colors.link)
                .backgroundColor(review.meeting?.at === slot ? Colors.link : Colors.selection)
                .enabled(!this.store.pickingMeeting)
                .onClick(() => {
                  Haptics.tap();
                  this.store.pickMeeting(this.model, review.id, 'slot', slot).catch(() => {});
                })
                .id('weekly.review.slot.' + slot)
            }, (slot: string) => slot + ':' + (review.meeting?.at === slot ? '1' : '0'))
          }
          .width('100%')
        }

        Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceS), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
          if (review.meeting.state === 'booked') {
            Button(tr('weekly_review_call_me_now'), { type: ButtonType.Capsule })
              .constraintSize({ minHeight: 36 })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              .responseRegion(ButtonStyles.barTouchRegion(36))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .backgroundColor(Colors.action)
              .fontColor(Colors.onAction)
              .enabled(!this.store.pickingMeeting)
              .onClick(() => {
                Haptics.impactMedium();
                this.store.pickMeeting(this.model, review.id, 'call').catch(() => {});
              })
              .id('weekly.review.call_now')
          }
          Button(tr('weekly_review_choice_document'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: 36 })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .responseRegion(ButtonStyles.barTouchRegion(36))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .backgroundColor(Colors.control)
            .fontColor(Colors.ink)
            .enabled(!this.store.pickingMeeting)
            .onClick(() => {
              Haptics.tap();
              this.store.pickMeeting(this.model, review.id, 'document').catch(() => {});
            })
            .id('weekly.review.choice.document')
          Button(tr('weekly_review_choice_skip'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: 36 })
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .responseRegion(ButtonStyles.barTouchRegion(36))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .backgroundColor(Colors.control)
            .fontColor(Colors.secondary)
            .enabled(!this.store.pickingMeeting)
            .onClick(() => {
              Haptics.tap();
              this.store.pickMeeting(this.model, review.id, 'skip').catch(() => {});
            })
            .id('weekly.review.choice.skip')
        }
        .width('100%')
      }
      .width('100%')
      .padding(Tokens.inset)
      .backgroundColor(Colors.surface)
      .borderRadius(Tokens.radiusCard)
      .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.env.dark), radius: Tokens.radiusCard })
    }
  }

  @Builder walkthroughTab() {
    Column({ space: Tokens.spaceS }) {
      if (this.store.loading) {
        Row({ space: Tokens.gap }) {
          LoadingProgress().width(24).height(24).color(Colors.link)
          Text(tr('loading'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .padding(Tokens.page)
      } else if (this.store.unsupported) {
        Text(tr('weekly_review_unsupported'))
          .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary'))
          .maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
          .padding(Tokens.page)
      } else if (!this.store.selected) {
        Column({ space: Tokens.gap }) {
          Text(tr('weekly_review_empty'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
          Button(tr('weekly_review_prepare_now'))
            .attributeModifier(ButtonStyles.primary)
            .enabled(!this.store.preparing)
            .onClick(() => {
              Haptics.tap();
              this.store.prepareNow(this.model).catch(() => {});
            })
            .id('weekly.review.prepare')
        }
        .width('100%')
        .padding(Tokens.page)
      } else if (this.store.selected.pages.length === 0) {
        Column({ space: Tokens.gap }) {
          Text(this.store.selected.title)
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
          Text(tr(this.store.selected.state === 'preparing' ? 'weekly_review_preparing' : 'weekly_review_failed'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .width('100%')
        .padding(Tokens.page)
      } else {
        Swiper(this.swiperController) {
          ForEach(this.store.selected.pages, (page: ReviewSlidePage, idx: number) => {
            this.slideCard(page, idx, this.store.selected ? this.store.selected.pages.length : 1)
          }, (page: ReviewSlidePage, idx: number) =>
            (this.store.selected ? this.store.selected.id + ':' + String(this.store.selected.version) + ':' : '') +
            page.kind + ':' + String(idx) + ':' + page.title)
        }
        .index(this.store.slideIndex)
        .loop(false)
        .indicator(false)
        .onChange((nextIdx: number) => {
          if (nextIdx !== this.store.slideIndex) {
            this.store.turnToSlide(nextIdx);
          }
        })
        .width('100%')
        .layoutWeight(1)
        .id('weekly.review.swiper')

        // Open-question detour answer banner
        if (this.store.detourQuestion) {
          Column({ space: Tokens.spaceXs }) {
            Text(tr('weekly_review_detour_label').replace('{q}', this.store.detourQuestion))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.link)
              .width('100%')
            Text(this.store.detourPending ? tr('weekly_review_detour_checking') : this.store.detourAnswer)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontColor(Colors.ink)
              .width('100%')
          }
          .width('100%')
          .padding(Tokens.inset)
          .backgroundColor(Colors.selection)
          .borderRadius(Tokens.radiusCard)
          .id('weekly.review.detour')
        }

        // Slide + Voice Walkthrough Controls
        Row({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.collapse).fontSize('16vp').fontColor([Colors.ink])
          }
          .attributeModifier(ButtonStyles.icon)
          .enabled(this.store.slideIndex > 0)
          .accessibilityText(tr('weekly_review_cmd_back'))
          .onClick(() => {
            Haptics.tap();
            this.store.turnToSlide(Math.max(0, this.store.slideIndex - 1));
          })
          .id('weekly.review.prev')

          Button(tr(this.store.walkthroughActive && this.store.voicePlaying ? 'weekly_review_pause_voice' : 'weekly_review_play_voice'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.touch })
            .layoutWeight(1)
            .backgroundColor(this.store.walkthroughActive ? Colors.selection : Colors.action)
            .fontColor(this.store.walkthroughActive ? Colors.link : Colors.onAction)
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .onClick(() => {
              Haptics.tap();
              if (this.store.walkthroughActive && this.store.voicePlaying) {
                this.store.pauseVoice();
              } else if (this.store.selected) {
                if (this.store.walkthroughActive) this.store.readCurrentSlide();
                else this.store.startWalkthrough(this.model, this.store.selected, this.initialCallId);
              }
            })
            .id('weekly.review.play')

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.refresh).fontSize('16vp').fontColor([Colors.ink])
          }
          .attributeModifier(ButtonStyles.icon)
          .accessibilityText(tr('weekly_review_cmd_again'))
          .onClick(() => {
            Haptics.tap();
            this.store.readCurrentSlide();
          })
          .id('weekly.review.again')

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.expand).fontSize('16vp').fontColor([Colors.ink])
          }
          .attributeModifier(ButtonStyles.icon)
          .enabled(this.store.slideIndex + 1 < this.store.selected.pages.length)
          .accessibilityText(tr('weekly_review_cmd_next'))
          .onClick(() => {
            Haptics.tap();
            this.store.turnToSlide(this.store.slideIndex + 1);
          })
          .id('weekly.review.next')
        }
        .width('100%')

        // Live voice-command preview banner (separate from commandDraft so partials never clobber typed text)
        if (this.store.voiceListening && this.store.voicePreview) {
          Text(this.store.voicePreview)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.link)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
            .backgroundColor(Colors.selection)
            .borderRadius(Tokens.radiusControl)
            .id('weekly.review.voice.preview')
        }

        // Voice command / Open-question input bar
        Row({ space: Tokens.spaceXs }) {
          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(this.store.voiceListening ? IconActions.symbol('voice_interrupt') : $r('sys.symbol.mic_fill'))
              .fontSize('18vp')
              .fontColor([this.store.voiceListening ? Colors.onAction : Colors.link])
          }
          .buttonStyle(this.store.voiceListening ? ButtonStyleMode.EMPHASIZED : ButtonStyleMode.NORMAL)
          .backgroundColor(this.store.voiceListening ? Colors.danger : Colors.control)
          .width(Tokens.touch)
          .height(Tokens.touch)
          .padding(0)
          .accessibilityText(tr('weekly_review_voice_cmd_hint'))
          .onClick(() => {
            Haptics.tap();
            if (this.store.voiceListening) this.store.stopVoiceCommandListen();
            else this.store.startVoiceCommandListen(this.model);
          })
          .id('weekly.review.mic')

          TextInput({
            text: this.commandDraft,
            placeholder: tr('weekly_review_command_placeholder')
          })
            .layoutWeight(1)
            .constraintSize({ minHeight: Tokens.touch })
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .placeholderColor(Colors.tertiary)
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusCapsule)
            .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
            .onChange((val: string) => { this.commandDraft = val; })
            .onSubmit(() => this.submitCommandOrQuestion())
            .id('weekly.review.command.input')

          Button({ type: ButtonType.Circle }) {
            SymbolGlyph(Symbols.send).fontSize('16vp').fontColor([Colors.onAction])
          }
          .attributeModifier(ButtonStyles.iconPrimary)
          .enabled(this.commandDraft.trim().length > 0)
          .accessibilityText(tr('send'))
          .onClick(() => this.submitCommandOrQuestion())
          .id('weekly.review.command.send')
        }
        .width('100%')

        this.meetingBar(this.store.selected)
      }
    }
    .width('100%')
    .layoutWeight(1)
    .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.page })
  }

  @Builder historyTab() {
    Column({ space: Tokens.spaceS }) {
      Button(tr(this.store.preparing ? 'weekly_review_preparing' : 'weekly_review_prepare_now'))
        .attributeModifier(ButtonStyles.primary)
        .width('100%')
        .enabled(!this.store.preparing)
        .onClick(() => {
          Haptics.tap();
          this.store.prepareNow(this.model).catch(() => {});
        })
        .id('weekly.review.history.prepare')

      List({ space: Tokens.spaceXs }) {
        ForEach(this.store.reviews, (rev: ReviewSummaryEntry) => {
          ListItem() {
            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.gap }) {
                Column({ space: 2 }) {
                  Text(rev.title)
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontWeight(FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .width('100%')
                  Text(rev.id + ' · v' + String(rev.version))
                    .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('caption'))
                    .maxFontScale(Tokens.typeMaxScale('caption'))
                    .fontFeature(Tokens.tabularNumerals)
                    .fontColor(Colors.secondary)
                    .width('100%')
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                PersonaStatusPill({
                  label: tr('weekly_review_state_' + rev.state),
                  tone: rev.state === 'ready' ? 'teal' : rev.state === 'failed' ? 'danger' : 'working'
                })
              }
              .width('100%')
              .padding(Tokens.inset)
            }
            .buttonStyle(ButtonStyleMode.TEXTUAL)
            .backgroundColor(Colors.surface)
            .borderRadius(Tokens.radiusCard)
            .constraintSize({ minHeight: Tokens.touch })
            .width('100%')
            .onClick(() => {
              Haptics.selection();
              this.store.loadReview(this.model, rev.id).then(() => {
                this.activeTab = 'walkthrough';
              }).catch(() => {});
            })
            .id('weekly.review.row.' + rev.id)
          }
        }, (rev: ReviewSummaryEntry) => rev.id + ':' + rev.state + ':' + String(rev.version))
      }
      .width('100%')
      .layoutWeight(1)
    }
    .width('100%')
    .layoutWeight(1)
    .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.page })
  }

  @Builder settingsTab() {
    Scroll() {
      Column({ space: Tokens.spaceM }) {
        if (this.store.settings) {
          Row({ space: Tokens.gap }) {
            Column({ space: 2 }) {
              Text(tr('weekly_review_settings_enabled'))
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontWeight(FontWeight.Medium)
                .fontColor(Colors.ink)
              Text(tr('weekly_review_settings_enabled_hint'))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.secondary)
            }
            .layoutWeight(1)
            .alignItems(HorizontalAlign.Start)
            Toggle({ type: ToggleType.Switch, isOn: this.store.settings.enabled })
              .selectedColor(Colors.action)
              .accessibilityText(tr('weekly_review_settings_enabled'))
              .onChange((on: boolean) => {
                this.updateSettings((cur: ReviewSettingsState): ReviewSettingsState => ({
                  enabled: on, weekday: cur.weekday, time: cur.time, sources: cur.sources, call: cur.call
                }));
              })
              .id('weekly.review.settings.enabled')
          }
          .width('100%')
          .padding(Tokens.inset)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusCard)

          Column({ space: Tokens.spaceS }) {
            Text(tr('weekly_review_settings_weekday'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            Flex({ wrap: FlexWrap.Wrap, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
              ForEach(WEEKDAYS, (day: number) => {
                Button(this.weekdayLabel(day), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: 34 })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .responseRegion(ButtonStyles.barTouchRegion(34))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .backgroundColor(this.store.settings?.weekday === day ? Colors.action : Colors.control)
                  .fontColor(this.store.settings?.weekday === day ? Colors.onAction : Colors.ink)
                  .onClick(() => {
                    Haptics.selection();
                    this.updateSettings((cur: ReviewSettingsState): ReviewSettingsState => ({
                      enabled: cur.enabled, weekday: day, time: cur.time, sources: cur.sources, call: cur.call
                    }));
                  })
                  .id('weekly.review.weekday.' + String(day))
              }, (day: number) => String(day) + ':' + (this.store.settings?.weekday === day ? '1' : '0'))
            }
            .width('100%')

            Row({ space: Tokens.gap }) {
              Text(tr('weekly_review_settings_time'))
                .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('secondary'))
                .maxFontScale(Tokens.typeMaxScale('secondary'))
                .fontColor(Colors.ink)
                .layoutWeight(1)
              TextInput({ text: this.timeDraft, placeholder: '17:00' })
                .width(100)
                .constraintSize({ minHeight: Tokens.touch })
                .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyUi'))
                .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                .fontColor(Colors.ink)
                .placeholderColor(Colors.tertiary)
                .fontFeature(Tokens.tabularNumerals)
                .backgroundColor(Colors.control)
                .borderRadius(Tokens.radiusControl)
                .onChange((val: string) => { this.timeDraft = val; })
                .onBlur(() => this.commitTimeDraft())
                .onSubmit(() => this.commitTimeDraft())
                .id('weekly.review.settings.time')
              if (/^([01]\d|2[0-3]):[0-5]\d$/.test(this.timeDraft.trim()) && this.timeDraft.trim() !== this.store.settings.time) {
                Button(tr('save'), { type: ButtonType.Capsule })
                  .constraintSize({ minHeight: 36 })
                  .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
                  .responseRegion(ButtonStyles.barTouchRegion(36))
                  .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('caption'))
                  .maxFontScale(Tokens.typeMaxScale('caption'))
                  .backgroundColor(Colors.action)
                  .fontColor(Colors.onAction)
                  .onClick(() => {
                    Haptics.tap();
                    this.commitTimeDraft();
                  })
                  .id('weekly.review.settings.time.save')
              }
            }
            .width('100%')
          }
          .width('100%')
          .padding(Tokens.inset)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusCard)

          // Call Mode (ring | notify)
          Column({ space: Tokens.spaceS }) {
            Text(tr('weekly_review_settings_call_mode'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            Row({ space: Tokens.spaceS }) {
              Button(tr('weekly_review_call_mode_ring'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.touch })
                .layoutWeight(1)
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .backgroundColor(this.store.settings.call === 'ring' ? Colors.action : Colors.control)
                .fontColor(this.store.settings.call === 'ring' ? Colors.onAction : Colors.ink)
                .onClick(() => {
                  Haptics.selection();
                  this.updateSettings((cur: ReviewSettingsState): ReviewSettingsState => ({
                    enabled: cur.enabled, weekday: cur.weekday, time: cur.time, sources: cur.sources, call: 'ring'
                  }));
                })
                .id('weekly.review.call_mode.ring')
              Button(tr('weekly_review_call_mode_notify'), { type: ButtonType.Capsule })
                .constraintSize({ minHeight: Tokens.touch })
                .layoutWeight(1)
                .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('buttonSecondary'))
                .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
                .backgroundColor(this.store.settings.call === 'notify' ? Colors.action : Colors.control)
                .fontColor(this.store.settings.call === 'notify' ? Colors.onAction : Colors.ink)
                .onClick(() => {
                  Haptics.selection();
                  this.updateSettings((cur: ReviewSettingsState): ReviewSettingsState => ({
                    enabled: cur.enabled, weekday: cur.weekday, time: cur.time, sources: cur.sources, call: 'notify'
                  }));
                })
                .id('weekly.review.call_mode.notify')
            }
            .width('100%')
          }
          .width('100%')
          .padding(Tokens.inset)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusCard)

          // Sources switches
          Column({ space: Tokens.spaceXs }) {
            Text(tr('weekly_review_settings_sources'))
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
              .width('100%')
            ForEach(WEEKLY_REVIEW_SOURCES.slice(), (src: ReviewSourceKey) => {
              Row({ space: Tokens.gap }) {
                Text(tr('weekly_review_source_' + src))
                  .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
                  .minFontScale(Tokens.typeMinScale('secondary'))
                  .maxFontScale(Tokens.typeMaxScale('secondary'))
                  .fontColor(Colors.ink)
                  .layoutWeight(1)
                Toggle({ type: ToggleType.Switch, isOn: this.store.settings ? this.sourceEnabled(this.store.settings, src) : true })
                  .selectedColor(Colors.action)
                  .accessibilityText(tr('weekly_review_source_' + src))
                  .onChange((on: boolean) => this.toggleSource(src, on))
                  .id('weekly.review.source.' + src)
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.touch })
              .alignItems(VerticalAlign.Center)
            }, (src: ReviewSourceKey) => src + ':' + (this.store.settings && this.sourceEnabled(this.store.settings, src) ? '1' : '0'))
          }
          .width('100%')
          .padding(Tokens.inset)
          .backgroundColor(Colors.surface)
          .borderRadius(Tokens.radiusCard)
        }
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, bottom: Tokens.page })
    }
    .width('100%')
    .layoutWeight(1)
  }

  build() {
    Column({ space: Tokens.spaceS }) {
      PersonaSheetHeader({
        title: tr('weekly_review_title'),
        subtitle: this.store.selected ? this.store.selected.title : tr('weekly_review_subtitle'),
        onClose: () => {
          this.store.stopWalkthrough().catch(() => {});
          this.onClose();
        }
      })

      Row({ space: Tokens.spaceXs }) {
        ForEach(['walkthrough', 'history', 'settings'], (tab: string) => {
          Button(tr('weekly_review_tab_' + tab), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: 36 })
            .responseRegion(ButtonStyles.barTouchRegion(36))
            .layoutWeight(1)
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(this.activeTab === tab ? FontWeight.Medium : FontWeight.Normal)
            .backgroundColor(this.activeTab === tab ? Colors.action : Colors.control)
            .fontColor(this.activeTab === tab ? Colors.onAction : Colors.secondary)
            .onClick(() => {
              Haptics.selection();
              this.activeTab = tab as 'walkthrough' | 'history' | 'settings';
            })
            .id('weekly.review.tab.' + tab)
        }, (tab: string) => tab + ':' + (this.activeTab === tab ? '1' : '0'))
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page })

      if (this.activeTab === 'walkthrough') {
        this.walkthroughTab()
      } else if (this.activeTab === 'history') {
        this.historyTab()
      } else {
        this.settingsTab()
      }
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('weekly.review.sheet')
  }
}
