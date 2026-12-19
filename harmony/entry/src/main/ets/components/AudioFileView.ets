import { common } from '@kit.AbilityKit';
import { fileIo } from '@kit.CoreFileKit';
import { media } from '@kit.MediaKit';
import { util } from '@kit.ArkTS';
import {
  AUDIO_PLAYBACK_SPEEDS,
  formatAudioClock,
  formatPlaybackSpeed
} from '../core/RichFileTypes';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';

function toPlaybackSpeed(rate: number): media.PlaybackSpeed {
  if (Math.abs(rate - 0.75) < 0.01) return media.PlaybackSpeed.SPEED_FORWARD_0_75_X;
  if (Math.abs(rate - 1.25) < 0.01) return media.PlaybackSpeed.SPEED_FORWARD_1_25_X;
  if (Math.abs(rate - 1.5) < 0.01) return media.PlaybackSpeed.SPEED_FORWARD_1_50_X;
  if (Math.abs(rate - 2) < 0.01) return media.PlaybackSpeed.SPEED_FORWARD_2_00_X;
  return media.PlaybackSpeed.SPEED_FORWARD_1_00_X;
}

function safeAudioExtension(name: string): string {
  const dot = name.lastIndexOf('.');
  if (dot < 0) return '.bin';
  const ext = name.slice(dot).toLowerCase();
  return /^\.[a-z0-9]{1,8}$/.test(ext) ? ext : '.bin';
}

/** Native audio file player backed by @kit.MediaKit AVPlayer over a temporary cache file descriptor. */
@ComponentV2
export struct AudioFileView {
  @Require @Param fileName: string;
  @Require @Param bytes: ArrayBuffer;
  @Param mime: string = '';

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private loading: boolean = true;
  @Local private ready: boolean = false;
  @Local private failed: boolean = false;
  @Local private playing: boolean = false;
  @Local private positionSeconds: number = 0;
  @Local private durationSeconds: number = 0;
  @Local private scrubSeconds: number = -1;
  @Local private speedIndex: number = 1;

  private player: media.AVPlayer | undefined = undefined;
  private tempFd: number = -1;
  private tempPath: string = '';
  private generation: number = 0;

  aboutToAppear(): void {
    void this.preparePlayer();
  }

  aboutToDisappear(): void {
    this.generation++;
    void this.teardownPlayer();
  }

  @Monitor('bytes', 'fileName')
  sourceChanged(): void {
    void this.preparePlayer();
  }

  private async teardownPlayer(): Promise<void> {
    const activePlayer = this.player;
    const fd = this.tempFd;
    const path = this.tempPath;
    this.player = undefined;
    this.tempFd = -1;
    this.tempPath = '';
    this.ready = false;
    this.playing = false;
    this.positionSeconds = 0;
    this.durationSeconds = 0;
    this.scrubSeconds = -1;

    if (activePlayer) {
      try { await activePlayer.stop(); } catch (_) {}
      try { await activePlayer.reset(); } catch (_) {}
      try { await activePlayer.release(); } catch (_) {}
    }
    if (fd >= 0) {
      try { fileIo.closeSync(fd); } catch (_) {}
    }
    if (path) {
      try { fileIo.unlinkSync(path); } catch (_) {}
    }
  }

  private async preparePlayer(): Promise<void> {
    const ticket = ++this.generation;
    await this.teardownPlayer();
    if (ticket !== this.generation) return;

    this.loading = true;
    this.failed = false;

    if (!this.bytes || this.bytes.byteLength === 0) {
      this.loading = false;
      this.failed = true;
      return;
    }

    const host = this.getUIContext().getHostContext() as common.UIAbilityContext | undefined;
    if (!host) {
      this.loading = false;
      this.failed = true;
      return;
    }

    const dirPath = host.cacheDir + '/audio-preview';
    try {
      if (!fileIo.accessSync(dirPath)) {
        fileIo.mkdirSync(dirPath, true);
      }
    } catch (_) {
      try { fileIo.mkdirSync(dirPath, true); } catch (_ignored) {}
    }

    const filePath = dirPath + '/' + util.generateRandomUUID() + safeAudioExtension(this.fileName);
    let openedFd = -1;
    try {
      const writeFile = fileIo.openSync(filePath, fileIo.OpenMode.CREATE | fileIo.OpenMode.READ_WRITE | fileIo.OpenMode.TRUNC);
      try {
        fileIo.writeSync(writeFile.fd, this.bytes);
      } finally {
        fileIo.closeSync(writeFile.fd);
      }

      const readFile = fileIo.openSync(filePath, fileIo.OpenMode.READ_ONLY);
      openedFd = readFile.fd;

      if (ticket !== this.generation) {
        try { fileIo.closeSync(openedFd); } catch (_) {}
        try { fileIo.unlinkSync(filePath); } catch (_) {}
        return;
      }

      const avPlayer = await media.createAVPlayer();
      if (ticket !== this.generation) {
        try { await avPlayer.release(); } catch (_) {}
        try { fileIo.closeSync(openedFd); } catch (_) {}
        try { fileIo.unlinkSync(filePath); } catch (_) {}
        return;
      }

      this.tempPath = filePath;
      this.tempFd = openedFd;
      this.player = avPlayer;

      avPlayer.on('stateChange', (state: media.AVPlayerState): void => {
        if (ticket !== this.generation) return;
        if (state === 'initialized') {
          void avPlayer.prepare().catch((): void => {
            if (ticket === this.generation) {
              this.loading = false;
              this.failed = true;
            }
          });
        } else if (state === 'prepared') {
          const durationMs = avPlayer.duration;
          this.durationSeconds = durationMs > 0 ? durationMs / 1000 : 0;
          this.ready = true;
          this.loading = false;
          this.applySpeed();
        } else if (state === 'playing') {
          this.playing = true;
        } else if (state === 'paused' || state === 'stopped') {
          this.playing = false;
        } else if (state === 'completed') {
          this.playing = false;
          this.positionSeconds = 0;
          try { avPlayer.seek(0); } catch (_) {}
        } else if (state === 'error') {
          this.loading = false;
          this.failed = true;
          this.playing = false;
        }
      });

      avPlayer.on('timeUpdate', (timeMs: number): void => {
        if (ticket === this.generation && this.scrubSeconds < 0 && Number.isFinite(timeMs) && timeMs >= 0) {
          this.positionSeconds = timeMs / 1000;
        }
      });

      avPlayer.on('durationUpdate', (durationMs: number): void => {
        if (ticket === this.generation && Number.isFinite(durationMs) && durationMs > 0) {
          this.durationSeconds = durationMs / 1000;
        }
      });

      avPlayer.on('error', (): void => {
        if (ticket === this.generation) {
          this.loading = false;
          this.failed = true;
          this.playing = false;
        }
      });

      avPlayer.fdSrc = { fd: openedFd, offset: 0, length: this.bytes.byteLength };
    } catch (_) {
      if (openedFd >= 0) {
        try { fileIo.closeSync(openedFd); } catch (_e) {}
      }
      try { fileIo.unlinkSync(filePath); } catch (_e2) {}
      if (ticket === this.generation) {
        this.loading = false;
        this.failed = true;
      }
    }
  }

  private applySpeed(): void {
    const rate = AUDIO_PLAYBACK_SPEEDS[this.speedIndex] ?? 1;
    try {
      this.player?.setSpeed(toPlaybackSpeed(rate));
    } catch (_) {}
  }

  private togglePlayPause(): void {
    const avPlayer = this.player;
    if (!avPlayer || !this.ready) return;
    if (this.playing) {
      void avPlayer.pause().catch((): void => {});
    } else {
      void avPlayer.play().then((): void => {
        this.applySpeed();
      }).catch((): void => {});
    }
  }

  private seekToSeconds(targetSeconds: number): void {
    const avPlayer = this.player;
    if (!avPlayer || !this.ready) return;
    const bounded = Math.max(0, Math.min(this.durationSeconds > 0 ? this.durationSeconds : targetSeconds, targetSeconds));
    this.positionSeconds = bounded;
    try {
      avPlayer.seek(Math.round(bounded * 1000));
    } catch (_) {}
  }

  private cycleSpeed(): void {
    this.speedIndex = (this.speedIndex + 1) % AUDIO_PLAYBACK_SPEEDS.length;
    this.applySpeed();
  }

  private currentShownSeconds(): number {
    return this.scrubSeconds >= 0 ? this.scrubSeconds : this.positionSeconds;
  }

  build() {
    Column({ space: Tokens.page }) {
      if (this.loading) {
        Column({ space: Tokens.gap }) {
          LoadingProgress().width(Tokens.touch).height(Tokens.touch)
          Text(tr('rich_media_audio_loading'))
            .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
        }
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .width('100%')
      } else if (this.failed || !this.ready) {
        Column({ space: Tokens.gap }) {
          SymbolGlyph($r('sys.symbol.exclamationmark_circle')).fontSize('36vp').fontColor([Colors.secondary])
          Text(tr('rich_media_audio_unavailable'))
            .fontSize(Tokens.typeSize('bodyUi', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('bodyUi'))
            .maxFontScale(Tokens.typeMaxScale('bodyUi'))
            .fontColor(Colors.ink)
            .textAlign(TextAlign.Center)
          if (this.mime) {
            Text(this.mime)
              .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('caption'))
              .maxFontScale(Tokens.typeMaxScale('caption'))
              .fontColor(Colors.secondary)
          }
        }
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .width('100%')
        .padding(Tokens.page)
      } else {
        Column({ space: Tokens.page }) {
          Column() {
            SymbolGlyph($r('sys.symbol.waveform')).fontSize('42vp').fontColor([Colors.link])
          }
          .width(80)
          .height(80)
          .justifyContent(FlexAlign.Center)
          .alignItems(HorizontalAlign.Center)
          .backgroundColor(Colors.control)
          .borderRadius(Tokens.radiusCard)

          Text(this.fileName)
            .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('cardTitle'))
            .maxFontScale(Tokens.typeMaxScale('cardTitle'))
            .fontWeight(FontWeight.Medium)
            .fontColor(Colors.ink)
            .maxLines(2)
            .textAlign(TextAlign.Center)

          Column({ space: 4 }) {
            Slider({
              value: this.currentShownSeconds(),
              min: 0,
              max: Math.max(this.durationSeconds, 0.1),
              step: 0.25
            })
              .onChange((value: number, mode: SliderChangeMode): void => {
                if (mode === SliderChangeMode.Begin || mode === SliderChangeMode.Moving) {
                  this.scrubSeconds = value;
                } else {
                  this.scrubSeconds = -1;
                  this.seekToSeconds(value);
                }
              })
              .id('file.audio.slider')

            Row() {
              Text(formatAudioClock(this.currentShownSeconds()))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
              Blank()
              Text('-' + formatAudioClock(Math.max(0, this.durationSeconds - this.currentShownSeconds())))
                .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontFeature(Tokens.tabularNumerals)
                .fontColor(Colors.secondary)
            }
            .width('100%')
          }
          .width('100%')

          Row({ space: 28 }) {
            Button({ type: ButtonType.Circle }) {
              SymbolGlyph($r('sys.symbol.gobackward_15')).fontSize('24vp').fontColor([Colors.link])
            }
            .attributeModifier(ButtonStyles.icon)
            .accessibilityText(tr('rich_media_audio_back_15'))
            .bindTips(tr('rich_media_audio_back_15'))
            .onClick((): void => {
              this.seekToSeconds(this.currentShownSeconds() - 15);
            })

            Button({ type: ButtonType.Circle }) {
              SymbolGlyph(this.playing ? $r('sys.symbol.pause_fill') : $r('sys.symbol.play_fill'))
                .fontSize('30vp')
                .fontColor([Colors.onAction])
            }
            .width(56)
            .height(56)
            .backgroundColor(Colors.link)
            .accessibilityText(tr(this.playing ? 'rich_media_audio_pause' : 'rich_media_audio_play'))
            .onClick((): void => {
              this.togglePlayPause();
            })

            Button({ type: ButtonType.Circle }) {
              SymbolGlyph($r('sys.symbol.goforward_15')).fontSize('24vp').fontColor([Colors.link])
            }
            .attributeModifier(ButtonStyles.icon)
            .accessibilityText(tr('rich_media_audio_forward_15'))
            .bindTips(tr('rich_media_audio_forward_15'))
            .onClick((): void => {
              this.seekToSeconds(this.currentShownSeconds() + 15);
            })
          }
          .alignItems(VerticalAlign.Center)

          Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.NORMAL }) {
            Text(tr('rich_media_audio_speed').replace('{1}', formatPlaybackSpeed(AUDIO_PLAYBACK_SPEEDS[this.speedIndex] ?? 1)))
              .fontSize(Tokens.typeSize('buttonSecondary', this.env.isCompactSlab))
              .minFontScale(Tokens.typeMinScale('buttonSecondary'))
              .maxFontScale(Tokens.typeMaxScale('buttonSecondary'))
              .fontFeature(Tokens.tabularNumerals)
              .fontColor(Colors.ink)
          }
            .padding({ left: Tokens.inset, right: Tokens.inset })
            .constraintSize({ minHeight: Tokens.touch })
            .onClick((): void => {
              this.cycleSpeed();
            })
            .id('file.audio.speed')
        }
        .width('100%')
        .layoutWeight(1)
        .justifyContent(FlexAlign.Center)
        .alignItems(HorizontalAlign.Center)
        .padding(Tokens.page)
      }
    }
    .width('100%')
    .height('100%')
    .id('file.audio.root')
  }
}
