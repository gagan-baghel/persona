package persona.feature.machines

import androidx.activity.ComponentActivity
import androidx.compose.foundation.layout.Column
import androidx.compose.foundation.layout.height
import androidx.compose.foundation.lazy.LazyColumn
import androidx.compose.ui.Modifier
import androidx.compose.ui.unit.dp
import androidx.compose.ui.test.getUnclippedBoundsInRoot
import androidx.compose.ui.test.junit4.createAndroidComposeRule
import androidx.compose.ui.test.onAllNodesWithContentDescription
import androidx.compose.ui.test.onAllNodesWithText
import androidx.compose.ui.test.onNodeWithText
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Rule
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import persona.core.designsystem.PersonaTheme
import java.time.Instant

/** Subscription quota when the hub gives two accounts the same id (#5304): both are drawn, the page does not crash. */
@RunWith(AndroidJUnit4::class)
class UsageWindowsListTest {
    @get:Rule val rule = createAndroidComposeRule<ComponentActivity>()

    @Config(sdk = [35])
    @Test fun accountsSharingAnIdAreAllDrawn() {
        val now = Instant.ofEpochSecond(1_793_600_000L)
        // Two Codex accounts without resets_at: the hub's id is sha256(provider|minutes|0) for both.
        val accounts = listOf("Codex A", "Codex B").map {
            UsageAccount("same", "codex", it, sampledAt = now.minusSeconds(30).toString(), windows = listOf(UsageWindow("7d", 10080, 20.0)))
        }
        rule.setContent { PersonaTheme(reduceMotion = true) { LazyColumn { usageWindows(accounts, now) } } }
        rule.onNodeWithText("Codex A").assertExists()
        rule.onNodeWithText("Codex B").assertExists()
    }

    /** The source line names the computers that read the account, not "this computer" (#1907); an older hub's `local` reads "Computer". */
    @Config(sdk = [35])
    @Test fun theComputersAreNamed() {
        val now = Instant.ofEpochSecond(1_793_600_000L)
        val accounts = listOf(
            UsageAccount("a", "codex", "Codex A", sampledAt = now.minusSeconds(30).toString(), local = true, machines = listOf("MacBook", "Studio"),
                sources = listOf("Relay"), windows = listOf(UsageWindow("7d", 10080, 20.0))),
            UsageAccount("b", "codex", "Codex B", sampledAt = now.minusSeconds(30).toString(), local = true, windows = listOf(UsageWindow("7d", 10080, 10.0))),
        )
        rule.setContent { PersonaTheme(reduceMotion = true) { LazyColumn { usageWindows(accounts, now) } } }
        rule.onNodeWithText("MacBook · Studio · Relay").assertExists()
        rule.onNodeWithText(rule.activity.getString(R.string.machines_usage_source_local)).assertExists()
    }

    /** A gateway that turned the key away says where to fix it, not that it can't be reached (#1902). */
    @Config(sdk = [35])
    @Test fun aRejectedKeyIsNotCalledUnreachable() {
        val now = Instant.ofEpochSecond(1_793_600_000L)
        val accounts = listOf("rejected" to "Seat A", "failed" to "Seat B").map { (problem, name) ->
            UsageAccount(name, "codex", name, sampledAt = now.minusSeconds(30).toString(), stale = true, sources = listOf("Relay"), problem = problem,
                windows = listOf(UsageWindow("7d", 10080, 20.0)))
        }
        rule.setContent { PersonaTheme(reduceMotion = true) { LazyColumn { usageWindows(accounts, now) } } }
        val words = { id: Int -> rule.activity.getString(id) }
        rule.onNodeWithText(words(R.string.machines_usage_problem_rejected)).assertExists()
        rule.onNodeWithText(words(R.string.machines_usage_problem_failed)).assertExists()
        rule.onNodeWithText(words(R.string.machines_usage_problem_unreachable)).assertDoesNotExist()
        assertNull(problemText("something-newer")) // a reason this build doesn't know: no words, the card still says "out of date"
    }

    /** Primary product+plan title stays above readable account_label without duplicate plan notes (#28999, #30829). */
    @Config(sdk = [35], qualifiers = "en-w360dp-h1400dp-xhdpi")
    @Test fun productTitleRendersAboveReadableAccountLabelAndKeepsLegacyAccountsCompact() {
        val now = Instant.ofEpochSecond(1_793_600_000L)
        val reset5h = now.plusSeconds(3 * 3600).toString()
        val reset7d = now.plusSeconds(48 * 3600).toString()
        val accounts = listOf(
            UsageAccount(
                id = "agy-1",
                provider = "agy",
                name = "Google AI Ultra",
                plan = "Google AI Ultra",
                sampledAt = now.minusSeconds(30).toString(),
                machines = listOf("MacBook"),
                windows = listOf(UsageWindow("5h", 300, 42.0, reset5h)),
                accountLabel = "alex@example.com",
            ),
            UsageAccount(
                id = "codex-work",
                provider = "codex",
                name = "Codex",
                plan = "plus",
                sampledAt = now.minusSeconds(30).toString(),
                machines = listOf("MacBook"),
                windows = listOf(UsageWindow("5h", 300, 74.0, reset5h), UsageWindow("7d", 10080, 38.0, reset7d)),
                accountLabel = "Work Codex",
            ),
            UsageAccount(
                id = "codex-legacy",
                provider = "codex",
                name = "Codex Pro",
                plan = "pro",
                sampledAt = now.minusSeconds(30).toString(),
                sources = listOf("Relay"),
                windows = listOf(UsageWindow("7d", 10080, 22.0, reset7d)),
                accountLabel = null,
            ),
            UsageAccount(
                id = "claude-max",
                provider = "claude",
                name = "Claude",
                plan = "max",
                sampledAt = now.minusSeconds(30).toString(),
                machines = listOf("Studio"),
                windows = listOf(UsageWindow("5h", 300, 30.0, reset5h)),
                accountLabel = "research@example.com",
            ),
        )
        rule.setContent {
            PersonaTheme(reduceMotion = true) {
                Column(Modifier.height(1400.dp)) {
                    SidebarUsageStrip(accounts, now = now) {}
                    LazyColumn { usageWindows(accounts, now) }
                }
            }
        }
        assertTrue(rule.onAllNodesWithText("Antigravity").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("Google AI Ultra").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("alex@example.com").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("Codex Plus").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("Work Codex").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("Claude Max").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("research@example.com").fetchSemanticsNodes().isNotEmpty())
        assertTrue(rule.onAllNodesWithText("Codex Pro").fetchSemanticsNodes().isNotEmpty())
        // Duplicate plan string is not repeated beside sources when title already carries the tier.
        assertEquals(0, rule.onAllNodesWithText("max · Studio").fetchSemanticsNodes().size)
        // Primary title sits above its secondary account label (both in SidebarUsageStrip and in the provider card).
        val stripTitleTop = rule.onAllNodesWithText("Google AI Ultra", useUnmergedTree = true)[0].getUnclippedBoundsInRoot().top
        val stripLabelTop = rule.onAllNodesWithText("alex@example.com", useUnmergedTree = true)[0].getUnclippedBoundsInRoot().top
        assertTrue("sidebar title should sit above account label", stripTitleTop < stripLabelTop)
        val cardTitleTop = rule.onAllNodesWithText("Google AI Ultra", useUnmergedTree = true)[1].getUnclippedBoundsInRoot().top
        val cardLabelTop = rule.onAllNodesWithText("alex@example.com", useUnmergedTree = true)[1].getUnclippedBoundsInRoot().top
        assertTrue("card title should sit above account label", cardTitleTop < cardLabelTop)
        // Reset chart semantics include the readable account label.
        assertTrue(rule.onAllNodesWithContentDescription("Codex Plus · Work Codex", substring = true).fetchSemanticsNodes().isNotEmpty())
    }
}
