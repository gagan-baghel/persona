package persona.feature.settings

import android.graphics.Bitmap
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.runtime.getValue
import androidx.compose.runtime.key
import androidx.compose.runtime.mutableStateOf
import androidx.compose.runtime.setValue
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.assertCountEquals
import androidx.compose.ui.test.assertIsDisplayed
import androidx.compose.ui.test.assertIsEnabled
import androidx.compose.ui.test.assertIsNotEnabled
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.hasScrollToNodeAction
import androidx.compose.ui.test.hasSetTextAction
import androidx.compose.ui.test.hasText
import androidx.compose.ui.test.junit4.createComposeRule
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.test.onNodeWithText
import androidx.compose.ui.test.performClick
import androidx.compose.ui.test.performScrollToNode
import androidx.compose.ui.test.performTextInput
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.FeishuBotOwner
import persona.core.contracts.api.FeishuBotSettings
import persona.core.contracts.api.FeishuBotStatus
import persona.core.contracts.api.FeishuBotUpdate
import persona.core.contracts.api.FeishuTokenProvider
import persona.core.contracts.api.FeishuTokenSource
import persona.core.contracts.api.FeishuTokenStatus
import persona.core.designsystem.AppStyle
import persona.core.designsystem.PersonaTheme
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import java.io.File
import java.time.Instant

/**
 * UI behavior and 360dp visual verification for the Lark bot token source setting (#31924).
 * Screenshots are only written when `-Dpersona.shots=<dir>` is provided.
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
@Config(sdk = [35], qualifiers = "zh-w360dp-h1600dp-xhdpi")
class FeishuBotTokenSourceScreenTest {
    @get:Rule val rule = createComposeRule()

    private var style by mutableStateOf(AppStyle.Glass)
    private var dark by mutableStateOf(false)

    private val provider = FeishuTokenProvider("example-tokens/lark", "Example Tokens", "example-tokens")

    private class StubBot(
        var status: FeishuBotStatus,
        var onSwitch: ((provider: String, appId: String?, domain: String?) -> FeishuBotStatus)? = null,
        var onTest: (() -> FeishuBotStatus)? = null,
    ) : FeishuBotSettings {
        val updates = mutableListOf<FeishuBotUpdate>()
        val switches = mutableListOf<Triple<String, String?, String?>>()
        var tests = 0
        override suspend fun status() = status
        override suspend fun update(update: FeishuBotUpdate): FeishuBotStatus {
            updates += update
            if (!update.appSecret.isNullOrEmpty()) {
                status = status.copy(
                    appId = update.appId ?: status.appId,
                    domain = update.domain ?: status.domain,
                    hasSecret = true,
                    configured = true,
                    secretStored = true,
                    tokenSource = FeishuTokenSource.Secret,
                    tokenProvider = null,
                    tokenProviderName = null,
                    configSecretIgnored = false,
                )
            }
            return status
        }

        override suspend fun setTokenSource(provider: String, appId: String?, domain: String?): FeishuBotStatus {
            switches += Triple(provider, appId, domain)
            val next = onSwitch?.invoke(provider, appId, domain) ?: status
            status = next
            return next
        }

        override suspend fun testTokenSource(): FeishuBotStatus {
            tests++
            val next = onTest?.invoke() ?: status
            status = next
            return next
        }
    }

    private fun show(api: FeishuBotSettings) = rule.setContent {
        PersonaTheme(darkTheme = dark, reduceMotion = true, style = style) {
            key(style, dark) {
                Box(Modifier.testTag("shot").fillMaxSize().background(PersonaTheme.palette.background)) {
                    FeishuBotPage(api, onBack = {})
                }
            }
        }
    }

    private fun bringIn(text: String) = rule.waitUntil(5_000) {
        runCatching {
            rule.onAllNodes(hasScrollToNodeAction())[0].performScrollToNode(hasText(text, substring = true))
        }.isSuccess
    }

    private fun captureIfRequested(name: String, scrollTo: String) {
        val dir = (System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS"))?.takeIf { it.isNotBlank() } ?: return
        val out = File(dir).also { it.mkdirs() }
        for (s in AppStyle.entries) for (d in listOf(false, true)) {
            style = s
            dark = d
            rule.waitForIdle()
            bringIn(scrollTo)
            rule.waitForIdle()
            val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
            File(out, "feishu-token-$name-${s.name.lowercase()}-${if (d) "dark" else "light"}.png").outputStream()
                .use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
        }
    }

    private fun baseStatus() = FeishuBotStatus(
        enabled = true,
        appId = "cli_a1b2c3",
        domain = "https://open.feishu.cn",
        hasSecret = true,
        configured = true,
        secretStored = true,
        connected = true,
        botName = "Persona 助手",
        owner = FeishuBotOwner("示例用户", 1),
        tokenSource = FeishuTokenSource.Secret,
        tokenProviders = listOf(provider),
    )

    private fun extensionStatus(ok: Boolean = true, error: String? = null, configSecretIgnored: Boolean = false) = baseStatus().copy(
        hasSecret = false,
        configured = true,
        secretStored = false,
        tokenSource = FeishuTokenSource.Extension,
        tokenProvider = provider.id,
        tokenProviderName = provider.name,
        tokenStatus = FeishuTokenStatus(at = Instant.now().minusSeconds(120).epochSecond, ok = ok, call = "tenant", error = error),
        configSecretIgnored = configSecretIgnored,
    )

    @Test fun olderHubShowsNoTokenSourceControls() {
        show(StubBot(FeishuBotStatus(enabled = true, appId = "cli_old", hasSecret = true, connected = true, botName = "Persona 助手")))
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("App ID")).fetchSemanticsNodes().isNotEmpty() }
        rule.onAllNodes(hasText("令牌来源")).assertCountEquals(0)
        rule.onAllNodes(hasText("由扩展提供")).assertCountEquals(0)
        rule.onNodeWithText("App Secret").assertIsDisplayed()
        rule.onNodeWithText("验证并保存").assertIsDisplayed()
    }

    @Test fun noProviderShowsDisabledExtensionOptionAndHintZh() {
        show(StubBot(baseStatus().copy(tokenProviders = emptyList())))
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("令牌来源")).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("由扩展提供").assertIsDisplayed().assertIsNotEnabled()
        rule.onNodeWithText("请先安装一个能提供飞书令牌的扩展", substring = true).assertIsDisplayed()
        // Both the Token source "App Secret" radio row and the "App Secret" text field label are displayed.
        rule.onAllNodes(hasText("App Secret")).assertCountEquals(2)
        captureIfRequested("no-provider-zh", "验证并保存")
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h1600dp-xhdpi")
    fun noProviderShowsDisabledExtensionOptionAndHintEn() {
        show(StubBot(baseStatus().copy(botName = "Persona Bot", tokenProviders = emptyList())))
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("Token source")).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("From an extension").assertIsDisplayed().assertIsNotEnabled()
        rule.onNodeWithText("first install an extension that supplies Lark tokens", substring = true).assertIsDisplayed()
        captureIfRequested("no-provider-en", "Verify and save")
    }

    @Test fun switchingToExtensionHandlesFailureAndSuccess() {
        var shouldFail = true
        val hubError = "扩展没能为这个应用拿到可用的令牌，设置未改动：app not allowed"
        val bot = StubBot(baseStatus()).apply {
            onSwitch = { _, _, _ ->
                if (shouldFail) throw HubFailure(HubError.Server, hubError, status = 502)
                extensionStatus()
            }
        }
        show(bot)
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("由扩展提供")).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("由扩展提供").assertIsEnabled().performClick()
        rule.waitForIdle()

        // App Secret and Verify & Save are hidden; extension provider and Test and switch appear.
        rule.onAllNodes(hasText("验证并保存")).assertCountEquals(0)
        rule.onNodeWithText("Example Tokens").assertIsDisplayed()
        rule.onNodeWithText("测试并切换").assertIsDisplayed().assertIsEnabled().performClick()
        rule.waitUntil(5_000) { rule.onAllNodes(hasText(hubError)).fetchSemanticsNodes().isNotEmpty() }
        // Exact hub error sentence is displayed directly without a duplicate client prefix.
        rule.onNodeWithText(hubError).assertIsDisplayed()
        rule.onAllNodes(hasText("没能从扩展拿到令牌：", substring = true)).assertCountEquals(0)
        assertEquals(1, bot.switches.size)
        // Still on App Secret on the hub: no "Last check" row yet.
        rule.onAllNodes(hasText("上次检查")).assertCountEquals(0)

        // Retry succeeds and transitions to active extension mode with "Test again".
        shouldFail = false
        rule.onNodeWithText("测试并切换").performClick()
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("再测一次")).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("上次检查").assertIsDisplayed()
        rule.onNodeWithText("再测一次").assertIsDisplayed().assertIsEnabled()
        assertTrue(bot.updates.isEmpty())
    }

    @Test fun extensionModeShowsStatusRetestsAndSwitchesBackToSecretZh() {
        val bot = StubBot(extensionStatus(ok = false, error = "provider token call failed", configSecretIgnored = true)).apply {
            onTest = { extensionStatus(ok = true, configSecretIgnored = true) }
        }
        show(bot)
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("再测一次")).fetchSemanticsNodes().isNotEmpty() }
        // Even with hasSecret = false, extension mode is configured -> shows Connected, NOT "no credentials".
        rule.onNodeWithText("已连接").assertIsDisplayed()
        rule.onAllNodes(hasText("还没填应用凭证")).assertCountEquals(0)
        rule.onNodeWithText("Example Tokens").assertIsDisplayed()
        rule.onNodeWithText("上次检查").assertIsDisplayed()
        rule.onNodeWithText("provider token call failed").assertIsDisplayed()
        rule.onNodeWithText("可以删掉", substring = true).assertIsDisplayed()
        captureIfRequested("extension-failed-zh", "可以删掉")

        // "Test again" calls testTokenSource() and updates the status row.
        rule.onNodeWithText("再测一次").performClick()
        rule.waitUntil(5_000) { bot.tests == 1 }
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("成功", substring = true)).fetchSemanticsNodes().isNotEmpty() }
        assertEquals(0, bot.switches.size)
        captureIfRequested("extension-ok-zh", "可以删掉")

        // Switching back to App Secret shows the secret input and requires entering a secret.
        rule.onNodeWithText("App Secret").performClick()
        rule.waitForIdle()
        rule.onNodeWithText("填写 App Secret 即可切换回来", substring = true).assertIsDisplayed()
        rule.onNodeWithText("验证并保存").assertIsNotEnabled()
        rule.onAllNodes(hasSetTextAction())[1].performTextInput("new-secret-value")
        rule.onNodeWithText("验证并保存").assertIsEnabled().performClick()
        rule.waitUntil(5_000) { bot.updates.isNotEmpty() }
        assertEquals("new-secret-value", bot.updates.single().appSecret)
    }

    @Test
    @Config(sdk = [35], qualifiers = "en-w360dp-h1600dp-xhdpi")
    fun extensionModeShowsStatusEn() {
        val bot = StubBot(extensionStatus(ok = true, configSecretIgnored = true).copy(botName = "Persona Bot"))
        show(bot)
        rule.waitUntil(5_000) { rule.onAllNodes(hasText("Test again")).fetchSemanticsNodes().isNotEmpty() }
        rule.onNodeWithText("Connected").assertIsDisplayed()
        rule.onNodeWithText("Example Tokens").assertIsDisplayed()
        rule.onNodeWithText("Last check").assertIsDisplayed()
        rule.onNodeWithText("Worked ", substring = true).assertIsDisplayed()
        captureIfRequested("extension-ok-en", "Test again")
    }
}
