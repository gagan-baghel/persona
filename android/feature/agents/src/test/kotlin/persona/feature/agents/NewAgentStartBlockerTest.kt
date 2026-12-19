package persona.feature.agents

import android.content.res.Configuration
import androidx.test.ext.junit.runners.AndroidJUnit4
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNotEquals
import org.junit.Assert.assertNotNull
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import org.junit.runner.RunWith
import org.robolectric.RuntimeEnvironment
import org.robolectric.annotation.Config
import persona.core.contracts.Machine
import persona.core.contracts.api.AgentLauncher
import persona.core.contracts.api.AgentModel
import persona.core.contracts.api.AgentStartRequest
import persona.core.contracts.api.DraftUploadState
import persona.core.contracts.api.LauncherModels
import persona.core.contracts.api.ModelBinding
import persona.core.contracts.api.ModelProvider
import persona.core.contracts.api.ModelPurpose
import persona.core.contracts.api.ModelPurposeDetail
import persona.core.contracts.api.OrchestratorConfig
import persona.core.contracts.api.OrchestratorSpec
import persona.core.contracts.api.PickerTier
import persona.feature.chat.ComposerAttachment
import java.util.Locale

/**
 * Exhaustive unit tests for [firstStartBlocker], [firstFooterStartBlocker], [isValidStartDirectory],
 * [startable] equivalence, target mapping, and `en` / `zh-Hans` / `ja` localization (#21341).
 */
@RunWith(AndroidJUnit4::class)
@Config(sdk = [35])
class NewAgentStartBlockerTest {
    private val onlineMachine = Machine("m1", "Workstation", online = true, home = "/home/example")
    private val offlineMachine = Machine("m2", "Laptop", online = false)
    private val claudeLauncher = AgentLauncher("claude", agentType = "claude")
    private val codexRequired = AgentLauncher("codex", agentType = "codex", promptOptional = false)
    private val agyLauncher = AgentLauncher("agy-work", agentType = "agy")
    private val agyModels = LauncherModels(
        agent = "agy",
        models = listOf(
            AgentModel(id = "gemini-4-neon", name = "Gemini 4 Neon", isDefault = true),
            AgentModel(
                id = "gemini-pro-orchestrator",
                name = "Gemini Pro Orchestrator",
                orchestrator = OrchestratorSpec(defaultPlanner = "gemini-4-neon", defaultExecutor = "claude-4"),
            ),
            AgentModel(id = "claude-4", name = "Claude 4"),
        ),
    )

    private fun readyState(): NewAgentState = NewAgentState(
        initialized = true,
        machineId = "m1",
        startMachine = onlineMachine,
        selection = AgentDefaults(cwd = "/code/app", launcher = "claude"),
        launchers = listOf(claudeLauncher, codexRequired, agyLauncher),
    )

    @Test
    fun readyStateHasNoBlockerAndIsStartable() {
        val state = readyState()
        val machines = listOf(onlineMachine)
        assertNull(firstStartBlocker(state, machines))
        assertNull(firstFooterStartBlocker(state, machines, online = true))
        assertTrue(startable(state, machines))
    }

    @Test
    fun directoryValidationAcceptsAbsoluteAndTildePathsAndRejectsInvalidOnes() {
        val valid = listOf(
            "/code/app",
            "/",
            "  /Users/me/work  ",
            "~",
            "~/projects/app",
            "C:\\Users\\example\\repo",
            "d:/work/repo",
            "\\\\server\\share\\dir",
            "//server/share",
        )
        for (path in valid) {
            assertTrue("Expected valid directory: $path", isValidStartDirectory(path))
        }
        val invalid = listOf(
            "",
            "   ",
            "relative/path",
            "./project",
            "../project",
            "~other",
            "C:",
            "C:relative",
            "//server",
            "//./pipe",
            "\\\\?\\C:\\dir",
            "/??/C:/dir",
            "/code/\u0000bad",
            "/code/\nbad",
        )
        for (path in invalid) {
            assertFalse("Expected invalid directory: $path", isValidStartDirectory(path))
        }
    }

    @Test
    fun footerBlockerCoversHubOfflineLoadingHostLoadingAndPendingReceipt() {
        val machines = listOf(onlineMachine)
        val ready = readyState()

        val offline = requireNotNull(firstFooterStartBlocker(ready, machines, online = false))
        assertEquals(NewAgentStartBlockerCode.HubOffline, offline.code)
        assertEquals(R.string.agents_new_offline_footer, offline.message.id)
        assertNull(offline.target)

        val uninit = requireNotNull(firstFooterStartBlocker(ready.copy(initialized = false), machines, online = true))
        assertEquals(NewAgentStartBlockerCode.Initializing, uninit.code)
        assertTrue(uninit.transient)

        val loading = requireNotNull(firstFooterStartBlocker(ready.copy(loading = true), machines, online = true))
        assertEquals(NewAgentStartBlockerCode.LoadingOptions, loading.code)
        assertTrue(loading.transient)

        val hostLoading = requireNotNull(firstFooterStartBlocker(ready.copy(hostLoading = true), machines, online = true))
        assertEquals(NewAgentStartBlockerCode.LoadingHostLaunchers, hostLoading.code)
        assertTrue(hostLoading.transient)

        // Pending receipt lets "Check result again" run when online, even if form fields are incomplete.
        val pendingOp = AgentStartOperation("op-1", AgentStartRequest("m1", "/code/app", "claude"))
        val pendingState = ready.copy(pending = pendingOp, selection = AgentDefaults(cwd = "", launcher = ""))
        assertNull(firstFooterStartBlocker(pendingState, emptyList(), online = true))
        assertEquals(
            NewAgentStartBlockerCode.HubOffline,
            firstFooterStartBlocker(pendingState, emptyList(), online = false)?.code,
        )
    }

    @Test
    fun everyStartableBlockerIsReportedWithExpectedCodeToneAndTarget() {
        val machines = listOf(onlineMachine, offlineMachine)
        val base = readyState()

        // 1. Preset waiting for model list.
        val presetWaiting = base.copy(
            pickedTier = PickerTier("review", "claude", model = "claude-4"),
            models = NewAgentModels(machineId = "m1", launcher = "claude", loading = true),
        )
        val presetBlocker = requireNotNull(firstStartBlocker(presetWaiting, machines))
        assertEquals(NewAgentStartBlockerCode.PresetNeedsModels, presetBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Busy, presetBlocker.tone)
        assertTrue(presetBlocker.transient)
        assertEquals("newAgent.presetLoading", presetBlocker.legacyTag)
        assertFalse(startable(presetWaiting, machines))

        // 2. No online machines / no machine picked / selected machine offline / space offline.
        val noOnline = base.copy(machineId = "")
        assertEquals(NewAgentStartBlockerCode.NoOnlineMachine, firstStartBlocker(noOnline, listOf(offlineMachine))?.code)
        assertEquals(NewAgentStartBlockerCode.MachineMissing, firstStartBlocker(noOnline, machines)?.code)
        assertEquals(NewAgentStartBlockerCode.MachineOffline, firstStartBlocker(base.copy(machineId = "m2"), machines)?.code)
        val spaceOffline = base.copy(space = AgentSpacePreset("m2", "ws-1", "/code/space", "Space"), machineId = "m2")
        val spaceBlocker = requireNotNull(firstStartBlocker(spaceOffline, machines))
        assertEquals(NewAgentStartBlockerCode.MachineOffline, spaceBlocker.code)
        assertEquals("space", spaceBlocker.target?.itemKey(spaceOffline))

        // 3. Blank and invalid directories.
        val blankDir = base.copy(selection = base.selection.copy(cwd = "   "))
        val blankBlocker = requireNotNull(firstStartBlocker(blankDir, machines))
        assertEquals(NewAgentStartBlockerCode.DirectoryMissing, blankBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Info, blankBlocker.tone)
        assertEquals(NewAgentBlockerTarget.Directory, blankBlocker.target)
        assertTrue(blankBlocker.autoLocate)
        assertFalse(startable(blankDir, machines))

        val invalidDir = base.copy(selection = base.selection.copy(cwd = "relative/path"))
        val invalidBlocker = requireNotNull(firstStartBlocker(invalidDir, machines))
        assertEquals(NewAgentStartBlockerCode.DirectoryInvalid, invalidBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Error, invalidBlocker.tone)
        assertEquals(NewAgentBlockerTarget.Directory, invalidBlocker.target)
        assertTrue(invalidBlocker.autoLocate)
        assertFalse(startable(invalidDir, machines))

        // 4. No launchers vs launcher not selected (and following model config unblocks).
        val noLaunchers = base.copy(launchers = emptyList(), selection = base.selection.copy(launcher = ""))
        assertEquals(NewAgentStartBlockerCode.NoLaunchers, firstStartBlocker(noLaunchers, machines)?.code)
        assertEquals(NewAgentStartBlockerTone.Error, firstStartBlocker(noLaunchers, machines)?.tone)

        val missingLauncher = base.copy(selection = base.selection.copy(launcher = ""))
        assertEquals(NewAgentStartBlockerCode.LauncherMissing, firstStartBlocker(missingLauncher, machines)?.code)
        assertEquals(NewAgentStartBlockerTone.Info, firstStartBlocker(missingLauncher, machines)?.tone)

        val following = missingLauncher.copy(
            modelConfig = NewAgentModelConfig.Follow(
                ModelPurposeDetail(
                    purpose = ModelPurpose("agent.new", effective = ModelBinding(provider = "launcher.claude")),
                    providers = listOf(ModelProvider("launcher.claude", "Claude")),
                ),
            ),
        )
        assertNull(firstStartBlocker(following, machines))
        assertTrue(startable(following, machines))

        // 5. Orchestrator validation errors (recursive and invalid ID).
        val orchBase = base.copy(
            selection = base.selection.copy(launcher = "agy-work"),
            models = NewAgentModels(machineId = "m1", launcher = "agy-work", list = agyModels),
            model = "gemini-pro-orchestrator",
        )
        val orchRecursive = orchBase.copy(orchestrator = OrchestratorConfig(planner = "gemini-pro-orchestrator"))
        val orchBlocker = requireNotNull(firstStartBlocker(orchRecursive, machines))
        assertEquals(NewAgentStartBlockerCode.OrchestratorInvalid, orchBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Error, orchBlocker.tone)
        assertEquals(NewAgentBlockerTarget.Orchestrator, orchBlocker.target)
        assertTrue(orchBlocker.autoLocate)
        assertFalse(startable(orchRecursive, machines))

        val orchInvalidId = orchBase.copy(orchestrator = OrchestratorConfig(executor = "bad model id"))
        assertEquals(NewAgentStartBlockerCode.OrchestratorInvalid, firstStartBlocker(orchInvalidId, machines)?.code)

        // 6. Attachments: unsupported launcher, uploading, failed upload.
        val uploadingFile = ComposerAttachment("u1", "log.txt", "content://log", image = false, uploadState = DraftUploadState.Uploading)
        val failedFile = ComposerAttachment("f1", "err.txt", "content://err", image = false, error = "Disk full", uploadState = DraftUploadState.Failed)
        val uploadedFile = ComposerAttachment("ok1", "ok.txt", "content://ok", image = false, path = "/up/ok.txt", uploadState = DraftUploadState.Uploaded)

        val unsupportedAttach = base.copy(
            selection = base.selection.copy(launcher = "codex"),
            attachments = listOf(uploadedFile),
        )
        val unsupportedBlocker = requireNotNull(firstStartBlocker(unsupportedAttach, machines))
        assertEquals(NewAgentStartBlockerCode.AttachmentsUnsupported, unsupportedBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Error, unsupportedBlocker.tone)
        assertEquals("newAgent.attachHold", unsupportedBlocker.legacyTag)
        assertEquals(listOf("Codex"), unsupportedBlocker.message.args)

        val uploadingAttach = base.copy(attachments = listOf(uploadingFile, failedFile))
        val uploadingBlocker = requireNotNull(firstStartBlocker(uploadingAttach, machines))
        assertEquals(NewAgentStartBlockerCode.AttachmentsUploading, uploadingBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Busy, uploadingBlocker.tone)
        assertTrue(uploadingBlocker.transient)
        assertEquals("newAgent.attachHold", uploadingBlocker.legacyTag)

        val failedAttach = base.copy(attachments = listOf(failedFile))
        val failedBlocker = requireNotNull(firstStartBlocker(failedAttach, machines))
        assertEquals(NewAgentStartBlockerCode.AttachmentsFailed, failedBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Error, failedBlocker.tone)
        assertTrue(failedBlocker.autoLocate)
        assertEquals("newAgent.attachHold", failedBlocker.legacyTag)

        // 7. Required first message (empty, whitespace, unreadable forward vs usable forward / typed prompt).
        val codexNoPrompt = base.copy(selection = base.selection.copy(launcher = "codex"), prompt = "  ")
        val promptBlocker = requireNotNull(firstStartBlocker(codexNoPrompt, machines))
        assertEquals(NewAgentStartBlockerCode.PromptRequired, promptBlocker.code)
        assertEquals(NewAgentStartBlockerTone.Info, promptBlocker.tone)
        assertEquals(NewAgentBlockerTarget.Prompt, promptBlocker.target)
        assertFalse(promptBlocker.autoLocate)
        assertFalse(startable(codexNoPrompt, machines))

        assertEquals(
            NewAgentStartBlockerCode.PromptRequired,
            firstStartBlocker(codexNoPrompt.copy(context = "not-a-forward"), machines)?.code,
        )
        val validForward = "<persona-context kind=\"forward\" title=\"Forwarded\" url=\"persona://session/m/s?at=x%230\" " +
            "msg=\"x#0\" role=\"persona\" author=\"Persona\" chat=\"Persona\">\nBody\n</persona-context>"
        assertNull(firstStartBlocker(codexNoPrompt.copy(context = validForward), machines))
        assertNull(firstStartBlocker(codexNoPrompt.copy(prompt = "Hello"), machines))
    }

    @Test
    fun priorityOrderPicksFirstBlockingReasonDeterministically() {
        val machines = listOf(onlineMachine)
        val multiBlocked = NewAgentState(
            initialized = true,
            machineId = "m1",
            startMachine = onlineMachine,
            selection = AgentDefaults(cwd = "", launcher = "codex"),
            launchers = listOf(codexRequired),
            attachments = listOf(ComposerAttachment("a", "f.txt", "content://f", image = false)),
            prompt = "",
        )
        // Hub offline wins over everything.
        assertEquals(
            NewAgentStartBlockerCode.HubOffline,
            firstFooterStartBlocker(multiBlocked.copy(loading = true), machines, online = false)?.code,
        )
        // Loading wins over form blockers.
        assertEquals(
            NewAgentStartBlockerCode.LoadingOptions,
            firstFooterStartBlocker(multiBlocked.copy(loading = true), machines, online = true)?.code,
        )
        // Directory missing wins over attachments and prompt.
        assertEquals(NewAgentStartBlockerCode.DirectoryMissing, firstStartBlocker(multiBlocked, machines)?.code)
        // Fixing directory moves to attachments unsupported (higher priority than prompt required).
        val withDir = multiBlocked.copy(selection = multiBlocked.selection.copy(cwd = "/code/app"))
        assertEquals(NewAgentStartBlockerCode.AttachmentsUnsupported, firstStartBlocker(withDir, machines)?.code)
        // Removing attachment moves to prompt required.
        val noAttach = withDir.copy(attachments = emptyList())
        assertEquals(NewAgentStartBlockerCode.PromptRequired, firstStartBlocker(noAttach, machines)?.code)
    }

    @Test
    fun allBlockerMessagesResolveInEnglishChineseAndJapanese() {
        val app = RuntimeEnvironment.getApplication()
        fun localized(locale: Locale) = app.createConfigurationContext(
            Configuration(app.resources.configuration).apply { setLocale(locale) },
        ).resources

        val enRes = localized(Locale.ENGLISH)
        val zhRes = localized(Locale.SIMPLIFIED_CHINESE)
        val jaRes = localized(Locale.JAPANESE)

        val sampleBlockers = listOf(
            AgentText(R.string.agents_new_offline_footer),
            AgentText(R.string.agents_new_blocked_loading),
            AgentText(R.string.agents_new_blocked_loading_launchers),
            AgentText(R.string.agents_new_preset_loading),
            AgentText(R.string.agents_new_blocked_no_online_machine),
            AgentText(R.string.agents_new_blocked_machine_missing),
            AgentText(R.string.agents_new_blocked_machine_offline),
            AgentText(R.string.agents_new_blocked_directory_missing),
            AgentText(R.string.agents_new_blocked_directory_invalid),
            AgentText(R.string.agents_new_blocked_no_launchers),
            AgentText(R.string.agents_new_blocked_launcher_missing),
            AgentText(R.string.agents_new_blocked_orchestrator),
            AgentText(R.string.agents_attach_launcher_hold, "Codex"),
            AgentText(R.string.agents_attach_uploading_hold),
            AgentText(R.string.agents_new_blocked_attachment_failed),
            AgentText(R.string.agents_new_blocked_prompt_required),
            AgentText(R.string.agents_new_blocker_locate),
        )

        for (text in sampleBlockers) {
            val en = text.resolve(enRes)
            val zh = text.resolve(zhRes)
            val ja = text.resolve(jaRes)
            assertTrue("en blank for $text", en.isNotBlank())
            assertTrue("zh blank for $text", zh.isNotBlank())
            assertTrue("ja blank for $text", ja.isNotBlank())
            assertNotEquals("zh fell back to en for $text", en, zh)
            assertNotEquals("ja fell back to en for $text", en, ja)
            assertNotEquals("ja matches zh for $text", zh, ja)
        }
    }

    @Test
    fun itemKeysMatchFormSectionsForSpaceAndRegularForms() {
        val regular = readyState()
        val inSpace = regular.copy(space = AgentSpacePreset("m1", "ws", "/code/space", "Space"))

        assertEquals("machines", NewAgentBlockerTarget.Machine.itemKey(regular))
        assertEquals("space", NewAgentBlockerTarget.Machine.itemKey(inSpace))
        assertEquals("directory", NewAgentBlockerTarget.Directory.itemKey(regular))
        assertEquals("space", NewAgentBlockerTarget.Directory.itemKey(inSpace))
        assertEquals("launcher-search", NewAgentBlockerTarget.Launcher.itemKey(regular))
        assertEquals("model", NewAgentBlockerTarget.Model.itemKey(regular))
        assertEquals("orchestrator", NewAgentBlockerTarget.Orchestrator.itemKey(regular))
        assertEquals("attachments", NewAgentBlockerTarget.Attachments.itemKey(regular))
        assertEquals("prompt", NewAgentBlockerTarget.Prompt.itemKey(regular))
    }
}
