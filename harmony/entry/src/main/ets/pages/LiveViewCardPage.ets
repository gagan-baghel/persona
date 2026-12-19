import type { common } from '@kit.AbilityKit';
import { Colors } from '../design/Colors';
import { Strings, tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';

function readStorageString(storage: LocalStorage | undefined, key: string, fallback: string): string {
  if (!storage) return fallback;
  const value = storage.get<string>(key);
  return typeof value === 'string' && value.length > 0 ? value : fallback;
}

@Entry
@ComponentV2
struct LiveViewCardPage {
  @Local mode: string = 'fleet';
  @Local phase: string = 'working';
  @Local title: string = 'Persona';
  @Local subtitle: string = '';
  @Local needsYou: string = '0';
  @Local working: string = '0';
  @Local unread: string = '0';
  @Local item0: string = '';
  @Local item1: string = '';
  @Local topic: string = '';
  @Local status: string = '';
  @Local fontColor: string = '';

  aboutToAppear(): void {
    try {
      const host = this.getUIContext().getHostContext() as common.Context | undefined;
      if (host?.resourceManager) {
        Strings.bind(host.resourceManager);
      }
    } catch (_) {}
    try {
      const storage = this.getUIContext().getSharedLocalStorage();
      this.mode = readStorageString(storage, 'mode', 'fleet');
      this.phase = readStorageString(storage, 'phase', 'working');
      this.title = readStorageString(storage, 'title', 'Persona');
      this.subtitle = readStorageString(storage, 'subtitle', '');
      this.needsYou = readStorageString(storage, 'needsYou', '0');
      this.working = readStorageString(storage, 'working', '0');
      this.unread = readStorageString(storage, 'unread', '0');
      this.item0 = readStorageString(storage, 'item0', '');
      this.item1 = readStorageString(storage, 'item1', '');
      this.topic = readStorageString(storage, 'topic', '');
      this.status = readStorageString(storage, 'status', '');
      this.fontColor = readStorageString(storage, 'fontColor', '');
    } catch (_) {}
  }

  private primaryTextColor(): ResourceColor {
    if (this.fontColor && /^#[0-9A-Fa-f]{6,8}$/.test(this.fontColor)) return this.fontColor;
    return Colors.ink;
  }

  private recordingAccentColor(): ResourceColor {
    if (this.phase === 'paused') return Colors.working;
    if (this.phase === 'uploading') return Colors.action;
    return Colors.danger;
  }

  private recordingBadgeLabel(): string {
    if (this.phase === 'paused') return tr('live_view_recording_capsule_paused');
    if (this.phase === 'uploading') return tr('live_view_recording_capsule_upload');
    return tr('live_view_card_recording_badge');
  }

  private recordingBadgeFill(): ResourceColor {
    if (this.phase === 'paused') return Colors.workingWash;
    if (this.phase === 'uploading') return Colors.accentWell;
    return Colors.dangerWash;
  }

  @Builder
  private countPill(label: string, count: string, accentText: ResourceColor, accentBg: ResourceColor) {
    Row({ space: Tokens.fine }) {
      Text(count)
        .fontSize(Tokens.typeSize('badge'))
        .minFontScale(Tokens.typeMinScale('badge'))
        .maxFontScale(Tokens.typeMaxScale('badge'))
        .fontWeight(FontWeight.Bold)
        .fontColor(accentText)
      Text(label)
        .fontSize(Tokens.typeSize('label'))
        .minFontScale(Tokens.typeMinScale('label'))
        .maxFontScale(Tokens.typeMaxScale('label'))
        .fontColor(Colors.secondary)
        .maxLines(1)
        .textOverflow({ overflow: TextOverflow.Ellipsis })
    }
    .padding({ left: Tokens.gap, right: Tokens.gap, top: Tokens.fine, bottom: Tokens.fine })
    .borderRadius(Tokens.radiusControl)
    .backgroundColor(accentBg)
    .margin({ right: Tokens.spaceXs, bottom: Tokens.fine })
  }

  build() {
    Column({ space: Tokens.spaceXs }) {
      if (this.mode === 'recording') {
        Row({ space: Tokens.spaceXs }) {
          Circle({ width: Tokens.gap, height: Tokens.gap })
            .fill(this.recordingAccentColor())
          Text(this.topic || this.title || tr('live_view_recording_default_topic'))
            .fontSize(Tokens.typeSize('secondary'))
            .minFontScale(Tokens.typeMinScale('secondary'))
            .maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.primaryTextColor())
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .layoutWeight(1)
          Text(this.recordingBadgeLabel())
            .fontSize(Tokens.typeSize('badge'))
            .minFontScale(Tokens.typeMinScale('badge'))
            .maxFontScale(Tokens.typeMaxScale('badge'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.recordingAccentColor())
            .padding({ left: Tokens.spaceXs, right: Tokens.spaceXs, top: Tokens.hairline, bottom: Tokens.hairline })
            .borderRadius(Tokens.radiusBadge)
            .backgroundColor(this.recordingBadgeFill())
        }
        .width('100%')
        .alignItems(VerticalAlign.Center)

        if (this.status) {
          Text(this.status)
            .fontSize(Tokens.typeSize('caption'))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
        }
      } else {
        Flex({ wrap: FlexWrap.Wrap, alignItems: ItemAlign.Center, alignContent: FlexAlign.Center }) {
          if (Number(this.needsYou) > 0) {
            this.countPill(tr('live_view_card_needs_badge'), this.needsYou, Colors.needs, Colors.needsWash)
          }
          if (Number(this.working) > 0) {
            this.countPill(tr('live_view_card_working_badge'), this.working, Colors.working, Colors.workingWash)
          }
          if (Number(this.unread) > 0) {
            this.countPill(tr('live_view_card_unread_badge'), this.unread, Colors.unread, Colors.unreadWash)
          }
        }
        .width('100%')

        if (this.item0) {
          Text(this.item0)
            .fontSize(Tokens.typeSize('caption'))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontWeight(FontWeight.Medium)
            .fontColor(this.primaryTextColor())
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
        } else if (this.subtitle) {
          Text(this.subtitle)
            .fontSize(Tokens.typeSize('caption'))
            .minFontScale(Tokens.typeMinScale('caption'))
            .maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(this.primaryTextColor())
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
        }

        if (this.item1) {
          Text(this.item1)
            .fontSize(Tokens.typeSize('label'))
            .minFontScale(Tokens.typeMinScale('label'))
            .maxFontScale(Tokens.typeMaxScale('label'))
            .fontColor(Colors.secondary)
            .maxLines(1)
            .textOverflow({ overflow: TextOverflow.Ellipsis })
            .width('100%')
        }
      }
    }
    .width('100%')
    .padding({ top: Tokens.fine, bottom: Tokens.fine })
    .alignItems(HorizontalAlign.Start)
  }
}
