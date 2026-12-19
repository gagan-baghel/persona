package persona.feature.chat

import android.content.Context
import android.content.SharedPreferences
import androidx.core.content.edit
import persona.core.domain.tasks.JUST_DONE_MS

internal class FinishedClearedStore(context: Context) {
    private val prefs = context.applicationContext.getSharedPreferences("finished_cleared", Context.MODE_PRIVATE)

    fun read(): Map<String, Long> =
        prefs.all.mapNotNull { (id, at) -> (at as? Long)?.let { id to it } }.toMap()

    fun clear(completions: Map<String, Long>, now: Long = System.currentTimeMillis()) {
        prefs.edit {
            read().forEach { (id, at) -> if (now - at >= JUST_DONE_MS) remove(id) }
            completions.forEach { (id, at) -> putLong(id, at) }
        }
    }

    fun undo(completions: Map<String, Long>) {
        val current = read()
        prefs.edit {
            completions.forEach { (id, at) -> if (current[id] == at) remove(id) }
        }
    }

    fun observe(onChange: () -> Unit): () -> Unit {
        val listener = SharedPreferences.OnSharedPreferenceChangeListener { _, _ -> onChange() }
        prefs.registerOnSharedPreferenceChangeListener(listener)
        return { prefs.unregisterOnSharedPreferenceChangeListener(listener) }
    }
}
