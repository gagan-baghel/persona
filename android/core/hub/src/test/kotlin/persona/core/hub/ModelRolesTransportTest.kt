package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.mockwebserver.MockResponse
import okhttp3.mockwebserver.MockWebServer
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.AssistantConfigUpdate
import persona.core.contracts.api.ModelProfileTier
import persona.core.contracts.api.ModelRoleSave
import persona.core.contracts.api.ModelRoleSaveInput
import persona.core.contracts.api.ModelRolesUnavailable
import persona.core.contracts.api.SUPERVISE_ROLE
import persona.core.contracts.api.isAssistantConfigurationConflict

class ModelRolesTransportTest {
    @Test fun roleReadPinsTheDefaultAssistantThatConfirmedTheFlag() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager(null)
            server.respond("""{"manager":"home","collaboration_roles":true}""")
            server.respond("""{"revision":1,"roles":{}}""")
            val view = api.modelRoles()
            assertEquals(1L, view.revision)
            assertNull(view.effectiveDefaultRole)
            assertEquals("/api/v1/assistant?manager=", server.takeRequest().path)
            with(server.takeRequest()) {
                assertEquals("/api/v1/model-roles?manager=home", path)
                assertEquals("home", getHeader(ManagerHeader))
            }
        }
    }

    @Test fun noModelRoleRequestsWhenOffUnsupportedOrMismatched() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")
            val save = ModelRoleSaveInput(0, ModelProfileTier(launcher = "local"))
            val assistant = "/api/v1/assistant?manager=work"

            server.respond("""{"manager":"work","collaboration_roles":false}""")
            assertTrue(runCatching { api.modelRoles() }.exceptionOrNull() is ModelRolesUnavailable)
            assertEquals(assistant, server.takeRequest().path)
            server.respond("""{"manager":"work"}""")
            assertTrue(runCatching { api.saveModelRole("review", save) }.exceptionOrNull() is ModelRolesUnavailable)
            assertEquals(assistant, server.takeRequest().path)
            server.respond("""{"manager":"other","collaboration_roles":true}""")
            assertTrue(runCatching { api.deleteModelRole("review", 0) }.exceptionOrNull() is ModelRolesUnavailable)
            assertEquals(assistant, server.takeRequest().path)
            assertTrue(runCatching { api.deleteModelRole(SUPERVISE_ROLE, 0) }.exceptionOrNull() is IllegalArgumentException)
            assertTrue(runCatching {
                api.saveModelRole(SUPERVISE_ROLE, save.copy(default = true))
            }.exceptionOrNull() is IllegalArgumentException)
            assertEquals(3, server.requestCount)
        }
    }

    @Test fun changingTheDefaultKeepsTheLauncherAndUsesTheSelectedCatalogRevision() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")
            val enabled = """{"manager":"work","collaboration_roles":true}"""
            server.respond(enabled)
            server.respond("""{"revision":6,"effective_default_role":"review","roles":{"write":{"launcher":"managed"}}}""")
            val initial = api.modelRoles()
            assertNull(initial.defaultRole)
            assertEquals("review", initial.effectiveDefaultRole)
            server.takeRequest()
            server.takeRequest()

            server.respond(enabled)
            server.respond("""{"revision":7,"default_role":"write","effective_default_role":"write","roles":{}}""")
            val tier = initial.roles.getValue("write").tier
            val configured = api.saveModelRole("write", ModelRoleSaveInput(initial.revision, tier, default = true))
            val afterSet = (configured as ModelRoleSave.Saved).view
            assertEquals("write", afterSet.defaultRole)
            assertEquals("write", afterSet.effectiveDefaultRole)
            server.takeRequest()
            with(server.takeRequest()) {
                assertEquals("/api/v1/model-roles/write?manager=work", path)
                assertEquals("""{"launcher":"managed","candidate_policy":"","delegation_mode":"","readonly":false,"revision":6,"default":true}""", body.readUtf8())
            }

            server.respond(enabled)
            server.respond("""{"revision":8,"effective_default_role":"review","roles":{}}""")
            val cleared = api.saveModelRole("write", ModelRoleSaveInput(afterSet.revision, tier, default = false))
            val afterClear = (cleared as ModelRoleSave.Saved).view
            assertNull(afterClear.defaultRole)
            assertEquals("review", afterClear.effectiveDefaultRole)
            server.takeRequest()
            assertEquals("""{"launcher":"managed","candidate_policy":"","delegation_mode":"","readonly":false,"revision":7,"default":false}""", server.takeRequest().body.readUtf8())
        }
    }

    @Test fun scopedCasEnablesRolesAndUsesCatalogRevisionForWrites() = runBlocking {
        MockWebServer().use { server ->
            val api = HttpAssistantManagement(server.url("/").toString(), "test-token", OkHttpClient()).forManager("work")
            server.respond("""{"manager":"work"}""")
            assertNull(api.config().collaborationRoles)
            server.takeRequest()

            val enable = AssistantConfigUpdate(collaborationRoles = true, expectedCollaborationRoles = false)
            server.respond("""{"manager":"work","collaboration_roles":true}""")
            assertEquals(true, api.updateConfig(enable).collaborationRoles)
            with(server.takeRequest()) {
                assertEquals("PUT", method)
                assertEquals("work", getHeader(ManagerHeader))
                assertEquals("""{"collaboration_roles":true,"expected_collaboration_roles":false}""", body.readUtf8())
            }
            server.enqueue(MockResponse().setResponseCode(409).setBody("""{"code":"configuration_conflict"}"""))
            assertTrue(isAssistantConfigurationConflict(runCatching { api.updateConfig(enable) }.exceptionOrNull()!!))
            server.takeRequest()

            server.respond("""{"manager":"work","collaboration_roles":true}""")
            server.respond("""{"revision":4,"roles":{"supervise":{"launcher":"local","built_in":true}}}""")
            val view = api.modelRoles()
            assertTrue(view.roles.getValue(SUPERVISE_ROLE).builtIn)
            server.takeRequest()
            with(server.takeRequest()) {
                assertEquals("GET", method)
                assertEquals("/api/v1/model-roles?manager=work", path)
                assertEquals("work", getHeader(ManagerHeader))
            }

            server.respond("""{"manager":"work","collaboration_roles":true}""")
            server.respond("""{"revision":5,"roles":{"review":{"launcher":"local"}}}""")
            val saved = api.saveModelRole("review", ModelRoleSaveInput(view.revision, ModelProfileTier(launcher = "local")))
            assertEquals(5L, (saved as ModelRoleSave.Saved).view.revision)
            server.takeRequest()
            with(server.takeRequest()) {
                assertEquals("PUT", method)
                assertEquals("/api/v1/model-roles/review?manager=work", path)
                assertEquals("""{"launcher":"local","candidate_policy":"","delegation_mode":"","readonly":false,"revision":4}""", body.readUtf8())
            }

            server.respond("""{"manager":"work","collaboration_roles":true}""")
            server.enqueue(MockResponse().setResponseCode(409))
            assertEquals(ModelRoleSave.Conflict, api.deleteModelRole("review", 5))
            server.takeRequest()
            with(server.takeRequest()) {
                assertEquals("DELETE", method)
                assertEquals("/api/v1/model-roles/review?revision=5&manager=work", path)
            }
        }
    }

    private fun MockWebServer.respond(body: String) = enqueue(MockResponse().setBody(body))
}
