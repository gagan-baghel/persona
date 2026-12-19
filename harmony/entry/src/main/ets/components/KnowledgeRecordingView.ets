import { LengthMetrics } from '@kit.ArkUI';
import type { MeetingAsk } from '../models/MeetingRoom';
import { Symbols } from '../design/Symbols';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { Motion } from '../design/Motion';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { NeedsYouPulseDot, WorkingArcSpinner } from './StatusMotionMarks';
import { formatRecordingTitleOrTime, KnowledgeRecording } from '../models/KnowledgeRecording';
import type { KnowledgeRecordingEntry } from '../models/KnowledgeRecording';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';
import { meetingEcho } from '../platform/MeetingEchoPreference';
import type { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { formatTapeClock } from '../core/MeetingTapes';
import { formatMeetingReminderDurationParts } from '../core/SupervisionFleet';
import { MeetingTapesPage } from './MeetingTapesPage';

/** Capture controls for the local recording owned by the current Knowledge Hub/manager. */
@ComponentV2
export struct KnowledgeRecordingView {
  @Event onStart:()=>void=()=>{};
  @Local roomQuestion:string='';
  @Require @Param model: KnowledgeRecording;
  @Param clientModel: ClientModel | undefined = undefined;
  @Param recordingAllowed: boolean = true;
  @Event onDeleteLocal: () => void = () => {};
  @Local private environment: NativeEnvironment = nativeEnvironment;
  @Local private meetingTapesOpen: boolean = false;

  @Local elapsed: number = 0;
  private tick: number = -1;
  aboutToAppear(): void { meetingEcho.load(this.getUIContext().getHostContext()); this.updateClock(); }
  @Monitor('model.captureState','model.entry') updateClock(): void {
    if (this.tick !== -1) clearInterval(this.tick);
    this.tick = -1;
    const start = this.model.entry ? Date.parse(this.model.entry.startedAt) : 0;
    if (this.model.captureState !== 'recording' || !Number.isFinite(start) || !start) {
      this.elapsed = this.model.entry?.duration || 0; return;
    }
    const update = ():void => { this.elapsed = Math.max(0,(Date.now() - start) / 1000); };
    update(); this.tick = setInterval(update,1000);
  }
  private duration(): string {
    const n = Math.floor(this.elapsed);
    return String(Math.floor(n/60)).padStart(2,'0') + ':' + String(n%60).padStart(2,'0');
  }
  aboutToDisappear(): void {
    if (this.tick !== -1) clearInterval(this.tick);
    this.tick = -1;
    this.model.stopForBackground().catch(() => undefined);
  }

  private statusKey(): string {
    if (this.model.captureState === 'requesting') return 'knowledge_recording_requesting';
    if (this.model.captureState === 'recording') return 'knowledge_recording_active';
    if (this.model.transcriptionState === 'transcribing') return 'knowledge_recording_transcribing';
    if (this.model.transcriptionState === 'complete') {
      if (this.model.uploadState === 'uploading') return 'knowledge_recording_uploading';
      if (this.model.uploadState === 'stored') return 'knowledge_recording_uploaded';
      if (this.model.uploadState === 'unknown') return 'knowledge_recording_upload_unknown';
      if (this.model.uploadState === 'failed') return 'knowledge_recording_upload_failed';
      if (this.model.uploadState === 'deleted') return 'knowledge_recording_deleted';
      if (this.model.uploadState === 'stale') return 'knowledge_recording_stale';
      if (this.model.uploadState === 'expired') return 'knowledge_recording_expired';
      return 'knowledge_recording_transcribed';
    }
    if (this.model.captureState === 'stopped') return 'knowledge_recording_stopped';
    return 'knowledge_recording_capture_ready';
  }

  private transcribeLabel(): string {
    return this.model.transcriptionState === 'failed' ? tr('knowledge_recording_retry_transcribe') : tr('knowledge_recording_transcribe');
  }

  private confirmTranscription(): void {
    const owner = this.model, entry = owner.entry;
    if (!entry || !owner.canTranscribe()) return;
    this.getUIContext().showAlertDialog({ title: this.transcribeLabel(), message: tr('knowledge_recording_save_notice'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: { value: tr('confirm'), action: () => {
        if (this.model === owner && owner.entry === entry && owner.canTranscribe()) owner.transcribeAndUpload().catch(() => false);
      } } });
  }

  private recordingOptions(): SelectOption[] {
    return this.model.entries.map((entry: KnowledgeRecordingEntry): SelectOption => ({
      value: formatRecordingTitleOrTime(entry.title, entry.startedAt, tr('knowledge_kind_recordings'))
    }));
  }

  private recordingIndex(): number {
    const selectedId = this.model.entry?.id || '';
    const index = this.model.entries.findIndex((entry: KnowledgeRecordingEntry) => entry.id === selectedId);
    return index >= 0 ? index : 0;
  }

  private canWithdraw():boolean {
    return ['negotiating','connecting','live','reconnecting','waiting_network','finishing'].includes(this.model.hubAudio.phase);
  }
  private hubStatus():string {
    const phase=this.model.hubAudio.phase;
    if (phase==='device') return this.model.entry?.effectiveTranscription==='device' ? 'meeting_audio_fallback' : 'meeting_audio_previous';
    return 'meeting_audio_'+phase;
  }
  private hasHubTranscription():boolean {
    return this.model.hubAudio.phase!=='device' || this.model.entry?.askedTranscription==='hub';
  }
  private phoneLines():boolean {
    return this.model.hubAudio.usePhoneLines(this.model.entry?.roomRole || 'off');
  }
  private currentLine():string { return this.phoneLines() ? this.model.room.latest : this.model.hubAudio.latestLine; }
  private currentCaption():string {
    return this.model.hubAudio.showCaption() ? this.model.hubAudio.caption : '';
  }
  @Builder hubTranscription() {
    Column({space:7}) {
      Text(tr('meeting_cloud_transcription'))
        .fontSize(Tokens.typeSize('sectionHeader', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('sectionHeader')).maxFontScale(Tokens.typeMaxScale('sectionHeader'))
        .fontWeight(600).fontColor(Colors.ink)
      Text(tr(this.hubStatus()))
        .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary).id('recordings.hub.status')
      if (this.model.hubAudio.problem && this.model.hubAudio.problem!=='no_interim' && this.model.hubAudio.phase==='live') {
        Text(tr('meeting_audio_processing_problem'))
          .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.working)
      }
      if (this.model.hubAudio.ackSeconds>0) {
        Text(tr('meeting_audio_received').replace('{seconds}',String(Math.floor(this.model.hubAudio.ackSeconds))))
          .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontFeature(Tokens.tabularNumerals)
          .fontColor(Colors.secondary).id('recordings.hub.received')
      }
      if (this.currentLine() || this.currentCaption()) {
        if (this.currentLine()) {
          Text(tr(this.phoneLines() ? 'phone_meeting_local_transcription' : 'meeting_cloud_transcription'))
            .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).id('recordings.hub.source')
          Text(this.currentLine())
            .fontSize(Tokens.typeSize('bodyReading', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyReading')).maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .fontColor(Colors.ink)
            .copyOption(CopyOptions.LocalDevice).width('100%').id('recordings.hub.line')
        }
        if (this.currentCaption()) {
          if (this.phoneLines() || !this.currentLine()) Text(tr('meeting_cloud_transcription'))
            .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).id('recordings.hub.captionSource')
          Text(this.currentCaption())
            .fontSize(Tokens.typeSize('bodyReading', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyReading')).maxFontScale(Tokens.typeMaxScale('bodyReading'))
            .fontColor(Colors.secondary).width('100%').id('recordings.hub.caption')
        }
      } else if (this.phoneLines() && this.model.entry?.roomRole==='off' && this.model.roomSpeechProblem) {
        Text(tr(this.model.roomSpeechProblem))
          .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary)
      }
      if (this.canWithdraw()) {
        Button(tr('meeting_audio_withdraw'),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .constraintSize({minHeight:Tokens.controlBar})
          .fontColor(Colors.danger).onClick(() => { Haptics.attention(); this.model.withdrawHubAudio(); }).id('recordings.hub.withdraw')
        Text(tr('meeting_audio_withdraw_note'))
          .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
      }
    }.width('100%').alignItems(HorizontalAlign.Start).padding(15).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(this.environment.dark),radius:PhoneStyle.cardRadius})
      .shadow(PhoneStyle.cardElevation(this.environment.dark)).id('recordings.hub')
  }

  private reminderPromptText(): string {
    const reason = this.model.hubAudio.reminderReason;
    const mins = this.model.hubAudio.reminderMinutes;
    if (reason === 'quiet') {
      return tr('supervision_meeting_reminder_quiet').replace('{minutes}', String(mins));
    }
    if (reason === 'long') {
      const parts = formatMeetingReminderDurationParts(mins);
      const duration = parts.hours === 0
        ? tr('supervision_meeting_duration_minutes').replace('{count}', String(parts.minutes))
        : parts.minutes === 0
          ? tr('supervision_meeting_duration_hours').replace('{count}', String(parts.hours))
          : tr('supervision_meeting_duration_hours_minutes').replace('{hours}', String(parts.hours)).replace('{minutes}', String(parts.minutes));
      return tr('supervision_meeting_reminder_long').replace('{duration}', duration);
    }
    return '';
  }

  @Builder hubReminderBanner() {
    if (this.model.hubAudio.reminderReason && this.model.captureState === 'recording') {
      Column({ space: 8 }) {
        Row({ space: 8 }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_triangle_fill'))
            .fontSize('16vp')
            .fontColor([Colors.working])
            .accessibilityLevel('no')
          Text(this.reminderPromptText())
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink)
            .layoutWeight(1)
        }.width('100%').alignItems(VerticalAlign.Top)
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(8), cross: LengthMetrics.vp(6) } }) {
          Button(tr('supervision_meeting_stop'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: 14, right: 14 })
            .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.onAction)
            .backgroundColor(Colors.danger)
            .onClick(() => {
              Haptics.attention();
              this.model.stop().catch(() => false);
            })
            .id('recordings.reminder.stop')
          Button(tr('supervision_meeting_keep_recording'), { type: ButtonType.Capsule })
            .constraintSize({ minHeight: Tokens.controlBar })
            .padding({ left: 14, right: 14 })
            .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('buttonSecondary'))
            .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
            .fontColor(Colors.ink)
            .backgroundColor(Colors.surface)
            .enabled(!this.model.keepingReminder)
            .onClick(() => {
              Haptics.selection();
              this.model.keepReminder().catch(() => false);
            })
            .id('recordings.reminder.keep')
        }.width('100%')
      }
      .width('100%')
      .padding(12)
      .backgroundColor(Colors.workingWash)
      .borderRadius(Tokens.radiusCard)
      .id('recordings.hub.reminder')
    }
  }

  @Builder meetingRoom() {
    Column({space:8}) {
      Text(tr('phone_meeting_room'))
        .fontSize(Tokens.typeSize('sectionHeader', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('sectionHeader')).maxFontScale(Tokens.typeMaxScale('sectionHeader'))
        .fontWeight(600).fontColor(Colors.ink)
      Text(tr(this.model.room.state==='ended' ? 'phone_meeting_closed' : this.model.room.state==='unavailable' ? 'phone_meeting_unavailable' :
        this.model.room.state==='ready' ? 'phone_meeting_live_ready' : 'phone_meeting_live_starting'))
        .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
      if (this.model.roomSpeechProblem) Text(tr(this.model.roomSpeechProblem))
        .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.secondary)
      if (this.model.room.problem) Row({space:8}) {
        Text(tr(this.model.room.problem))
          .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).layoutWeight(1)
        Button(tr('retry'),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .constraintSize({minHeight:Tokens.controlBar})
          .fontColor(Colors.link).onClick(() => { Haptics.tap(); this.model.room.sync(); })
      }.width('100%')
      if (!this.hasHubTranscription() && this.model.room.latest) Text(this.model.room.latest)
        .fontSize(Tokens.typeSize('bodyReading', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('bodyReading')).maxFontScale(Tokens.typeMaxScale('bodyReading'))
        .fontColor(Colors.ink).width('100%').id('recordings.room.line')
      if (this.model.captureState==='recording') Row({space:8}) {
        Text(tr('phone_meeting_speaker'))
          .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.ink).layoutWeight(1)
        Toggle({type:ToggleType.Switch,isOn:this.model.entry?.roomRole==='participant'}).enabled(!this.model.speakerChanging)
          .accessibilityText(tr('phone_meeting_speaker')).onChange((on:boolean)=>{ Haptics.selection(); this.model.setRoomSpeaker(on,meetingEcho.enabled && meetingEcho.supported); })
          .id('recordings.room.speaker')
      }.width('100%')
      ForEach(this.model.room.shownAsks,(ask:MeetingAsk) => {
        Column({space:4}) {
          Text(ask.question)
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(600).fontColor(Colors.ink)
          Text(ask.answer || tr(ask.state==='failed' ? 'phone_meeting_no_answer' : 'pending'))
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }.width('100%').alignItems(HorizontalAlign.Start).id('recordings.room.answer.'+ask.id)
      },(ask:MeetingAsk)=> ask.id + ':' + ask.state + ':' + ask.answer)
      if (this.model.captureState==='recording') Row({space:6}) {
        TextInput({text:this.roomQuestion,placeholder:tr('phone_meeting_question')})
          .fontSize(Tokens.typeSize('bodyUi', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
          .layoutWeight(1)
          .onChange((v:string)=>this.roomQuestion=v).id('recordings.room.question')
        Button(tr('send'),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .constraintSize({minHeight:Tokens.controlBar})
          .enabled(!!this.roomQuestion.trim()).fontColor(Colors.link)
          .onClick(() => { Haptics.tap(); const value=this.roomQuestion; this.roomQuestion=''; this.model.askRoom(value).then((ok:boolean) => { if (!ok && !this.roomQuestion) this.roomQuestion=value; }); })
          .id('recordings.room.ask')
      }.width('100%')
    }.width('100%').alignItems(HorizontalAlign.Start).padding(15).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
      .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(this.environment.dark),radius:PhoneStyle.cardRadius})
      .shadow(PhoneStyle.cardElevation(this.environment.dark)).id('recordings.room')
  }
  private confirmEraseLastTenMinutes(): void {
    this.getUIContext().showAlertDialog({
      title: tr('tapes_roll_erase_confirm_title'),
      message: tr('tapes_roll_erase_confirm_body'),
      primaryButton: { value: tr('cancel'), action: () => {} },
      secondaryButton: {
        value: tr('tapes_roll_erase_confirm_action'),
        fontColor: Colors.danger,
        action: () => {
          Haptics.tick();
          this.model.eraseLastTenMinutes().then((res) => {
            if (res.removedSegments.length > 0 || res.trimmedBytes > 0 || this.model.entry) {
              toastCenter.success(tr('tapes_roll_erased_toast'));
            } else {
              toastCenter.info(tr('tapes_roll_erase_empty_toast'));
            }
          }).catch(() => {
            toastCenter.error(tr('tapes_roll_erase_failed_toast'));
          });
        }
      }
    });
  }

  @Builder rollingRecordingCard() {
    Column({ space: 8 }) {
      Row({ space: 8 }) {
        Column({ space: 2 }) {
          Text(tr('tapes_roll_allday_title'))
            .fontSize(Tokens.typeSize('sectionHeader', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('sectionHeader')).maxFontScale(Tokens.typeMaxScale('sectionHeader'))
            .fontWeight(600).fontColor(Colors.ink)
          Text(tr('tapes_roll_allday_subtitle'))
            .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Toggle({ type: ToggleType.Switch, isOn: this.model.rollingModeEnabled })
          .selectedColor(Colors.action)
          .onChange((on: boolean) => {
            if (on !== this.model.rollingModeEnabled) {
              Haptics.selection();
              this.model.setRollingMode(on);
            }
          })
          .id('knowledge.recording.rolling.toggle')
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlBar })
      .alignItems(VerticalAlign.Center)

      if (this.model.rollingModeEnabled || this.model.rollingSegments.length > 0) {
        Text(
          tr('tapes_roll_allday_coverage')
            .replace('{segments}', String(this.model.rollingSegments.length))
            .replace('{duration}', formatTapeClock(this.model.rollingDurationSec))
        )
          .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .fontFeature(Tokens.tabularNumerals)
          .width('100%')
          .id('knowledge.recording.rolling.coverage')

        Button(tr('tapes_roll_erase_10m'), { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.danger)
          .backgroundColor(Colors.dangerWash)
          .enabled(this.model.canEraseLastTenMinutes())
          .onClick(() => {
            Haptics.tick();
            this.confirmEraseLastTenMinutes();
          })
          .id('knowledge.recording.rolling.erase_10m')
      }

      if (this.clientModel) {
        Button(tr('tapes_roll_open_tapes'), { type: ButtonType.Capsule })
          .width('100%')
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.link)
          .backgroundColor(Colors.needsWash)
          .onClick(() => {
            Haptics.selection();
            this.meetingTapesOpen = true;
          })
          .id('knowledge.recording.open_meeting_tapes')
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding(15)
    .backgroundColor(Colors.surface)
    .borderRadius(PhoneStyle.cardRadius)
    .border({ width: PhoneStyle.surfaceEdgeWidth(0.5), color: PhoneStyle.cardBorder(this.environment.dark), radius: PhoneStyle.cardRadius })
    .shadow(PhoneStyle.cardElevation(this.environment.dark))
    .id('knowledge.recording.rolling.card')
  }

  @Builder meetingTapesSheet() {
    if (this.clientModel) {
      MeetingTapesPage({
        model: this.clientModel,
        onClose: () => { this.meetingTapesOpen = false; }
      })
    }
  }

  build() {
    Column({space:12}) {
      Column({space:8}) {
        Row({space:8}) {
          if (this.model.captureState === 'recording') {
            NeedsYouPulseDot({ dotSize: 9, tint: Colors.danger, surface: Colors.surface, bordered: true })
          }
          SymbolGlyph($r('sys.symbol.mic_fill')).fontSize('19vp').fontColor([Colors.danger])
          Text(tr(this.statusKey()))
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium).fontColor(Colors.ink).layoutWeight(1)
            .id('knowledge.recording.status')
          if (this.model.captureState === 'requesting' || this.model.transcriptionState === 'transcribing' || this.model.uploadState === 'uploading')
            WorkingArcSpinner({ diameter: 16, tint: Colors.working, surface: Color.Transparent, showCoreDot: false })
        }.width('100%').alignItems(VerticalAlign.Center)
        if (this.model.entry) {
          Text(formatRecordingTitleOrTime(this.model.entry.title, this.model.entry.startedAt, tr('knowledge_kind_recordings')))
            .fontSize(Tokens.typeSize('cardTitle', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle')).maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontFeature(Tokens.tabularNumerals).fontWeight(600).fontColor(Colors.ink).maxLines(2)
        }
        Text(this.duration())
          .fontSize(Tokens.typeSize('display', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('display')).maxFontScale(Tokens.typeMaxScale('display'))
          .fontWeight(FontWeight.Bold).fontFeature(Tokens.tabularNumerals).fontColor(Colors.ink).id('knowledge.recording.duration')
        if (this.model.canStop()) Button(tr('knowledge_recording_stop'))
          .fontSize(Tokens.typeSize('buttonPrimary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .width('100%').constraintSize({minHeight:44}).fontColor(Color.White).backgroundColor(Colors.danger)
          .onClick(() => { Haptics.attention(); this.model.stop().catch(() => false); }).id('knowledge.recording.stop')
        else if (this.recordingAllowed) Button(tr('phone_record_start'))
          .fontSize(Tokens.typeSize('buttonPrimary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .width('100%').constraintSize({minHeight:44}).fontColor(Color.White).backgroundColor(Colors.danger)
          .enabled(this.model.canStart())
          .onTouch((event: TouchEvent) => { if (event.type === TouchType.Down && this.model.canStart()) Haptics.tap(); })
          .onClick(() => this.onStart()).id('knowledge.recording.start')
        else Text(tr('xiaoyi_recording_module_off'))
          .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
          .fontColor(Colors.secondary).width('100%').id('knowledge.recording.module_off')
        if (this.model.hubAudio.phase==='device' && this.model.entry?.askedTranscription!=='hub') Text(tr('phone_record_audio_local'))
          .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary).width('100%')
        if (this.model.endedElsewhereNotice) Text(tr('supervision_meeting_ended_elsewhere'))
          .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.working).width('100%').id('knowledge.recording.ended_elsewhere')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(15).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({width:this.model.captureState === 'recording' ? 0.8 : PhoneStyle.surfaceEdgeWidth(0.5),
          color:this.model.captureState === 'recording' ? Colors.danger : PhoneStyle.cardBorder(this.environment.dark),radius:PhoneStyle.cardRadius})
        .shadow(PhoneStyle.cardElevation(this.environment.dark))
        .animation(Motion.state(this.environment.reduceMotion))
      this.hubReminderBanner()
      if (this.hasHubTranscription()) this.hubTranscription()
      if (this.model.room.active && this.model.entry?.roomRole!=='off') this.meetingRoom()
      this.rollingRecordingCard()
      if (this.model.entries.length > 1) Select(this.recordingOptions()).selected(this.recordingIndex())
        .enabled(this.model.canSelectEntry()).onSelect((i:number) => {
          Haptics.selection();
          const selected = this.model.entries[i]; if (selected) this.model.selectEntry(selected.id);
        }).width('100%').id('knowledge.recording.select')
      if (this.model.error) Text(trError(this.model.error))
        .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.danger).width('100%').id('knowledge.recording.error')
      if (this.model.entry && this.model.captureState === 'stopped') Column({space:4}) {
        if (this.model.canPlay()) Button({type:ButtonType.Normal}) {
          Row({space:9}) {
            SymbolGlyph(this.model.playingId ? Symbols.stop : $r('sys.symbol.play_fill')).fontSize('17vp').fontColor([Colors.link])
            Text(tr(this.model.playingId ? 'stop' : 'phone_record_play'))
              .fontSize(Tokens.typeSize('bodyUi', this.environment.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('bodyUi')).maxFontScale(Tokens.typeMaxScale('bodyUi'))
              .fontColor(Colors.ink).layoutWeight(1)
          }.width('100%').constraintSize({minHeight:44})
        }.padding({left:12,right:12}).width('100%').backgroundColor(Colors.surface)
          .onClick(() => { Haptics.tap(); this.model.playSelected().catch(() => false); }).id('knowledge.recording.play')
        if (this.model.canTranscribe()) Button(this.transcribeLabel(),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonPrimary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary')).maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .constraintSize({minHeight:Tokens.controlBar})
          .width('100%').enabled(this.model.canTranscribe()).onClick(() => { Haptics.tap(); this.confirmTranscription(); }).id('knowledge.recording.transcribe')
        if (this.model.transcriptionState === 'transcribing') Button(tr('cancel'),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .constraintSize({minHeight:Tokens.controlBar})
          .onClick(() => { Haptics.tap(); this.model.cancelTranscription().catch(() => undefined); }).id('knowledge.recording.cancel')
        if (this.model.canRetryUpload()) Button(tr('knowledge_recording_retry_upload'),{buttonStyle:ButtonStyleMode.TEXTUAL})
          .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .constraintSize({minHeight:Tokens.controlBar})
          .onClick(() => { Haptics.tap(); this.model.retryUpload().catch(() => false); }).id('knowledge.recording.retry_upload')
      }.width('100%').padding(6).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(this.environment.dark),radius:PhoneStyle.cardRadius})
        .shadow(PhoneStyle.cardElevation(this.environment.dark))
      if (this.model.entry?.transcript) Column({space:6}) {
        Text(tr('knowledge_transcript'))
          .fontSize(Tokens.typeSize('sectionHeader', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('sectionHeader')).maxFontScale(Tokens.typeMaxScale('sectionHeader'))
          .fontWeight(600).fontColor(Colors.secondary)
        Text(this.model.entry!.transcript)
          .fontSize(Tokens.typeSize('bodyReading', this.environment.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('bodyReading')).maxFontScale(Tokens.typeMaxScale('bodyReading'))
          .fontColor(Colors.ink).copyOption(CopyOptions.LocalDevice).id('knowledge.recording.transcript')
      }.width('100%').alignItems(HorizontalAlign.Start).padding(14).backgroundColor(Colors.surface).borderRadius(PhoneStyle.cardRadius)
        .border({width:PhoneStyle.surfaceEdgeWidth(0.5),color:PhoneStyle.cardBorder(this.environment.dark),radius:PhoneStyle.cardRadius})
        .shadow(PhoneStyle.cardElevation(this.environment.dark))
      if (this.model.canDeleteLocal()) Button(tr('knowledge_recording_delete_local'),{buttonStyle:ButtonStyleMode.TEXTUAL})
        .fontSize(Tokens.typeSize('buttonSecondary', this.environment.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('buttonSecondary')).maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
        .constraintSize({minHeight:Tokens.controlBar}).fontColor(Colors.danger)
        .onClick(() => { Haptics.attention(); this.onDeleteLocal(); }).id('knowledge.recording.delete_local')
      Column().width(0).height(0)
        .bindSheet($$this.meetingTapesOpen, this.meetingTapesSheet(), {
          height: SheetSize.LARGE,
          showClose: false,
          backgroundColor: Colors.sheetBackground
        })
    }.padding({left:16,right:16,top:8,bottom:18}).width('100%').alignItems(HorizontalAlign.Start)
  }
}
