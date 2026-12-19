package persona.core.domain.usage

import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Test
import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import java.time.Instant

class UsageAccountLabelTest {
    private val now = Instant.parse("2026-11-23T04:00:00Z")
    private fun window(label: String = "5h", minutes: Int = 300, used: Double = 25.0, resetHours: Long = 2) =
        UsageWindow(label, minutes, used, resetsAt = now.plusSeconds(resetHours * 3600).toString())

    private fun account(
        id: String,
        provider: String,
        name: String,
        plan: String? = null,
        accountLabel: String? = null,
        windows: List<UsageWindow> = listOf(window()),
    ) = UsageAccount(
        id = id,
        provider = provider,
        name = name,
        plan = plan,
        windows = windows,
        sampledAt = now.minusSeconds(60).toString(),
        accountLabel = accountLabel,
    )

    @Test fun normalizesAccountLabelsAndEnforcesUtf8ByteLimit() {
        assertNull(normalizeUsageAccountLabel(null))
        assertNull(normalizeUsageAccountLabel(""))
        assertNull(normalizeUsageAccountLabel("   \n\t\r  "))
        assertEquals("Research Desk", normalizeUsageAccountLabel("  Research\n Desk  "))
        assertEquals("alex@example.com", normalizeUsageAccountLabel("  alex@example.com\t"))

        val maxAscii = "x".repeat(USAGE_ACCOUNT_LABEL_MAX_BYTES)
        assertEquals(maxAscii, normalizeUsageAccountLabel(maxAscii))
        assertNull(normalizeUsageAccountLabel("x".repeat(USAGE_ACCOUNT_LABEL_MAX_BYTES + 1)))

        val maxEmoji = "\uD83C\uDF3F".repeat(32) // 32 * 4 = 128 UTF-8 bytes
        assertEquals(maxEmoji, normalizeUsageAccountLabel(maxEmoji))
        assertNull(normalizeUsageAccountLabel("界".repeat(43))) // 43 * 3 = 129 UTF-8 bytes
        assertNull(normalizeUsageAccountLabel("\ud800"))
        assertNull(normalizeUsageAccountLabel("bad\udc00label"))
    }

    @Test fun formatsPlanLabelsConsistentlyAcrossProviders() {
        assertEquals("Max", formatUsagePlanLabel("max"))
        assertEquals("Prolite", formatUsagePlanLabel("prolite"))
        assertEquals("Google AI Ultra", formatUsagePlanLabel("google ai ultra"))
        assertEquals("Claude Max 20x", formatUsagePlanLabel("claude_max_20x"))
        assertEquals("API", formatUsagePlanLabel("api"))
        assertEquals("Pro+", formatUsagePlanLabel("Pro+"))
    }

    @Test fun keepsProductAndTierInPrimaryTitleAboveReadableAccountLabel() {
        val google = usageAccountDisplay(
            account("g1", "agy", "Google AI Ultra", plan = "Google AI Ultra", accountLabel = "alex@example.com"),
        )
        assertEquals(UsageAccountDisplay("Google AI Ultra", "alex@example.com", ""), google)

        val codexPro = usageAccountDisplay(
            account("c1", "codex", "Codex Pro", plan = "pro", accountLabel = "Work Codex"),
        )
        assertEquals(UsageAccountDisplay("Codex Pro", "Work Codex", ""), codexPro)

        val codexPlus = usageAccountDisplay(
            account("c2", "codex", "Codex", plan = "plus", accountLabel = "Studio"),
        )
        assertEquals(UsageAccountDisplay("Codex Plus", "Studio", ""), codexPlus)

        val claudeMax = usageAccountDisplay(
            account("a1", "claude", "Claude", plan = "max", accountLabel = "  research@example.com  "),
        )
        assertEquals(UsageAccountDisplay("Claude Max", "research@example.com", ""), claudeMax)
    }

    @Test fun preventsEmailFromBecomingProductTitleAndDeduplicatesIdenticalLabels() {
        // When a transitional payload puts the email in both name and account_label while supplying a plan,
        // promote product+plan into the primary title and keep the email as the secondary label.
        val emailTitleGoogle = usageAccountDisplay(
            account("g-email", "agy", "alex@example.com", plan = "Google AI Ultra", accountLabel = "alex@example.com"),
        )
        assertEquals(UsageAccountDisplay("Google AI Ultra", "alex@example.com", ""), emailTitleGoogle)

        val emailTitleCodex = usageAccountDisplay(
            account("c-email", "codex", "alex@example.com", plan = "plus", accountLabel = "alex@example.com"),
        )
        assertEquals(UsageAccountDisplay("Codex Plus", "alex@example.com", ""), emailTitleCodex)

        val antigravityGeneric = usageAccountDisplay(
            account("g-gen", "antigravity", "Antigravity", plan = "Google AI Ultra", accountLabel = "alex@example.com"),
        )
        assertEquals(UsageAccountDisplay("Google AI Ultra", "alex@example.com", ""), antigravityGeneric)

        // Suppress redundant secondary label when it matches the primary title (case-insensitive).
        val duplicateLabel = usageAccountDisplay(
            account("dup", "codex", "Work Codex", plan = null, accountLabel = "work codex"),
        )
        assertEquals(UsageAccountDisplay("Work Codex", null, ""), duplicateLabel)
    }

    @Test fun preservesLegacyLayoutWhenAccountLabelIsMissingOrBlank() {
        val legacyGoogle = usageAccountDisplay(
            account("legacy-g", "antigravity", "alex@example.com", plan = "Google AI Ultra", accountLabel = null),
        )
        assertEquals(UsageAccountDisplay("alex@example.com", null, "Google AI Ultra"), legacyGoogle)

        val legacyClaude = usageAccountDisplay(
            account("legacy-c", "claude", "Claude", plan = "max", accountLabel = "   "),
        )
        assertEquals(UsageAccountDisplay("Claude", null, "max"), legacyClaude)

        val legacyCodex = usageAccountDisplay(
            account("legacy-x", "codex", "Codex Pro", plan = "pro", accountLabel = null),
        )
        assertEquals(UsageAccountDisplay("Codex Pro", null, ""), legacyCodex)
    }

    @Test fun groupingPreservesDistinctAccountLabelsAndIdentityUnderSameProvider() {
        val accounts = listOf(
            account("codex-a", "codex", "Codex Pro", plan = "pro", accountLabel = "Work Codex",
                windows = listOf(window("7d", 10080, 40.0, resetHours = 10))),
            account("codex-b", "codex", "Codex Pro", plan = "pro", accountLabel = "Personal Codex",
                windows = listOf(window("7d", 10080, 20.0, resetHours = 24))),
            account("agy-1", "agy", "Google AI Ultra", plan = "Google AI Ultra", accountLabel = "alex@example.com"),
            account("agy-2", "antigravity", "Google AI Ultra", plan = "Google AI Ultra", accountLabel = "  \t  "),
        )

        val live = liveAccounts(accounts, now)
        assertNull(live.first { it.id == "agy-2" }.accountLabel)

        val groups = groupByProvider(live)
        assertEquals(listOf("antigravity", "codex"), groups.map { it.provider })

        val agyGroup = groups[0]
        assertEquals(listOf("agy-1", "agy-2"), agyGroup.accounts.map { it.id })
        assertEquals(listOf("alex@example.com", null), agyGroup.accounts.map { it.accountLabel })

        val codexGroup = groups[1]
        assertEquals(listOf("codex-a", "codex-b"), codexGroup.accounts.map { it.id })
        assertEquals(listOf("Work Codex", "Personal Codex"), codexGroup.accounts.map { it.accountLabel })
    }
}
