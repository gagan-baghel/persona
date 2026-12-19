import { useContext } from "react";
import { t } from "../i18n";
import { contentThemeKey, themeKey, type ThemeIdentity } from "./extension-theme-choice";
import { ExtensionThemeProvider, PaletteContext } from "./extension-theme-provider";

export { ExtensionThemeProvider };

/** The legacy palette overrides the built-in Theme color. Content themes leave that choice available. */
export function useActiveExtensionTheme() {
  const { available, selected } = useContext(PaletteContext);
  return selected ? available.find((theme) => themeKey(theme) === selected) : undefined;
}

function option(theme: ThemeIdentity, id: string) {
  const label = theme.name === theme.extension_name ? theme.name : `${theme.name} · ${theme.extension_name}`;
  return <option key={id} value={id}>{label}</option>;
}

export function ExtensionThemePicker() {
  const { available, content, selected, select, want } = useContext(PaletteContext);
  const hasOptions = available.length > 0 || content.length > 0;
  const current = available.some((theme) => themeKey(theme) === selected) ||
    content.some((theme) => contentThemeKey(theme) === selected) ? selected : "";
  const palettes = available.map((theme) => option(theme, themeKey(theme)));
  // Keep the ref attached while the catalog is loading so discovery follows this picker's actual lifetime.
  return <div ref={want} hidden={!hasOptions}>
    {hasOptions && <div className="flex items-center gap-3 px-4 py-2.5" data-settings-row="extension-theme">
      <span className="min-w-0 flex-1 text-[13px] text-ink">{t("ui-extensionthemepicker.label")}</span>
      <select aria-label={t("ui-extensionthemepicker.label")} value={current} onChange={(e) => select(e.target.value)} className="h-8 max-w-[60%] rounded-control bg-field px-2.5 text-[12.5px] text-ink shadow-inset-field outline-none focus:shadow-[inset_0_0_0_1px_var(--accent)]">
        <option value="">{t("ui-extensionthemepicker.default")}</option>
        {content.length > 0 && <optgroup label={t("chat-chatsearch.category_text")}>
          {content.map((theme) => option(theme, contentThemeKey(theme)))}
        </optgroup>}
        {content.length && palettes.length ? <optgroup label={t("ui-look.accent")}>{palettes}</optgroup> : palettes}
      </select>
    </div>}
  </div>;
}
