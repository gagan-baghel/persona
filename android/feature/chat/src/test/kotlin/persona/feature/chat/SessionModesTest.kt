package persona.feature.chat

import android.content.Context
import androidx.test.core.app.ApplicationProvider
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import persona.core.contracts.BuiltinDrivers
import persona.core.contracts.DriverDescriptorWire
import persona.core.contracts.DriverDispatchWire
import persona.core.contracts.DriverEffortLevel
import persona.core.contracts.DriverFamily
import persona.core.contracts.DriverPermissionMode
import persona.core.contracts.Session
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test

/** The old App's SessionModesTest and ModelPickerTest (81dc6928), as iOS names the modes. */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class SessionModesTest {
    private val res = ApplicationProvider.getApplicationContext<Context>().resources
    private fun claude(mode: String?) = Session(sessionId = "s", agent = "claude", permissionMode = mode)

    @Test fun runningSessionsCannotPickBypassButShowItWhenOn() {
        assertEquals(listOf("default", "acceptEdits", "plan", "auto"), SessionModes.switchable(claude("default")).map { it.id })
        assertEquals(listOf("default", "acceptEdits", "plan", "auto"), SessionModes.switchable(claude(null)).map { it.id })
        assertEquals("bypassPermissions", SessionModes.switchable(claude("bypassPermissions")).last().id)
        assertEquals("完全访问", SessionModes.switchable(claude("bypassPermissions")).last().title(res))
        // A newer Claude Code's mode is listed by its raw name, so the current one still shows as picked.
        assertEquals("future", SessionModes.switchable(claude("future")).last().title(res))
        assertEquals("默认权限", SessionModes.modeLabel("default", res))
        assertEquals("很高", SessionModes.effortLabel("xhigh", res))
        assertEquals("future", SessionModes.modeLabel("future", res))
        assertNull(SessionModes.modeLabel(null, res))
    }

    // #17054: an Orca chat's modes are what its row reports (#17046's bridge): a Claude chat that takes full access at any
    // time offers it, another provider's chat offers the modes Orca lists for it, Plan included only where listed.
    @Test fun anOrcaChatOffersWhatItsRowReports() {
        fun chat(agent: String, caps: persona.core.contracts.SessionCapabilities, bypass: Boolean = false) = Session(sessionId = "s", agent = agent,
            permissionMode = "default", sourceKind = "runtime", sourceInstanceId = "orca", spaceKind = "orca", bypassAvailable = bypass, capabilities = caps)
        val claude = chat("claude", persona.core.contracts.SessionCapabilities(read = true, send = true, modes = true), bypass = true)
        assertEquals(listOf("default", "acceptEdits", "plan", "auto", "bypassPermissions"), SessionModes.switchable(claude).map { it.id })
        val codex = chat("codex", persona.core.contracts.SessionCapabilities(read = true, send = true, modes = false,
            permissionModes = listOf("default", "auto", "bypassPermissions")))
        assertEquals(listOf("default", "auto", "bypassPermissions"), SessionModes.switchable(codex).map { it.id })
        assertFalse(SessionModes.switchable(codex).any { it.id == "plan" })
    }

    @Test fun aCodexThreadOffersItsOwnLevels() {
        val codex = Session(sessionId = "s", agent = "codex", effort = "high", efforts = listOf("low", "high", "ultra", "turbo"))
        assertEquals(listOf("low", "high", "ultra", "turbo"), SessionModes.effortOptions(codex).map { it.id })
        assertEquals(listOf("低", "高", "Ultra", "turbo"), SessionModes.effortOptions(codex).map { it.title(res) })
        assertEquals("Minimal", SessionModes.effortLabel("minimal", res))
        // Claude Code's sessions keep Claude's levels.
        assertEquals(SessionModes.effortLevels, SessionModes.effortOptions(Session(sessionId = "s")))
    }

    @Test fun modelAliasesAsIos() {
        val alias = SessionModes::claudeModelId
        assertEquals("opus", alias("claude-opus-5-5[1m]"))
        assertEquals("sonnet", alias("us.anthropic.claude-sonnet-5-5"))
        assertEquals("haiku", alias("claude-haiku-5-5"))
        assertEquals("default", alias(null))
        assertEquals("default", alias("deepseek/v4.1"))
        assertEquals(listOf("default", "opus", "sonnet", "haiku"), SessionModes.claudeModels.map { it.id })
    }

    @Test fun theGptHintKeepsTheModesAndEveryVersionVariant() {
        val session = Session(sessionId = "s", model = "gpt-6.1-sol", permissionMode = "default", effort = "high")
        assertEquals("GPT-6.1 Sol", chatModeHint(session, res))
        assertEquals("GPT-6.1", chatModeHint(session.copy(model = "gpt-6.1"), res))
        assertEquals("GPT-4o Mini", chatModeHint(session.copy(model = "gpt-4o-mini"), res))
        assertEquals("GPT-6.1 Codex Max", chatModeHint(session.copy(model = "gpt-6.1-codex-max"), res))
        assertEquals("允许编辑，思考很高，GPT-6.1 Sol", chatModeHint(session.copy(permissionMode = "acceptEdits", effort = "xhigh"), res))
        // The current model does not grant a session permission or effort controls.
        assertEquals("GPT-6.1 Sol", chatModeHint(session.copy(permissionMode = "acceptEdits", effort = "xhigh"), res, includeModes = false))
        assertEquals("gpt-6.1-sol", session.model)
    }

    @Test fun nonGptAndUnknownModelsDoNotChangeTheExistingHint() {
        val session = Session(sessionId = "s", permissionMode = "acceptEdits", effort = "xhigh")
        listOf(null, "", " \t", "unknown", "claude-opus-5-5", "deepseek/v4.1", "gateway/gpt-6.1", "gpt-", "gpt-6.1--sol").forEach { model ->
            assertEquals(model, "允许编辑，思考很高", chatModeHint(session.copy(model = model), res))
            assertNull(chatModeHint(session.copy(model = model), res, includeModes = false))
            assertNull(chatModeHint(session.copy(model = model, permissionMode = "default", effort = "high"), res))
        }
        assertNull(chatModeHint(null, res))
    }

    @Test fun ultracodeShowsOnlyForTheUsersRunningClaudeOnAHubThatHasIt() {
        val claude = Session(sessionId = "s", status = "idle")
        val has = setOf(Ultracode.FEATURE)
        assertTrue(Ultracode.offered(claude, has))
        assertFalse(Ultracode.offered(claude, emptySet()))
        assertFalse(Ultracode.offered(claude.copy(assistant = true), has))
        assertFalse(Ultracode.offered(claude.copy(agent = "codex"), has))
        assertFalse(Ultracode.offered(claude.copy(status = "offline"), has))
        assertFalse(Ultracode.offered(claude.copy(sourceKind = "claude_cli"), has))
        assertFalse(Ultracode.offered(null, has))
        // The hint names it while it is on (unknown is not on); not on an offline row, which a resume starts off.
        assertEquals("ultracode", chatModeHint(claude.copy(ultracode = true), res))
        assertNull(chatModeHint(claude.copy(ultracode = null), res))
        assertNull(chatModeHint(claude.copy(ultracode = true, status = "offline"), res))
        assertNull(chatModeHint(claude.copy(ultracode = true), res, includeModes = false))
    }

    @Test fun theUltracodeSwitchStandsWhereItWasPutUntilTheNodeAnswers() {
        val off = Session(sessionId = "s", status = "idle", ultracode = false)
        assertFalse(Ultracode.shownOn(off, null))
        assertTrue(Ultracode.shownOn(off, Ultracode.Ask(true)))
        // Queued for the next turn: the queue flag holds it on, and says so.
        val queued = off.copy(ultracodePending = true)
        val answered = Ultracode.Ask(true, sending = false, answered = queued)
        assertTrue(Ultracode.shownOn(queued, answered))
        assertFalse(Ultracode.spent(queued, answered))
        assertEquals("下一轮生效", Ultracode.line(queued, answered, res))
        assertEquals("已有切换请求正在等待，将于本轮结束后生效", Ultracode.line(queued, null, res))
        assertEquals("下一轮生效，等这一轮结束", Ultracode.line(queued.copy(ultracodeNote = "等这一轮结束"), answered, res))
        // The request came back before the push: still where it was put, until the session moves.
        val back = Ultracode.Ask(true, sending = false, answered = off)
        assertTrue(Ultracode.shownOn(off, back))
        val on = off.copy(ultracode = true)
        assertTrue(Ultracode.spent(on, back))
        assertTrue(Ultracode.shownOn(on, null))
        // The node's reason wins over what was asked, and is the line.
        val refused = off.copy(ultracodeNote = "模型不支持")
        assertFalse(Ultracode.shownOn(refused, Ultracode.Ask(true, sending = false, answered = refused)))
        assertEquals("模型不支持", Ultracode.line(refused, null, res))
        assertEquals("每个任务都将以多 Agent 工作流运行 · 消耗较多额度 · 仅对当前会话生效", Ultracode.line(off, null, res))
    }

    @Test fun theHintNamesWhatIsNotTheDefault() {
        val session = Session(sessionId = "s", permissionMode = "default", effort = "high")
        assertNull(chatModeHint(session, res))
        assertEquals("允许编辑，思考很高", chatModeHint(session.copy(permissionMode = "acceptEdits", effort = "xhigh"), res))
        assertEquals("完全访问", chatModeHint(session.copy(permissionMode = "bypassPermissions"), res))
        assertEquals("future", chatModeHint(session.copy(permissionMode = "future"), res))
    }

    /** #582: the after-resume notice shows while it was on before a resume and nothing turned it back on. */
    @Test fun theAfterResumeNoticeShowsUntilItIsOnAgain() {
        val lost = persona.core.contracts.Session(machineId = "m", sessionId = "s", agent = "claude", status = "idle",
            ultracode = false, ultracodeLostAt = "2026-11-11T12:00:00Z")
        val features = setOf(Ultracode.FEATURE)
        org.junit.Assert.assertTrue(Ultracode.lostShown(lost, features))
        org.junit.Assert.assertFalse(Ultracode.lostShown(lost.copy(ultracode = true), features))
        org.junit.Assert.assertFalse(Ultracode.lostShown(lost.copy(ultracodeLostAt = null), features))
        org.junit.Assert.assertFalse(Ultracode.lostShown(lost, emptySet()))
        org.junit.Assert.assertFalse(Ultracode.lostShown(lost.copy(assistant = true), features))
    }

    /** #582: the quota under the switch (iOS `quotaLine`, `quotaAge`, `quotaWarnShown`). */
    @Test fun theQuotaLineSaysEachWindowAndWarnsOnlyUnderASwitchThatCanBeOn() {
        val now = java.time.Instant.parse("2026-11-11T12:00:00Z")
        val q = persona.core.domain.usage.UltracodeQuota("Claude", listOf(
            persona.core.domain.usage.UltracodeQuota.Window(persona.core.domain.usage.UltracodeQuota.Kind.FiveHours, 86.6),
            persona.core.domain.usage.UltracodeQuota.Window(persona.core.domain.usage.UltracodeQuota.Kind.Week, 41.0)), warn = true, stale = false, sampledAt = null)
        assertEquals("Claude 额度：5 小时 86% · 每周 41%", quotaLine(q, res))
        assertNull("current numbers: no age", quotaAge(q, now, res))
        assertEquals("已过期 · 2 小时前", quotaAge(q.copy(stale = true, sampledAt = now.minusSeconds(7200)), now, res))
        val off = Session(sessionId = "s", status = "idle", ultracode = false)
        assertTrue("off and can be turned on", Ultracode.quotaWarnShown(off, null, enabled = true))
        assertTrue("on", Ultracode.quotaWarnShown(off.copy(ultracode = true), null, enabled = false))
        assertFalse("can't be changed", Ultracode.quotaWarnShown(off, null, enabled = false))
        val turningOff = off.copy(ultracode = true, ultracodePending = true)
        assertFalse("turning it off waits", Ultracode.quotaWarnShown(turningOff, Ultracode.Ask(false, sending = false, answered = turningOff), enabled = true))
        assertFalse("under the node's reason", Ultracode.quotaWarnShown(off.copy(ultracodeNote = "模型不支持"), null, enabled = true))
    }

    @Test fun restrictedAgyOmitsAutoAndSignalsDegradationNotice() {
        val noAuto = listOf("default", "acceptEdits", "plan", "bypassPermissions")
        val agyCaps = persona.core.contracts.SessionCapabilities(read = true, send = true, modes = true, permissionModes = noAuto)
        val degradedAgent = Session(
            machineId = "box", sessionId = "s-agy", agent = "agy", status = "idle", state = "idle",
            sourceKind = "runtime", permissionMode = SessionModes.BYPASS, capabilities = agyCaps,
        )
        val degradedAssistant = degradedAgent.copy(assistant = true)

        for (s in listOf(degradedAgent, degradedAssistant)) {
            val options = SessionModes.switchable(s)
            assertEquals(noAuto, options.map { it.id })
            assertEquals("默认权限", options.first().title(res))
            assertTrue(SessionModes.autoModeDegraded(s))
            assertEquals(R.string.chat_modes_auto_degraded_bypass, SessionModes.autoDegradedNote(s))
            // Native or explicitly chosen bypassPermissions must not trigger the chat banner on its own.
            assertFalse(SessionModes.autoDegradedBannerShown(s))
            assertTrue(SessionModes.autoDegradedBannerShown(s.copy(autoDegraded = true)))
            assertTrue(SessionModes.autoDegradedBannerShown(s, degradedFromAuto = true))
        }

        // Switching away from bypass clears the chat banner while keeping the unavailable menu note.
        val onDefault = degradedAgent.copy(permissionMode = "default")
        assertTrue(SessionModes.autoModeDegraded(onDefault))
        assertEquals(R.string.chat_modes_auto_unavailable, SessionModes.autoDegradedNote(onDefault))
        assertFalse(SessionModes.autoDegradedBannerShown(onDefault))
        assertFalse(SessionModes.autoDegradedBannerShown(onDefault.copy(autoDegraded = true)))
        assertFalse(SessionModes.autoDegradedBannerShown(onDefault, degradedFromAuto = true))

        // Older hub (permission_modes absent) or machine supporting auto: no degradation notice, Auto remains listed.
        val unrestricted = degradedAgent.copy(capabilities = persona.core.contracts.SessionCapabilities(read = true, send = true, modes = true))
        assertTrue(SessionModes.switchable(unrestricted).any { it.id == "auto" })
        assertFalse(SessionModes.autoModeDegraded(unrestricted))
        assertNull(SessionModes.autoDegradedNote(unrestricted))
        assertFalse(SessionModes.autoDegradedBannerShown(unrestricted))
        assertFalse(SessionModes.autoDegradedBannerShown(unrestricted, degradedFromAuto = true))

        // Listed-mode providers (Paseo/Codex) do not trigger Auto degradation notices.
        val paseo = Session(
            machineId = "box", sessionId = "s-paseo", agent = "paseo", status = "idle", sourceKind = "runtime",
            permissionMode = SessionModes.BYPASS,
            capabilities = persona.core.contracts.SessionCapabilities(read = true, send = true, modes = false, permissionModes = listOf("default", "bypassPermissions")),
        )
        assertFalse(SessionModes.autoModeDegraded(paseo))
        assertNull(SessionModes.autoDegradedNote(paseo))
    }

    @Test fun modeHintAndModeSheetReflectLiveSpeed() {
        val tiers = listOf(
            persona.core.contracts.ServiceTier("default", "Standard"),
            persona.core.contracts.ServiceTier("priority", "Fast"),
            persona.core.contracts.ServiceTier("ultrafast", "Ultrafast"),
        )
        val codex = Session(
            machineId = "box", sessionId = "s-speed", agent = "codex", status = "idle", state = "idle",
            capabilities = persona.core.contracts.SessionCapabilities(read = true, send = true, modes = false),
            serviceTiers = tiers,
        )
        assertTrue(SessionModes.hasModeSheet(codex, hasWorktrees = false))
        assertFalse(SessionModes.hasModeSheet(codex.copy(serviceTiers = emptyList()), hasWorktrees = false))
        assertNull(chatModeHint(codex.copy(serviceTier = "default"), res))
        assertEquals("Fast", chatModeHint(codex.copy(serviceTier = "priority"), res))
        assertEquals("超快", chatModeHint(codex.copy(serviceTier = "ultrafast"), res))
    }

    @Test fun driverDescriptorControlsEffortsModesAndCompanionConfirmation() {
        val futureDriver = DriverDescriptorWire(
            family = DriverFamily.Unknown("future-driver"),
            displayName = "Future Agent",
            permissionModes = listOf(
                DriverPermissionMode.Default,
                DriverPermissionMode.Plan,
                DriverPermissionMode.Unknown("future-mode"),
            ),
            effortLevels = listOf(
                DriverEffortLevel.Low,
                DriverEffortLevel.High,
                DriverEffortLevel.Unknown("quantum"),
            ),
            dispatch = DriverDispatchWire(companion = true),
        )
        val futureSession = Session(
            sessionId = "s-future",
            agent = "future-driver",
            status = "idle",
            permissionMode = "default",
            driver = futureDriver,
            capabilities = persona.core.contracts.SessionCapabilities(read = true, send = true, modes = true),
        )
        // Unknown permission and effort tokens are filtered safely.
        assertEquals(listOf("default", "plan"), SessionModes.switchable(futureSession).map { it.id })
        assertEquals(listOf("low", "high"), SessionModes.effortOptions(futureSession).map { it.id })
        // Companion descriptor suppresses bypass confirmation just like AGY.
        assertNull(SessionModes.confirmation(futureSession, SessionModes.BYPASS))

        // Unknown driver without advertised effort levels degrades to empty instead of Claude defaults.
        val sparseUnknown = futureSession.copy(driver = DriverDescriptorWire(family = DriverFamily.Unknown("empty-driver")))
        assertTrue(SessionModes.effortOptions(sparseUnknown).isEmpty())

        // Built-in TraeX descriptor exposes Codex's 7 effort levels when session.efforts is empty.
        val traexSession = Session(sessionId = "s-traex", agent = "traex", driver = BuiltinDrivers.Traex)
        assertEquals(DriverEffortLevel.CODEX_DEFAULTS.map { it.raw }, SessionModes.effortOptions(traexSession).map { it.id })
    }
}
