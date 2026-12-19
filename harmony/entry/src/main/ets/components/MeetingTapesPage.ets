import { util } from '@kit.ArkTS';
import { LengthMetrics } from '@kit.ArkUI';
import { Colors } from '../design/Colors';
import { PhoneStyle } from '../design/PhoneStyle';
import { PersonaSectionLabel, PersonaSheetHeader, PersonaStatusPill } from '../design/NormalizedPrimitives';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import { tr } from '../design/Strings';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import type { ClientModel } from '../models/ClientModel';
import { toastCenter } from '../models/ToastCenter';
import { ResourceRow, Wire } from '../models/Wire';
import {
  advanceTapePosition,
  buildDownloadRemoteTapeFilePath,
  buildListRemoteTapesPath,
  clampTapePosition,
  createBundledSampleMeetingTape,
  evaluateTapeFrameAt,
  formatTapeClock,
  formatTapeSpeedLabel,
  MEETING_TAPE_FILE_NAME,
  MEETING_TAPE_MAX_BYTES,
  MEETING_TAPE_SPEEDS,
  parseMeetingTapeJson,
  parseRemoteTapeListing,
  shouldPlayTapeSound,
  summarizeMeetingTape
} from '../core/MeetingTapes';
import type {
  MeetingTapeData,
  MeetingTapeFrame,
  MeetingTapeHighlight,
  MeetingTapeLine,
  MeetingTapeTopic,
  RemoteMeetingTapeEntry
} from '../core/MeetingTapes';

/**
 * Developer Meeting Tapes Replay Page (`MeetingTapesPage.swift` parity):
 *   - List local / bundled / imported tapes and connected-machine `~/.persona/meeting-tapes`
 *   - Play / Pause / Restart controls with `1×` / `1.5×` / `2×` / `4×` speed toggle
 *   - Sound mute toggle (automatically silent at `4×`)
 *   - Scrubbing timeline slider and live transcript + topics + highlights feed replay
 */
@ComponentV2
export struct MeetingTapesPage {
  @Require @Param model: ClientModel;
  @Event onClose: () => void = (): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private localTapes: MeetingTapeData[] = [createBundledSampleMeetingTape()];
  @Local private remoteTapes: RemoteMeetingTapeEntry[] = [];
  @Local private remoteLoading: boolean = false;
  @Local private fetchingRemoteId: string = '';
  @Local private activeTape: MeetingTapeData = createBundledSampleMeetingTape();
  @Local private playing: boolean = false;
  @Local private speed: number = 1;
  @Local private soundEnabled: boolean = true;
  @Local private positionSec: number = 0;
  @Local private importOpen: boolean = false;
  @Local private importDraft: string = '';
  @Local private importError: string = '';
  private playTimer: number = -1;
  private lastTickMs: number = 0;
  private mounted: boolean = false;
  private remoteSeq: number = 0;

  aboutToAppear(): void {
    this.mounted = true;
    const bundled = createBundledSampleMeetingTape();
    this.localTapes = [bundled];
    this.activeTape = bundled;
    void this.refreshRemoteTapes();
  }

  aboutToDisappear(): void {
    this.mounted = false;
    this.remoteSeq++;
    this.stopTimer();
  }

  private stopTimer(): void {
    if (this.playTimer !== -1) {
      clearInterval(this.playTimer);
      this.playTimer = -1;
    }
    this.playing = false;
  }

  private togglePlay(): void {
    Haptics.tap();
    if (this.playing) {
      this.stopTimer();
      return;
    }
    if (this.positionSec >= this.activeTape.lengthSec) {
      this.positionSec = 0;
    }
    this.playing = true;
    this.lastTickMs = Date.now();
    this.playTimer = setInterval(() => {
      if (!this.mounted || !this.playing) {
        this.stopTimer();
        return;
      }
      const now = Date.now();
      const dt = Math.max(0.05, (now - this.lastTickMs) / 1000);
      this.lastTickMs = now;
      const stepped = advanceTapePosition(this.activeTape, this.positionSec, dt, this.speed);
      this.positionSec = stepped.position;
      if (stepped.ended) {
        this.stopTimer();
      }
    }, 100);
  }

  private restartTape(): void {
    Haptics.selection();
    this.positionSec = 0;
    this.lastTickMs = Date.now();
  }

  private selectTape(tape: MeetingTapeData): void {
    Haptics.selection();
    this.stopTimer();
    this.activeTape = tape;
    this.positionSec = 0;
  }

  private async refreshRemoteTapes(): Promise<void> {
    const owner = this.model;
    const seq = ++this.remoteSeq;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    if (!owner.connected && !owner.demo) {
      this.remoteTapes = [];
      return;
    }
    const onlineMachines = owner.machines.filter((m: ResourceRow) => Wire.bool(m.data(), 'online', true));
    if (onlineMachines.length === 0) {
      this.remoteTapes = [];
      return;
    }
    this.remoteLoading = true;
    try {
      const found: RemoteMeetingTapeEntry[] = [];
      for (const m of onlineMachines) {
        try {
          const res = await owner.repo().call(buildListRemoteTapesPath(m.id));
          if (!this.mounted || seq !== this.remoteSeq || owner !== this.model || !owner.owns(generation, scope)) return;
          const items = parseRemoteTapeListing(res, m.id, m.title || m.id);
          for (const entry of items) found.push(entry);
        } catch (_) {
          // Computer without ~/.persona/meeting-tapes simply contributes 0 tapes.
        }
      }
      if (this.mounted && seq === this.remoteSeq) {
        this.remoteTapes = found;
      }
    } finally {
      if (this.mounted && seq === this.remoteSeq) {
        this.remoteLoading = false;
      }
    }
  }

  private async fetchRemoteTape(remote: RemoteMeetingTapeEntry): Promise<void> {
    if (this.fetchingRemoteId) return;
    Haptics.tap();
    const owner = this.model;
    const scope = owner.scope();
    const generation = owner.connectionGeneration();
    this.fetchingRemoteId = remote.id;
    try {
      const filePath = remote.path.endsWith('/')
        ? remote.path + MEETING_TAPE_FILE_NAME
        : remote.path + '/' + MEETING_TAPE_FILE_NAME;
      const response = await owner.repo().transport.requestBytes(
        buildDownloadRemoteTapeFilePath(remote.machineId, filePath),
        'GET'
      );
      if (!this.mounted || owner !== this.model || !owner.owns(generation, scope)) return;
      if (response.data.byteLength <= 0 || response.data.byteLength > MEETING_TAPE_MAX_BYTES) {
        Haptics.error();
        toastCenter.error(tr('tapes_roll_fetch_failed'));
        return;
      }
      const decoder = util.TextDecoder.create('utf-8', { fatal: false });
      const rawJson = decoder.decodeToString(new Uint8Array(response.data));
      const parsed = parseMeetingTapeJson(rawJson, 'remote-' + remote.name, 'remote', remote.machineName);
      if (!parsed) {
        Haptics.error();
        toastCenter.error(tr('tapes_roll_fetch_failed'));
        return;
      }
      this.localTapes = [parsed].concat(this.localTapes.filter((t: MeetingTapeData) => t.id !== parsed.id));
      this.selectTape(parsed);
      Haptics.success();
      toastCenter.success(tr('tapes_roll_import_loaded').replace('{title}', summarizeMeetingTape(parsed).title));
    } catch (_) {
      if (this.mounted) {
        Haptics.error();
        toastCenter.error(tr('tapes_roll_fetch_failed'));
      }
    } finally {
      if (this.mounted && this.fetchingRemoteId === remote.id) {
        this.fetchingRemoteId = '';
      }
    }
  }

  private submitImport(): void {
    const parsed = parseMeetingTapeJson(this.importDraft, 'imported-' + String(Date.now()), 'local', '');
    if (!parsed) {
      this.importError = tr('tapes_roll_import_invalid');
      Haptics.error();
      return;
    }
    this.importError = '';
    this.importDraft = '';
    this.importOpen = false;
    this.localTapes = [parsed].concat(this.localTapes);
    this.selectTape(parsed);
    Haptics.success();
    toastCenter.success(tr('tapes_roll_import_loaded').replace('{title}', summarizeMeetingTape(parsed).title));
  }

  private currentFrame(): MeetingTapeFrame {
    return evaluateTapeFrameAt(this.activeTape, this.positionSec);
  }

  @Builder playbackControlsCard() {
    Column({ space: Tokens.spaceM }) {
      Row({ space: Tokens.spaceS }) {
        Column({ space: 2 }) {
          Text(summarizeMeetingTape(this.activeTape).title)
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Bold)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
          Text(
            tr('tapes_roll_lines_meta')
              .replace('{lines}', String(summarizeMeetingTape(this.activeTape).lineCount))
              .replace('{duration}', formatTapeClock(this.activeTape.lengthSec))
          )
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        PersonaStatusPill({
          tone: this.playing ? 'unread' : 'neutral',
          label: formatTapeSpeedLabel(this.speed)
        })
      }
      .width('100%')

      // Scrubbing timeline slider
      Column({ space: Tokens.spaceXxs }) {
        Slider({
          value: this.positionSec,
          min: 0,
          max: Math.max(1, this.activeTape.lengthSec),
          step: 1,
          style: SliderStyle.OutSet
        })
          .blockColor(Colors.action)
          .trackColor(Colors.control)
          .selectedColor(Colors.link)
          .onChange((value: number) => {
            this.positionSec = clampTapePosition(this.activeTape, value);
          })
          .id('meeting.tapes.scrubber')

        Row() {
          Text(formatTapeClock(this.positionSec))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
          Blank().layoutWeight(1)
          Text(formatTapeClock(this.activeTape.lengthSec))
            .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .fontFeature(Tokens.tabularNumerals)
        }
        .width('100%')
      }
      .width('100%')

      // Play / Pause / Restart
      Row({ space: Tokens.spaceS }) {
        Button(tr(this.playing ? 'tapes_roll_pause' : 'tapes_roll_play'), { type: ButtonType.Capsule })
          .layoutWeight(1)
          .constraintSize({ minHeight: Tokens.controlBar })
          .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonPrimary'))
          .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
          .fontColor(Colors.onAction)
          .backgroundColor(Colors.action)
          .onClick(() => this.togglePlay())
          .id('meeting.tapes.play_pause')

        Button(tr('tapes_roll_reset'), { type: ButtonType.Capsule })
          .constraintSize({ minWidth: 96, minHeight: Tokens.controlBar })
          .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
          .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('buttonSecondary'))
          .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
          .fontColor(Colors.ink)
          .backgroundColor(Colors.control)
          .onClick(() => this.restartTape())
          .id('meeting.tapes.reset')
      }
      .width('100%')

      // Speed selector (1× / 1.5× / 2× / 4×)
      Column({ space: Tokens.spaceXs }) {
        Text(tr('tapes_roll_speed_label'))
          .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
          .minFontScale(Tokens.typeMinScale('label'))
          .maxFontScale(Tokens.typeMaxScale('label'))
          .fontColor(Colors.secondary)
          .width('100%')
        Row({ space: Tokens.spaceXxs }) {
          ForEach(MEETING_TAPE_SPEEDS as number[], (sp: number) => {
            Button({ type: ButtonType.Normal }) {
              Text(formatTapeSpeedLabel(sp))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontWeight(this.speed === sp ? FontWeight.Bold : FontWeight.Medium)
                .fontColor(this.speed === sp ? Colors.ink : Colors.secondary)
            }
              .layoutWeight(1)
              .constraintSize({ minHeight: Tokens.controlBar })
              .backgroundColor(this.speed === sp ? Colors.surface : Color.Transparent)
              .borderRadius(Tokens.radiusControl)
              .onClick(() => {
                Haptics.selection();
                this.speed = sp;
              })
              .id('meeting.tapes.speed.' + String(sp))
          }, (sp: number) => String(sp))
        }
        .width('100%')
        .padding(3)
        .backgroundColor(Colors.control)
        .borderRadius(Tokens.radiusControl + 2)
      }
      .width('100%')

      // Sound toggle
      Row({ space: Tokens.spaceS }) {
        Column({ space: 2 }) {
          Text(tr('tapes_roll_sound_label'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
          if (!shouldPlayTapeSound(this.speed, this.soundEnabled) && this.speed > 2) {
            Text(tr('tapes_roll_silent_4x'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontColor(Colors.secondary)
          }
        }
        .layoutWeight(1)
        .alignItems(HorizontalAlign.Start)

        Toggle({ type: ToggleType.Switch, isOn: this.soundEnabled })
          .selectedColor(Colors.action)
          .accessibilityText(tr('tapes_roll_sound_label'))
          .onChange((on: boolean) => {
            Haptics.selection();
            this.soundEnabled = on;
          })
          .id('meeting.tapes.sound')
      }
      .width('100%')
      .constraintSize({ minHeight: Tokens.controlBar })
      .alignItems(VerticalAlign.Center)
    }
    .width('100%')
    .padding(Tokens.spaceL)
    .backgroundColor(Colors.sheetCard)
    .borderRadius(PhoneStyle.cardRadius)
    .border({
      width: PhoneStyle.surfaceEdgeWidth(0.5),
      color: PhoneStyle.cardBorder(this.env.dark),
      radius: PhoneStyle.cardRadius
    })
    .id('meeting.tapes.player')
  }

  @Builder liveFeedCard() {
    Column({ space: Tokens.spaceS }) {
      PersonaSectionLabel({ text: tr('tapes_roll_live_feed') })

      Column({ space: Tokens.spaceS }) {
        if (this.currentFrame().topics.length > 0) {
          Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center, space: { main: LengthMetrics.vp(Tokens.spaceXs), cross: LengthMetrics.vp(Tokens.spaceXs) } }) {
            ForEach(this.currentFrame().topics, (topic: MeetingTapeTopic) => {
              PersonaStatusPill({
                tone: topic.active ? 'needs' : 'neutral',
                label: topic.title
              })
            }, (topic: MeetingTapeTopic) => topic.id + ':' + (topic.active ? '1' : '0'))
          }
          .width('100%')
        }

        if (this.currentFrame().highlights.length > 0) {
          Column({ space: Tokens.spaceXxs }) {
            Text(tr('tapes_roll_highlights_label'))
              .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('label'))
              .maxFontScale(Tokens.typeMaxScale('label'))
              .fontWeight(FontWeight.Medium)
              .fontColor(Colors.ai)
            ForEach(this.currentFrame().highlights, (hl: MeetingTapeHighlight) => {
              Text('• ' + hl.text)
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .width('100%')
            }, (hl: MeetingTapeHighlight) => hl.id)
          }
          .width('100%')
          .padding(Tokens.spaceS)
          .backgroundColor(Colors.aiWash)
          .borderRadius(Tokens.radiusControl)
          .alignItems(HorizontalAlign.Start)
        }

        if (this.currentFrame().lines.length === 0 && !this.currentFrame().interimText) {
          Text(tr('tapes_roll_empty_transcript'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
            .width('100%')
            .padding({ top: Tokens.spaceS, bottom: Tokens.spaceS })
        } else {
          ForEach(this.currentFrame().lines, (line: MeetingTapeLine) => {
            Column({ space: 2 }) {
              Text(formatTapeClock(line.start) + (line.source ? ' · ' + line.source : ''))
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.secondary)
                .fontFeature(Tokens.tabularNumerals)
              Text(line.text)
                .fontSize(Tokens.typeSize('bodyReading', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('bodyReading'))
                .maxFontScale(Tokens.typeMaxScale('bodyReading'))
                .fontColor(Colors.ink)
                .width('100%')
            }
            .width('100%')
            .alignItems(HorizontalAlign.Start)
            .id('meeting.tapes.line.' + String(line.n))
          }, (line: MeetingTapeLine) => String(line.n) + ':' + line.text)

          if (this.currentFrame().interimText) {
            Text(this.currentFrame().interimText)
              .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('secondary'))
              .maxFontScale(Tokens.typeMaxScale('secondary'))
              .fontStyle(FontStyle.Italic)
              .fontColor(Colors.secondary)
              .width('100%')
              .id('meeting.tapes.interim')
          }
        }
      }
      .width('100%')
      .padding(Tokens.spaceL)
      .backgroundColor(Colors.sheetCard)
      .borderRadius(PhoneStyle.cardRadius)
      .alignItems(HorizontalAlign.Start)
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .id('meeting.tapes.feed')
  }

  @Builder librarySection() {
    Column({ space: Tokens.spaceM }) {
      Column({ space: Tokens.spaceXs }) {
        Row() {
          PersonaSectionLabel({ text: tr('tapes_roll_local_section') }).layoutWeight(1)
          Button(tr('tapes_roll_import_action'), { type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL })
            .constraintSize({ minHeight: Tokens.controlBar })
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.link)
            .onClick(() => {
              Haptics.selection();
              this.importOpen = !this.importOpen;
              this.importError = '';
            })
            .id('meeting.tapes.import.toggle')
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        if (this.importOpen) {
          Column({ space: Tokens.spaceS }) {
            TextArea({ text: this.importDraft, placeholder: tr('tapes_roll_import_placeholder') })
              .constraintSize({ minHeight: 110 })
              .fontFamily('monospace')
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .onChange((val: string) => { this.importDraft = val; this.importError = ''; })
              .id('meeting.tapes.import.input')
            if (this.importError) {
              Text(this.importError)
                .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('label'))
                .maxFontScale(Tokens.typeMaxScale('label'))
                .fontColor(Colors.danger)
                .width('100%')
            }
            Button(tr('tapes_roll_import_confirm'), { type: ButtonType.Capsule })
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlBar })
              .fontSize(Tokens.typeSize('buttonPrimary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonPrimary'))
              .maxFontScale(Tokens.typeMaxScale('buttonPrimary'))
              .backgroundColor(Colors.action)
              .fontColor(Colors.onAction)
              .enabled(!!this.importDraft.trim())
              .onClick(() => this.submitImport())
              .id('meeting.tapes.import.confirm')
          }
          .width('100%')
          .padding(Tokens.spaceM)
          .backgroundColor(Colors.sheetCard)
          .borderRadius(PhoneStyle.cardRadius)
        }

        Column({ space: Tokens.spaceXs }) {
          ForEach(this.localTapes, (tape: MeetingTapeData) => {
            Button({ type: ButtonType.Normal }) {
              Row({ space: Tokens.spaceS }) {
                SymbolGlyph($r('sys.symbol.waveform_circle'))
                  .fontSize('18vp')
                  .fontColor([this.activeTape.id === tape.id ? Colors.link : Colors.secondary])
                Column({ space: 2 }) {
                  Text(summarizeMeetingTape(tape).title)
                    .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('bodyUi'))
                    .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                    .fontWeight(this.activeTape.id === tape.id ? FontWeight.Bold : FontWeight.Medium)
                    .fontColor(Colors.ink)
                    .maxLines(2)
                    .textOverflow({ overflow: TextOverflow.Ellipsis })
                  Text(
                    tr('tapes_roll_lines_meta')
                      .replace('{lines}', String(summarizeMeetingTape(tape).lineCount))
                      .replace('{duration}', formatTapeClock(tape.lengthSec))
                  )
                    .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                    .minFontScale(Tokens.typeMinScale('label'))
                    .maxFontScale(Tokens.typeMaxScale('label'))
                    .fontColor(Colors.secondary)
                    .fontFeature(Tokens.tabularNumerals)
                }
                .layoutWeight(1)
                .alignItems(HorizontalAlign.Start)

                if (this.activeTape.id === tape.id) {
                  SymbolGlyph(Symbols.check).fontSize('15vp').fontColor([Colors.link])
                }
              }
              .width('100%')
              .constraintSize({ minHeight: Tokens.controlTouch })
              .padding({ left: Tokens.spaceM, right: Tokens.spaceM, top: Tokens.spaceS, bottom: Tokens.spaceS })
            }
            .width('100%')
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
            .onClick(() => this.selectTape(tape))
            .id('meeting.tapes.local.' + tape.id)
          }, (tape: MeetingTapeData) => tape.id + ':' + (this.activeTape.id === tape.id ? '1' : '0'))
        }
        .width('100%')
      }
      .width('100%')

      // Remote connected-machine tapes (~/.persona/meeting-tapes)
      Column({ space: Tokens.spaceXs }) {
        Row() {
          PersonaSectionLabel({ text: tr('tapes_roll_remote_section') }).layoutWeight(1)
          Button({ type: ButtonType.Circle }) {
            if (this.remoteLoading) LoadingProgress().width(16).height(16).color(Colors.link)
            else SymbolGlyph(Symbols.refresh).fontSize('15vp').fontColor([Colors.ink])
          }
          .width(Tokens.controlBar)
          .height(Tokens.controlBar)
          .backgroundColor(Colors.control)
          .accessibilityText(tr('refresh'))
          .onClick(() => { void this.refreshRemoteTapes(); })
          .id('meeting.tapes.remote.refresh')
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        if (this.remoteTapes.length === 0) {
          Text(tr('tapes_roll_remote_empty'))
            .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .width('100%')
            .padding(Tokens.spaceM)
            .backgroundColor(Colors.sheetCard)
            .borderRadius(PhoneStyle.cardRadius)
        } else {
          Column({ space: Tokens.spaceXs }) {
            ForEach(this.remoteTapes, (remote: RemoteMeetingTapeEntry) => {
              Button({ type: ButtonType.Normal }) {
                Row({ space: Tokens.spaceS }) {
                  SymbolGlyph(Symbols.machine).fontSize('18vp').fontColor([Colors.secondary])
                  Column({ space: 2 }) {
                    Text(remote.name)
                      .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('bodyUi'))
                      .maxFontScale(Tokens.typeMaxScale('bodyUi'))
                      .fontColor(Colors.ink)
                      .maxLines(2)
                      .textOverflow({ overflow: TextOverflow.Ellipsis })
                    Text(remote.machineName)
                      .fontSize(Tokens.typeSize('label', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('label'))
                      .maxFontScale(Tokens.typeMaxScale('label'))
                      .fontColor(Colors.secondary)
                  }
                  .layoutWeight(1)
                  .alignItems(HorizontalAlign.Start)

                  if (this.fetchingRemoteId === remote.id) {
                    LoadingProgress().width(18).height(18).color(Colors.link)
                  } else {
                    Text(tr('tapes_roll_fetch_action'))
                      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                      .minFontScale(Tokens.typeMinScale('caption'))
                      .maxFontScale(Tokens.typeMaxScale('caption'))
                      .fontWeight(FontWeight.Medium)
                      .fontColor(Colors.link)
                  }
                }
                .width('100%')
                .constraintSize({ minHeight: Tokens.controlTouch })
                .padding({ left: Tokens.spaceM, right: Tokens.spaceM })
              }
              .width('100%')
              .backgroundColor(Colors.sheetCard)
              .borderRadius(PhoneStyle.cardRadius)
              .enabled(!this.fetchingRemoteId)
              .onClick(() => { void this.fetchRemoteTape(remote); })
              .id('meeting.tapes.remote.' + remote.name)
            }, (remote: RemoteMeetingTapeEntry) => remote.id + ':' + (this.fetchingRemoteId === remote.id ? '1' : '0'))
          }
          .width('100%')
        }
      }
      .width('100%')
    }
    .width('100%')
  }

  build() {
    Column({ space: 0 }) {
      PersonaSheetHeader({
        title: tr('tapes_roll_title'),
        closeIdentity: 'meeting.tapes.close',
        showDivider: true,
        onClose: () => this.onClose()
      })

      Scroll() {
        Column({ space: Tokens.spaceM }) {
          this.playbackControlsCard()
          this.liveFeedCard()
          this.librarySection()
        }
        .width('100%')
        .padding({ left: Tokens.spaceL, right: Tokens.spaceL, top: Tokens.spaceM, bottom: Tokens.spaceXl })
      }
      .width('100%')
      .layoutWeight(1)
      .align(Alignment.TopStart)
    }
    .width('100%')
    .height('100%')
    .backgroundColor(Colors.sheetBackground)
    .id('meeting.tapes.page')
  }
}
