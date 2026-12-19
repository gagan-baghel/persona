import { archiveSourceTranslationSpec, parseArchiveSource } from '../core/AssistantSearch';
import { Colors } from '../design/Colors';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { Wire } from '../models/Wire';

@ComponentV2
export struct ConversationArchivedBanner {
  @Param data: Record<string, Object> | undefined = undefined;
  @Param compactSlab: boolean = false;

  private bannerText(): string {
    const raw = this.data;
    if (!raw || !Wire.bool(raw, 'archived')) return '';
    const spec = archiveSourceTranslationSpec(parseArchiveSource(raw['archive_source']));
    if (!spec.key) return tr('phone_chat_archived');
    const detail = spec.param ? tr(spec.key).replace('{arg}', spec.param) : tr(spec.key);
    return tr('phone_chat_archived') + ' · ' + detail;
  }

  build() {
    if (this.data && Wire.bool(this.data!, 'archived')) {
      Row({ space: Tokens.spaceS }) {
        SymbolGlyph($r('sys.symbol.archivebox')).fontSize('14vp').fontColor([Colors.secondary])
        Text(this.bannerText())
          .fontSize(Tokens.typeSize('caption', this.compactSlab))
          .minFontScale(Tokens.typeMinScale('caption'))
          .maxFontScale(Tokens.typeMaxScale('caption'))
          .fontColor(Colors.secondary)
          .maxLines(2)
          .textOverflow({ overflow: TextOverflow.Ellipsis })
          .layoutWeight(1)
      }
      .width('100%')
      .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      .backgroundColor(Colors.control)
      .id('chat.archived.banner')
    }
  }
}
