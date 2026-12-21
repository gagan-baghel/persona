package persona.module.knowledge

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.width
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.runtime.snapshots.Snapshot
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.ExperimentalTestApi
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.navigation3.runtime.NavKey
import androidx.test.ext.junit.runners.AndroidJUnit4
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.HubScope
import persona.core.contracts.api.KnowledgeConnection
import persona.core.contracts.api.KnowledgeDetail
import persona.core.contracts.api.KnowledgeEntry
import persona.core.contracts.api.KnowledgeHit
import persona.core.contracts.api.KnowledgeKind
import persona.core.contracts.api.KnowledgeList
import persona.core.contracts.api.KnowledgeRepository
import persona.core.contracts.api.TopicPoint
import persona.core.contracts.api.TopicSource
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.navigation.AppTab
import persona.core.navigation.Navigator
import java.io.File

/**
 * 360dp visual verification screenshots for the Knowledge Map topic tree Markdown export actions
 * in Light/Dark × EN/ZH (plus JA check). Writes PNGs to `-Dpersona.shots=<dir>` when set.
 */
@OptIn(ExperimentalTestApi::class)
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class KnowledgeMapExportShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun out(): File = File(System.getProperty("persona.shots") ?: "build/i18n-shots").also { it.mkdirs() }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun exportRootPanelEn360() = captureVariants("en")

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun exportRootPanelZh360() = captureVariants("zh")

    @Config(sdk = [35], qualifiers = "ja-w360dp-h780dp-xhdpi")
    @Test fun exportRootPanelJa360() = captureVariants("ja", darkModes = listOf(false))

    private fun captureVariants(lang: String, darkModes: List<Boolean> = listOf(false, true)) {
        var dark by mutableStateOf(false)
        val model = KnowledgeMapViewModel(connection)
        rule.setContent {
            PersonaTheme(darkTheme = dark, reduceMotion = true, style = AppStyle.Glass) {
                Box(Modifier.testTag("shot").width(360.dp).height(760.dp).background(PersonaTheme.palette.background)) {
                    KnowledgeMapScreen(model, ExportShotNavigator, "assistant")
                }
            }
        }
        rule.waitUntilExactlyOneExists(hasText("Gardening"), 10_000)
        rule.waitUntil(10_000) { !model.page.value.loading }
        for (isDark in darkModes) {
            rule.runOnIdle {
                dark = isDark
                Snapshot.sendApplyNotifications()
            }
            rule.waitForIdle()
            val dir = out()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            val fileName = "kb-map-export-360dp-$lang-${if (isDark) "dark" else "light"}.png"
            File(dir, fileName).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    private val connection = object : KnowledgeConnection { override val current = MutableStateFlow<KnowledgeRepository?>(ExportDemoRepo) }
}

private object ExportShotNavigator : Navigator {
    override fun navigate(key: NavKey) = Unit
    override fun back() = Unit
    override fun selectTab(tab: AppTab) = Unit
}

private object ExportDemoRepo : KnowledgeRepository {
    override val scope = HubScope("demo", "export-shots")

    private val topics = listOf(
        KnowledgeEntry("topics", "gardening", "Gardening", "Balcony vegetables and herbs", extra = "5"),
        KnowledgeEntry("topics", "coffee", "Coffee", "Brewing at home", extra = "3"),
        KnowledgeEntry("topics", "travel", "Travel", "Trips planned this year", extra = "2"),
    )

    private fun point(id: String, kind: String, text: String, why: String? = null, path: List<String>? = null) =
        TopicPoint(id, path, kind, text, why, listOf(TopicSource("chats", "c1", "2026-11-01")), "2026-11-02")

    override suspend fun list(kind: KnowledgeKind, tag: String?) = KnowledgeList(
        if (kind == KnowledgeKind.Topics) topics else emptyList(),
        emptyList(),
    )

    override suspend fun detail(kind: KnowledgeKind, id: String) = KnowledgeDetail(
        kind = "topics",
        id = id,
        path = "data/topics/$id",
        meta = buildJsonObject { put("name", topics.first { it.id == id }.name) },
        points = when (id) {
            "gardening" -> listOf(
                point("g1", "concept", "Tomatoes need six hours of direct sun"),
                point("g2", "pitfall", "Overwatering rots the roots", "The soil stays wet"),
                point("g3", "practice", "Water in the morning", path = listOf("Watering")),
                point("g4", "fact", "Basil stops growing below 10 degrees", path = listOf("Herbs")),
                point("g5", "practice", "Pinch flowers to keep leaves", path = listOf("Herbs")),
            )
            "coffee" -> listOf(
                point("c1", "practice", "Grind right before brewing"),
                point("c2", "fact", "Water at 93 degrees extracts best"),
                point("c3", "decision", "Buy whole beans in small bags", "Stays fresh longer", path = listOf("Beans")),
            )
            else -> listOf(
                point("t1", "decision", "Travel in spring", "Fewer crowds"),
                point("t2", "fact", "Museums close on Mondays", path = listOf("Planning")),
            )
        },
        links = listOf(KnowledgeEntry("chats", "c1", "Balcony chat")),
    )

    override suspend fun search(query: String) = emptyList<KnowledgeHit>()
}
