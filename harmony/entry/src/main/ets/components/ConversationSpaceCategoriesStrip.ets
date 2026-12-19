import {
  buildConversationCategoriesPayload,
  conversationCategoriesPath,
  infoCategoryLabelKey,
  isCategoryRemovable,
  parseConversationCategories
} from '../core/SpacesWorkspace';
import type { ConversationCategories } from '../core/SpacesWorkspace';
import { Colors } from '../design/Colors';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Symbols } from '../design/Symbols';
import { Tokens } from '../design/Tokens';
import type { ClientModel } from '../models/ClientModel';
import { Wire } from '../models/Wire';
import { Haptics } from '../platform/Haptics';

@ComponentV2
export struct ConversationSpaceCategoriesStrip {
  @Param @Require model: ClientModel;
  @Param active: boolean = false;
  @Param compactSlab: boolean = false;

  @Local private spaceCats: ConversationCategories | null = null;
  @Local private spaceCatsTarget: string = '';
  @Local private spaceCatsBusy: boolean = false;
  private spaceCatsSeq: number = 0;

  aboutToAppear(): void {
    this.syncSpaceCategories();
  }

  @Monitor('model', 'model.selected', 'model.connected', 'active')
  contextChanged(): void {
    this.syncSpaceCategories();
  }

  private syncSpaceCategories(): void {
    const space = Wire.text(this.model.selected.data(), 'space');
    const convId = this.model.selected.session || this.model.selected.id;
    if (!this.active || this.model.selected.kind !== 'conversation' || !space || !convId) {
      this.spaceCats = null;
      this.spaceCatsTarget = '';
      return;
    }
    if (!this.model.connected && !this.model.demo) return;
    const scopeKey = this.model.scope() + '|' + convId;
    if (this.spaceCatsTarget === scopeKey && this.spaceCats !== null) return;
    this.spaceCatsTarget = scopeKey;
    const seq = ++this.spaceCatsSeq;
    const owner = this.model;
    const gen = owner.connectionGeneration();
    const scope = owner.scope();
    owner.repo().call(conversationCategoriesPath(convId)).then((raw: Record<string, Object>) => {
      if (this.active && seq === this.spaceCatsSeq && this.model === owner && owner.owns(gen, scope)) {
        this.spaceCats = parseConversationCategories(raw);
      }
    }).catch(() => {});
  }

  private async mutateSpaceCategory(add: string[], remove: string[]): Promise<void> {
    if (this.spaceCatsBusy) return;
    const convId = this.model.selected.session || this.model.selected.id;
    if (!convId || (!this.model.connected && !this.model.demo)) return;
    this.spaceCatsBusy = true;
    try {
      const raw = await this.model.repo().call(
        conversationCategoriesPath(convId),
        'PUT',
        buildConversationCategoriesPayload(add, remove)
      );
      this.spaceCats = parseConversationCategories(raw);
      Haptics.selection();
    } catch (_) {
    } finally {
      this.spaceCatsBusy = false;
    }
  }

  @Builder
  private restoreSpaceCategoryMenu() {
    Menu() {
      if (this.spaceCats) {
        ForEach(this.spaceCats.removed, (cat: string) => {
          MenuItem({ content: tr(infoCategoryLabelKey(cat) || cat) || cat })
            .onClick(() => { void this.mutateSpaceCategory([cat], []); })
            .id('chat.space.cat.restore.' + cat)
        }, (cat: string) => cat)
      }
    }
  }

  build() {
    if (this.model.selected.kind === 'conversation' && Wire.text(this.model.selected.data(), 'space') &&
      this.spaceCats && (this.spaceCats.categories.length > 0 || this.spaceCats.removed.length > 0)) {
      Scroll() {
        Row({ space: Tokens.spaceXs }) {
          ForEach(this.spaceCats.categories, (cat: string) => {
            Row({ space: Tokens.spaceXxs }) {
              Text(tr(infoCategoryLabelKey(cat) || cat) || cat)
                .fontSize(Tokens.typeSize('caption', this.compactSlab))
                .minFontScale(Tokens.typeMinScale('caption'))
                .maxFontScale(Tokens.typeMaxScale('caption'))
                .fontColor(Colors.ink)
                .maxLines(1)
              if (!isCategoryRemovable(this.spaceCats, cat)) {
                SymbolGlyph($r('sys.symbol.lock')).fontSize('11vp').fontColor([Colors.secondary])
                  .accessibilityText(tr('space_cat_locked'))
              } else {
                Button({ type: ButtonType.Circle }) {
                  SymbolGlyph($r('sys.symbol.xmark')).fontSize('10vp').fontColor([Colors.secondary])
                }
                .width(Tokens.controlCompact)
                .height(Tokens.controlCompact)
                .padding(0)
                .backgroundColor(Color.Transparent)
                .responseRegion(ButtonStyles.touchRegion(Tokens.controlCompact))
                .accessibilityText(tr('space_cat_remove'))
                .enabled(!this.spaceCatsBusy)
                .onClick(() => { void this.mutateSpaceCategory([], [cat]); })
                .id('chat.space.cat.remove.' + cat)
              }
            }
            .padding({ left: Tokens.spaceS, right: isCategoryRemovable(this.spaceCats, cat) ? Tokens.spaceXxs : Tokens.spaceS, top: Tokens.spaceXxs, bottom: Tokens.spaceXxs })
            .backgroundColor(Colors.control)
            .borderRadius(Tokens.radiusCapsule)
            .id('chat.space.cat.' + cat)
          }, (cat: string) => cat)
          if (this.spaceCats.removed.length > 0) {
            Button({ type: ButtonType.Circle }) {
              SymbolGlyph(Symbols.plus).fontSize('13vp').fontColor([Colors.link])
            }
            .width(Tokens.controlBar)
            .height(Tokens.controlBar)
            .padding(0)
            .backgroundColor(Colors.control)
            .responseRegion(ButtonStyles.touchRegion(Tokens.controlBar))
            .accessibilityText(tr('space_cat_restore'))
            .bindMenu(this.restoreSpaceCategoryMenu)
            .id('chat.space.cat.restore')
          }
        }
        .padding({ left: Tokens.page, right: Tokens.page, top: Tokens.spaceXs, bottom: Tokens.spaceXs })
      }
      .scrollable(ScrollDirection.Horizontal)
      .scrollBar(BarState.Off)
      .width('100%')
      .id('chat.space.categories')
    }
  }
}
