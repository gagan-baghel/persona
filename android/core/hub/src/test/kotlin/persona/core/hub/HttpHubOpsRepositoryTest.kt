package persona.core.hub

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.runBlocking
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.JsonCodec
import persona.core.contracts.api.ExtensionMarketSettings
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

class HttpHubOpsRepositoryTest {

    @Test
    fun callsBackupDiscoveryScopeEntriesApplyAndSettingsEndpoints() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody(
                    """{"backups":[{"id":"snap/1","version":"1.50.0","build":50,"commit":"abcdef123456","updated_at":"2026-12-03T10:00:00Z","created_at":"2026-12-03T10:05:00Z"}]}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"policy_version":2,"path":"managers","parent":"","breadcrumbs":[{"name":"managers","path":"managers"}],"entries":[]}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"path":"files","parent":"","breadcrumbs":[],"entries":[],"backup":{"id":"snap/1","version":"1.50.0","build":50,"commit":"abcdef123456","updated_at":"2026-12-03T10:00:00Z","created_at":"2026-12-03T10:05:00Z","policy_version":2}}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"version":"1.50.0","build":50,"channel":"dev","state":"applying_backup","can_update":true}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"version":"1.50.0","build":50,"channel":"dev","state":"idle","can_update":true}""",
                ),
            )

            val repo = HttpHubOpsRepository(
                baseUrl = server.url("/").toString(),
                token = "tok-test",
                client = OkHttpClient(),
            )

            val backups = repo.listBackups()
            assertEquals(1, backups.size)
            assertEquals("snap/1", backups.first().id)

            val scope = repo.backupScope("managers")
            assertEquals(2, scope.policyVersion)
            assertEquals("managers", scope.path)

            val entries = repo.backupEntries("snap/1", "files")
            assertEquals("snap/1", entries.backup.id)
            assertEquals(2, entries.backup.policyVersion)

            val applied = repo.applyBackup("snap/1")
            assertEquals("applying_backup", applied.state)

            val saved = repo.saveBackupSettings(directory = "/srv/backups", retain = 10)
            assertEquals("idle", saved.state)

            val r1 = server.takeRequest()
            assertEquals("GET", r1.method)
            assertEquals("/api/v1/hub/update/backups", r1.path)

            val r2 = server.takeRequest()
            assertEquals("GET", r2.method)
            assertEquals("/api/v1/hub/update/backup-scope?path=managers", r2.path)

            val r3 = server.takeRequest()
            assertEquals("GET", r3.method)
            assertEquals("/api/v1/hub/update/backups/snap%2F1/entries?path=files", r3.path)

            val r4 = server.takeRequest()
            assertEquals("POST", r4.method)
            assertEquals("/api/v1/hub/update/backups/snap%2F1/apply", r4.path)

            val r5 = server.takeRequest()
            assertEquals("PUT", r5.method)
            assertEquals("/api/v1/hub/update/settings", r5.path)
            val body5 = JsonCodec.parseToJsonElement(r5.body.readUtf8()).jsonObject
            assertEquals("/srv/backups", body5["development_backup_directory"]?.jsonPrimitive?.content)
            assertEquals("10", body5["development_backup_retain"]?.jsonPrimitive?.content)
        }
    }

    @Test
    fun readsAndWritesExtensionMarketSettingsWithManagerHeaderAndStrictValidation() = runBlocking {
        MockWebServer().use { server ->
            server.enqueue(
                MockResponse().setBody(
                    """{"registry_mirror":"https://reg.example.com/p","catalog_mirror":"https://cat.example.com/c.json"}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody(
                    """{"registry_mirror":"","catalog_mirror":""}""",
                ),
            )
            server.enqueue(
                MockResponse().setBody("""{"registry_mirror":123}"""),
            )

            val repo = HttpHubOpsRepository(
                baseUrl = server.url("/").toString(),
                token = "tok-test",
                client = OkHttpClient(),
            )

            val initial = repo.getExtensionMarketSettings("mgr-work")
            assertEquals("https://reg.example.com/p", initial.registryMirror)
            assertEquals("https://cat.example.com/c.json", initial.catalogMirror)

            val cleared = repo.setExtensionMarketSettings("mgr-work", ExtensionMarketSettings("", ""))
            assertEquals("", cleared.registryMirror)
            assertEquals("", cleared.catalogMirror)

            val r1 = server.takeRequest()
            assertEquals("GET", r1.method)
            assertEquals("/api/v1/extensions/-/market-settings?manager=mgr-work", r1.path)
            assertEquals("mgr-work", r1.getHeader("X-Persona-Manager"))

            val r2 = server.takeRequest()
            assertEquals("PUT", r2.method)
            assertEquals("/api/v1/extensions/-/market-settings?manager=mgr-work", r2.path)
            assertEquals("mgr-work", r2.getHeader("X-Persona-Manager"))

            try {
                repo.getExtensionMarketSettings("mgr-work")
                fail("Expected HubFailure for malformed market settings payload")
            } catch (error: HubFailure) {
                assertEquals(HubError.Protocol, error.kind)
            }
        }
    }

    @Test
    fun abortsWithCancellationExceptionWhenScopeRetires() = runBlocking {
        var current = false
        val repo = HttpHubOpsRepository(
            baseUrl = "https://hub.invalid",
            token = "tok",
            client = OkHttpClient(),
            isCurrent = { current },
        )
        try {
            repo.listBackups()
            fail("Expected CancellationException when scope is retired")
        } catch (cancelled: CancellationException) {
            assertTrue(cancelled.message?.contains("retired") == true)
        }
    }
}
