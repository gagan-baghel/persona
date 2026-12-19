export interface ThemeIdentity {
  extension: string;
  extension_name: string;
  id: string;
  name: string;
}

export function themeKey(theme: ThemeIdentity): string {
  return `${theme.extension}/${theme.id}`;
}

export const CONTENT_THEME_PREFIX = "tokens:";

export function contentThemeKey(theme: ThemeIdentity): string {
  return CONTENT_THEME_PREFIX + themeKey(theme);
}
