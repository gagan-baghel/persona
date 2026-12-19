package persona.feature.settings

import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.ui.Modifier
import androidx.compose.ui.platform.LocalDensity
import androidx.compose.ui.semantics.SemanticsActions
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.text.TextLayoutResult
import androidx.compose.ui.unit.Density
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.LauncherQuota
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.QuotaUsage
import persona.core.designsystem.PersonaTheme

@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "en-w360dp-h1200dp-xhdpi")
class LauncherQuotaUsageLayoutTest {
    @get:Rule val rule = createComposeRule()

    @Test fun largeTextKeepsTheWholeUsageAndCostVisible() {
        val usage = QuotaUsage("Month", 20004, 6012000000, 2190.4)
        val state = LauncherQuotaState(LauncherQuotaAnswer(machine = "mac", quota = LauncherQuota("example", usage = listOf(usage))))
        rule.setContent {
            val density = LocalDensity.current
            CompositionLocalProvider(LocalDensity provides Density(density.density, 2f)) {
                PersonaTheme(darkTheme = false, reduceMotion = true) {
                    Box {
                        Box(Modifier.width(240.dp)) {
                            LazyColumn { launcherQuotaItems(state, { it }, onRefresh = {}) }
                        }
                    }
                }
            }
        }
        val node = rule.onNodeWithText("20K requests · 6.01B tokens · $2190", useUnmergedTree = true).fetchSemanticsNode()
        val layouts = mutableListOf<TextLayoutResult>()
        assertTrue(node.config[SemanticsActions.GetTextLayoutResult].action!!.invoke(layouts))
        assertFalse("The token and cost figures must not be clipped", layouts.single().hasVisualOverflow)
        assertTrue("The usage wraps when it cannot fit", layouts.single().lineCount > 1)
    }
}
