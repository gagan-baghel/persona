import { Theme } from '@kit.ArkUI';
import { Colors } from './Colors';
import { PhoneStyleSurface } from '../core/DeviceLook';
import { systemLookTheme } from './LookTheme';

/** Explicit attributes use resolved theme tokens rather than global system resource IDs. */
@ComponentV2
export struct ThemeScope {
  @Param systemControls: boolean = false;
  @Param selectedAccentInk: string = '';
  @Param styleID: string = 'glass';
  @Param interfaceAccent: string = '#007AFF';
  @Param surfaces: PhoneStyleSurface = { page: '', card: '', edge: '', shadow: '' };
  @BuilderParam content: () => void;
  aboutToAppear(): void { this.controlAppearanceChanged(); }
  @Monitor('systemControls', 'selectedAccentInk', 'styleID', 'surfaces', 'interfaceAccent') controlAppearanceChanged(): void {
    Colors.systemControls = this.systemControls;
    Colors.selectedAccentInk = this.selectedAccentInk;
    Colors.styleID = this.styleID;
    Colors.interfaceAccent = this.interfaceAccent;
    Colors.stylePage = this.surfaces.page;
    Colors.styleCard = this.surfaces.card;
    Colors.styleEdge = this.surfaces.edge;
    Colors.styleShadow = this.surfaces.shadow;
  }
  onWillApplyTheme(theme: Theme): void {
    Colors.action = theme.colors.compBackgroundEmphasize;
    Colors.onAction = theme.colors.fontOnPrimary;
    Colors.link = theme.colors.fontEmphasize;
    Colors.iconAccent = theme.colors.iconEmphasize;
  }
  build() { this.content() }
}

/**
 * Content the page itself builds for a sheet, menu or popup sits outside every theme scope, so it used ArkUI's system
 * theme. Now that the app's look is the default theme (#30971), it pins the system emphasis to keep that appearance.
 * Use it only around content that lives as long as its sheet, menu or popup: a scope records every component first
 * rendered inside it until the scope itself is destroyed.
 */
@ComponentV2
export struct SystemThemeScope {
  @BuilderParam content: () => void;
  build() {
    WithTheme({ theme: systemLookTheme() }) { this.content() }
  }
}
