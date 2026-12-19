import { collaborationRoleLabel } from '../core/CollaborationRoles';
import {
  parseSupervisionPrompt, supervisionBody, supervisionConversationAddress, supervisionLinkAddress,
  supervisionSessionAddress, supervisionSignalKey, supervisionTaskAddress
} from '../core/SupervisionActivity';
import type { SupervisionActivity, SupervisionSection, SupervisionTask } from '../core/SupervisionActivity';
import { replyModelName } from '../core/EngineSwitch';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { ResourceRow } from '../models/Wire';
import { Haptics } from '../platform/Haptics';
import { NativeEnvironment, nativeEnvironment } from '../platform/NativeEnvironment';
import { DisclosureChevron } from './Disclosure';
import { MarkdownText } from './MarkdownText';

@ComponentV2
export struct SupervisionRoleActivity {
  @Require @Param activity: SupervisionActivity;
  @Require @Param model: ClientModel;
  @Require @Param row: ResourceRow;
  @Require @Param identity: string;
  @Param outcome: string = '';
  @Param open: boolean = false;
  @Param clipped: boolean = false;
  @Param canReadOriginal: boolean = false;
  @Event onReadOriginal: () => Promise<string> = async (): Promise<string> => '';
  @Event hold: (change: () => void) => void = (change: () => void): void => change();
  @Event onToggle: () => void = () => {};
  @Event onLink: (url: string) => void = (_url: string): void => {};

  @Local private env: NativeEnvironment = nativeEnvironment;
  @Local private original: string = '';
  @Local private reading: boolean = false;
  @Local private readFailed: boolean = false;
  private readTicket: number = 0;
  private priorIdentity: string = '';
  private priorText: string = '';

  @Monitor('identity', 'activity')
  resetOriginal(): void {
    if (this.identity === this.priorIdentity && this.activity.text === this.priorText) return;
    this.priorIdentity = this.identity;
    this.priorText = this.activity.text;
    this.readTicket++;
    this.original = '';
    this.reading = false;
    this.readFailed = false;
  }

  aboutToAppear(): void {
    this.resetOriginal();
    if (this.model.chatCollaborationRolesEnabled() && !this.model.collaborationRoleCatalog) {
      void this.model.loadCollaborationRoles();
    }
  }
  aboutToDisappear(): void { this.readTicket++; }

  @Computed get tasks(): SupervisionTask[] {
    return parseSupervisionPrompt(this.original || this.activity.text) || [];
  }

  private signal(task: SupervisionTask): string {
    return task.estimatedMinutes === undefined ? tr(supervisionSignalKey(task.signal))
      : tr('supervision_activity_estimate_due_minutes').replace('{minutes}', String(task.estimatedMinutes));
  }

  private title(): string {
    if (this.outcome) return this.outcome;
    if (this.tasks.length > 1) {
      return tr('supervision_activity_tasks').replace('{count}', String(this.tasks.length));
    }
    const task = this.tasks[0];
    if (!task) return tr('supervision_activity_title');
    return task.signal === 'review' ? tr('supervision_activity_review').replace('{title}', () => task.title)
      : tr('supervision_activity_task').replace('{signal}', () => this.signal(task)).replace('{title}', () => task.title);
  }

  private statusLine(): string {
    const state = tr('supervision_activity_' + this.activity.status);
    const label = collaborationRoleLabel('supervise', '', this.model.collaborationRoleCatalog,
      tr('supervision_activity_role'));
    const name = label.startsWith('@') ? label : '@' + label;
    return [name, replyModelName(this.activity.model), state].filter((value: string): boolean => !!value).join(' · ');
  }

  private sessionAddress(task: SupervisionTask): string {
    return supervisionSessionAddress(task, this.row.manager || this.model.profile.manager,
      this.model.machines, this.model.sessions);
  }

  private async readOriginal(): Promise<void> {
    if (!this.canReadOriginal || this.reading || this.original) return;
    const ticket = ++this.readTicket;
    this.reading = true;
    this.readFailed = false;
    try {
      const source = await this.onReadOriginal();
      if (ticket === this.readTicket) this.hold(() => { this.original = source; });
    } catch (_) {
      if (ticket === this.readTicket) this.hold(() => { this.readFailed = true; });
    } finally {
      if (ticket === this.readTicket) this.reading = false;
    }
  }

  private openLink(address: string): void {
    this.onLink(supervisionLinkAddress(address, this.model.profile.baseUrl));
  }

  @Builder link(label: string, address: string) {
    Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
      Text(label)
        .fontSize(Tokens.typeSize('secondary', this.env.isCompactSlab))
        .minFontScale(Tokens.typeMinScale('secondary'))
        .maxFontScale(Tokens.typeMaxScale('secondary'))
        .fontColor(Colors.link).maxLines(1).textOverflow({ overflow: TextOverflow.Ellipsis })
    }
    .backgroundColor(Color.Transparent)
    .constraintSize({ minHeight: Tokens.controlTouch, minWidth: Tokens.controlTouch })
    .accessibilityText(label)
    .onClick((): void => this.openLink(address))
  }

  @Builder titleText(label: string) {
    Text(label)
      .fontSize(Tokens.typeSize('cardTitle', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('cardTitle'))
      .maxFontScale(Tokens.typeMaxScale('cardTitle'))
      .fontWeight(FontWeight.Medium).fontColor(Colors.ink)
  }

  @Builder secondary(label: string, tint: ResourceColor) {
    Text(label)
      .fontSize(Tokens.typeSize('caption', this.env.isCompactSlab))
      .minFontScale(Tokens.typeMinScale('caption'))
      .maxFontScale(Tokens.typeMaxScale('caption'))
      .fontColor(tint)
  }

  @Builder task(task: SupervisionTask) {
    Column({ space: Tokens.spaceXs }) {
      if (supervisionTaskAddress(task)) {
        this.link(task.title, supervisionTaskAddress(task))
      } else {
        this.titleText(task.title)
      }
      this.secondary(this.signal(task), Colors.secondary)
      Flex({ wrap: FlexWrap.Wrap }) {
        if (task.origin && supervisionConversationAddress(task.origin.id, this.row.session || this.row.id, task.origin.url)) {
          this.link(task.origin.title || tr('supervision_activity_source'),
            supervisionConversationAddress(task.origin.id, this.row.session || this.row.id, task.origin.url))
        }
        if (this.sessionAddress(task)) {
          this.link(tr('supervision_activity_open_session'), this.sessionAddress(task))
        }
      }.width('100%')
      ForEach(task.sections, (section: SupervisionSection, index: number) => {
        if (index > 0 || section.kind !== 'report') {
          this.secondary(tr('supervision_activity_section_' + section.kind), Colors.secondary)
        }
        MarkdownText({ text: section.text, compact: true, onLink: (url: string): void => this.openLink(url) })
      }, (_section: SupervisionSection, index: number): string => String(index))
    }.width('100%').alignItems(HorizontalAlign.Start)
  }

  @Builder details() {
    Column({ space: Tokens.spaceS }) {
      if (this.tasks.length) {
        ForEach(this.tasks, (task: SupervisionTask, index: number) => {
          if (index > 0) {
            Divider().color(Colors.divider)
          }
          this.task(task)
        }, (task: SupervisionTask, index: number): string =>
          JSON.stringify([index, task]))
      } else if (this.original || this.activity.text) {
        MarkdownText({ text: supervisionBody(this.original || this.activity.text), compact: true,
          onLink: (url: string): void => this.openLink(url) })
      }
      if (this.clipped && this.canReadOriginal && !this.original) {
        Button(tr(this.readFailed ? 'retry' : this.reading ? 'loading' : 'supervision_activity_original'))
          .attributeModifier(ButtonStyles.quiet)
          .enabled(!this.reading)
          .onClick((): void => { void this.readOriginal(); })
      }
      if (supervisionConversationAddress(this.activity.conversation, this.row.session || this.row.id)) {
        this.link(tr('supervision_activity_source'),
          supervisionConversationAddress(this.activity.conversation, this.row.session || this.row.id))
      }
    }
    .width('100%').padding(Tokens.spaceS).alignItems(HorizontalAlign.Start)
  }

  build() {
    Column() {
      Button({ type: ButtonType.Normal, buttonStyle: ButtonStyleMode.TEXTUAL }) {
        Row({ space: Tokens.spaceS }) {
          Column({ space: Tokens.spaceXs }) {
            this.titleText(this.title())
            this.secondary(this.statusLine(), this.activity.status === 'stopped' ? Colors.danger : Colors.secondary)
          }.layoutWeight(1).alignItems(HorizontalAlign.Start)
          DisclosureChevron({ open: this.open })
        }.width('100%').padding(Tokens.spaceS)
      }
      .width('100%').padding(0).backgroundColor(Color.Transparent)
      .constraintSize({ minHeight: Tokens.controlTouch })
      .accessibilityText(this.title() + ' · ' + this.statusLine())
      .accessibilityStateDescription(tr(this.open ? 'control_expanded' : 'control_collapsed'))
      .onClick((): void => { Haptics.tap(); this.onToggle(); })
      .id('chat.supervision.toggle.' + this.identity)
      if (this.open) {
        Divider().color(Colors.divider)
        this.details()
      }
    }
    .width('100%').backgroundColor(Colors.subtle)
    .border({ width: Tokens.divider, color: Colors.divider, radius: Tokens.radiusControl })
    .clip(true)
    .id('chat.supervision.' + this.identity)
  }
}
