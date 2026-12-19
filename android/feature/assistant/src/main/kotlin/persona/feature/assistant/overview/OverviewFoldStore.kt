package persona.feature.assistant.overview

import android.content.Context
import persona.core.domain.navigation.OverviewSectionId

/** Persistent per-device collapse state for Overview sections and extension cards. */
interface OverviewFoldStateStore {
    fun isSectionFolded(section: OverviewSectionId): Boolean
    fun setSectionFolded(section: OverviewSectionId, folded: Boolean)
    fun isCardsFolded(): Boolean
    fun setCardsFolded(folded: Boolean)
}

/** SharedPreferences-backed Overview fold persistence, scoped per hub identity. */
class SharedPrefsOverviewFoldStore(
    context: Context,
    scopeKey: String,
) : OverviewFoldStateStore {
    private val prefs = context.applicationContext.getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)
    private val prefix = "${scopeKey.ifBlank { "default" }}:"

    override fun isSectionFolded(section: OverviewSectionId): Boolean =
        prefs.getBoolean("${prefix}section:${section.wire}", false)

    override fun setSectionFolded(section: OverviewSectionId, folded: Boolean) {
        prefs.edit().putBoolean("${prefix}section:${section.wire}", folded).apply()
    }

    override fun isCardsFolded(): Boolean = prefs.getBoolean("${prefix}cards", false)

    override fun setCardsFolded(folded: Boolean) {
        prefs.edit().putBoolean("${prefix}cards", folded).apply()
    }

    companion object {
        const val PREFS_NAME = "assistant-overview-folds"
    }
}

/** In-memory fold store for unit/UI tests and previews. */
class MemoryOverviewFoldStore(
    initialSections: Map<OverviewSectionId, Boolean> = emptyMap(),
    initialCardsFolded: Boolean = false,
) : OverviewFoldStateStore {
    private val sections = initialSections.toMutableMap()
    private var cards = initialCardsFolded

    override fun isSectionFolded(section: OverviewSectionId): Boolean = sections[section] == true
    override fun setSectionFolded(section: OverviewSectionId, folded: Boolean) {
        sections[section] = folded
    }
    override fun isCardsFolded(): Boolean = cards
    override fun setCardsFolded(folded: Boolean) {
        cards = folded
    }
}
