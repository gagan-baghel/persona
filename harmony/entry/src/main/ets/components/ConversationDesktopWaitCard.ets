import type { DesktopSessionProposal } from '../core/ConversationMetadata';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import type { ResourceRow } from '../models/Wire';

@ComponentV2
export struct ConversationDesktopWaitCard {
  @Param proposal: DesktopSessionProposal | undefined = undefined;
  @Param handoffComputer: ResourceRow | undefined = undefined;
  @Event onOpenComputer: (computer: ResourceRow) => void = () => {};

  build() {
    Column({ space: 3 }) {
      Row({ space: 8 }) {
        Text(tr(this.proposal ? 'claude_start_needs_input' : 'claude_desktop_needs_input'))
          .fontSize(Tokens.meta)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.meta))
          .maxFontScale(Tokens.interfaceScaleFor(Tokens.meta))
          .fontWeight(FontWeight.Medium)
          .fontColor(Colors.ink)
          .layoutWeight(1)
        if (this.handoffComputer) {
          Button(tr('claude_desktop_view_request'), { buttonStyle: ButtonStyleMode.TEXTUAL })
            .fontSize(Tokens.meta)
            .minFontScale(Tokens.typeMinScaleFor(Tokens.meta))
            .maxFontScale(Tokens.interfaceScaleFor(Tokens.meta))
            .fontColor(Colors.link)
            .height('auto')
            .constraintSize({ minHeight: 36 })
            .onClick(() => {
              const computer = this.handoffComputer;
              if (computer) this.onOpenComputer(computer);
            })
            .id('chat.desktop.wait.open')
        }
      }.width('100%')
      if (this.proposal?.title) {
        Text(this.proposal!.title)
          .fontSize(Tokens.meta)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.meta))
          .maxFontScale(Tokens.interfaceScaleFor(Tokens.meta))
          .fontColor(Colors.ink)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      if (this.proposal?.branch) {
        Text(tr('claude_desktop_worktree_branch').replace('{branch}', () => this.proposal!.branch))
          .fontSize(Tokens.caption)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.caption))
          .maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
      }
      if (!this.handoffComputer) {
        Text(tr('claude_desktop_handle_on_computer'))
          .fontSize(Tokens.caption)
          .minFontScale(Tokens.typeMinScaleFor(Tokens.caption))
          .maxFontScale(Tokens.interfaceScaleFor(Tokens.caption))
          .fontColor(Colors.secondary)
      }
    }
    .width('100%')
    .alignItems(HorizontalAlign.Start)
    .padding({ left: 12, right: 8, top: 4, bottom: 8 })
    .backgroundColor(Colors.grouped)
    .borderRadius(Tokens.inset)
    .id('chat.desktop.wait')
  }
}
