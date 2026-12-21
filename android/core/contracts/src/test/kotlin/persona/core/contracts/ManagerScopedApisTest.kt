package persona.core.contracts

import kotlinx.coroutines.currentCoroutineContext
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.runBlocking
import org.junit.Assert.assertEquals
import org.junit.Test
import persona.core.contracts.api.AgentTriage
import persona.core.contracts.api.AssistantManagerChoice
import persona.core.contracts.api.ChannelManagement
import persona.core.contracts.api.ConnectorsManagement
import persona.core.contracts.api.ExtensionManagement
import persona.core.contracts.api.ExtensionUi
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.api.ExtensionUploadInput
import persona.core.contracts.api.GitHubInboxOptions
import persona.core.contracts.api.FeishuBotSettings
import persona.core.contracts.api.HubSent
import persona.core.contracts.api.LarkSyncSettings
import persona.core.contracts.api.ManagerPins
import persona.core.contracts.api.RequestManager
import persona.core.contracts.api.forManager
import persona.core.contracts.api.pinned
import java.lang.reflect.Proxy

/**
 * A settings page of the current assistant reads and writes that assistant's only (docs/assistant/managers.md "Clients"):
 * every call through a scoped API runs with its manager as the request manager, whichever method it is.
 */
class ManagerScopedApisTest {
    /** A stand-in for [type] that records, for each call, the manager its coroutine names, and answers with [answer]. */
    @Suppress("UNCHECKED_CAST")
    private fun <T> recorder(type: Class<T>, seen: MutableList<Pair<String, String?>>, answer: (String) -> Any? = { null }): T =
        Proxy.newProxyInstance(type.classLoader, arrayOf(type)) { _, method, args ->
            val continuation = args?.lastOrNull() as? kotlin.coroutines.Continuation<*>
            seen += method.name to continuation?.context?.get(RequestManager)?.id
            when (method.name) {
                "getAvailable" -> flowOf(true)
                "getConversations" -> flowOf(emptyList<Session>())
                else -> answer(method.name)
            }
        } as T

    @Test fun everyCallOfAScopedApiNamesItsManager() = runBlocking {
        val seen = mutableListOf<Pair<String, String?>>()
        // Outside, nothing is named.
        assertEquals(null, currentCoroutineContext()[RequestManager])
        recorder(AgentTriage::class.java, seen).forManager("m-2").let { runCatching { it.switches() } }
        recorder(ConnectorsManagement::class.java, seen).forManager("m-2").let { api ->
            val _ = runCatching { api.connectors() }
            val _ = runCatching { api.mailAccounts() }
            val _ = runCatching { api.larkStatus() }
            val _ = runCatching { api.deleteMailAccount("a") }
            val _ = runCatching { api.gitHubAuth() }
            val _ = runCatching { api.setGitHubAuth(null) }
            runCatching { api.setGitHubInboxOptions(GitHubInboxOptions()) }
        }
        recorder(ChannelManagement::class.java, seen).forManager("m-2").let { api -> val _ = runCatching { api.channels() }; runCatching { api.unbind("c") } }
        recorder(FeishuBotSettings::class.java, seen).forManager("m-2").let { api ->
            val _ = runCatching { api.status() }
            val _ = runCatching { api.setTokenSource("ext/p", "cli_a1", "feishu") }
            runCatching { api.testTokenSource() }
        }
        recorder(HubSent::class.java, seen).forManager("m-2").let { runCatching { it.page() } }
        assertEquals(listOf("switches", "connectors", "mailAccounts", "larkStatus", "deleteMailAccount", "gitHubAuth", "setGitHubAuth", "setGitHubInboxOptions", "channels", "unbind", "status", "setTokenSource", "testTokenSource", "page"),
            seen.map { it.first })
        assertEquals(List(seen.size) { "m-2" }, seen.map { it.second })
    }

    @Test fun theLarkBotsDailySyncNamesItsManagerToo() = runBlocking {
        val seen = mutableListOf<Pair<String, String?>>()
        val sync = recorder(LarkSyncSettings::class.java, seen)
        val bot = recorder(FeishuBotSettings::class.java, seen) { name -> if (name == "getSync") sync else null }
        val scoped = bot.forManager("m-2").sync!!
        val _ = runCatching { scoped.view() }
        val _ = runCatching { scoped.runBinding("k") }
        val _ = runCatching { scoped.finishOAuth("s", "c") }
        val _ = runCatching { scoped.oauthRedirectUri() }
        assertEquals(listOf("getSync" to null, "view" to "m-2", "runBinding" to "m-2", "finishOAuth" to "m-2", "oauthRedirectUri" to "m-2"), seen)
    }

    @Test fun pinnedExtensionManagementPinsNotificationCategoriesAndContributionWrites() = runBlocking {
        AssistantManagerChoice.choose("hub", "m-2", "assistant")
        try {
            val seen = mutableListOf<Pair<String, String?>>()
            val source = Proxy.newProxyInstance(
                ExtensionManagement::class.java.classLoader,
                arrayOf(ExtensionManagement::class.java),
            ) { _, method, args ->
                val pins = (args?.lastOrNull() as? kotlin.coroutines.Continuation<*>)?.context?.get(ManagerPins)
                when (method.name) {
                    "notificationCategories" -> {
                        seen += "list" to pins?.manager(listOf("extensions", "-", "notification-categories"), "hub")
                        null
                    }
                    "setContribution" -> {
                        seen += "put" to pins?.manager(
                            listOf("extensions", "health-reminders", "-", "contributions", "notification_categories", "hydration"),
                            "hub",
                        )
                        throw UnsupportedOperationException("recorded")
                    }
                    else -> null
                }
            } as ExtensionManagement
            val pinned = source.pinned(ManagerPins.of(listOf(listOf("extensions"), listOf("plugins")), "m-2", "hub"))
            assertEquals(null, pinned.notificationCategories())
            val _ = runCatching { pinned.setContribution("health-reminders", "notification_categories", "hydration", false) }
            assertEquals(listOf("list" to "m-2", "put" to "m-2"), seen)
        } finally {
            AssistantManagerChoice.reset()
        }
    }

    @Test fun pinnedExtensionApisForwardUploadsAndActionUploadsWithManagerPins() = runBlocking {
        AssistantManagerChoice.choose("hub", "m-4", "assistant")
        try {
            val seen = mutableListOf<Pair<String, String?>>()
            val source = Proxy.newProxyInstance(
                ExtensionManagement::class.java.classLoader,
                arrayOf(ExtensionManagement::class.java),
            ) { _, method, args ->
                val pins = (args?.lastOrNull() as? kotlin.coroutines.Continuation<*>)?.context?.get(ManagerPins)
                when (method.name) {
                    "uploadUiFiles" -> {
                        seen += "upload" to pins?.manager(listOf("extensions", "bookshelf", "-", "ui", "shelf", "uploads"), "hub")
                        listOf("up_1")
                    }
                    "uiAction" -> {
                        seen += "action" to pins?.manager(listOf("extensions", "bookshelf", "-", "ui", "shelf"), "hub")
                        ExtensionUiResult(toast = "ok")
                    }
                    else -> null
                }
            } as ExtensionManagement
            val pins = ManagerPins.of(listOf(listOf("extensions", "bookshelf")), "m-4", "hub")
            val input = listOf(ExtensionUploadInput("a.txt", 0L) { java.io.ByteArrayInputStream(ByteArray(0)) })

            val pinnedMgmt = source.pinned(pins)
            assertEquals(listOf("up_1"), pinnedMgmt.uploadUiFiles("bookshelf", "shelf", input))
            assertEquals("ok", pinnedMgmt.uiAction("bookshelf", "shelf", "import", uploads = listOf("up_1")).toast)

            val pinnedUi: ExtensionUi = (source as ExtensionUi).pinned(pins)
            assertEquals(listOf("up_1"), pinnedUi.uploadUiFiles("bookshelf", "shelf", input))
            assertEquals("ok", pinnedUi.uiAction("bookshelf", "shelf", "import", uploads = listOf("up_1")).toast)

            assertEquals(
                listOf("upload" to "m-4", "action" to "m-4", "upload" to "m-4", "action" to "m-4"),
                seen,
            )
        } finally {
            AssistantManagerChoice.reset()
        }
    }
}
