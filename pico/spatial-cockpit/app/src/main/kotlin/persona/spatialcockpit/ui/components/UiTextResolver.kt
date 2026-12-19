package persona.spatialcockpit.ui.components

import android.annotation.SuppressLint
import android.content.res.Resources
import androidx.compose.runtime.Composable
import androidx.compose.runtime.ReadOnlyComposable
import androidx.compose.ui.platform.LocalConfiguration
import androidx.compose.ui.platform.LocalContext
import persona.spatialcockpit.domain.text.TextKey
import persona.spatialcockpit.domain.text.UiText
import persona.spatialcockpit.domain.text.render
import persona.spatialcockpit.domain.text.resourceName
import java.util.EnumMap

/**
 * Resolves [UiText] from `strings_cockpit.xml`. Keys map to resources by name ([resourceName]); the unit test
 * `CockpitStringsTest` proves every key exists in English, Simplified Chinese and Japanese, and `res/raw/keep_cockpit.xml`
 * keeps them through resource shrinking.
 */
object UiTextResolver {
    private val ids = EnumMap<TextKey, Int>(TextKey::class.java)

    @SuppressLint("DiscouragedApi") // Name lookup keeps the domain layer free of R; ids are cached per key.
    private fun idOf(resources: Resources, packageName: String, key: TextKey): Int = synchronized(ids) {
        ids.getOrPut(key) { resources.getIdentifier(key.resourceName, "string", packageName) }
    }

    fun resolve(text: UiText, resources: Resources, packageName: String): String = text.render { key, args ->
        val id = idOf(resources, packageName, key)
        // A missing key shows its name instead of crashing the headset UI; the unit test keeps this from shipping.
        if (id == 0) key.resourceName else resources.getString(id, *args)
    }
}

/** The text in the current language; recomposes when the locale changes. */
@Composable
@ReadOnlyComposable
fun UiText.resolve(): String {
    LocalConfiguration.current
    val context = LocalContext.current
    return UiTextResolver.resolve(this, context.resources, context.packageName)
}

@Composable
@ReadOnlyComposable
fun TextKey.resolve(vararg args: Any): String = UiText.of(this, *args).resolve()
