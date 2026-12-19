package persona.android.quota

import java.time.Instant
import kotlinx.serialization.json.Json
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.LauncherQuota
import persona.core.contracts.api.LauncherQuotaAnswer
import persona.core.contracts.api.QuotaModelWindows
import persona.core.contracts.api.QuotaPool
import persona.core.contracts.api.QuotaWindow
import persona.core.contracts.api.UsageAccount
import persona.core.contracts.api.UsageWindow
import persona.core.hub.HubError
import persona.core.hub.HubFailure

class QuotaSnapshotTest {
    private val now = Instant.parse("2026-01-10T10:00:00Z")
    private val at = now.epochSecond

    @Test fun remainingIsBoundedAndNeverAssumesAnUnknownWindowIsFull() {
        assertEquals(listOf(100, 100, 80, 0, 0, null, null, null),
            listOf(-1.0, 0.0, 20.0, 100.0, 160.0, null, Double.NaN, Double.POSITIVE_INFINITY).map(::remaining))
        assertEquals(15, QuotaWindow(usedRatio = 0.85).remainingPercent())
        assertEquals(60, QuotaWindow(used = 2.0, limit = 5.0).remainingPercent())
        assertEquals(75, QuotaWindow(used = 25.0, unit = "percent").remainingPercent())
        assertEquals(0, QuotaWindow(exhausted = true).remainingPercent())
        assertNull(QuotaWindow(used = 1.0, limit = 0.0).remainingPercent())
        assertNull(QuotaWindow().remainingPercent())
    }

    @Test fun edgeColorsReflectTheDisplayedRemainingAmount() {
        assertEquals(listOf(Level.Critical, Level.Critical, Level.Low, Level.Low, Level.Normal, Level.Unknown),
            listOf(0, 5, 6, 20, 21, null).map { QuotaRow("Example", "5h", it, null).level })
    }

    @Test fun liveWindowsAndGatewaysShareAnOrderAndExpireEvenWithoutAnotherPoll() {
        val plan = UsageAccount("private-id", "claude", name = "private-name", windows = listOf(
            UsageWindow("week", 10080, 45.0), UsageWindow("5h", usedPercent = 96.0, resetsAt = now.plusSeconds(80).toString()),
            UsageWindow("1h", usedPercent = 99.0, resetsAt = now.toString())), staleAt = now.plusSeconds(10).toString())
        val usage = subscriptions(listOf(plan, plan.copy(sampledAt = now.minusSeconds(259201).toString())), now)
        val gateway = LauncherQuotaAnswer(quota = LauncherQuota("gateway", keyName = "private-key-name",
            budget = listOf(QuotaWindow("5h", 0.8)), pools = listOf(QuotaPool("private-pool",
                windows = listOf(QuotaWindow()), models = listOf(QuotaModelWindows("model", listOf(QuotaWindow("7d", 0.25))))))))
        val cache = QuotaSnapshot().update("one/usage", at, mapOf("plan" to usage))
            .update("two/gateways", at, gateways(listOf(gateway)))
        val view = cache.display(at, true, false)
        assertEquals(listOf(4, 20, 55, 75, null), view.rows.map { it.left })
        assertEquals("7d", view.rows[2].label)
        assertFalse(view.stale)
        assertTrue(cache.display(at + 10, true, false).stale)
        assertEquals(20, cache.display(at + 80, true, false).rows.first().left)
        assertTrue(cache.display(at + 259201, true, false).rows.isEmpty())
        assertFalse(Json.encodeToString(QuotaSnapshot.serializer(), cache).contains("private"))
        assertEquals(listOf(4, 55), cache.retain(setOf("one")).display(at, true, false).rows.map { it.left })
        assertTrue(cache.display(at, false, false).rows.isEmpty())
    }

    @Test fun anotherLauncherCannotExtendAnOlderWindowsLifetime() {
        val first = QuotaRow("First", "5h", 12, null)
        val second = QuotaRow("Second", "7d", 47, null)
        val snapshot = QuotaSnapshot().update("one/gateways", at, mapOf("a" to listOf(first)))
            .update("one/gateways", at + 7200, mapOf("b" to listOf(second)), partial = true)
        assertTrue(snapshot.display(at + 7200, true, false).stale)
        assertEquals(listOf("Second"), snapshot.display(at + 259201, true, false).rows.map { it.provider })
    }

    @Test fun failurePreservesLastSuccessAndEmptySuccessClearsIt() {
        val demo = demoSnapshot(now)
        val failed = demo.update("demo/usage", at + 20, emptyMap(), failed = true)
        val result = failed.display(at + 20, false, true)
        assertTrue(result.failed)
        assertTrue(result.demo)
        assertEquals(at, result.updated)
        assertEquals(demo.display(at, false, true).rows, result.rows)
        val fresh = failed.update("demo/usage", at + 25, emptyMap()).display(at + 25, false, true)
        assertFalse(fresh.failed)
        assertTrue(fresh.rows.isEmpty())
        assertTrue(demo.retain(emptySet()).readings.isEmpty())
    }

    @Test fun filterBeforeTruncatingAndKeepChoicesAcrossReorderingAndResets() {
        val snapshot = demoSnapshot(now)
        val state = snapshot.display(at, false, true)
        assertSame(state, state.select(emptySet()))
        assertEquals(listOf(18, 46, 61, 76), state.rows.map { it.left })
        val keys = state.rows.filter { it.provider == "Codex" }.reversed().map { it.identity }.toSet()
        assertEquals(2, keys.size)
        val later = demoSnapshot(now.plusSeconds(900)).display(at + 900, false, true).select(keys)
        assertEquals(listOf(46, 76), later.rows.map { it.left })
        assertFalse(later.missing)
        val partial = snapshot.display(at + 169 * 60, false, true).select(keys)
        assertTrue(partial.missing)
        assertEquals(listOf(76), partial.rows.map { it.left })
        val gone = snapshot.display(at + 6101 * 60, false, true).select(keys)
        assertTrue(gone.missing)
        assertTrue(gone.rows.isEmpty())
    }

    @Test fun accountAndPairingIdentitySurviveUpdatedAmountsAndDuplicateLabels() {
        fun snapshot(first: Double) = listOf("one", "two").fold(QuotaSnapshot()) { result, scope ->
            val accounts = listOf("a" to first, "b" to 50.0).map { (id, used) ->
                UsageAccount(id, "example", windows = listOf(UsageWindow("5h", usedPercent = used)))
            }
            result.update("$scope/usage", at, mapOf("plan" to subscriptions(accounts, now)))
        }
        val rows = snapshot(80.0).display(at, true, false).rows
        assertEquals(4, rows.map { it.identity }.distinct().size)
        assertEquals(4, rows.map { it.provider }.distinct().size)
        val selected = snapshot(10.0).display(at, true, false).select(setOf(rows.first().identity))
        assertEquals(90, selected.rows.single().left)
        assertEquals(rows.first().provider, selected.rows.single().provider)
    }

    @Test fun sameGatewayWindowInTwoPoolsAndModelsKeepsSeparateIdentities() {
        val window = QuotaWindow("daily", 0.3)
        val pools = listOf("private-pool-a", "private-pool-b").map { pool ->
            QuotaPool(pool, windows = listOf(window), models = listOf(QuotaModelWindows("model", listOf(window))))
        }
        val quotas = listOf("private-key-a", "private-key-b").map { key ->
            LauncherQuotaAnswer(quota = LauncherQuota("example", keyName = key, budget = listOf(window), pools = pools))
        }
        val snapshot = QuotaSnapshot().update("one/gateways", at, gateways(quotas))
        val rows = snapshot.display(at, true, false).rows
        assertEquals(10, rows.map { it.identity }.toSet().size)
        assertFalse(Json.encodeToString(QuotaSnapshot.serializer(), snapshot).contains("private"))
    }

    private val online = mapOf("plan" to listOf(QuotaRow("Online", "5h", 65, null, identity = "plan")))
    private val backup = mapOf("plan" to listOf(QuotaRow("Backup", "5h", 20, null, identity = "plan")))

    @Test fun timeoutWithoutCachedWindowsDoesNotOverrideAHealthySpace() {
        val state = QuotaSnapshot().update("one/usage", at, online)
            .readError("two/usage", at + 10, HubFailure(HubError.NoNetwork))
            .display(at + 10, paired = true, demo = false)
        assertFalse(state.failed)
        assertEquals("Online", state.rows.single().provider)
        assertEquals(at, state.updated)
        val missing = state.select(setOf("missing"))
        assertTrue(missing.missing)
        assertTrue(missing.failed)
    }

    @Test fun selectedWindowsKeepTheirOwnFailureFreshnessAndTimestamp() {
        val previous = QuotaSnapshot().update("two/usage", at - 8000, backup)
            .update("two/usage", at - 100, emptyMap(), failed = true)
        val snapshot = previous.update("one/usage", at, online)
        for (result in listOf(snapshot, snapshot.readError("two/usage", at + 10, HubFailure(HubError.NoNetwork)))) {
            val state = result.display(at + 10, true, false)
            assertFalse(state.failed)
            assertFalse(state.stale)
            val first = state.select(setOf(state.rows.single { it.provider == "Online" }.identity))
            val second = state.select(setOf(state.rows.single { it.provider == "Backup" }.identity))
            assertFalse(first.failed)
            assertFalse(first.stale)
            assertEquals(at, first.updated)
            assertTrue(second.failed)
            assertTrue(second.stale)
            assertEquals(at - 8000, second.updated)
            assertEquals(20, second.rows.single().left)
            assertFalse(state.select(state.rows.map { it.identity }.toSet()).failed)
        }
    }

    @Test fun allSourcesFailWithoutLosingTheirLastSuccessfulWindows() {
        val before = QuotaSnapshot().update("one/usage", at, online).update("two/usage", at - 60, backup)
        val state = before.update("one/usage", at + 1, emptyMap(), failed = true)
            .readError("two/usage", at + 10, HubFailure(HubError.NoNetwork)).display(at + 10, true, false)
        assertTrue(state.failed)
        assertEquals(before.display(at, true, false).rows, state.rows)
        assertEquals(at, state.updated)
        assertTrue(state.rows.all { state.select(setOf(it.identity)).failed })
    }

    @Test fun anEmptyOrExpiredSuccessCannotHideAFailure() {
        val failed = QuotaSnapshot().update("two/usage", at, emptyMap(), failed = true)
        assertTrue(failed.update("one/usage", at, emptyMap()).display(at, true, false).failed)
        assertTrue(failed.update("one/usage", at, online).display(at + 259201, true, false).failed)
        assertTrue(failed.update("one/usage", at, online).display(at + 7201, true, false).failed)
    }

    @Test fun firstFreshResultEndsLoadingOnlyForWidgetsWithThatResult() {
        val cached = QuotaSnapshot().update("one/usage", at - 30, online).update("two/usage", at - 60, backup)
        assertTrue(cached.display(at, true, false, refreshed = emptySet(), refreshing = true).loading)
        val state = cached.update("one/usage", at, online).display(at, true, false, refreshed = setOf("one/usage"), refreshing = true)
        val first = state.select(setOf(state.rows.single { it.provider == "Online" }.identity))
        val second = state.select(setOf(state.rows.single { it.provider == "Backup" }.identity))
        assertFalse(state.loading)
        assertFalse(first.loading)
        assertTrue(second.loading)
        assertEquals(at - 60, second.updated)
    }

    @Test fun aMissingBulkGatewayEndpointDoesNotFailSubscriptionRefresh() {
        val state = QuotaSnapshot().update("one/usage", at, online)
            .readError("one/gateways", at + 1, HubFailure(HubError.Server, status = 404))
        assertFalse(state.readings.getValue("one/gateways").failed)
        val display = state.display(at + 1, true, false)
        assertFalse(display.failed)
        assertEquals(at, display.updated)
        assertEquals(65, display.rows.single().left)
    }

    @Test fun skippedConnectionCannotCountAsASuccessInTheNewRound() {
        val cached = QuotaSnapshot().update("two/usage", at - 60, backup)
            .readError("one/usage", at, HubFailure(HubError.NoNetwork))
        val failed = cached.display(at, true, false, refreshed = emptySet())
        assertTrue(failed.failed)
        assertFalse(failed.loading)
        assertEquals(20, failed.rows.single().left)
        val recovered = cached.update("one/usage", at + 1, online)
            .display(at + 1, true, false, refreshed = setOf("one/usage"))
        assertFalse(recovered.failed)
        assertEquals(at + 1, recovered.updated)
    }

    @Test fun cachedDemoWindowsKeepTheManualRefreshFeedback() {
        val state = demoSnapshot(now).display(at, paired = false, demo = true, refreshing = true)
        assertTrue(state.loading)
        assertTrue(state.select(setOf(state.rows.first().identity)).loading)
    }
}
