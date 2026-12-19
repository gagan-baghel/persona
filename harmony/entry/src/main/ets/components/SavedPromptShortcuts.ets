import { pinnedSavedPrompts, savedPromptPlacementProjection } from '../core/SavedPromptPlacements';
import type { SavedPrompt } from '../core/SavedPrompts';
import type { UIPlacementFormFactor } from '../core/UIPlacementProjection';
import { ButtonStyles } from '../design/Controls';
import { tr } from '../design/Strings';
import { Tokens } from '../design/Tokens';
import { ClientModel } from '../models/ClientModel';
import { savedPromptsFor, SavedPromptsStore } from '../models/SavedPromptsStore';
import type { UIPlacementBucket, UIPlacementEntry } from '../models/UIPlacementsWire';

@ComponentV2
export struct SavedPromptShortcuts {
  @Require @Param model: ClientModel;
  @Require @Param formFactor: UIPlacementFormFactor;
  @Param fillEnabled: boolean = true;
  @Event admit: () => boolean = () => false;

  private get store(): SavedPromptsStore { return savedPromptsFor(this.model); }

  @Computed get projection(): UIPlacementBucket | undefined {
    return savedPromptPlacementProjection(this.model.activePrivatePlacements(), this.formFactor);
  }

  aboutToAppear(): void { this.loadPrompts(); }

  @Monitor('model', 'model.privatePlacementRead', 'formFactor')
  loadPrompts(): void {
    if (this.projection?.entries?.some((entry: UIPlacementEntry) => entry.visibility === 'pinned')) {
      this.store.configure(this.model);
    }
  }

  @Computed get pinned(): SavedPrompt[] {
    return this.projection ? pinnedSavedPrompts(this.projection, this.store.promptsFor(this.model)) : [];
  }

  @Builder shortcuts(target: string) {
    Scroll() {
      Row({ space: Tokens.gap }) {
        ForEach(this.pinned, (prompt: SavedPrompt) => {
          Button(prompt.name, { type: ButtonType.Capsule })
            .attributeModifier(ButtonStyles.secondary)
            .constraintSize({ maxWidth: Tokens.popupWidth, minHeight: Tokens.touch })
            .enabled(this.fillEnabled && !this.model.draftLoading)
            .accessibilityText(tr('conversation_layout_fill_prompt').replace('{name}', prompt.name))
            .onClick(() => {
              if (this.admit()) this.store.fillPlacedDraft(this.model, this.formFactor, prompt.id, target);
            })
            .id('chat.saved-prompt.' + prompt.id)
        }, (prompt: SavedPrompt) => target + ':' + this.formFactor + ':' + prompt.id + ':' + prompt.name)
      }
    }.scrollable(ScrollDirection.Horizontal).scrollBar(BarState.Off).align(Alignment.Start).width('100%')
      .id('chat.saved-prompt.shortcuts')
  }

  build() {
    if (this.pinned.length > 0) this.shortcuts(this.model.composerPlacementTarget())
  }
}
