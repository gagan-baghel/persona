package persona.feature.inbox

import java.util.Locale
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.async
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.InboxFolder
import persona.core.contracts.InboxFolderBy
import persona.core.contracts.InboxFolderMove
import persona.core.contracts.InboxFolderSettingsPatch
import persona.core.contracts.InboxFolderState
import persona.core.contracts.InboxFolders
import persona.core.contracts.api.InboxAssistantTransport
import persona.core.contracts.api.InboxEntry
import persona.core.contracts.api.ManagerPins
import persona.core.domain.inbox.InboxItem
import persona.core.hub.HubError
import persona.core.hub.HubFailure
import persona.core.inbox.InboxRecord
import persona.core.inbox.InboxSnapshot
import persona.core.inbox.LarkContentSource
import persona.core.inbox.LarkConversation
import persona.core.inbox.LarkPart
import persona.core.inbox.ReplyDraft
import persona.core.inbox.ReplyRequest
import persona.core.inbox.ReplyTarget
import kotlin.coroutines.coroutineContext

@OptIn(ExperimentalCoroutinesApi::class)
class InboxFoldersModelTest {
    private class FakeFoldersRepo : InboxRepository {
        override val entries = MutableStateFlow(emptyList<InboxEntry>())
        override val snapshot = MutableStateFlow(InboxSnapshot())
        override suspend fun refresh() = Unit
        override fun conversation(feedId: String, startPosition: Long?) = flowOf(LarkConversation())
        override suspend fun loadOlder(feedId: String) = Unit
        override suspend fun refreshConversation(feedId: String) = Unit
        override suspend fun setDone(itemId: String, done: Boolean) = Unit
        override suspend fun readDraft(target: ReplyTarget): ReplyDraft? = null
        override suspend fun saveDraft(target: ReplyTarget, draft: ReplyDraft) = Unit
        override suspend fun reply(target: ReplyTarget, request: ReplyRequest) = Unit
        override suspend fun downloadFile(file: LarkPart.File): String = ""

        var loadCount = 0
        var lastPinnedManager: String? = null
        var foldersHandler: suspend (String?) -> InboxFolderState? = {
            InboxFolderState(
                enabled = false,
                rules = "Existing rule",
                folders = listOf(InboxFolder("work/ci", 5, 2)),
            )
        }
        var updateHandler: suspend (InboxFolderSettingsPatch, String?) -> InboxFolderState = { patch, _ ->
            InboxFolderState(enabled = patch.enabled ?: false, rules = patch.rules.orEmpty(), folders = emptyList())
        }
        var moveHandler: suspend (InboxRecord, InboxFolderMove) -> InboxRecord = { record, move ->
            val (folder, by) = when (move) {
                is InboxFolderMove.Set -> InboxFolders.normalizeFolder(move.path) to InboxFolderBy.USER
                InboxFolderMove.Unfiled -> "" to InboxFolderBy.USER
                InboxFolderMove.LetAiDecide -> null to null
            }
            record.copy(item = record.item.copy(folder = folder, folderBy = by))
        }

        override suspend fun inboxFolders(manager: String?): InboxFolderState? {
            loadCount++
            lastPinnedManager = coroutineContext[ManagerPins]?.manager(listOf("inbox", "folders"))
            return foldersHandler(manager)
        }

        override suspend fun updateInboxFolders(patch: InboxFolderSettingsPatch, manager: String?): InboxFolderState {
            lastPinnedManager = coroutineContext[ManagerPins]?.manager(listOf("inbox", "folders"))
            return updateHandler(patch, manager)
        }

        override suspend fun moveInboxItemFolder(record: InboxRecord, move: InboxFolderMove): InboxRecord {
            lastPinnedManager = coroutineContext[ManagerPins]?.manager(listOf("inbox", record.hubItemId, "folder"))
            return moveHandler(record, move)
        }
    }

    private fun record(id: String, folder: String? = null, folderBy: String? = null) = InboxRecord(
        item = InboxItem(id = id, title = "Item $id", folder = folder, folderBy = folderBy),
        source = "lark",
    )

    @Test fun controllerLoadsSavesDegradesOn404AndRetriesTransientFailures() = runTest(StandardTestDispatcher()) {
        val repo = FakeFoldersRepo()
        val controller = InboxFoldersController(repo)

        controller.load(null)
        assertTrue(controller.supported)
        assertTrue(controller.loaded)
        assertFalse(controller.enabled)
        assertEquals("Existing rule", controller.rules)
        assertFalse(controller.isVisible(hasFiledItems = false))
        assertTrue(controller.isVisible(hasFiledItems = true))
        assertEquals("", controller.effectiveFolder("work", hasFiledItems = false))

        val saved = controller.updateSettings(null, enabled = true, rules = "Build alerts go to work/builds")
        assertTrue(saved.isSuccess)
        assertTrue(controller.enabled)
        assertEquals("Build alerts go to work/builds", controller.rules)
        assertTrue(controller.isVisible(hasFiledItems = false))
        assertEquals("work", controller.effectiveFolder("work", hasFiledItems = false))

        // Scope switch resets state and old hub returning null disables cleanly without error
        repo.foldersHandler = { null }
        controller.load("assistant-old")
        assertFalse(controller.supported)
        assertTrue(controller.loaded)
        assertFalse(controller.loadFailed)
        assertFalse(controller.isVisible(hasFiledItems = true))
        assertEquals("", controller.effectiveFolder("work", hasFiledItems = true))

        val countBefore = repo.loadCount
        controller.load("assistant-old")
        assertEquals(countBefore, repo.loadCount)

        // Transient 503 retries on next load
        var attempts = 0
        repo.foldersHandler = {
            attempts++
            if (attempts == 1) throw HubFailure(HubError.Protocol, status = 503, message = "Unavailable")
            InboxFolderState(enabled = true, rules = "Recovered", folders = emptyList())
        }
        controller.load("assistant-retry")
        assertTrue(controller.supported)
        assertFalse(controller.loaded)
        assertTrue(controller.loadFailed)

        controller.load("assistant-retry")
        assertTrue(controller.loaded)
        assertFalse(controller.loadFailed)
        assertTrue(controller.enabled)
        assertEquals("Recovered", controller.rules)
    }

    private fun fakeContentSource(scopeName: String): LarkContentSource {
        val empty = JsonObject(emptyMap())
        val transport = object : InboxAssistantTransport {
            override val scope: String = scopeName
            override suspend fun inbox(): JsonObject = empty
            override suspend fun setDone(itemId: String, done: Boolean): JsonObject = empty
            override suspend fun reply(itemId: String?, feedId: String?, text: String, clientId: String): JsonObject = empty
            override suspend fun messages(feedId: String, around: Long?, before: String?, after: String?): JsonObject = empty
            override suspend fun assistant(): JsonObject = empty
            override suspend fun createConversation(main: Boolean): JsonObject = empty
            override suspend fun pins(): JsonObject = empty
            override suspend fun mutes(): JsonObject = empty
            override suspend fun readDocument(url: String) = throw UnsupportedOperationException()
            override suspend fun media(ref: String) = ByteArray(0)
            override suspend fun documentMedia(ref: String) = ByteArray(0)
            override suspend fun avatar(ref: String) = ByteArray(0)
        }
        return LarkContentSource(transport)
    }

    @Test fun staleLoadResponseCannotOverwriteNewerSettingsSaveAndClearsLoading() = runTest(StandardTestDispatcher()) {
        val repo = FakeFoldersRepo()
        val slowLoad = CompletableDeferred<InboxFolderState>()
        repo.foldersHandler = { slowLoad.await() }
        val controller = InboxFoldersController(repo)

        val loadJob = async { controller.load(null) }
        testScheduler.runCurrent()
        assertTrue(controller.loading)

        val saveResult = controller.updateSettings(null, enabled = true, rules = "Fresh rule")
        assertTrue(saveResult.isSuccess)
        assertTrue(controller.enabled)
        assertEquals("Fresh rule", controller.rules)

        slowLoad.complete(InboxFolderState(enabled = false, rules = "Stale rule", folders = emptyList()))
        loadJob.await()

        assertTrue(controller.enabled)
        assertEquals("Fresh rule", controller.rules)
        assertFalse(controller.loading)
        assertFalse(controller.savingSettings)
    }

    @Test fun overlappingForcedLoadsOnlyClearLoadingWhenLatestFinishes() = runTest(StandardTestDispatcher()) {
        val repo = FakeFoldersRepo()
        val first = CompletableDeferred<InboxFolderState>()
        val second = CompletableDeferred<InboxFolderState>()
        var calls = 0
        repo.foldersHandler = {
            calls++
            if (calls == 1) first.await() else second.await()
        }
        val controller = InboxFoldersController(repo)

        val job1 = async { controller.load(null) }
        testScheduler.runCurrent()
        assertTrue(controller.loading)

        val job2 = async { controller.load(null, force = true) }
        testScheduler.runCurrent()
        assertTrue(controller.loading)

        first.complete(InboxFolderState(enabled = false, rules = "Older", folders = emptyList()))
        job1.await()
        assertTrue(controller.loading)

        second.complete(InboxFolderState(enabled = true, rules = "Newer", folders = emptyList()))
        job2.await()
        assertFalse(controller.loading)
        assertTrue(controller.enabled)
        assertEquals("Newer", controller.rules)
    }

    @Test fun move404DoesNotDisableFoldersGloballyWhile405Does() = runTest(StandardTestDispatcher()) {
        val repo = FakeFoldersRepo()
        val controller = InboxFoldersController(repo)
        controller.load(null)
        assertTrue(controller.supported)
        assertEquals("Existing rule", controller.rules)

        repo.moveHandler = { _, _ -> throw HubFailure(HubError.Protocol, status = 404, message = "Item not found") }
        val missingResult = controller.move(record("gone"), InboxFolderMove.Set("work/ci"))
        assertTrue(missingResult.isFailure)
        assertTrue(controller.supported)
        assertTrue(controller.loaded)
        assertEquals("Existing rule", controller.rules)
        assertNull(controller.movingItemId)

        repo.moveHandler = { _, _ -> throw HubFailure(HubError.Protocol, status = 405, message = "Method not allowed") }
        val unsupportedResult = controller.move(record("r1"), InboxFolderMove.Set("work/ci"))
        assertTrue(unsupportedResult.isFailure)
        assertFalse(controller.supported)
        assertNull(controller.movingItemId)
    }

    @Test fun switchingContentSourceResetsUnsupportedStateAndReloads() = runTest(StandardTestDispatcher()) {
        val repo = FakeFoldersRepo()
        val controller = InboxFoldersController(repo)
        val oldHub = fakeContentSource("hub-old")
        val newHub = fakeContentSource("hub-new")

        // Initial disconnected error on null contentSource recovers once connected to oldHub
        repo.foldersHandler = { throw IllegalStateException("Not connected") }
        controller.load(null, contentSource = null)
        assertTrue(controller.loadFailed)
        assertFalse(controller.loaded)

        // Connected to oldHub (404/null -> unsupported)
        repo.foldersHandler = { null }
        controller.load(null, contentSource = oldHub)
        assertFalse(controller.supported)
        assertTrue(controller.loaded)

        // Switched to newHub on the same singleton repository -> resets supported=true and loads fresh state
        repo.foldersHandler = { InboxFolderState(enabled = true, rules = "New hub rules", folders = emptyList()) }
        controller.load(null, contentSource = newHub)
        assertTrue(controller.supported)
        assertTrue(controller.loaded)
        assertTrue(controller.enabled)
        assertEquals("New hub rules", controller.rules)

        // Calling updateSettings without specifying contentSource keeps the active hub scope
        val saved = controller.updateSettings(null, enabled = true, rules = "Updated rules")
        assertTrue(saved.isSuccess)
        assertEquals("Updated rules", controller.rules)
    }

    @Test fun moveFolderStateValidatesNormalizesSuggestsAndGuardsActions() {
        val item = record("i1", folder = "old/path", folderBy = InboxFolderBy.MODEL)
        val state = InboxMoveFolderState(record = item)
        val known = listOf("old/path", "work/alerts")
        val hubFolders = listOf(InboxFolder("projects/alpha/ci", 3, 1))

        state.pathInput = " /// ../ "
        assertTrue(state.hasRawInput)
        assertTrue(state.isInvalidInput)
        assertFalse(state.canMoveToPath)

        state.pathInput = " work//alerts "
        assertEquals("work/alerts", state.normalizedPath)
        assertFalse(state.isInvalidInput)
        assertTrue(state.canMoveToPath)
        assertFalse("work/alerts" in state.filteredSuggestions(known, hubFolders, Locale.US))

        state.pathInput = ""
        assertEquals(
            listOf("old", "old/path", "projects", "projects/alpha", "projects/alpha/ci", "work", "work/alerts"),
            state.filteredSuggestions(known, hubFolders, Locale.US),
        )

        val manualUnfiled = InboxMoveFolderState(record("u1", folder = "", folderBy = InboxFolderBy.USER))
        assertFalse(manualUnfiled.canMarkUnfiled)
        assertTrue(manualUnfiled.canLetAiDecide)

        val untouched = InboxMoveFolderState(record("u2", folder = null, folderBy = null))
        assertTrue(untouched.canMarkUnfiled)
        assertFalse(untouched.canLetAiDecide)
    }

    @Test fun rowFolderBadgeHidesWhenHiddenOrFilteredToExactFolder() {
        assertEquals("engine", rowFolderBadge("work/alerts/engine", activeFolder = "", foldersVisible = true))
        assertEquals("engine", rowFolderBadge("work/alerts/engine", activeFolder = "work/alerts", foldersVisible = true))
        assertNull(rowFolderBadge("work/alerts/engine", activeFolder = "work/alerts/engine", foldersVisible = true))
        assertNull(rowFolderBadge("work/alerts/engine", activeFolder = "", foldersVisible = false))
        assertNull(rowFolderBadge(null, activeFolder = "", foldersVisible = true))
        assertNull(rowFolderBadge("", activeFolder = "", foldersVisible = true))
    }

    @Test fun pinnedRepositoryForwardsFolderCallsWithManagerPins() = runTest(StandardTestDispatcher()) {
        val base = FakeFoldersRepo()
        val pins = ManagerPins.of(listOf(listOf("inbox")), "mgr-side")!!
        val pinned = base.pinned(pins)

        pinned.inboxFolders()
        assertEquals("mgr-side", base.lastPinnedManager)

        base.lastPinnedManager = null
        pinned.updateInboxFolders(InboxFolderSettingsPatch(enabled = true))
        assertEquals("mgr-side", base.lastPinnedManager)

        base.lastPinnedManager = null
        pinned.moveInboxItemFolder(record("i1"), InboxFolderMove.Set("work/ci"))
        assertEquals("mgr-side", base.lastPinnedManager)
    }
}
