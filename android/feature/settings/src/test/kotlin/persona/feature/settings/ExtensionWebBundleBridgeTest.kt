@file:OptIn(kotlinx.coroutines.ExperimentalCoroutinesApi::class)

package persona.feature.settings

import kotlinx.coroutines.*
import kotlinx.coroutines.test.runCurrent
import kotlinx.coroutines.test.runTest
import kotlinx.serialization.json.*
import org.junit.Assert.*
import org.junit.Test
import persona.core.contracts.ExtensionUiEvent
import persona.core.contracts.WebBundleGrantRevoked
import persona.core.contracts.api.*
import persona.core.contracts.generated.*

class ExtensionWebBundleBridgeTest {
    private val place = ExtensionUiPlace("notes", "report", webBundle = ExtensionWebBundle(ExtensionWebBundleTier.Privileged, "index.html"))
    private val sent = mutableListOf<JsonObject>()
    private val copied = mutableListOf<ExtensionCopyAction>()
    private val prompts = mutableListOf<Pair<String, Boolean>>()
    private val errors = mutableListOf<Int>()
    private val verifications = mutableListOf<String>()
    private var outcome = BiometricOutcome.Unavailable
    private val biometrics = WebBundleBiometrics { name -> verifications.add(name); outcome }
    private var allowed = false
    private var sequence = 0
    private fun WebBundleBridge.ready() = receive("""{"nonce":"instance","kind":"ready"}""", true, 0) {
        sent.add(Json.parseToJsonElement(it).jsonObject)
    }
    private fun WebBundleBridge.post(kind: String, name: String, params: String = "{}", gesture: Boolean = false,
                                     main: Boolean = true, nonce: String = "instance", time: Long = 100) {
        receive("""{"nonce":"$nonce","kind":"$kind","id":${++sequence},"name":"$name","gesture":$gesture,"params":$params}""",
            main, time) { error("Only the authenticated channel can reply") }
    }

    private fun CoroutineScope.bridge(api: BundleApi, verify: WebBundleBiometrics = biometrics, copy: (ExtensionCopyAction) -> Boolean = copied::add) =
        WebBundleBridge(this, api, api.status, "instance", copy, { name, destructive -> prompts.add(name to destructive); allowed },
            verify, errors::add) { fail("Unexpected stop") }.apply { ready() }

    private fun WebBundleBridge.tap(name: String, kind: String = "action") {
        gesture.record(100)
        post(kind, name, """{"verification_method":"owner_confirm"}""", gesture = true)
    }

    private val protectedStatus = bundleStatus().let { status -> status.copy(actions = status.actions.copy(
        biometric = listOf("share"), biometricOrConfirm = listOf("delete"))) }

    @Test fun biometricOnlyNeverFallsBackEvenWithConfirmationMetadataOrGuestClaims() = runTest {
        allowed = true
        val api = BundleApi(protectedStatus)
        val bridge = backgroundScope.bridge(api)
        for (refusal in listOf(BiometricOutcome.Unavailable, BiometricOutcome.Cancelled, BiometricOutcome.Failed)) {
            outcome = refusal
            bridge.tap("share")
            runCurrent()
            assertEquals(JsonPrimitive(false), sent.last()["ok"])
        }
        assertEquals(listOf(R.string.settings_bundle_biometric_unavailable, R.string.settings_bundle_biometric_cancelled,
            R.string.settings_bundle_biometric_failed), errors)
        assertTrue(api.actions.isEmpty())
        outcome = BiometricOutcome.Verified
        bridge.tap("share", "legacy")
        runCurrent()
        assertTrue(prompts.isEmpty())
        assertEquals(List(4) { "share" }, verifications)
        assertTrue(api.actions.single().confirmed)
        assertEquals(WebBundleVerificationMethod.Biometric, api.actions.single().verificationMethod)
    }

    @Test fun onlyUnavailableBiometricsAllowExplicitOwnerConfirmation() = runTest {
        val api = BundleApi(protectedStatus)
        val bridge = backgroundScope.bridge(api)
        for (attempt in listOf(BiometricOutcome.Cancelled, BiometricOutcome.Failed, BiometricOutcome.Verified)) {
            outcome = attempt
            bridge.tap("delete")
            runCurrent()
        }
        assertTrue(prompts.isEmpty())
        assertTrue(api.actions.single().confirmed)
        assertEquals(WebBundleVerificationMethod.Biometric, api.actions.single().verificationMethod)
        outcome = BiometricOutcome.Unavailable
        bridge.tap("delete")
        runCurrent()
        assertEquals(1, api.actions.size)
        allowed = true
        bridge.tap("delete")
        runCurrent()
        assertEquals(listOf("delete" to true, "delete" to true), prompts)
        assertTrue(api.actions.last().confirmed)
        assertEquals(WebBundleVerificationMethod.OwnerConfirm, api.actions.last().verificationMethod)
        bridge.tap("save")
        runCurrent()
        assertFalse(api.actions.last().confirmed)
        assertNull(api.actions.last().verificationMethod)
        assertEquals(5, verifications.size)
    }

    private open class CopyApi : BundleApi() {
        var delivery = ExtensionCopyAction("private value", true, 10, "Code", "Copied")
        val consumed = mutableListOf<Pair<String, WebBundleBinding>>()
        override suspend fun invokeWebBundleAction(extensionId: String, pageId: String, action: String, req: WebBundleAction, manager: String?) =
            WebBundleResult("discard", "private value", JsonPrimitive("opaque"), WebBundleProtectedCopyRef("opaque", "later", 10))

        override suspend fun consumeWebBundleCopyRef(extensionId: String, pageId: String, ref: String, binding: WebBundleBinding, manager: String?): ExtensionCopyAction {
            assertEquals(listOf("notes", "report", "work"), listOf(extensionId, pageId, manager))
            consumed.add(ref to binding)
            return delivery
        }
    }

    @Test fun protectedCopyIsConsumedOnceByTheHostAndOnlyTheReceiptReachesThePage() = runTest {
        val api = CopyApi()
        val bridge = backgroundScope.bridge(api)
        bridge.tap("save")
        runCurrent()
        assertEquals(listOf("opaque" to api.status.binding()), api.consumed)
        assertEquals(listOf(api.delivery), copied)
        assertEquals(Json.parseToJsonElement("""{"copied":true,"protectedCopyApplied":true,"label":"Code","toast":"Copied"}"""), sent.single()["value"])
        assertFalse(sent.toString().contains("private value") || sent.toString().contains("opaque"))
    }

    @Test fun failedWriteInvalidDeliveryAndFailedConsumptionNeverReportSuccess() = runTest {
        val api = CopyApi()
        val bridge = backgroundScope.bridge(api) { copied.add(it); false }
        val valid = api.delivery
        for (delivery in listOf(valid, valid.copy(sensitive = false), valid.copy(clearAfterSeconds = 0),
            valid.copy(text = "é".repeat(2049)), valid.copy(text = ""), valid.copy(label = "opaque"), valid.copy(toast = valid.text))) {
            api.delivery = delivery
            bridge.tap("save")
            runCurrent()
        }
        val broken = object : CopyApi() {
            override suspend fun consumeWebBundleCopyRef(extensionId: String, pageId: String, ref: String, binding: WebBundleBinding, manager: String?) =
                throw object : RuntimeException("private value $ref"), HubCodedFailure {
                    override val status = 404
                    override val code = "web_bundle_copy_ref_gone"
                }
        }
        backgroundScope.bridge(broken).tap("save")
        runCurrent()
        assertEquals(listOf(valid), copied)
        assertEquals(8, sent.size)
        assertEquals(List(8) { R.string.settings_ext_copy_failed }, errors)
        assertTrue(sent.all { it["ok"] == JsonPrimitive(false) && "value" !in it })
        assertFalse(sent.toString().contains("private value") || sent.toString().contains("opaque"))
    }

    @Test fun stoppingCancelsBiometricsAndConsumptionWithoutWritingOrReplying() = runTest {
        val api = BundleApi(protectedStatus)
        val pending = CompletableDeferred<Unit>()
        val bridge = backgroundScope.bridge(api, WebBundleBiometrics {
            try { awaitCancellation() } finally { pending.complete(Unit) }
        })
        bridge.tap("share")
        runCurrent()
        bridge.stop()
        runCurrent()
        assertTrue(pending.isCompleted && api.actions.isEmpty())
        val consuming = CompletableDeferred<Unit>()
        val slow = object : CopyApi() {
            override suspend fun consumeWebBundleCopyRef(extensionId: String, pageId: String, ref: String, binding: WebBundleBinding, manager: String?): ExtensionCopyAction {
                try { awaitCancellation() } finally { consuming.complete(Unit) }
            }
        }
        val second = backgroundScope.bridge(slow)
        second.tap("save")
        runCurrent()
        second.stop()
        runCurrent()
        assertTrue(consuming.isCompleted && sent.isEmpty() && copied.isEmpty() && errors.isEmpty())
    }

    @Test fun queriesNeedAnExactGrantNotATapAndStaticPagesNeverReachTheApi() = runTest {
        val api = BundleApi()
        val bridge = backgroundScope.bridge(api)
        val input = """{"filter":[1,true,null]}"""
        bridge.post("query", "notes.list", input, main = false)
        bridge.post("query", "notes.list", input, nonce = "expired")
        bridge.post("query", "notes.list.other")
        bridge.post("query", "notes.list", input)
        sequence--
        bridge.post("query", "notes.list", input)
        runCurrent()
        assertEquals(1, api.queries.size)
        assertEquals(2, sent.size)
        assertEquals(JsonPrimitive(false), sent.first()["ok"])
        assertEquals(JsonPrimitive("instance"), sent.last()["nonce"])
        assertEquals(Json.parseToJsonElement(input), sent.last()["value"])
        val static = BundleApi(api.status.copy(tier = ExtensionWebBundleTier.Static))
        val restricted = backgroundScope.bridge(static)
        restricted.post("query", "notes.list")
        restricted.gesture.record(100)
        restricted.post("action", "save", gesture = true)
        runCurrent()
        assertTrue(static.queries.isEmpty() && static.actions.isEmpty())
        assertTrue(sent.takeLast(2).all { it["ok"] == JsonPrimitive(false) })
    }

    @Test fun gestureIsNativeFreshAndSingleUseAndConfirmationCannotComeFromGuestData() = runTest {
        val api = BundleApi()
        val bridge = backgroundScope.bridge(api)
        bridge.post("action", "save", gesture = true)
        runCurrent()
        bridge.gesture.record(100)
        bridge.post("action", "save", gesture = true, time = 2000)
        runCurrent()
        bridge.gesture.record(100)
        bridge.post("action", "share", """{"confirmed":true}""", true)
        bridge.post("action", "save", gesture = true)
        runCurrent()
        assertEquals(listOf("share" to false), prompts)
        assertTrue(api.actions.isEmpty())
        allowed = true
        bridge.gesture.record(100)
        bridge.post("action", "delete", """{"ids":[1,2]}""", true)
        runCurrent()
        assertEquals("delete" to true, prompts.last())
        assertTrue(api.actions.single().confirmed)
        assertEquals(api.actions.single().params, sent.last().getValue("value").jsonObject["data"])
        bridge.gesture.record(100)
        bridge.post("legacy", "save", """{"field":"note"}""", true)
        runCurrent()
        assertEquals(mapOf("field" to "note"), api.actions.last().payload)
        assertNull(api.actions.last().params)
        bridge.gesture.record(100)
        bridge.post("action", "admin", gesture = true)
        runCurrent()
        assertEquals(2, api.actions.size)
    }

    @Test fun sensitiveCopyAndUtf8LimitsApplyBeforeDispatch() = runTest {
        val api = BundleApi()
        val bridge = backgroundScope.bridge(api)
        val options = """{"text":"temporary","sensitive":true,"clearAfterSeconds":10}"""
        bridge.post("copy", "", options, true)
        runCurrent()
        bridge.gesture.record(100)
        bridge.post("copy", "", options.replace("10", "1"), true)
        runCurrent()
        bridge.gesture.record(100)
        bridge.post("copy", "", options, true)
        runCurrent()
        assertEquals(listOf(ExtensionCopyAction("temporary", true, 10)), copied)
        bridge.post("query", "notes.list", JsonPrimitive("é".repeat(32768)).toString())
        bridge.gesture.record(100)
        bridge.post("action", "save", JsonPrimitive("é".repeat(8192)).toString(), true)
        runCurrent()
        assertTrue(api.actions.isEmpty() && api.queries.isEmpty())
        assertTrue(sent.takeLast(2).all { it["ok"] == JsonPrimitive(false) })
    }

    @Test fun stoppingDuringPayloadLoadCannotMountALateDocument() = runTest {
        val cancelled = CompletableDeferred<Unit>()
        val page = WebBundlePage(backgroundScope, BundleApi(), place, "work", {
            try { awaitCancellation() } finally { cancelled.complete(Unit) }
        }, copied::add, biometrics, errors::add)
        page.refresh()
        runCurrent()
        assertTrue(page.status!!.enabled)
        page.decide(false)
        runCurrent()
        assertTrue(cancelled.isCompleted)
        assertTrue(page.status!!.revoked)
        assertNull(page.run)
    }

    @Test fun revocationCancelsInFlightWorkAndDismissesNativeConfirmation() = runTest {
        val cancelled = CompletableDeferred<Unit>()
        val api = object : BundleApi() {
            override suspend fun queryWebBundleData(extensionId: String, pageId: String, query: String, req: WebBundleQuery, manager: String?): ExtensionUIQueryResult {
                try { awaitCancellation() } finally { cancelled.complete(Unit) }
            }
        }
        val page = WebBundlePage(backgroundScope, api, place, "work", { ExtensionWebBundleDocument("", emptySet(), "instance") }, copied::add, biometrics, errors::add)
        page.refresh()
        runCurrent()
        val bridge = requireNotNull(page.run).bridge
        bridge.ready()
        bridge.post("query", "notes.list")
        bridge.gesture.record(100)
        bridge.post("action", "delete", gesture = true)
        runCurrent()
        val prompt = requireNotNull(page.confirmation)
        page.revoked(WebBundleGrantRevoked("other", "grant"))
        assertNotNull(page.run)
        page.revoked(WebBundleGrantRevoked("work", "grant"))
        assertNull(page.run)
        assertNull(page.confirmation)
        prompt.answer.complete(true)
        runCurrent()
        assertTrue(cancelled.isCompleted && api.actions.isEmpty() && sent.isEmpty())
        page.refresh()
        runCurrent()
        assertNull(page.run)
        assertTrue(page.status!!.revoked)
    }

    @Test fun authorizationPrecedesLoadAndOnlyAuthorityChangesReplaceTheDocument() = runTest {
        val api = BundleApi(bundleStatus().copy(grant = null, state = WebBundleState.Pending))
        var loads = 0
        val page = WebBundlePage(backgroundScope, api, place, "work", {
            loads++
            ExtensionWebBundleDocument("", emptySet(), "instance")
        }, copied::add, biometrics, errors::add)
        page.refresh()
        runCurrent()
        assertEquals(0, loads)
        page.decide(true)
        runCurrent()
        api.status = bundleStatus()
        val bridge = requireNotNull(page.run).bridge
        bridge.ready()
        val tokens = HtmlThemeTokens.RequiredVariables.associateWith { "test" }
        bridge.updateTheme(HtmlThemeTokens(true, "dark", tokens))
        assertEquals(25, sent.last().getValue("theme").jsonObject.getValue("tokens").jsonObject.size)
        page.invalidate(ExtensionUiEvent("notes", "report", invalidate = true, manager = "work"))
        runCurrent()
        assertEquals(JsonPrimitive("ui.invalidate"), sent.last()["kind"])
        assertSame(bridge, page.run?.bridge)
        api.status = api.status.copy(digest = "new", grant = api.status.grant!!.copy(digest = "new", id = "new"))
        page.refresh()
        runCurrent()
        assertNotSame(bridge, page.run?.bridge)
        assertEquals(2, loads)
        bridge.post("query", "notes.list")
        page.decide(false)
        assertNull(page.run)
        runCurrent()
        assertTrue(api.queries.isEmpty() && page.status!!.revoked)
    }
}
