package persona.feature.machines

import android.graphics.Bitmap
import androidx.activity.ComponentActivity
import androidx.compose.foundation.background
import androidx.compose.foundation.layout.Arrangement
import androidx.compose.foundation.layout.Box
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.fillMaxSize
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.layout.padding
import androidx.compose.foundation.layout.width
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.ui.Modifier
import androidx.compose.ui.graphics.asAndroidBitmap
import androidx.compose.ui.platform.testTag
import androidx.compose.ui.test.captureToImage
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithTag
import androidx.compose.ui.unit.dp
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import org.robolectric.annotation.GraphicsMode
import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import persona.core.designsystem.AppStyle
import persona.core.designsystem.JCard
import persona.core.designsystem.PersonaTheme
import persona.core.designsystem.Tokens
import java.io.File
import java.time.Instant

/**
 * 360dp narrow-screen screenshots for subscription quota product+plan primary titles and optional readable
 * `account_label` secondary rows across cards, reset timelines, and sidebar usage summaries (#28999, #30829).
 * Fictional fixture accounts only. Writes to `-Dpersona.shots=...` (or `build/quota-account-label-shots`).
 */
@RunWith(AndroidJUnit4::class)
@GraphicsMode(GraphicsMode.Mode.NATIVE)
class UsageAccountLabelShotsTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    private fun outDir(): File = File(
        System.getProperty("persona.shots") ?: System.getenv("PERSONA_SHOTS") ?: "build/quota-account-label-shots",
    ).also { it.mkdirs() }

    private val now = Instant.parse("2026-11-23T04:00:00Z")
    private fun at(hours: Double) = now.plusSeconds((hours * 3600).toLong()).toString()
    private fun sampled(minutesAgo: Long) = now.minusSeconds(minutesAgo * 60).toString()
    private fun five(used: Double, hours: Double, protect: Double? = null) =
        UsageWindow("5h", 300, used, at(hours), protectPercent = protect)
    private fun week(used: Double, hours: Double, protect: Double? = null) =
        UsageWindow("7d", 10080, used, at(hours), protectPercent = protect)

    private val multiAccountFixtures = listOf(
        UsageAccount(
            id = "agy-ultra",
            provider = "agy",
            name = "Google AI Ultra",
            plan = "Google AI Ultra",
            sampledAt = sampled(3),
            local = true,
            machines = listOf("MacBook"),
            windows = listOf(five(62.0, 2.5), week(28.0, 72.0)),
            accountLabel = "alex@example.com",
        ),
        UsageAccount(
            id = "codex-work",
            provider = "codex",
            name = "Codex",
            plan = "plus",
            sampledAt = sampled(5),
            local = true,
            machines = listOf("MacBook"),
            windows = listOf(five(84.0, 1.5), week(46.0, 30.0)),
            accountLabel = "Work Codex",
        ),
        UsageAccount(
            id = "codex-long-email",
            provider = "codex",
            name = "Codex Pro",
            plan = "pro",
            sampledAt = sampled(8),
            sources = listOf("Relay"),
            windows = listOf(five(18.0, 4.0), week(34.0, 96.0)),
            accountLabel = "very.long.workspace.account.name@subdomain.example.com",
        ),
    )

    private val compatFixtures = listOf(
        UsageAccount(
            id = "claude-legacy",
            provider = "claude",
            name = "Claude",
            plan = "max",
            sampledAt = sampled(6),
            local = true,
            machines = listOf("Studio"),
            windows = listOf(five(26.0, 3.5), week(42.0, 40.0)),
            accountLabel = null,
        ),
        UsageAccount(
            id = "claude-labeled",
            provider = "claude",
            name = "Claude",
            plan = "max",
            sampledAt = sampled(4),
            local = true,
            machines = listOf("MacBook"),
            windows = listOf(five(74.0, 1.5, protect = 95.0), week(58.0, 66.0)),
            accountLabel = "research@example.com",
        ),
        UsageAccount(
            id = "codex-legacy-stale",
            provider = "codex",
            name = "Codex Pro",
            plan = "pro",
            sampledAt = sampled(45),
            stale = true,
            local = true,
            windows = listOf(week(51.0, 28.0)),
            accountLabel = null,
        ),
        UsageAccount(
            id = "codex-new-labeled",
            provider = "codex",
            name = "Codex Pro",
            plan = "pro",
            sampledAt = sampled(2),
            sources = listOf("Relay"),
            windows = listOf(five(35.0, 3.0), week(24.0, 110.0)),
            accountLabel = "team.sandbox@example.com",
        ),
    )

    private fun renderAndCapture(
        fileName: String,
        accounts: List<UsageAccount>,
        darkTheme: Boolean,
        expectedTexts: List<String>,
    ) {
        rule.setContent {
            PersonaTheme(darkTheme = darkTheme, reduceMotion = true, style = AppStyle.Glass) {
                Box(
                    Modifier
                        .testTag("shot")
                        .width(360.dp)
                        .height(780.dp)
                        .background(PersonaTheme.palette.background)
                        .padding(horizontal = Tokens.Space.l, vertical = Tokens.Space.m),
                ) {
                    Column(Modifier.fillMaxSize(), verticalArrangement = Arrangement.spacedBy(Tokens.Space.m)) {
                        JCard {
                            SidebarUsageStrip(accounts, now = now) {}
                        }
                        LazyColumn(Modifier.weight(1f)) {
                            usageWindows(accounts, now)
                        }
                    }
                }
            }
        }
        rule.waitForIdle()
        expectedTexts.forEach { expected ->
            assertTrue("Expected '$expected' in $fileName", rule.onAllNodesWithText(expected, substring = true).fetchSemanticsNodes().isNotEmpty())
        }
        val bitmap = rule.onNodeWithTag("shot").captureToImage().asAndroidBitmap()
        File(outDir(), fileName).outputStream().use { bitmap.compress(Bitmap.CompressFormat.PNG, 100, it) }
    }

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun quotaCardsEnLight() = renderAndCapture(
        fileName = "quota-cards-en-light.png",
        accounts = multiAccountFixtures,
        darkTheme = false,
        expectedTexts = listOf("Subscription limits", "Antigravity", "Google AI Ultra", "alex@example.com", "Codex Plus", "Work Codex"),
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun quotaCardsZhDark() = renderAndCapture(
        fileName = "quota-cards-zh-dark.png",
        accounts = multiAccountFixtures,
        darkTheme = true,
        expectedTexts = listOf("订阅额度", "Antigravity", "Google AI Ultra", "alex@example.com", "Codex Plus", "Work Codex"),
    )

    @Config(sdk = [35], qualifiers = "en-w360dp-h780dp-xhdpi")
    @Test fun machineHealthQuotaCompatEnLight() = renderAndCapture(
        fileName = "machine-health-quota-compat-en-light.png",
        accounts = compatFixtures,
        darkTheme = false,
        expectedTexts = listOf("Subscription limits", "Claude", "Claude Max", "research@example.com", "max · Studio", "Codex Pro"),
    )

    @Config(sdk = [35], qualifiers = "zh-w360dp-h780dp-xhdpi")
    @Test fun machineHealthQuotaCompatZhDark() = renderAndCapture(
        fileName = "machine-health-quota-compat-zh-dark.png",
        accounts = compatFixtures,
        darkTheme = true,
        expectedTexts = listOf("订阅额度", "Claude", "Claude Max", "research@example.com", "max · Studio", "Codex Pro"),
    )
}
