let preference: string = 'default';
let initialized: boolean = false;

/** Ability recreation in the same process is not a cold application launch. */
export function initializeClientLanguage(language: string): void {
  if (initialized) return;
  setClientLanguage(language); initialized = true;
}

export function setClientLanguage(language: string): void {
  preference = ['en-US', 'zh-CN', 'ja-JP'].includes(language) ? language : 'default';
}

export function supportedInterfaceLocale(tag: string): string {
  const language = tag.toLowerCase().split(/[-_]/)[0];
  return language === 'zh' ? 'zh-Hans' : language === 'ja' ? 'ja' : 'en';
}

/** Wire locale follows the committed UI preference; only system mode reads the OS language. */
export function clientLocale(systemLanguage: string): string {
  return supportedInterfaceLocale(preference === 'default' ? systemLanguage : preference);
}

/** Returns the raw committed interface language preference (`'default'` or a committed BCP-47 tag). */
export function interfaceLanguagePreference(): string {
  return preference;
}

/** Returns the resolved BCP-47 locale tag matching the current interface language (`'en' | 'zh-Hans' | 'ja'`). */
export function interfaceIntlLocale(systemLanguage: string = 'en'): string {
  return clientLocale(systemLanguage);
}
