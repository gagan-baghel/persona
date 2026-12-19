package persona.feature.assistant

import android.content.Context

/**
 * The sidebar fold choices kept on this device (#6228, the web's `localStorage` and iOS's `@StoredValue`):
 * `rememberSaveable` only survives configuration changes, so a cold start reopened the "Recent" section.
 * One small SharedPreferences-backed store, like [FailedStarts], process death included.
 */
internal class SidebarFoldStore(context: Context) {
    private val prefs = context.applicationContext
        .getSharedPreferences(PREFS_NAME, Context.MODE_PRIVATE)

    /** Whether the "Directions" section starts folded; the default is open, matching the web sidebar. */
    val directionsFolded: Boolean get() = prefs.getBoolean(KEY_DIRECTIONS_FOLDED, false)

    fun setDirectionsFolded(folded: Boolean) {
        prefs.edit().putBoolean(KEY_DIRECTIONS_FOLDED, folded).apply()
    }

    /** Whether the "Recent" section starts folded; the default is open, the same as the web's and iOS's. */
    val recentFolded: Boolean get() = prefs.getBoolean(KEY_RECENT_FOLDED, false)

    fun setRecentFolded(folded: Boolean) {
        prefs.edit().putBoolean(KEY_RECENT_FOLDED, folded).apply()
    }

    val pagesFolded: Boolean get() = prefs.getBoolean("pages.folded", false)
    val chatsFolded: Boolean get() = prefs.getBoolean("chats.folded", false)

    fun setPagesFolded(folded: Boolean) {
        prefs.edit().putBoolean("pages.folded", folded).apply()
    }

    fun setChatsFolded(folded: Boolean) {
        prefs.edit().putBoolean("chats.folded", folded).apply()
    }

    /** The Spaces section (#13500), open by default. */
    val spacesFolded: Boolean get() = prefs.getBoolean("spaces.folded", false)

    fun setSpacesFolded(folded: Boolean) {
        prefs.edit().putBoolean("spaces.folded", folded).apply()
    }

    /** Per-device fold preference for one sidebar conversation group (#25988); open by default. */
    fun isTagGroupFolded(tag: String): Boolean = prefs.getBoolean(tagGroupFoldKey(tag), false)

    fun setTagGroupFolded(tag: String, folded: Boolean) {
        prefs.edit().putBoolean(tagGroupFoldKey(tag), folded).apply()
    }

    /** Carries a saved fold choice across a group rename without leaving an orphan key. */
    fun renameTagGroupFold(from: String, to: String) {
        if (from == to) return
        val oldKey = tagGroupFoldKey(from)
        if (!prefs.contains(oldKey)) return
        val folded = prefs.getBoolean(oldKey, false)
        prefs.edit().remove(oldKey).putBoolean(tagGroupFoldKey(to), folded).apply()
    }

    companion object {
        const val PREFS_NAME = "assistant-sidebar-folds"
        const val KEY_DIRECTIONS_FOLDED = "directions.folded"
        const val KEY_RECENT_FOLDED = "recent.folded"

        fun tagGroupFoldKey(tag: String): String =
            "tag-group:" + java.net.URLEncoder.encode(tag, Charsets.UTF_8.name())
    }
}
