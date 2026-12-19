package persona.core.hub

import kotlinx.coroutines.runBlocking
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.mockwebserver.MockResponse
import org.junit.Assert.assertEquals
import org.junit.Assert.assertNull
import org.junit.Assert.assertTrue
import org.junit.Test
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.generated.ExtensionAlertPriority
import persona.core.hub.ProtocolCompatibilityMockServer as MockWebServer

/**
 * T13402-16: `ExtensionManagement.notificationCategories()` is `GET /api/v1/extensions/-/notification-categories`
 * and must answer null on an older hub's 404 or any failure, so the Android channel sync never reconciles (and never
 * deletes channels) from a failed list.
 */
class HttpExtensionManagementCategoriesTest {
    private val device = ExtensionUiContext(tz = "Asia/Shanghai", locale = "zh-Hans-CN", platform = "android", uiVersion = 12)

    private fun <T> withHub(block: suspend (MockWebServer, HttpExtensionManagement) -> T): T = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            block(server, HttpExtensionManagement({ path, method, body ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            }, device = { device }, legacy = false))
        }
    }

    @Test fun parsesTheCategoryListFromTheHubWideRoute() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"categories":[
            {"extension":"example-gateway","extension_name":"Example Gateway","id":"digest","title":"Digest",
             "priority":"P2","enabled":true,"can_disable":true},
            {"extension":"health-reminders","extension_name":"Health","id":"reminders","title":"Reminders",
             "priority":"P0","enabled":false,"can_disable":false}
        ]}"""))

        val answer = api.notificationCategories()
        val categories = requireNotNull(answer).categories
        assertEquals(2, categories.size)

        val digest = categories[0]
        assertEquals("example-gateway", digest.extension.raw)
        assertEquals("Example Gateway", digest.extensionName)
        assertEquals("digest", digest.id.raw)
        assertEquals("Digest", digest.title)
        assertEquals(ExtensionAlertPriority.P2, digest.priority)
        assertTrue(digest.enabled)
        assertTrue(digest.canDisable)

        val reminders = categories[1]
        assertEquals("health-reminders", reminders.extension.raw)
        assertEquals("reminders", reminders.id.raw)
        assertEquals(ExtensionAlertPriority.P0, reminders.priority)
        assertEquals(false, reminders.enabled)
        assertEquals(false, reminders.canDisable)

        val request = server.takeRequest()
        assertEquals("GET", request.method)
        assertEquals("/api/v1/extensions/-/notification-categories", request.path)
    }

    @Test fun emptyListDecodesAsAnEmptySuccessfulAnswer() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"categories":[]}"""))
        val answer = requireNotNull(api.notificationCategories())
        assertTrue(answer.categories.isEmpty())
        assertEquals("/api/v1/extensions/-/notification-categories", server.takeRequest().path)
    }

    @Test fun olderHub404ReturnsNull() = withHub { server, api ->
        server.enqueue(MockResponse().setResponseCode(404).setBody("""{"code":"not_found"}"""))
        assertNull(api.notificationCategories())
        assertEquals("/api/v1/extensions/-/notification-categories", server.takeRequest().path)
    }

    @Test fun serverFailureReturnsNull() = withHub { server, api ->
        server.enqueue(MockResponse().setResponseCode(500).setBody("boom"))
        assertNull(api.notificationCategories())
        assertEquals("/api/v1/extensions/-/notification-categories", server.takeRequest().path)
    }

    @Test fun malformedBodyReturnsNullInsteadOfThrowing() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"categories":"not-a-list"}"""))
        assertNull(api.notificationCategories())
    }

    // Round-1 GPT finding: the lenient JsonCodec + generated defaults turned these 2xx bodies into an authoritative
    // empty/default list, which reconciliation would use to delete every existing ext.* channel. Strict raw
    // validation must reject each as null (no-op, no deletion).
    @Test fun missingCategoriesObjectIsNotAnAuthoritativeEmptyList() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{}"""))
        assertNull(api.notificationCategories())
    }

    @Test fun nullCategoriesIsMalformedAndReturnsNull() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"categories":null}"""))
        assertNull(api.notificationCategories())
    }

    @Test fun emptyDefaultRowIsRejected() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"categories":[{}]}"""))
        assertNull(api.notificationCategories())
    }

    @Test fun rowsWithBlankOrUnsafeIdsAreRejected() = withHub { server, api ->
        val bodies = listOf(
            """{"categories":[{"extension":"","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":true,"can_disable":true}]}""",
            """{"categories":[{"extension":"ex/t","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":true,"can_disable":true}]}""",
            """{"categories":[{"extension":"example","extension_name":"E","id":"","title":"D","priority":"P1","enabled":true,"can_disable":true}]}""",
            """{"categories":[{"extension":"example","extension_name":"E","id":"a/b","title":"D","priority":"P1","enabled":true,"can_disable":true}]}""",
        )
        bodies.forEach { body ->
            server.enqueue(MockResponse().setBody(body))
            assertNull("body must be rejected: $body", api.notificationCategories())
        }
    }

    @Test fun wrongFieldTypesAndMissingRequiredFieldsRejectTheWholeList() = withHub { server, api ->
        val bodies = listOf(
            // enabled is a string, not a boolean.
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":"yes","can_disable":true}]}""",
            // can_disable is null.
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":true,"can_disable":null}]}""",
            // title missing.
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","priority":"P1","enabled":true,"can_disable":true}]}""",
            // priority is a number.
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":1,"enabled":true,"can_disable":true}]}""",
            // A non-object row.
            """{"categories":["digest"]}""",
        )
        bodies.forEach { body ->
            server.enqueue(MockResponse().setBody(body))
            assertNull("body must be rejected: $body", api.notificationCategories())
        }
    }

    @Test fun quotedTrueAndFalseBooleansAreRejectedInsteadOfDecodingAsBooleans() = withHub { server, api ->
        // Round-3 GPT finding: kotlinx-serialization 1.12's JsonPrimitive.booleanOrNull accepts the quoted
        // strings "true"/"false" (probed against the project jar), so the previous `booleanOrNull != null` check
        // let malformed 2xx rows through and the lenient codec decoded them as Boolean. Such a list could become
        // authoritative and drive deletion; every quoted boolean variant must reject the whole answer as null.
        val bodies = listOf(
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":"true","can_disable":true}]}""",
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":"false","can_disable":true}]}""",
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":true,"can_disable":"true"}]}""",
            """{"categories":[{"extension":"example","extension_name":"E","id":"digest","title":"D","priority":"P1","enabled":true,"can_disable":"false"}]}""",
        )
        bodies.forEach { body ->
            server.enqueue(MockResponse().setBody(body))
            assertNull("quoted boolean body must be rejected: $body", api.notificationCategories())
        }
    }

    @Test fun strictParserRejectsQuotedBooleansDirectly() {
        val api = HttpExtensionManagement({ _, _, _ -> throw IllegalStateException("no request") })
        assertNull(api.parseNotificationCategories("""{"categories":[{"extension":"e","extension_name":"E","id":"c","title":"C","priority":"P1","enabled":"true","can_disable":true}]}"""))
        assertNull(api.parseNotificationCategories("""{"categories":[{"extension":"e","extension_name":"E","id":"c","title":"C","priority":"P1","enabled":true,"can_disable":"false"}]}"""))
        // Real JSON booleans still parse.
        val answer = requireNotNull(api.parseNotificationCategories(
            """{"categories":[{"extension":"e","extension_name":"E","id":"c","title":"C","priority":"P1","enabled":false,"can_disable":true}]}""",
        ))
        assertEquals(false, answer.categories.single().enabled)
        assertTrue(answer.categories.single().canDisable)
    }

    @Test fun oneMalformedRowRejectsTheEntireListSoReconciliationCannotDelete() = withHub { server, api ->
        // A valid row alongside a default row: accepting the valid one and dropping the bad one would still be a
        // partial list; the safe contract is null for the whole answer.
        server.enqueue(MockResponse().setBody("""{"categories":[
            {"extension":"good-ext","extension_name":"Good","id":"good-cat","title":"Good","priority":"P1","enabled":true,"can_disable":true},
            {}
        ]}"""))
        assertNull(api.notificationCategories())
    }

    @Test fun unknownPriorityStringStillDecodesAsUnknownForForwardCompatibility() = withHub { server, api ->
        server.enqueue(MockResponse().setBody("""{"categories":[
            {"extension":"example-gateway","extension_name":"Example","id":"future","title":"Future","priority":"P9","enabled":true,"can_disable":true}
        ]}"""))
        val answer = requireNotNull(api.notificationCategories())
        assertEquals(ExtensionAlertPriority.Unknown("P9"), answer.categories.single().priority)
    }

    @Test fun strictParserRejectsTheLenientDefaultProbesDirectly() {
        val api = HttpExtensionManagement({ _, _, _ -> throw IllegalStateException("no request") })
        assertNull(api.parseNotificationCategories("""{}"""))
        assertNull(api.parseNotificationCategories("""{"categories":null}"""))
        assertNull(api.parseNotificationCategories("""{"categories":[{}]}"""))
        assertNull(api.parseNotificationCategories("not json"))
        assertTrue(requireNotNull(api.parseNotificationCategories("""{"categories":[]}""")).categories.isEmpty())
    }

    @Test fun legacyPluginBaseAlsoCallsTheReservedRouteAndTreats404AsNull() = runBlocking {
        MockWebServer().use { server ->
            val http = OkHttpClient.Builder().retryOnConnectionFailure(false).build()
            val api = HttpExtensionManagement({ path, method, body ->
                http.newCall(Request.Builder().url(server.url(path)).method(method, body).build()).execute()
            }, device = { device }, legacy = true)
            server.enqueue(MockResponse().setResponseCode(404))
            assertNull(api.notificationCategories())
            assertEquals("/api/v1/plugins/-/notification-categories", server.takeRequest().path)
        }
    }
}
