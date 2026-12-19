import type { ClientModel } from '../models/ClientModel';
import { ResourceRow } from '../models/Wire';
import { MeetingAttendance } from '../models/MeetingAttendance';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { Colors } from '../design/Colors';
import { Tokens } from '../design/Tokens';
import { tr, trError } from '../design/Strings';

@ComponentV2
export struct MeetingAttendanceRow {
  @Require @Param model: ClientModel;
  @Require @Param recording: ResourceRow;
  @Require @Param detail: Record<string, Object>;
  @Param visible: boolean = true;
  @Local private environment: NativeEnvironment = nativeEnvironment;
  @Local private attendance: MeetingAttendance = new MeetingAttendance();

  aboutToAppear(): void { this.sync(); }
  aboutToDisappear(): void { this.attendance.close(); }

  @Monitor('model', 'model.profile', 'model.connected', 'model.viewerRole', 'model.features',
    'recording', 'detail', 'visible', 'environment.foreground')
  sync(): void {
    this.attendance.sync(this.model, this.recording, this.detail, this.visible && this.environment.foreground);
  }

  private roleName(): string {
    return tr(this.attendance.role === 'participant' ? 'meeting_bot_participant' : 'meeting_bot_listener');
  }

  private hint(): string {
    return tr(this.attendance.role === 'participant' ? 'meeting_bot_participant_hint' : 'meeting_bot_listener_hint');
  }

  build() {
    if (this.attendance.role) {
      Column({ space: Tokens.spaceXs }) {
        Row({ space: Tokens.spaceS }) {
          Text(tr('persona'))
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.secondary)
          Text(this.roleName())
            .fontSize(Tokens.typeSize('secondary', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('secondary')).maxFontScale(Tokens.typeMaxScale('secondary'))
            .fontColor(Colors.ink).fontWeight(FontWeight.Medium)
            .textAlign(TextAlign.End).layoutWeight(1).id('knowledge.recording.attendance.role')
          if (this.attendance.busy) {
            LoadingProgress().width(Tokens.symbol).height(Tokens.symbol)
              .id('knowledge.recording.attendance.saving')
          }
          if (this.attendance.switchable) {
            Toggle({ type: ToggleType.Switch, isOn: this.attendance.role === 'participant' })
              .enabled(!this.attendance.busy)
              .accessibilityText(tr('meeting_bot_speak') + ' · ' + this.roleName())
              .onChange((on: boolean) => { void this.attendance.choose(on ? 'participant' : 'listener'); })
              .id('knowledge.recording.attendance.switch')
          }
        }.width('100%').constraintSize({ minHeight: this.attendance.switchable ? Tokens.touch : 0 })
        if (this.attendance.switchable) {
          Text(this.hint())
            .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.secondary).width('100%').id('knowledge.recording.attendance.hint')
        }
        if (this.attendance.errorCode) {
          Text(tr('meeting_bot_switch_failed').replace('{error}', () => this.attendance.problem || trError(this.attendance.errorCode)))
            .fontSize(Tokens.typeSize('caption', this.environment.isCompactSlab))
            .minFontScale(Tokens.typeMinScale('caption')).maxFontScale(Tokens.typeMaxScale('caption'))
            .fontColor(Colors.danger).width('100%').id('knowledge.recording.attendance.error')
        }
      }.width('100%').id('knowledge.recording.attendance')
    }
  }
}
