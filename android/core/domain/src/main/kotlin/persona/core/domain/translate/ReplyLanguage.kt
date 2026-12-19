package persona.core.domain.translate

import persona.core.contracts.api.TranslationPrefs

/**
 * Pure language-family comparison for the reply Translate button (#21695, #21713;
 * `spec/fixtures/reply-language/cases.json`, Web `offersTranslation`, iOS `ReplyLanguage.offersTranslation`).
 *
 * This is strictly a comparison of the hub-supplied `Item.text_lang` against the interface language family;
 * no text language detection runs on the device.
 */
object ReplyLanguage {
    /**
     * Primary language family of a BCP-47 / locale tag: `"zh-Hans"`, `"zh-Hant"`, and `"zh_CN"` all map to `"zh"`;
     * `"en-US"` maps to `"en"`; blank or null maps to `""`.
     */
    fun family(code: String?): String {
        val trimmed = code?.trim().orEmpty()
        if (trimmed.isEmpty()) return ""
        val sep = trimmed.indexOfFirst { it == '-' || it == '_' }
        return (if (sep >= 0) trimmed.substring(0, sep) else trimmed).lowercase()
    }

    /**
     * Whether a finished assistant reply shows the inline Translate button under it.
     * Returns `true` when [textLang] is absent/blank or its language family differs from [uiLocale]'s family;
     * returns `false` when the reply is already in the interface language's family.
     */
    fun offersTranslation(textLang: String?, uiLocale: String): Boolean {
        val sourceFamily = family(textLang)
        val targetFamily = family(uiLocale)
        if (sourceFamily.isEmpty() || targetFamily.isEmpty()) return true
        return sourceFamily != targetFamily
    }

    /**
     * Maps an interface locale BCP-47 tag (e.g. `Locale.toLanguageTag()`) to one of the hub's supported
     * translation targets (`TranslationPrefs.languages`).
     */
    fun targetForLocale(localeTag: String?): String {
        val trimmed = localeTag?.trim().orEmpty()
        if (trimmed.isEmpty()) return TranslationPrefs.DEFAULT_TARGET
        val exact = TranslationPrefs.languages.firstOrNull { it.code.equals(trimmed, ignoreCase = true) }
        if (exact != null) return exact.code
        val primary = family(trimmed)
        if (primary == "zh") {
            val parts = trimmed.split('-', '_').drop(1).map { it.lowercase() }
            val traditional = parts.any { it == "hant" || it == "tw" || it == "hk" || it == "mo" }
            return if (traditional) "zh-Hant" else "zh-Hans"
        }
        return TranslationPrefs.languages.firstOrNull { it.code.equals(primary, ignoreCase = true) }?.code
            ?: TranslationPrefs.DEFAULT_TARGET
    }

    /**
     * Resolves the reply translation target language: uses [preferredTarget] when non-blank and supported by the hub,
     * otherwise falls back to [targetForLocale] of [uiLocaleTag].
     */
    fun resolveTarget(preferredTarget: String?, uiLocaleTag: String?): String {
        val trimmed = preferredTarget?.trim().orEmpty()
        if (trimmed.isNotEmpty()) {
            TranslationPrefs.languages.firstOrNull { it.code.equals(trimmed, ignoreCase = true) }?.let { return it.code }
        }
        return targetForLocale(uiLocaleTag)
    }
}
