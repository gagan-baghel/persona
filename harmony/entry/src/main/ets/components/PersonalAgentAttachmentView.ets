import { Colors } from '../design/Colors';
import { Symbols } from '../design/Symbols';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { PersonalAgentAttachment } from '../core/PersonalAgents';

/**
 * One attachment of a personal agent's message (#31778). A picture with a safe https:// address is a chip that loads
 * it from its site when tapped (this app has no hub remote image route yet, so it asks first, as the web does on such
 * a hub), then is drawn bounded and fit; a picture that fails goes back to the chip. Anything else is a chip with its
 * file name only, never the block's JSON or a path on the source's computer.
 */
@ComponentV2
export struct PersonalAgentAttachmentView {
  @Param attachment: PersonalAgentAttachment = { name: '', image: false, url: '' };
  @Param compact: boolean = false;
  @Local private loading: boolean = false;
  @Local private failed: boolean = false;

  private label(): string {
    return this.attachment.name || tr('attachment');
  }

  private host(): string {
    return this.attachment.url.replace(/^https:\/\//i, '').split(/[/?#]/)[0];
  }

  build() {
    if (this.attachment.image && this.attachment.url && this.loading && !this.failed) {
      Image(this.attachment.url)
        .objectFit(ImageFit.Contain)
        .width('100%')
        .constraintSize({ maxWidth: 360, maxHeight: 320 })
        .borderRadius(Tokens.radiusCard)
        .accessibilityText(this.label())
        .onError(() => { this.failed = true; })
    } else {
      Row({ space: Tokens.spaceXs }) {
        SymbolGlyph(this.attachment.image ? $r('sys.symbol.picture') : Symbols.document)
          .fontSize(Tokens.symbolFont)
          .fontColor([Colors.secondary])
        Text(this.attachment.image && this.attachment.url && !this.failed
          ? tr('personal_agent_image_load').replace('{host}', this.host())
          : this.label())
          .fontSize(Tokens.typeSize('caption', this.compact))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .maxLines(1)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .flexShrink(1)
      }
      .padding({ left: Tokens.spaceS, right: Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
      .borderRadius(Tokens.radiusCard)
      .backgroundColor(Colors.surface)
      .accessibilityText(this.label())
      .onClick(() => {
        if (this.attachment.image && this.attachment.url && !this.failed) this.loading = true;
      })
    }
  }
}
