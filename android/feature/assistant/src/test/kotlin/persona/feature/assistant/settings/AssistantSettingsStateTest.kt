package persona.feature.assistant.settings

import persona.core.contracts.Machine
import persona.core.contracts.api.AssistantConfig
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.AutoSupervisionMode
import persona.core.contracts.api.OrchestrationPolicy
import persona.core.contracts.api.StandingMemoryBytes
import persona.core.contracts.api.AgentSkill
import persona.core.contracts.api.AssistantRefused
import persona.core.contracts.api.AssistantSkills
import persona.core.contracts.api.MemoryCard
import persona.core.contracts.api.MemoryEdit
import persona.core.contracts.api.MemoryFile
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import org.junit.Assert.*
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.annotation.Config
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.robolectric.RuntimeEnvironment
import java.time.Instant
import java.util.Locale

/** Runs with Robolectric so the page's text resolves from the Chinese resources (the default test language). */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
@OptIn(ExperimentalCoroutinesApi::class)
class AssistantSettingsStateTest {
    private val res get() = RuntimeEnvironment.getApplication().resources
    private val SettingsNotice.shown get() = text.resolve(res)
    private val MemoryEntry.typeLabel get() = typeLabel(res)

    private class FakeApi : AssistantSettingsApi {
        var config = AssistantConfig(machineId = "server", launcher = "claude", cwd = "/home/me/.persona/assistant",
            timezone = "Asia/Shanghai", notesEffective = "from hub.json", main = "main-id")
        val updates = mutableListOf<AssistantConfigUpdate>()
        var memory = listOf(
            MemoryFile("MEMORY.md", "- [早报格式](morning.md) — 一屏以内\n- [周报](weekly.md) — 先给草稿", "2026-10-31T08:00:00Z"),
            MemoryFile("morning.md", "---\nname: morning-format\ndescription: 早报一屏以内\nmetadata:\n  type: feedback\n---\n\n早报一屏以内，结论先行。",
                "2026-10-30T08:00:00Z"),
            MemoryFile("weekly.md", "---\nname: weekly\ntype: \"user\"\n---\n周报先给草稿。", "2026-10-31T09:00:00Z"),
        )
        val saved = mutableListOf<Pair<String, MemoryEdit>>()
        val deleted = mutableListOf<String>()
        var fail = false
        var updateAnswer: ((AssistantConfigUpdate) -> AssistantConfig)? = null
        var configAnswer: suspend () -> AssistantConfig = { config }
        var beforeUpdate: suspend () -> Unit = {}
        var skillsAnswer: () -> AssistantSkills = { AssistantSkills("server", "服务器", listOf(AgentSkill("lark-gateway", "飞书", "builtin"))) }

        override suspend fun config(): AssistantConfig { check(!fail) { "hub unreachable" }; return configAnswer() }
        override suspend fun updateConfig(update: AssistantConfigUpdate): AssistantConfig {
            beforeUpdate()
            check(!fail) { "hub refused" }
            updates += update
            config = config.copy(
                machineId = update.machineId ?: config.machineId,
                launcher = update.launcher ?: config.launcher,
                // as the hub (#1855): a zone without timezone_picked is a device's sync, kept out while one was picked
                timezone = update.timezone?.takeUnless { update.timezonePicked == null && config.timezonePicked == true } ?: config.timezone,
                timezonePicked = update.timezonePicked ?: config.timezonePicked,
                notes = update.notes ?: config.notes,
                notesEffective = update.notes ?: config.notesEffective,
                main = if (update.main == AssistantConfigUpdate.CLEAR_MAIN) null else update.main ?: config.main,
                mainTasksQuiet = update.mainTasksQuiet ?: config.mainTasksQuiet,
                mainBackgroundFolded = update.mainBackgroundFolded ?: config.mainBackgroundFolded,
                recentTaskChats = update.recentTaskChats ?: config.recentTaskChats,
                nextSuggestions = update.nextSuggestions ?: config.nextSuggestions,
                mainSupervisesOwnTasks = update.mainSupervisesOwnTasks ?: config.mainSupervisesOwnTasks,
                closeEndedTerminals = update.closeEndedTerminals ?: config.closeEndedTerminals,
                defaultPermissionMode = update.defaultPermissionMode ?: config.defaultPermissionMode,
                ownerReplyApproval = update.ownerReplyApproval ?: config.ownerReplyApproval,
                persistentOwnerActionCards = update.persistentOwnerActionCards ?: config.persistentOwnerActionCards,
                ownerReplyApprovalPhrases = update.ownerReplyApprovalPhrases ?: config.ownerReplyApprovalPhrases,
                dashboards = update.dashboards ?: config.dashboards,
                autoSupervisionMode = update.autoSupervisionMode ?: config.autoSupervisionMode,
                autoSupervisionMessages = when {
                    update.autoSupervisionMode != null -> update.autoSupervisionMode != AutoSupervisionMode.Off
                    update.autoSupervisionMessages != null -> update.autoSupervisionMessages
                    else -> config.autoSupervisionMessages
                },
                memoryExtensionStandingBytes = update.memoryExtensionStandingBytes ?: config.memoryExtensionStandingBytes,
                memoryDreaming = update.memoryDreaming ?: config.memoryDreaming,
                orchestrationPolicy = update.orchestrationPolicy ?: config.orchestrationPolicy,
                promptRuntimeSlim = update.promptRuntimeSlim ?: config.promptRuntimeSlim,
                promptContextDedup = update.promptContextDedup ?: config.promptContextDedup,
                promptWorkerSlim = update.promptWorkerSlim ?: config.promptWorkerSlim,
                scheduleConclusionRelay = update.scheduleConclusionRelay ?: config.scheduleConclusionRelay,
                scheduleLauncherFallback = update.scheduleLauncherFallback ?: config.scheduleLauncherFallback,
                interjectBackground = update.interjectBackground ?: config.interjectBackground,
            )
            return updateAnswer?.invoke(update) ?: config
        }
        override suspend fun memory(): List<MemoryFile> { check(!fail) { "assistant machine is offline" }; return memory }
        override suspend fun editMemory(name: String, edit: MemoryEdit): MemoryFile {
            check(!fail) { "write failed" }
            saved += name to edit
            val original = memory.first { it.name == name }
            val entry = requireNotNull(original.card)
            val revised = original.copy(card = entry.copy(
                title = edit.title ?: entry.title, category = edit.category ?: entry.category, body = edit.body ?: entry.body,
            ))
            memory = memory.map { if (it.name == name) revised else it }
            return revised
        }
        override suspend fun deleteMemory(name: String) {
            check(!fail) { "delete failed" }
            deleted += name
            memory = memory.filterNot { it.name == name }
        }
        override suspend fun skills(): AssistantSkills = skillsAnswer()
    }

    private class Zone(override val phoneZone: String = "Asia/Shanghai", override var followPhone: Boolean = true) : TimezoneChoice

    private val server = Machine("server", name = "服务器", kind = "local", online = true, home = "/home/me")
    private val laptop = Machine("laptop", name = "笔记本", kind = "ssh", online = true, home = "/Users/me")
    private val offline = Machine("lab", name = "实验室", kind = "ssh", online = false)

    @Test fun futureDefaultsStayIndependentAndKeepExistingConversations() = runTest {
        val a = FakeApi().apply { config = config.copy(manager = "assistant", defaultPermissionMode = "default", permissionDefaults = persona.core.contracts.api.AssistantPermissionDefaults(1, "assistant", persona.core.contracts.api.AssistantPermissionDefaults.MODES)) }
        val b = FakeApi().apply { config = config.copy(manager = "work", defaultPermissionMode = "plan", permissionDefaults = persona.core.contracts.api.AssistantPermissionDefaults(1, "work", persona.core.contracts.api.AssistantPermissionDefaults.MODES)) }
        val first = AssistantSettingsState(a, Zone())
        val second = AssistantSettingsState(b, Zone())
        first.load(); second.load()
        first.setDefaultPermission("acceptEdits")
        second.setDefaultPermission("bypassPermissions")
        val restartedA = AssistantSettingsState(a, Zone()).also { it.load() }
        val restartedB = AssistantSettingsState(b, Zone()).also { it.load() }
        assertEquals("acceptEdits", restartedA.state.value.config?.defaultPermissionMode)
        assertEquals("bypassPermissions", restartedB.state.value.config?.defaultPermissionMode)
        assertEquals("main-id", a.config.main)
        assertEquals("main-id", b.config.main)
        assertEquals(AssistantConfigUpdate(defaultPermissionMode = "acceptEdits"), a.updates.single())
        assertEquals(AssistantConfigUpdate(defaultPermissionMode = "bypassPermissions"), b.updates.single())
        second.setDefaultPermission("default")
        assertEquals("default", second.state.value.config?.defaultPermissionMode)
    }

    @Test fun oldHubsNeverPretendToSaveDefaults() = runTest {
        val api = FakeApi()
        val model = AssistantSettingsState(api, Zone())
        model.load()
        model.setDefaultPermission("bypassPermissions")
        assertTrue(api.updates.isEmpty())
    }

    @Test fun quietTasksSwitchSavesAndComesBackOnFailure() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        // A hub without the setting: nothing to switch.
        state.setMainTasksQuiet(false)
        assertTrue(api.updates.isEmpty())
        api.config = api.config.copy(mainTasksQuiet = true)
        state.load()
        state.setMainTasksQuiet(false)
        assertEquals(false, api.updates.single().mainTasksQuiet)
        assertEquals(false, state.state.value.config?.mainTasksQuiet)
        api.fail = true
        state.setMainTasksQuiet(true)
        assertEquals(false, state.state.value.config?.mainTasksQuiet)
        assertTrue(state.state.value.notice?.error == true)
    }

    /** Dashboards (#15017): off when the hub leaves the field out; only `dashboards` is written; a failure puts it back. */
    @Test fun dashboardsSwitchSavesOnlyItsFieldAndComesBackOnFailure() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertNull(state.state.value.config?.dashboards)
        // Absent is off: turning it off again writes nothing.
        state.setDashboards(false)
        assertTrue(api.updates.isEmpty())
        state.setDashboards(true)
        assertEquals(AssistantConfigUpdate(dashboards = true), api.updates.single())
        assertEquals(true, state.state.value.config?.dashboards)
        api.fail = true
        state.setDashboards(false)
        assertEquals(true, state.state.value.config?.dashboards)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun backgroundFoldSwitchSavesAndComesBackOnFailure() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        // A hub without the setting: nothing to switch (the chat folds as if it were on).
        state.setMainBackgroundFolded(false)
        assertTrue(api.updates.isEmpty())
        assertTrue(state.state.value.config?.backgroundFolded == true)
        api.config = api.config.copy(mainBackgroundFolded = true)
        state.load()
        state.setMainBackgroundFolded(false)
        assertEquals(false, api.updates.single().mainBackgroundFolded)
        assertEquals(null, api.updates.single().mainTasksQuiet)
        assertEquals(false, state.state.value.config?.mainBackgroundFolded)
        api.fail = true
        state.setMainBackgroundFolded(true)
        assertEquals(false, state.state.value.config?.mainBackgroundFolded)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun recentTaskChatsSwitchUpdatesAtOnceAndRollsBack() = runTest {
        val seen = mutableListOf<Boolean?>()
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone(), recentTaskChatsChanged = { { value -> seen += value } })
        state.load()
        state.setRecentTaskChats(true)
        assertTrue("an older hub has no switch", api.updates.isEmpty())
        api.config = api.config.copy(recentTaskChats = false)
        state.load()
        state.setRecentTaskChats(true)
        assertEquals(AssistantConfigUpdate(recentTaskChats = true), api.updates.single())
        assertEquals(true, state.state.value.config?.recentTaskChats)
        assertEquals(true, seen.last())
        api.fail = true
        state.setRecentTaskChats(false)
        assertEquals("a refused write restores the previous list", true, state.state.value.config?.recentTaskChats)
        assertEquals(true, seen.last())
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun recentTaskChatsRestoresSnapshotWhenWriteIsCancelled() = runTest {
        val seen = mutableListOf<Boolean?>()
        var captures = 0
        val api = FakeApi().apply { config = config.copy(recentTaskChats = false) }
        val state = AssistantSettingsState(api, Zone(), recentTaskChatsChanged = {
            captures++
            { value -> seen += value }
        })
        state.load()
        val updateStarted = CompletableDeferred<Unit>()
        val never = CompletableDeferred<Unit>()
        api.beforeUpdate = {
            updateStarted.complete(Unit)
            never.await()
        }
        val writing = async { state.setRecentTaskChats(true) }
        updateStarted.await()
        writing.cancel()
        writing.join()

        assertTrue("the write was cancelled", writing.isCancelled)
        assertEquals("cancellation restores the previous setting", false, state.state.value.config?.recentTaskChats)
        assertEquals("cancellation restores the shared Recent snapshot", false, seen.last())
        assertEquals("one write reuses its captured snapshot updater", 1, captures)
    }

    @Test fun recentTaskChatsSerializesConfigLoadStartedBeforeWrite() = runTest {
        val api = FakeApi().apply { config = config.copy(recentTaskChats = false) }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        val release = CompletableDeferred<Unit>()
        api.configAnswer = {
            val stale = api.config
            release.await()
            stale
        }
        val loading = async { state.load() }
        runCurrent()
        val writing = async { state.setRecentTaskChats(true) }
        runCurrent()
        release.complete(Unit)
        loading.await()
        writing.await()
        assertEquals(true, state.state.value.config?.recentTaskChats)
        assertFalse(state.state.value.loading)
    }

    @Test fun recentTaskChatsSkipsConfigLoadStartedDuringWrite() = runTest {
        val api = FakeApi().apply { config = config.copy(recentTaskChats = false) }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        val updateStarted = CompletableDeferred<Unit>()
        val finishUpdate = CompletableDeferred<Unit>()
        api.beforeUpdate = {
            updateStarted.complete(Unit)
            finishUpdate.await()
        }
        val writing = async { state.setRecentTaskChats(true) }
        updateStarted.await()
        val loading = async { state.load() }
        runCurrent()
        assertEquals(true, state.state.value.config?.recentTaskChats)
        finishUpdate.complete(Unit)
        writing.await()
        loading.await()
        assertEquals(true, state.state.value.config?.recentTaskChats)
        assertFalse(state.state.value.loading)
    }

    @Test fun recentTaskChatsKeepsHubSuccessWhenSnapshotSyncFails() = runTest {
        val api = FakeApi().apply { config = config.copy(recentTaskChats = false) }
        var callbacks = 0
        val state = AssistantSettingsState(api, Zone(), recentTaskChatsChanged = {
            { _ ->
                callbacks++
                if (callbacks == 2) error("pairing closed")
            }
        })
        state.load()
        state.setRecentTaskChats(true)
        assertEquals(true, api.config.recentTaskChats)
        assertEquals(true, state.state.value.config?.recentTaskChats)
        assertTrue(state.state.value.notice?.error != true)
    }

    @Test fun nextSuggestionsSwitchWritesOnlyItselfAndFollowsTheHubAnswer() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        state.setNextSuggestions(true)
        assertTrue("an older hub has no switch to change", api.updates.isEmpty())
        assertNull(state.state.value.config?.nextSuggestions)

        api.config = api.config.copy(nextSuggestions = false)
        state.load()
        state.setNextSuggestions(false)
        assertTrue("already off: nothing is sent", api.updates.isEmpty())
        api.updateAnswer = { api.config.copy(nextSuggestions = false) }
        state.setNextSuggestions(true)
        assertEquals(AssistantConfigUpdate(nextSuggestions = true), api.updates.single())
        assertEquals("the hub's answer wins over the requested value", false, state.state.value.config?.nextSuggestions)
        assertFalse(state.state.value.busy)

        api.updateAnswer = { api.config.copy(nextSuggestions = null) }
        state.setNextSuggestions(true)
        assertEquals(2, api.updates.size)
        assertEquals("an older response shape keeps the requested value", true, state.state.value.config?.nextSuggestions)

        api.fail = true
        state.setNextSuggestions(false)
        assertEquals(true, state.state.value.config?.nextSuggestions)
        assertTrue(state.state.value.notice?.error == true)
        assertFalse(state.state.value.busy)
    }

    /** #5084: "The main chat supervises its own tasks", the background supervisor's off switch. */
    @Test fun superviseOwnTasksSwitchSavesAndComesBackOnFailure() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        // A hub without the background supervisor: nothing to switch.
        state.setMainSupervisesOwnTasks(true)
        assertTrue(api.updates.isEmpty())
        assertNull(state.state.value.config?.mainSupervisesOwnTasks)
        api.config = api.config.copy(mainSupervisesOwnTasks = false, backgroundSupervisor = "bg")
        state.load()
        state.setMainSupervisesOwnTasks(false)
        assertTrue("already off: nothing is sent", api.updates.isEmpty())
        state.setMainSupervisesOwnTasks(true)
        assertEquals(true, api.updates.single().mainSupervisesOwnTasks)
        assertEquals(null, api.updates.single().mainBackgroundFolded)
        assertEquals(true, state.state.value.config?.mainSupervisesOwnTasks)
        assertEquals("the conversation it made stays the hub's to say", "bg", state.state.value.config?.backgroundSupervisor)
        api.fail = true
        state.setMainSupervisesOwnTasks(false)
        assertEquals(true, state.state.value.config?.mainSupervisesOwnTasks)
        assertTrue(state.state.value.notice?.error == true)
    }

    /** #10355: "Close an Agent's terminal when it ends", off by default; only from a hub that has it. */
    @Test fun closeEndedTerminalsSwitchSavesAndComesBackOnFailure() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        state.setCloseEndedTerminals(true)
        assertTrue("a hub without it: nothing to switch", api.updates.isEmpty())
        api.config = api.config.copy(closeEndedTerminals = false)
        state.load()
        state.setCloseEndedTerminals(false)
        assertTrue("already off: nothing is sent", api.updates.isEmpty())
        state.setCloseEndedTerminals(true)
        assertEquals(true, api.updates.single().closeEndedTerminals)
        assertEquals(null, api.updates.single().mainSupervisesOwnTasks)
        assertEquals(true, state.state.value.config?.closeEndedTerminals)
        api.fail = true
        state.setCloseEndedTerminals(false)
        assertEquals(true, state.state.value.config?.closeEndedTerminals)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun readsWhereItRuns() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals("server", state.state.value.config?.machineId)
        assertTrue("the phone and the hub already agree on the zone", api.updates.isEmpty())
    }

    @Test fun movingWarnsThatMemoryAndConversationsStayAndStartsAFreshMainConversation() = runTest {
        val api = FakeApi()
        var moved = 0
        val state = AssistantSettingsState(api, Zone()) { moved++ }
        state.load()
        state.requestMove(server, listOf(server, laptop))
        assertNull("the machine it already runs on is not a move", state.state.value.move)

        state.requestMove(laptop, listOf(server, laptop))
        val move = requireNotNull(state.state.value.move)
        assertEquals("换到「笔记本」上运行？", move.title(res))
        assertTrue(move.text(res).startsWith("记忆和会话记录在原来那台机器上，不会跟过去。"))
        assertTrue(move.text(res).contains("「服务器」"))
        assertFalse(move.text(res).contains("离线"))
        assertTrue("nothing is written before the user confirms", api.updates.isEmpty())

        state.cancelMove()
        assertNull(state.state.value.move)
        assertTrue(api.updates.isEmpty())

        state.requestMove(laptop, listOf(server, laptop))
        state.confirmMove()
        // The main conversation is a transcript on the old machine, so it is cleared with the move.
        assertEquals(listOf(AssistantConfigUpdate(machineId = "laptop", main = AssistantConfigUpdate.CLEAR_MAIN)), api.updates)
        with(state.state.value) {
            assertEquals("laptop", config?.machineId)
            assertNull(config?.main)
            assertNull(this.move)
            assertNotNull("memory is read again from the new machine", memory.entries)
            assertFalse(notice!!.error)
        }
        assertEquals(1, moved)
    }

    /** The outbox bound the old machine's main conversation: a move tells it, before the list is read again. */
    @Test fun aMoveTellsTheOutboxTheMainConversationChangedBeforeRefreshing() = runTest {
        val api = FakeApi()
        val calls = mutableListOf<String>()
        val state = AssistantSettingsState(api, Zone(), mainChanged = { calls += "main changed" }) { calls += "moved" }
        state.load()
        state.requestMove(laptop, listOf(server, laptop))
        state.confirmMove()
        assertEquals(listOf("main changed", "moved"), calls)

        // A failing outbox does not undo the move or keep the list from being read again.
        val failing = AssistantSettingsState(FakeApi(), Zone(), mainChanged = { error("pairing closed") }) { calls += "moved again" }
        failing.load()
        failing.requestMove(laptop, listOf(server, laptop))
        failing.confirmMove()
        assertEquals("laptop", failing.state.value.config?.machineId)
        assertEquals("moved again", calls.last())
    }

    @Test fun movingToAnOfflineMachineSaysSoAndAFailedMoveChangesNothing() = runTest {
        val api = FakeApi()
        var moved = 0
        var mainChanged = 0
        val state = AssistantSettingsState(api, Zone(), mainChanged = { mainChanged++ }) { moved++ }
        state.load()
        state.requestMove(offline, listOf(server, offline))
        assertTrue(state.state.value.move!!.text(res).contains("「实验室」现在离线"))

        api.fail = true
        state.confirmMove()
        assertEquals("server", state.state.value.config?.machineId)
        assertEquals("main-id", state.state.value.config?.main)
        assertEquals("没换成，Persona 还在「服务器」上运行，请重试。", state.state.value.notice?.shown)
        assertEquals(0, moved)
        assertEquals("the main conversation did not change", 0, mainChanged)
    }

    @Test fun theHubZoneFollowsThePhoneUnlessTheUserPicksOne() = runTest {
        val api = FakeApi()
        val zone = Zone(phoneZone = "Europe/Paris")
        val state = AssistantSettingsState(api, zone)
        state.load()
        assertEquals(listOf(AssistantConfigUpdate(timezone = "Europe/Paris")), api.updates)
        assertEquals("Europe/Paris", state.state.value.config?.timezone)

        state.chooseZone("Asia/Tokyo")
        assertEquals("picking a zone needs following the phone turned off first", 1, api.updates.size)
        state.setFollowPhone(false)
        assertFalse(zone.followPhone)
        assertEquals("turning following off keeps the hub's zone, now picked",
            AssistantConfigUpdate(timezone = "Europe/Paris", timezonePicked = true), api.updates.last())
        state.chooseZone("Asia/Tokyo")
        assertEquals(AssistantConfigUpdate(timezone = "Asia/Tokyo", timezonePicked = true), api.updates.last())
        assertEquals(true, api.config.timezonePicked)

        // A phone that no longer follows leaves the hub alone when the page opens again.
        val reopened = AssistantSettingsState(api, zone)
        reopened.load()
        assertEquals(3, api.updates.size)
        assertEquals("Asia/Tokyo", reopened.state.value.config?.timezone)
        assertFalse(reopened.state.value.followPhone)

        reopened.setFollowPhone(true)
        assertTrue(zone.followPhone)
        assertEquals(AssistantConfigUpdate(timezone = "Europe/Paris", timezonePicked = false), api.updates.last())
        assertEquals(false, api.config.timezonePicked)
    }

    /** #1855: a zone picked on another device stays, here and on the Persona tab, and this phone's switch shows it. */
    @Test fun aZonePickedOnAnotherDeviceStays() = runTest {
        val api = FakeApi().apply { config = config.copy(timezone = "Europe/Berlin", timezonePicked = true) }
        val zone = Zone(phoneZone = "America/New_York") // this phone still followed its own zone
        val state = AssistantSettingsState(api, zone)
        state.load()
        assertTrue("the picked zone is left alone", api.updates.isEmpty())
        assertFalse("the switch goes by the hub", state.state.value.followPhone)
        assertFalse("and the phone keeps that", zone.followPhone)
        assertEquals("Europe/Berlin", followPhoneZone(api, Zone(phoneZone = "America/New_York")).timezone)
        assertTrue(api.updates.isEmpty())
        // An app from before (a zone without timezone_picked) does not move it either.
        api.updateConfig(AssistantConfigUpdate(timezone = "America/New_York"))
        assertEquals("Europe/Berlin", api.config.timezone)
    }

    /** #1855: a zone picked on this phone before the hub kept the choice is told to the hub once the page opens. */
    @Test fun aZonePickedBeforeTheHubKeptItGoesToTheHub() = runTest {
        val api = FakeApi().apply { config = config.copy(timezone = "Europe/Berlin") }
        AssistantSettingsState(api, Zone(phoneZone = "America/New_York", followPhone = false)).load()
        assertEquals(listOf(AssistantConfigUpdate(timezone = "Europe/Berlin", timezonePicked = true)), api.updates)
        assertEquals(true, api.config.timezonePicked)
    }

    /** Match phone the hub could not be told about goes back, with the reason. */
    @Test fun matchPhoneGoesBackWhenTheHubCannotBeTold() = runTest {
        val api = FakeApi()
        val zone = Zone()
        val state = AssistantSettingsState(api, zone).also { it.load() }
        api.fail = true
        state.setFollowPhone(false)
        assertTrue(state.state.value.followPhone)
        assertTrue(zone.followPhone)
        assertEquals(true, state.state.value.notice?.error)
    }

    @Test fun phoneZoneSyncOnlySendsWhatDiffers() = runTest {
        assertEquals("Europe/Paris", zoneToSync(Zone("Europe/Paris"), "Asia/Shanghai"))
        assertEquals("Europe/Paris", zoneToSync(Zone("Europe/Paris"), null))
        assertNull(zoneToSync(Zone("Asia/Shanghai"), "Asia/Shanghai"))
        assertNull(zoneToSync(Zone("Europe/Paris", followPhone = false), "Asia/Shanghai"))
        val api = FakeApi()
        assertEquals("Asia/Shanghai", followPhoneZone(api, Zone()).timezone)
        assertTrue(api.updates.isEmpty())
        assertEquals("Europe/Paris", followPhoneZone(api, Zone("Europe/Paris")).timezone)
        assertEquals(listOf(AssistantConfigUpdate(timezone = "Europe/Paris")), api.updates)
    }

    @Test fun notesSaveWhatTheUserWroteEvenEmpty() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals("never saved in the app: shows what hub.json tells the assistant", "from hub.json", state.state.value.config!!.notesShown())
        assertTrue(state.saveNotes("代码在 ~/code 下"))
        assertEquals("代码在 ~/code 下", state.state.value.config!!.notesShown())
        assertTrue(state.saveNotes(""))
        assertEquals(AssistantConfigUpdate(notes = ""), api.updates.last())
        assertEquals("", state.state.value.config!!.notesShown())

        api.fail = true
        assertFalse(state.saveNotes("lost?"))
        assertTrue(state.state.value.notice!!.error)
        assertEquals("", state.state.value.config!!.notes)
    }

    @Test fun memoryIsReadEditedAndDeleted() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        state.loadMemory()
        val memory = state.state.value.memory
        // Newest first, titled from the index, the index itself kept apart.
        assertEquals(listOf("weekly.md", "morning.md"), memory.entries?.map { it.file.name })
        assertEquals(listOf("周报", "早报格式"), memory.entries?.map { it.title })
        val morning = memory.entries!!.last()
        assertEquals("早报一屏以内", morning.description)
        assertEquals("反馈", morning.typeLabel)
        assertEquals("早报一屏以内，结论先行。", morning.body)
        val weekly = memory.entries!!.first()
        assertEquals("from the index line when the front matter has none", "先给草稿", weekly.description)
        assertEquals("用户", weekly.typeLabel)

        assertNull(morning.file.card?.revision)
        api.memory = api.memory.map { file ->
            if (file.name == "morning.md") file.copy(content = "", card = MemoryCard(
                title = morning.title, body = morning.body, category = morning.type, description = morning.description,
                revision = "before", editMetadata = true,
            )) else file
        }
        state.loadMemory()
        val edit = MemoryEdit(revision = "before", title = "新的早报格式", body = "早报一屏以内，先说结论。")
        assertTrue(state.saveMemory("morning.md", edit))
        assertEquals(listOf("morning.md" to edit), api.saved)
        val changed = state.state.value.memory.entries!!.first { it.file.name == "morning.md" }
        assertEquals(edit.body, changed.body)
        assertEquals(edit.title, changed.title)
        assertEquals("feedback", changed.type)
        assertEquals("记忆已更新", state.state.value.notice?.shown)
        assertFalse(state.state.value.notice!!.error)

        api.fail = true
        assertFalse(state.saveMemory("morning.md", MemoryEdit("before", body = "won't land")))
        assertEquals("write failed", state.state.value.notice?.shown)
        assertFalse(state.deleteMemory("weekly.md"))
        assertEquals(2, state.state.value.memory.entries?.size)

        api.fail = false
        assertTrue(state.deleteMemory("weekly.md"))
        assertEquals(listOf("weekly.md"), api.deleted)
        assertEquals(listOf("morning.md"), state.state.value.memory.entries?.map { it.file.name })
        assertEquals("已删除这条记忆", state.state.value.notice?.shown)
        assertFalse(state.state.value.notice!!.error)
    }

    @Test fun unreadableMemoryIsReportedNotThrown() = runTest {
        val api = FakeApi()
        api.fail = true
        val state = AssistantSettingsState(api, Zone())
        state.loadMemory()
        assertTrue(state.state.value.memory.failed)
        assertNull(state.state.value.memory.entries)
        state.load()
        assertTrue(state.state.value.loadFailed)
        assertNull(state.state.value.config)
    }

    @Test fun memoryFilesParseWithAndWithoutFrontMatter() {
        val plain = parseMemory(MemoryFile("plain-note.md", "只有正文\n第二行"))
        assertEquals("plain note", plain.title)
        assertNull(plain.description)
        assertEquals("未分类", plain.typeLabel)
        assertEquals("只有正文\n第二行", plain.body)
        val unterminated = parseMemory(MemoryFile("open.md", "---\nname: open\n正文"))
        assertEquals("open", unterminated.title)
        assertEquals("---\nname: open\n正文", unterminated.body)
        val quoted = parseMemory(MemoryFile("q.md", "---\nname: 'quoted name'\ndescription: \"说明\"\ntype: project\n---\n\n"))
        assertEquals("quoted name", quoted.title)
        assertEquals("说明", quoted.description)
        assertEquals("项目", quoted.typeLabel)
        assertEquals("", quoted.body)
        assertEquals(mapOf("a.md" to ("标题 A" to "说明"), "b.md" to ("标题 B" to null)),
            memoryIndexLines("# Memory\n- [标题 A](a.md) — 说明\n- [标题 B](b.md)\n不是索引的一行"))
    }

    @Test fun pathsAndZonesReadWell() {
        assertEquals("~/.persona/assistant", homeRelative("/home/me/.persona/assistant", "/home/me"))
        assertEquals("~/.persona/assistant", homeRelative("/home/me/.persona/assistant", "/home/me/"))
        assertEquals("/srv/assistant", homeRelative("/srv/assistant", "/home/me"))
        assertEquals("/home/user/x", homeRelative("/home/user/x", "/home/me"))
        assertEquals("", homeRelative("", null))
        val winter = Instant.parse("2026-01-15T00:00:00Z")
        assertEquals("UTC+8", zoneOffset("Asia/Shanghai", winter))
        assertEquals("UTC+5:30", zoneOffset("Asia/Kolkata", winter))
        assertEquals("UTC-5", zoneOffset("America/New_York", winter))
        assertEquals("UTC", zoneOffset("Europe/London", winter))
        assertNull(zoneOffset("Not/AZone", winter))
        val zones = pickableZones(winter)
        assertTrue("Asia/Shanghai" in zones)
        assertFalse(zones.any { it.startsWith("Etc/") })
        assertTrue(zones.indexOf("America/New_York") < zones.indexOf("Asia/Shanghai"))
        assertTrue(zoneMatches("America/New_York", "new york", Locale.ENGLISH))
        assertTrue(zoneMatches("Asia/Shanghai", "shanghai", Locale.ENGLISH))
        assertFalse(zoneMatches("Asia/Shanghai", "Paris", Locale.ENGLISH))
    }

    @Test fun skillsListTheMachinesAndAnEmptyListIsTheEmptyState() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        assertFalse("nothing is shown as empty before the hub answers", state.state.value.skills.empty)
        state.loadSkills()
        with(state.state.value.skills) {
            assertEquals(listOf("lark-gateway"), list?.skills?.map { it.name })
            assertTrue(list!!.skills.single().builtin)
            assertEquals("服务器", list?.machine)
            assertFalse(empty)
        }
        api.skillsAnswer = { AssistantSkills("server", "服务器", emptyList()) }
        state.loadSkills()
        with(state.state.value.skills) {
            assertTrue(empty)
            assertFalse(failed)
            assertNull(reason)
        }
    }

    @Test fun skillsThatCannotBeReadShowTheHubsReasonAndKeepWhatWasListed() = runTest {
        val api = FakeApi()
        val state = AssistantSettingsState(api, Zone())
        api.skillsAnswer = { throw AssistantRefused("conflict", "还没有选助手所在的机器") }
        state.loadSkills()
        with(state.state.value.skills) {
            assertTrue(failed)
            assertTrue(empty)
            assertEquals("还没有选助手所在的机器", reason)
        }
        // Without the hub's words (a dropped connection) the page says it in its own.
        api.skillsAnswer = { error("socket closed") }
        state.loadSkills()
        assertNull(state.state.value.skills.reason)

        api.skillsAnswer = { AssistantSkills("server", null, listOf(AgentSkill("weekly-report"))) }
        state.loadSkills()
        api.skillsAnswer = { error("socket closed") }
        state.loadSkills()
        with(state.state.value.skills) {
            assertEquals(listOf("weekly-report"), list?.skills?.map { it.name })
            assertFalse("a failed reload keeps the list", empty)
            assertFalse(loading)
        }
    }

    @Test fun exactApprovalSettingsDefaultOffPersistAndReverse() = runTest {
        val api = FakeApi().apply {
            config = config.copy(ownerReplyApproval = false, persistentOwnerActionCards = false,
                ownerReplyApprovalPhrases = listOf("发", "同意"))
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(false, state.state.value.config?.ownerReplyApproval)
        assertEquals(false, state.state.value.config?.persistentOwnerActionCards)

        state.setOwnerReplyApproval(true)
        state.setPersistentOwnerActionCards(true)
        state.setOwnerApprovalPhrases(listOf("发", "Agree"))
        assertEquals(AssistantConfigUpdate(ownerReplyApproval = true), api.updates[0])
        assertEquals(AssistantConfigUpdate(persistentOwnerActionCards = true), api.updates[1])
        assertEquals(AssistantConfigUpdate(ownerReplyApprovalPhrases = listOf("发", "Agree")), api.updates[2])
        assertEquals(listOf("发", "Agree"), state.state.value.config?.ownerReplyApprovalPhrases)

        state.setOwnerReplyApproval(false)
        state.setPersistentOwnerActionCards(false)
        assertEquals(false, api.config.ownerReplyApproval)
        assertEquals(false, api.config.persistentOwnerActionCards)
        assertEquals(listOf("发", "Agree"), api.config.ownerReplyApprovalPhrases)
    }

    @Test fun exactApprovalSettingsRejectStaleEchoAndHideOnOlderHubs() = runTest {
        val old = FakeApi()
        val oldState = AssistantSettingsState(old, Zone())
        oldState.load()
        oldState.setOwnerReplyApproval(true)
        oldState.setPersistentOwnerActionCards(true)
        oldState.setOwnerApprovalPhrases(listOf("发"))
        assertTrue(old.updates.isEmpty())

        val api = FakeApi().apply {
            config = config.copy(ownerReplyApproval = false, persistentOwnerActionCards = false,
                ownerReplyApprovalPhrases = listOf("发", "同意"))
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        api.updateAnswer = { api.config.copy(ownerReplyApproval = false) }
        state.setOwnerReplyApproval(true)
        assertEquals(false, state.state.value.config?.ownerReplyApproval)
        assertTrue(state.state.value.notice?.error == true)

        api.updateAnswer = null
        state.setOwnerApprovalPhrases(listOf("发", "Agree"))
        assertEquals(listOf("发", "Agree"), state.state.value.config?.ownerReplyApprovalPhrases)
    }

    @Test fun autoSupervisionModeWritesOnlyModeAndRejectsUnconfirmedEcho() = runTest {
        val api = FakeApi().apply {
            config = config.copy(
                manager = "assistant",
                autoSupervisionMode = AutoSupervisionMode.All,
                autoSupervisionMessages = true,
            )
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(AutoSupervisionMode.All, state.state.value.config?.effectiveSupervisionMode)

        state.setAutoSupervisionMode(AutoSupervisionMode.Outcomes)
        assertEquals(listOf(AssistantConfigUpdate(autoSupervisionMode = AutoSupervisionMode.Outcomes)), api.updates)
        assertEquals(AutoSupervisionMode.Outcomes, state.state.value.config?.effectiveSupervisionMode)
        assertNull(state.state.value.notice)

        // Unconfirmed echo keeps the confirmed value and reports the unconfirmed notice.
        api.updateAnswer = { api.config.copy(autoSupervisionMode = AutoSupervisionMode.Outcomes) }
        state.setAutoSupervisionMode(AutoSupervisionMode.Off)
        assertEquals(AutoSupervisionMode.Outcomes, state.state.value.config?.effectiveSupervisionMode)
        assertTrue(state.state.value.notice?.error == true)
        assertEquals(res.getString(persona.feature.assistant.R.string.assistant_settings_auto_supervision_mode_unconfirmed),
            state.state.value.notice?.shown)

        // Manager mismatch also fails confirmation without mutating the confirmed value.
        api.updateAnswer = { api.config.copy(manager = "other", autoSupervisionMode = AutoSupervisionMode.Off) }
        state.setAutoSupervisionMode(AutoSupervisionMode.Off)
        assertEquals(AutoSupervisionMode.Outcomes, state.state.value.config?.effectiveSupervisionMode)
        assertTrue(state.state.value.notice?.error == true)

        // Hub refusal keeps the confirmed value and surfaces the error.
        api.updateAnswer = null
        api.fail = true
        state.setAutoSupervisionMode(AutoSupervisionMode.Off)
        assertEquals(AutoSupervisionMode.Outcomes, state.state.value.config?.effectiveSupervisionMode)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun autoSupervisionModeFallsBackToLegacyBooleanOnOlderHubAndIsNoOpWhenAbsent() = runTest {
        val absentApi = FakeApi()
        val absentState = AssistantSettingsState(absentApi, Zone())
        absentState.load()
        absentState.setAutoSupervisionMode(AutoSupervisionMode.Off)
        assertTrue(absentApi.updates.isEmpty())

        val legacyApi = FakeApi().apply {
            config = config.copy(autoSupervisionMessages = true)
        }
        val legacyState = AssistantSettingsState(legacyApi, Zone())
        legacyState.load()
        // Outcomes is not supported by a legacy boolean-only hub.
        legacyState.setAutoSupervisionMode(AutoSupervisionMode.Outcomes)
        assertTrue(legacyApi.updates.isEmpty())

        legacyState.setAutoSupervisionMode(AutoSupervisionMode.Off)
        assertEquals(listOf(AssistantConfigUpdate(autoSupervisionMessages = false)), legacyApi.updates)
        assertEquals(AutoSupervisionMode.Off, legacyState.state.value.config?.effectiveSupervisionMode)
    }

    @Test fun standingMemoryBytesWritesBytesConfirmsEchoAndRejectsUnconfirmedOrAbsent() = runTest {
        val absentApi = FakeApi()
        val absentState = AssistantSettingsState(absentApi, Zone())
        absentState.load()
        absentState.setStandingMemoryBytes(StandingMemoryBytes.Kb8)
        assertTrue(absentApi.updates.isEmpty())

        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", memoryExtensionStandingBytes = StandingMemoryBytes.Kb4)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(StandingMemoryBytes.Kb4, state.state.value.config?.memoryExtensionStandingBytes)

        // Unknown choice is refused client-side before hitting the hub.
        state.setStandingMemoryBytes(StandingMemoryBytes.Unknown(32768))
        assertTrue(api.updates.isEmpty())

        state.setStandingMemoryBytes(StandingMemoryBytes.Kb8)
        assertEquals(listOf(AssistantConfigUpdate(memoryExtensionStandingBytes = StandingMemoryBytes.Kb8)), api.updates)
        assertEquals(StandingMemoryBytes.Kb8, state.state.value.config?.memoryExtensionStandingBytes)
        assertNull(state.state.value.notice)

        // Unconfirmed echo keeps 8 KB and sets error notice.
        api.updateAnswer = { api.config.copy(memoryExtensionStandingBytes = StandingMemoryBytes.Kb8) }
        state.setStandingMemoryBytes(StandingMemoryBytes.Kb16)
        assertEquals(StandingMemoryBytes.Kb8, state.state.value.config?.memoryExtensionStandingBytes)
        assertTrue(state.state.value.notice?.error == true)
        assertEquals(res.getString(persona.feature.assistant.R.string.assistant_settings_standing_memory_unconfirmed),
            state.state.value.notice?.shown)

        // Refusal leaves 8 KB unchanged.
        api.updateAnswer = null
        api.fail = true
        state.setStandingMemoryBytes(StandingMemoryBytes.Kb16)
        assertEquals(StandingMemoryBytes.Kb8, state.state.value.config?.memoryExtensionStandingBytes)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun memoryDreamingConfirmsEchoAndRejectsUnconfirmedOrAbsent() = runTest {
        val absentApi = FakeApi()
        val absentState = AssistantSettingsState(absentApi, Zone())
        absentState.load()
        absentState.setMemoryDreaming(true)
        assertTrue(absentApi.updates.isEmpty())

        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", memoryDreaming = false)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(false, state.state.value.config?.memoryDreaming)

        state.setMemoryDreaming(true)
        assertEquals(listOf(AssistantConfigUpdate(memoryDreaming = true)), api.updates)
        assertEquals(true, state.state.value.config?.memoryDreaming)
        assertNull(state.state.value.notice)

        // Unconfirmed echo keeps true and sets error notice.
        api.updateAnswer = { api.config.copy(memoryDreaming = true) }
        state.setMemoryDreaming(false)
        assertEquals(true, state.state.value.config?.memoryDreaming)
        assertTrue(state.state.value.notice?.error == true)
        assertEquals(res.getString(persona.feature.assistant.R.string.assistant_settings_memory_dreaming_unconfirmed),
            state.state.value.notice?.shown)

        // Manager mismatch also fails confirmation without mutating the confirmed value.
        api.updateAnswer = { api.config.copy(manager = "other", memoryDreaming = false) }
        state.setMemoryDreaming(false)
        assertEquals(true, state.state.value.config?.memoryDreaming)
        assertTrue(state.state.value.notice?.error == true)

        // Refusal leaves true unchanged.
        api.updateAnswer = null
        api.fail = true
        state.setMemoryDreaming(false)
        assertEquals(true, state.state.value.config?.memoryDreaming)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun orchestrationPolicyConfirmsEchoAndRejectsUnconfirmedUnknownRetiredOrAbsent() = runTest {
        @Suppress("DEPRECATION")
        val legacy = OrchestrationPolicy.ModelLed
        val absentApi = FakeApi()
        val absentState = AssistantSettingsState(absentApi, Zone())
        absentState.load()
        absentState.setOrchestrationPolicy(OrchestrationPolicy.Guided)
        assertTrue(absentApi.updates.isEmpty())

        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", orchestrationPolicy = OrchestrationPolicy.Autonomous)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(OrchestrationPolicy.Autonomous, state.state.value.config?.effectiveOrchestrationPolicy)

        // Unknown values and the retired model_led are never written.
        state.setOrchestrationPolicy(OrchestrationPolicy.Unknown("bogus"))
        state.setOrchestrationPolicy(legacy)
        state.chooseOrchestrationPolicy(legacy)
        assertTrue(api.updates.isEmpty())

        // Valid switch writes only orchestration_policy and updates on confirmed echo.
        state.setOrchestrationPolicy(OrchestrationPolicy.Guided)
        assertEquals(listOf(AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Guided)), api.updates)
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)
        assertNull(state.state.value.notice)

        // Unconfirmed echo keeps Guided and sets error notice.
        api.updateAnswer = { api.config.copy(orchestrationPolicy = OrchestrationPolicy.Guided) }
        state.setOrchestrationPolicy(OrchestrationPolicy.Autonomous, confirmAutonomous = true)
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)
        assertTrue(state.state.value.notice?.error == true)
        assertEquals(res.getString(persona.feature.assistant.R.string.assistant_settings_orchestration_policy_unconfirmed),
            state.state.value.notice?.shown)

        // Manager mismatch also fails confirmation without mutating the confirmed value.
        api.updateAnswer = { api.config.copy(manager = "other", orchestrationPolicy = OrchestrationPolicy.Autonomous) }
        state.setOrchestrationPolicy(OrchestrationPolicy.Autonomous, confirmAutonomous = true)
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)
        assertTrue(state.state.value.notice?.error == true)

        // Refusal leaves Guided unchanged.
        api.updateAnswer = null
        api.fail = true
        state.setOrchestrationPolicy(OrchestrationPolicy.Autonomous, confirmAutonomous = true)
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun autonomousPolicyRequiresConfirmationAllowsOneTapDowngradeAndDegradesOnOldHub() = runTest {
        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", orchestrationPolicy = OrchestrationPolicy.Guided)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()

        // Direct setOrchestrationPolicy(Autonomous) without confirmAutonomous=true is refused locally.
        state.setOrchestrationPolicy(OrchestrationPolicy.Autonomous)
        assertTrue(api.updates.isEmpty())
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)

        // chooseOrchestrationPolicy(Autonomous) opens confirmation dialog and sends zero writes.
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Autonomous)
        assertTrue(state.state.value.pendingAutonomousConfirmation)
        assertTrue(api.updates.isEmpty())

        // Cancel clears pending confirmation without writing.
        state.cancelAutonomousConfirmation()
        assertFalse(state.state.value.pendingAutonomousConfirmation)
        assertTrue(api.updates.isEmpty())

        // Confirm writes confirmAutonomous=true and transitions to Autonomous.
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Autonomous)
        state.confirmAutonomousPolicy()
        assertFalse(state.state.value.pendingAutonomousConfirmation)
        assertEquals(
            listOf(AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Autonomous, confirmAutonomous = true)),
            api.updates,
        )
        assertEquals(OrchestrationPolicy.Autonomous, state.state.value.config?.effectiveOrchestrationPolicy)

        // One-tap downgrade Autonomous -> Guided writes directly without confirmAutonomous.
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Guided)
        assertEquals(AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Guided), api.updates.last())
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)

        // Older hub rejecting autonomous fails gracefully without corrupting state.
        api.fail = true
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Autonomous)
        state.confirmAutonomousPolicy()
        assertFalse(state.state.value.pendingAutonomousConfirmation)
        assertEquals(OrchestrationPolicy.Guided, state.state.value.config?.effectiveOrchestrationPolicy)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun promptSlimWritesOnlyItsFieldConfirmsEchoAndRollsBackOnRefusal() = runTest {
        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", orchestrationPolicy = OrchestrationPolicy.Guided,
                promptRuntimeSlim = false, promptContextDedup = false, promptWorkerSlim = true, scheduleConclusionRelay = false,
                scheduleLauncherFallback = false)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()

        assertTrue(state.setPromptSlim(PromptSlimSwitch.ConclusionRelay, true))
        assertEquals(listOf(AssistantConfigUpdate(scheduleConclusionRelay = true)), api.updates)
        assertEquals(true, state.state.value.config?.scheduleConclusionRelay)
        api.updates.clear()
        assertTrue(state.setPromptSlim(PromptSlimSwitch.LauncherFallback, true))
        assertEquals(listOf(AssistantConfigUpdate(scheduleLauncherFallback = true)), api.updates)
        assertEquals(true, state.state.value.config?.scheduleLauncherFallback)
        api.updates.clear()
        assertTrue(state.setPromptSlim(PromptSlimSwitch.RuntimeSlim, true))
        assertEquals(listOf(AssistantConfigUpdate(promptRuntimeSlim = true)), api.updates)
        assertEquals(true, state.state.value.config?.promptRuntimeSlim)
        assertTrue(state.setPromptSlim(PromptSlimSwitch.ContextDedup, true))
        assertEquals(AssistantConfigUpdate(promptContextDedup = true), api.updates.last())
        assertTrue(state.setPromptSlim(PromptSlimSwitch.WorkerSlim, false))
        assertEquals(AssistantConfigUpdate(promptWorkerSlim = false), api.updates.last())
        val config = requireNotNull(state.state.value.config)
        assertEquals(Triple(true, true, false), Triple(config.promptRuntimeSlim, config.promptContextDedup, config.promptWorkerSlim))

        // Same value: nothing is sent.
        assertFalse(state.setPromptSlim(PromptSlimSwitch.RuntimeSlim, true))
        assertEquals(3, api.updates.size)

        // Refusal rolls the switch back and shows an error.
        api.fail = true
        assertFalse(state.setPromptSlim(PromptSlimSwitch.RuntimeSlim, false))
        assertEquals(true, state.state.value.config?.promptRuntimeSlim)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun promptSlimIsReadOnlyWhereAutonomousTurnedItOnAndIgnoredOnAnOlderHub() = runTest {
        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", orchestrationPolicy = OrchestrationPolicy.Autonomous,
                promptRuntimeSlim = true, promptContextDedup = true, promptWorkerSlim = true, scheduleConclusionRelay = true,
                scheduleLauncherFallback = true)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        for (switch in PromptSlimSwitch.entries) assertFalse(state.setPromptSlim(switch, false))
        assertTrue(api.updates.isEmpty())

        // A hub before #29028 lets the saved value win under Autonomous: a switch it reports off is still written.
        val savedWinsApi = FakeApi().apply {
            config = config.copy(manager = "assistant", orchestrationPolicy = OrchestrationPolicy.Autonomous,
                promptRuntimeSlim = false, promptContextDedup = true, promptWorkerSlim = false)
        }
        val savedWins = AssistantSettingsState(savedWinsApi, Zone())
        savedWins.load()
        assertFalse(savedWins.setPromptSlim(PromptSlimSwitch.ContextDedup, false))
        assertTrue(savedWins.setPromptSlim(PromptSlimSwitch.RuntimeSlim, true))
        assertEquals(listOf(AssistantConfigUpdate(promptRuntimeSlim = true)), savedWinsApi.updates)

        val olderApi = FakeApi().apply { config = config.copy(manager = "assistant", orchestrationPolicy = OrchestrationPolicy.Guided) }
        val older = AssistantSettingsState(olderApi, Zone())
        older.load()
        for (switch in PromptSlimSwitch.entries) assertFalse(older.setPromptSlim(switch, true))
        assertTrue(olderApi.updates.isEmpty())
    }

    @Test fun switchingFromAnOlderHubsModelLedWritesOnlyThePolicyAndKeepsPromptSlimValues() = runTest {
        @Suppress("DEPRECATION")
        val legacy = OrchestrationPolicy.ModelLed
        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", orchestrationPolicy = legacy,
                promptRuntimeSlim = false, promptContextDedup = true, promptWorkerSlim = false)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(legacy, state.state.value.config?.effectiveOrchestrationPolicy)

        // Autonomous from model_led still asks first and sends nothing until confirmed.
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Autonomous)
        assertTrue(state.state.value.pendingAutonomousConfirmation)
        assertTrue(api.updates.isEmpty())
        state.cancelAutonomousConfirmation()

        // Conservative (guided) from model_led saves in one tap, with only orchestration_policy in the body.
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Guided)
        assertEquals(listOf(AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Guided)), api.updates)
        val config = requireNotNull(state.state.value.config)
        assertEquals(OrchestrationPolicy.Guided, config.effectiveOrchestrationPolicy)
        assertEquals(Triple(false, true, false), Triple(config.promptRuntimeSlim, config.promptContextDedup, config.promptWorkerSlim))

        // Confirmed Autonomous sends only orchestration_policy + confirm_autonomous.
        state.chooseOrchestrationPolicy(OrchestrationPolicy.Autonomous)
        state.confirmAutonomousPolicy()
        assertEquals(
            AssistantConfigUpdate(orchestrationPolicy = OrchestrationPolicy.Autonomous, confirmAutonomous = true),
            api.updates.last(),
        )
    }

    @Test fun interjectBackgroundConfirmsEchoAndRollsBackOnRefusalOrMismatch() = runTest {
        val absentApi = FakeApi()
        val absentState = AssistantSettingsState(absentApi, Zone())
        absentState.load()
        absentState.setInterjectBackground(true)
        assertTrue(absentApi.updates.isEmpty())

        val api = FakeApi().apply {
            config = config.copy(manager = "assistant", interjectBackground = false)
        }
        val state = AssistantSettingsState(api, Zone())
        state.load()
        assertEquals(false, state.state.value.config?.interjectBackground)

        state.setInterjectBackground(true)
        assertEquals(listOf(AssistantConfigUpdate(interjectBackground = true)), api.updates)
        assertEquals(true, state.state.value.config?.interjectBackground)
        assertNull(state.state.value.notice)

        // Unconfirmed echo rolls back to true and shows error notice.
        api.updateAnswer = { api.config.copy(interjectBackground = true) }
        state.setInterjectBackground(false)
        assertEquals(true, state.state.value.config?.interjectBackground)
        assertTrue(state.state.value.notice?.error == true)
        assertEquals(res.getString(persona.feature.assistant.R.string.assistant_settings_follow_up_behavior_unconfirmed),
            state.state.value.notice?.shown)

        // Manager mismatch also rolls back without keeping unconfirmed state.
        api.updateAnswer = { api.config.copy(manager = "other", interjectBackground = false) }
        state.setInterjectBackground(false)
        assertEquals(true, state.state.value.config?.interjectBackground)
        assertTrue(state.state.value.notice?.error == true)

        // Refusal rolls back to true and reports error notice.
        api.updateAnswer = null
        api.fail = true
        state.setInterjectBackground(false)
        assertEquals(true, state.state.value.config?.interjectBackground)
        assertTrue(state.state.value.notice?.error == true)
    }

    @Test fun followUpBehaviorCopyCoversAssistantAndAgentsInAllLocales() {
        val locales = listOf(
            Triple(java.util.Locale.ENGLISH, "Assistant", "Agents"),
            Triple(java.util.Locale.SIMPLIFIED_CHINESE, "助手", "Agent"),
            Triple(java.util.Locale.JAPANESE, "アシスタント", "エージェント"),
        )
        val app = androidx.test.core.app.ApplicationProvider.getApplicationContext<android.content.Context>()
        for ((locale, assistantWord, agentWord) in locales) {
            val cfg = android.content.res.Configuration(app.resources.configuration).apply { setLocale(locale) }
            val localized = app.createConfigurationContext(cfg).resources
            val caption = localized.getString(persona.feature.assistant.R.string.assistant_settings_follow_up_behavior_caption)
            assertTrue("Expected '$assistantWord' in ${locale.language} caption: $caption", caption.contains(assistantWord))
            assertTrue("Expected '$agentWord' in ${locale.language} caption: $caption", caption.contains(agentWord))
        }
    }
}
