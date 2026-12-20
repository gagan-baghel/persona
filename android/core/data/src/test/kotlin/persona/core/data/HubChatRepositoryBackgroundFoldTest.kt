package persona.core.data

import java.util.concurrent.CopyOnWriteArrayList
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.SupervisorJob
import kotlinx.coroutines.cancelAndJoin
import kotlinx.coroutines.delay
import kotlinx.coroutines.launch
import kotlinx.coroutines.runBlocking
import kotlinx.coroutines.withTimeout
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.Item
import persona.core.contracts.ItemsResponse
import persona.core.contracts.SessionKey
import persona.core.contracts.api.ItemsQuery

/** #35466: the session background-fold policy reaches latest reads and the dedicated range expansion sends fold_work. */
class HubChatRepositoryBackgroundFoldTest {
    private val key = SessionKey("computer-a", "session-bg-fold")

    private suspend fun awaitUntil(predicate: () -> Boolean) = withTimeout(5_000) {
        while (!predicate()) delay(5)
    }

    @Test
    fun policyFlagsLatestReadAndBackgroundPageUsesFoldWork() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val queries = CopyOnWriteArrayList<ItemsQuery>()
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                queries += query
                if (query.fromSeq != null) {
                    ItemsResponse(items = listOf(Item("r1", 11, role = "assistant", kind = "text", text = "inner")),
                        more = false, toSeq = query.throughSeq)
                } else {
                    ItemsResponse(items = listOf(Item("u1", 1, role = "user", kind = "text", text = "hi")),
                        hasMore = false, toSeq = 1)
                }
            }
        }
        val connection = FakeConnection()
        val cache = FakeItemsCache(CachedChat())
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = cache,
            sessions = FakeSessions(),
            scope = scope,
        )
        // Policy set before the cold open: the first latest read must already carry fold_background.
        repo.setBackgroundFoldRequest(key, true)

        val observer: Job = scope.launch { repo.observe(key).collect { } }
        try {
            awaitUntil { queries.any { it.fromSeq == null && it.afterSeq == null && it.beforeSeq == null } }
            assertTrue(
                "latest query should carry foldBackground, got $queries",
                queries.any { it.foldBackground && it.fromSeq == null && it.afterSeq == null },
            )

            val page = repo.loadBackgroundFoldPage(key, fromSeq = 2, throughSeq = 9)
            assertTrue(page.items.isNotEmpty())
            assertTrue(
                "background range query should carry foldWork, got $queries",
                queries.any { it.fromSeq == 2 && it.throughSeq == 9 && it.foldWork && !it.foldBackground },
            )
        } finally {
            observer.cancelAndJoin()
            job.cancel()
        }
    }

    @Test
    fun withoutPolicyLatestReadOmitsFoldBackground() = runBlocking {
        val job = SupervisorJob()
        val scope = CoroutineScope(job + Dispatchers.Default)
        val queries = CopyOnWriteArrayList<ItemsQuery>()
        val transport = FakeChatTransport().apply {
            fetch = { query ->
                queries += query
                ItemsResponse(items = listOf(Item("u1", 1, role = "user", kind = "text", text = "hi")),
                    hasMore = false, toSeq = 1)
            }
        }
        val connection = FakeConnection()
        val repo = HubChatRepository(
            transport = transport,
            connection = connection,
            cache = FakeItemsCache(CachedChat()),
            sessions = FakeSessions(),
            scope = scope,
        )
        val observer: Job = scope.launch { repo.observe(key).collect { } }
        try {
            awaitUntil { queries.any { it.fromSeq == null && it.afterSeq == null && it.beforeSeq == null } }
            assertTrue(queries.none { it.foldBackground })
        } finally {
            observer.cancelAndJoin()
            job.cancel()
        }
    }
}
