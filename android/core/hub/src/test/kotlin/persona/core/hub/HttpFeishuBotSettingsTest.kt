package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.api.FeishuBotUpdate
import persona.core.contracts.api.FeishuTokenProvider
import persona.core.contracts.api.FeishuTokenSource
import persona.core.contracts.api.FeishuTokenStatus
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.forManager
import kotlinx.coroutines.currentCoroutineContext

class HttpFeishuBotSettingsTest {
    private val timeouts = mutableListOf<Long?>()
    private val managers = mutableListOf<String?>()

    private fun <T> withHub(block: suspend (MockWebServer, HttpFeishuBotSettings) -> T): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpFeishuBotSettings { path, method, body, timeout ->
                timeouts += timeout
                managers += currentCoroutineContext()[RequestManager]?.id
                val req = Request.Builder().url(server.url(path)).method(method, body).apply {
                    currentCoroutineContext()[RequestManager]?.id?.let { header("X-Persona-Manager", it) }
                }.build()
                val response = http.newCall(req).execute()
                if (!response.isSuccessful) throw response.use { HubFailure.from(it) }
                response
            })
        }
    }

    @Test fun readsTheBotAndToleratesWhatItDoesNotKnow() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"enabled":true,"app_id":"cli_a1","domain":"https://larksuite.com","has_secret":true,"from_config":false,
            "features":{"main":true,"cards":true,"all_cards":false,"pushes":false,"sync":false,"agents":true},"connected":true,
            "last_event_at":1762300000,"bot_name":"Persona","owner":{"name":"示例用户","paired_at":1762200000},
            "target":"主对话","agents":[{"title":"修登录页","machine_id":"laptop","session_id":"s1"}],"unknown":[1]}"""))
        val status = api.status()
        assertEquals("cli_a1", status.appId)
        assertEquals("https://larksuite.com", status.domain)
        assertTrue(status.hasSecret && status.connected)
        assertEquals("示例用户", status.owner?.name)
        assertEquals("laptop", status.agents?.single()?.machineId)
        // Older hub leaves token-source fields out: defaults cleanly and stays undetectable as token-source capable.
        assertFalse(status.supportsTokenSource)
        assertEquals(FeishuTokenSource.Secret, status.effectiveTokenSource)
        assertTrue(status.isConfigured)
        assertTrue(status.isSecretStored)
        assertTrue(status.availableTokenProviders.isEmpty())
        assertNull(status.validTokenStatus)
        assertFalse(status.configSecretIgnored)
        val request = server.takeRequest()
        assertEquals("GET", request.method)
        assertEquals("/api/v1/bots/feishu", request.path)
    }

    @Test fun readsTokenSourceFieldsAndDefaults() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{
            "enabled":true,"app_id":"cli_ext","domain":"https://open.feishu.cn","has_secret":true,"from_config":false,"connected":true,
            "configured":true,"secret_stored":false,"token_source":"extension",
            "token_provider":"example-tokens/lark","token_provider_name":"Example tokens",
            "token_providers":[
                {"id":"example-tokens/lark","name":"Example tokens","extension":"example-tokens"},
                {"id":"fallback/id","name":"","extension":"fallback"},
                {"id":"","name":"Ignored","extension":"bad"}
            ],
            "token_status":{"at":1765000000,"ok":false,"call":"endpoint","error":"provider refused"},
            "config_secret_ignored":true
        }"""))
        val status = api.status()
        assertTrue(status.supportsTokenSource)
        assertTrue(status.usesExtensionTokens)
        assertTrue(status.isConfigured)
        assertFalse(status.isSecretStored)
        assertEquals("example-tokens/lark", status.activeTokenProvider)
        assertEquals("Example tokens", status.activeTokenProviderName)
        assertEquals(
            listOf(
                FeishuTokenProvider("example-tokens/lark", "Example tokens", "example-tokens"),
                FeishuTokenProvider("fallback/id", "fallback/id", "fallback"),
            ),
            status.availableTokenProviders,
        )
        assertEquals(FeishuTokenStatus(1765000000L, false, "endpoint", "provider refused"), status.validTokenStatus)
        assertTrue(status.configSecretIgnored)
    }

    @Test fun savesOnlyWhatChangedAndWaitsForTheCheck() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"enabled":true}"""))
        api.update(FeishuBotUpdate(enabled = true))
        assertEquals("""{"enabled":true}""", server.takeRequest().body.readUtf8())
        server.enqueue(MockResponse().setBody("""{"app_id":"cli_b2","has_secret":true}"""))
        // An empty secret is not sent: the hub keeps the one it has.
        api.update(FeishuBotUpdate(appId = "cli_b2", appSecret = "", domain = "feishu"))
        val request = server.takeRequest()
        assertEquals("PUT", request.method)
        assertEquals("""{"app_id":"cli_b2","domain":"feishu"}""", request.body.readUtf8())
        assertEquals(listOf(null, 40L), timeouts)
    }

    @Test fun switchesAndTestsTokenSourceWithManagerScope() = withHub { server, api ->
        val scoped = api.forManager("m-work")
        server.enqueue(MockResponse().setBody("""{"app_id":"cli_ext","configured":true,"secret_stored":false,"token_source":"extension","token_provider":"ext/one","token_provider_name":"One","token_providers":[{"id":"ext/one","name":"One","extension":"ext"}],"token_status":{"at":1765000010,"ok":true,"call":"test"}}"""))
        val switched = scoped.setTokenSource(" ext/one ", appId = " cli_ext ", domain = " lark ")
        val switchReq = server.takeRequest()
        assertEquals("POST", switchReq.method)
        assertEquals("/api/v1/bots/feishu/token-source", switchReq.path)
        assertEquals("m-work", switchReq.getHeader("X-Persona-Manager"))
        assertEquals("""{"provider":"ext/one","app_id":"cli_ext","domain":"lark"}""", switchReq.body.readUtf8())
        assertTrue(switched.usesExtensionTokens)
        assertEquals("One", switched.activeTokenProviderName)

        // Blank optional fields are omitted from the request body.
        server.enqueue(MockResponse().setBody("""{"token_source":"extension","token_provider":"ext/one"}"""))
        api.setTokenSource("ext/one", appId = "   ", domain = "")
        val minimalReq = server.takeRequest()
        assertEquals("""{"provider":"ext/one"}""", minimalReq.body.readUtf8())

        // "Test again" posts an empty JSON object to /token-source/test.
        server.enqueue(MockResponse().setBody("""{"token_source":"extension","token_provider":"ext/one","token_status":{"at":1765000020,"ok":true,"call":"test"}}"""))
        val tested = scoped.testTokenSource()
        val testReq = server.takeRequest()
        assertEquals("POST", testReq.method)
        assertEquals("/api/v1/bots/feishu/token-source/test", testReq.path)
        assertEquals("m-work", testReq.getHeader("X-Persona-Manager"))
        assertEquals("""{}""", testReq.body.readUtf8())
        assertEquals(1765000020L, tested.validTokenStatus?.at)
        assertEquals(listOf(40L, 40L, 40L), timeouts)
        assertEquals(listOf("m-work", null, "m-work"), managers)
    }

    @Test fun theHubsReasonComesBack() = withHub { server, api ->
        server.enqueue(MockResponse().setResponseCode(400).setBody("""{"error":"连不上飞书开放平台：app secret invalid"}"""))
        val failure = assertThrows(HubFailure::class.java) { runBlocking { api.update(FeishuBotUpdate(appId = "cli_x", appSecret = "bad")) } }
        assertEquals(400, failure.status)
        assertTrue(failure.message.contains("app secret invalid"))

        server.enqueue(MockResponse().setResponseCode(502).setBody("""{"error":"The extension refused: this app is not set up with it"}"""))
        val tokenFailure = assertThrows(HubFailure::class.java) { runBlocking { api.setTokenSource("ext/one", "cli_x") } }
        assertEquals(502, tokenFailure.status)
        assertEquals("The extension refused: this app is not set up with it", tokenFailure.message)

        server.enqueue(MockResponse().setResponseCode(502).setBody("""{"error":"provider temporarily unavailable"}"""))
        val retestFailure = assertThrows(HubFailure::class.java) { runBlocking { api.testTokenSource() } }
        assertEquals(502, retestFailure.status)
        assertEquals("provider temporarily unavailable", retestFailure.message)
    }
}
