package persona.feature.assistant.overview

import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.ExperimentalCoroutinesApi
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancel
import kotlinx.coroutines.flow.MutableSharedFlow
import kotlinx.coroutines.flow.MutableStateFlow
import kotlinx.coroutines.test.StandardTestDispatcher
import kotlinx.coroutines.test.TestScope
import kotlinx.coroutines.test.advanceUntilIdle
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.JsonObject
import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Hello
import persona.core.contracts.JsonCodec
import persona.core.contracts.NavigationEvent
import persona.core.contracts.ServerEvent
import persona.core.contracts.api.ConnectionState
import persona.core.contracts.api.HubConnection
import persona.core.contracts.api.NavigationSyncStatus
import persona.core.contracts.api.OverviewCardSpan
import persona.core.contracts.api.OverviewEntry
import persona.core.contracts.api.OverviewFetchResult
import persona.core.contracts.api.OverviewNavigationApi
import persona.core.contracts.api.OverviewNavigationWire
import persona.core.contracts.api.OverviewSaveResult

@OptIn(ExperimentalCoroutinesApi::class)
class OverviewNavigationRepositoryTest {

    private class MemoryCache(var stored: CachedOverviewNavigation = CachedOverviewNavigation()) : OverviewNavigationCache {
        override fun read(): CachedOverviewNavigation = stored
        override fun write(cached: CachedOverviewNavigation) { stored = cached }
    }

    private class FakeHubConnection : HubConnection {
        override val state = MutableStateFlow<ConnectionState>(ConnectionState.Online)
        override val events = MutableSharedFlow<ServerEvent>(extraBufferCapacity = 16)
        override fun reconnect() = Unit
        override fun send(message: JsonObject): Boolean = true
    }

    private class FakeOverviewApi(
        var onRead: () -> OverviewFetchResult = { OverviewFetchResult.Loaded(null) },
        var onPut: (List<OverviewEntry>) -> OverviewSaveResult = { OverviewSaveResult.Saved(it) },
    ) : OverviewNavigationApi {
        val puts = mutableListOf<List<OverviewEntry>>()
        override suspend fun readOverviewNavigation(): OverviewFetchResult = onRead()
        override suspend fun putOverview(entries: List<OverviewEntry>): OverviewSaveResult {
            puts += entries
            return onPut(entries)
        }
    }

    private suspend fun TestScope.withRepoScope(block: suspend (CoroutineScope) -> Unit) {
        val repoScope = CoroutineScope(SupervisorJob() + StandardTestDispatcher(testScheduler))
        try {
            block(repoScope)
        } finally {
            repoScope.cancel()
        }
    }

    @Test fun syncsWithHubAdoptsLivePushAndRestoresCacheOnRestart() = runTest {
        withRepoScope { repoScope ->
        val cache = MemoryCache()
        val conn = FakeHubConnection()
        val initial = listOf(
            OverviewEntry.Section("needs_you"),
            OverviewEntry.Card("colab-pool", "status", span = OverviewCardSpan.Full),
        )
        val api = FakeOverviewApi(onRead = { OverviewFetchResult.Loaded(initial) })

        val repo = OverviewNavigationRepository(api, conn, repoScope, cache)
        advanceUntilIdle()

        assertEquals(initial, repo.state.value.entries)
        assertEquals(NavigationSyncStatus.Synced, repo.state.value.syncStatus)

        val pushed = listOf(
            OverviewEntry.Card("colab-pool", "status", hidden = true),
            OverviewEntry.Section("needs_you"),
        )
        val raw = JsonCodec.parseToJsonElement(OverviewNavigationWire.encodeEntries(pushed))
        conn.events.emit(NavigationEvent(overview = raw))
        advanceUntilIdle()

        assertEquals(pushed, repo.state.value.entries)
        assertEquals(pushed, cache.stored.entries)

        // Cold restart without network restores last synced state from cache immediately.
        val offlineRepo = OverviewNavigationRepository(null, null, repoScope, cache)
        assertEquals(pushed, offlineRepo.state.value.entries)
        assertEquals(NavigationSyncStatus.LocalOnly, offlineRepo.state.value.syncStatus)
        }
    }

    @Test fun handsOverLocalArrangementWhenHubHasNoRecordYet() = runTest {
        withRepoScope { repoScope ->
        val local = listOf(OverviewEntry.Section("working"), OverviewEntry.Section("needs_you"))
        val cache = MemoryCache(CachedOverviewNavigation(entries = local))
        val api = FakeOverviewApi(onRead = { OverviewFetchResult.Loaded(null) })

        val repo = OverviewNavigationRepository(api, FakeHubConnection(), repoScope, cache)
        advanceUntilIdle()

        assertEquals(listOf(local), api.puts)
        assertEquals(NavigationSyncStatus.Synced, repo.state.value.syncStatus)
        }
    }

    @Test fun degradesToCardsOnlyOnPreSectionsHubAndKeepsSectionsLocally() = runTest {
        withRepoScope { repoScope ->
        val cache = MemoryCache()
        val conn = FakeHubConnection()
        val api = FakeOverviewApi(
            onRead = { OverviewFetchResult.Loaded(emptyList()) },
            onPut = { list ->
                if (list.any { it is OverviewEntry.Section }) OverviewSaveResult.SectionsUnsupported
                else OverviewSaveResult.Saved(list)
            },
        )
        val repo = OverviewNavigationRepository(api, conn, repoScope, cache)
        advanceUntilIdle()

        val desired = listOf(
            OverviewEntry.Section("working"),
            OverviewEntry.Card("colab-pool", "status", span = OverviewCardSpan.Full),
            OverviewEntry.Section("needs_you"),
        )
        assertTrue(repo.update(desired))
        advanceUntilIdle()

        assertEquals(2, api.puts.size)
        assertEquals(listOf(OverviewEntry.Card("colab-pool", "status", span = OverviewCardSpan.Full)), api.puts[1])
        assertTrue(repo.state.value.sectionsLocalOnly)
        assertEquals(NavigationSyncStatus.Synced, repo.state.value.syncStatus)
        assertEquals(desired, repo.state.value.entries)

        // Remote cards-only push keeps local section positions via keepOverviewSections.
        val remoteCards = listOf(
            OverviewEntry.Card("colab-pool", "status", span = OverviewCardSpan.Half),
            OverviewEntry.Card("finance", "summary"),
        )
        conn.events.emit(NavigationEvent(overview = JsonCodec.parseToJsonElement(OverviewNavigationWire.encodeEntries(remoteCards))))
        advanceUntilIdle()
        assertEquals(
            listOf("section:working", "colab-pool/status", "finance/summary", "section:needs_you"),
            repo.state.value.entries.map { it.key },
        )
        }
    }

    @Test fun readOnlyRevertsToAuthoritativeRemoteAndTransientErrorRetriesOnHello() = runTest {
        withRepoScope { repoScope ->
        val cache = MemoryCache()
        val conn = FakeHubConnection()
        val remote = listOf(OverviewEntry.Section("needs_you"), OverviewEntry.Section("unread", hidden = true))
        var failNetwork = false
        var readOnly = true
        val api = FakeOverviewApi(
            onRead = { OverviewFetchResult.Loaded(remote) },
            onPut = { list ->
                when {
                    failNetwork -> throw IllegalStateException("offline")
                    readOnly -> OverviewSaveResult.ReadOnly
                    else -> OverviewSaveResult.Saved(list)
                }
            },
        )

        val repo = OverviewNavigationRepository(api, conn, repoScope, cache)
        advanceUntilIdle()

        assertFalse(repo.update(emptyList()))
        assertEquals(NavigationSyncStatus.ReadOnly, repo.state.value.syncStatus)
        assertEquals(remote, repo.state.value.entries)

        readOnly = false
        failNetwork = true
        val next = listOf(OverviewEntry.Section("unread"), OverviewEntry.Section("needs_you"))
        assertFalse(repo.update(next))
        assertEquals(NavigationSyncStatus.Error, repo.state.value.syncStatus)
        assertTrue(cache.stored.pendingUpload)

        // Reconnect with non-resumed Hello flushes pending edit cleanly.
        failNetwork = false
        conn.events.emit(Hello(hubId = "h1", resumed = false))
        advanceUntilIdle()
        assertEquals(NavigationSyncStatus.Synced, repo.state.value.syncStatus)
        assertEquals(next, repo.state.value.entries)
        assertFalse(cache.stored.pendingUpload)
        }
    }
}
