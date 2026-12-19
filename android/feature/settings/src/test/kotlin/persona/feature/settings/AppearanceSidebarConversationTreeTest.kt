package persona.feature.settings

import android.content.Context
import android.content.res.Configuration
import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.rememberScrollState
import androidx.compose.foundation.verticalScroll
import androidx.compose.runtime.CompositionLocalProvider
import androidx.compose.runtime.getValue
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.test.assertIsOff
import androidx.compose.ui.test.assertIsOn
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollTo
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.After
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Before
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.designsystem.AppStyleStore
import persona.core.designsystem.LocalAppStyleStore
import persona.core.designsystem.PersonaTheme
import java.io.File
import java.util.Locale

@RunWith(AndroidJUnit4::class)
@Config(sdk = [35], qualifiers = "en-w360dp-h1200dp")
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class AppearanceSidebarConversationTreeTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Before
    @After
    fun clearPreferences() {
        rule.activity.getSharedPreferences("persona-appearance", Context.MODE_PRIVATE).edit().clear().commit()
    }

    @Test fun switchShowsBothPreviewStatesAndPersistsAcrossStoreRecreation() {
        val store = AppStyleStore(rule.activity)
        var dark by mutableStateOf(false)
        rule.setContent {
            CompositionLocalProvider(LocalAppStyleStore provides store) {
                PersonaTheme(darkTheme = dark, reduceMotion = true) {
                    AppearanceSettings(Modifier.background(PersonaTheme.palette.background).verticalScroll(rememberScrollState()))
                }
            }
        }
        rule.onNodeWithText("Icons & Navigation").performScrollTo().assertExists()
        val toggle = rule.onNodeWithTag("settings-sidebar-conversation-tree")
        for (darkTheme in listOf(false, true)) {
            rule.runOnIdle { dark = darkTheme }
            toggle.performScrollTo().assertIsOff()
            rule.onNodeWithText("Preview · Before").assertExists()
            rule.onNodeWithText("Preview · After").assertDoesNotExist()
            assertFalse(store.sidebarConversationTreeEnabled.value)
            capture(darkTheme, enabled = false)

            toggle.performClick().assertIsOn()
            rule.onNodeWithText("Preview · After").assertExists()
            assertTrue(store.sidebarConversationTreeEnabled.value)
            assertTrue(AppStyleStore(rule.activity).sidebarConversationTreeEnabled.value)
            capture(darkTheme, enabled = true)

            toggle.performClick().assertIsOff()
            rule.onNodeWithText("Preview · Before").assertExists()
            assertFalse(AppStyleStore(rule.activity).sidebarConversationTreeEnabled.value)
        }
    }

    @Test fun translatedSwitchTitlesCanFindAppearance() {
        val titles = mapOf(
            "en" to "Expand tasks & agents in sidebar",
            "zh-CN" to "侧栏展开对话任务与 Agent",
            "ja" to "サイドバーでタスクとエージェントを展開",
        )
        for ((language, title) in titles) {
            val config = Configuration(rule.activity.resources.configuration).apply {
                setLocale(Locale.forLanguageTag(language))
            }
            val resources = rule.activity.createConfigurationContext(config).resources
            assertEquals(title, resources.getString(R.string.settings_sidebar_conversation_tree))
            assertTrue(settingsSearchMatches(
                title,
                resources.getString(R.string.settings_style_title),
                aliases = resources.getString(R.string.settings_search_appearance_aliases),
            ))
        }
    }

    private fun capture(dark: Boolean, enabled: Boolean) {
        val folder = System.getenv("PERSONA_SIDEBAR_SHOTS")?.let(::File) ?: return
        folder.mkdirs()
        val theme = if (dark) "dark" else "light"
        val mode = if (enabled) "on" else "off"
        val option = rule.onNodeWithTag("settings-sidebar-conversation-tree-option").performScrollTo()
        val bitmap = option.captureToImage().asAndroidBitmap()
        folder.resolve("appearance-conversation-tree-$theme-$mode.png").outputStream().use {
            check(bitmap.compress(Bitmap.CompressFormat.PNG, 100, it))
        }
    }
}
