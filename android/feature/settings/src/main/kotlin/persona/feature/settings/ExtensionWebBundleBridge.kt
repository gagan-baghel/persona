package persona.feature.settings

import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.CoroutineScope
import kotlinx.coroutines.Job
import kotlinx.coroutines.cancel
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.isActive
import kotlinx.coroutines.launch
import kotlinx.serialization.json.*
import persona.core.contracts.api.*
import persona.core.contracts.generated.ExtensionCopyAction
import persona.core.contracts.generated.WebBundleLimits

internal class WebBundleGesture {
    private var last: Long? = null

    fun record(time: Long?) { last = time }

    fun consume(now: Long): Boolean {
        val time = last ?: return false
        last = null
        return now - time in 0..1000
    }
}

internal class WebBundleBridge(
    parent: CoroutineScope,
    private val api: ExtensionWebBundleApi,
    private val status: WebBundleStatus,
    private val nonce: String,
    private val copy: (ExtensionCopyAction) -> Boolean,
    private val confirm: suspend (String, Boolean) -> Boolean,
    private val biometrics: WebBundleBiometrics,
    private val reportError: (Int) -> Unit,
    private val onInvalid: () -> Unit,
) {
    private val scope = CoroutineScope(parent.coroutineContext + Job(parent.coroutineContext[Job]))
    private var sequence = 0L
    private var channel: ((String) -> Unit)? = null
    private var theme: HtmlThemeTokens? = null
    private var invalidated = false
    val gesture = WebBundleGesture()
    val ready get() = channel != null

    fun stop() {
        scope.cancel()
        channel = null
        gesture.record(null)
    }

    fun receive(raw: String, mainFrame: Boolean, now: Long, send: (String) -> Unit) {
        if (!mainFrame || !scope.isActive || raw.length > WebBundleLimits.QUERY_REQUEST_BYTES_MOST + 1024) return
        val message = runCatching { Json.parseToJsonElement(raw) as? JsonObject }.getOrNull() ?: return
        if (message["nonce"] != JsonPrimitive(nonce)) return
        val kind = (message["kind"] as? JsonPrimitive)?.content ?: return
        when (kind) {
            "ready" -> {
                if (channel != null) return
                channel = send
                theme?.let { publishTheme(it) }
                if (invalidated) invalidate()
                return
            }
            "closed" -> { stop(); onInvalid(); return }
        }
        val id = (message["id"] as? JsonPrimitive)?.longOrNull ?: return
        if (id <= sequence || channel == null) return
        sequence = id
        scope.launch {
            val value = try {
                val limit = if (kind == "query") WebBundleLimits.QUERY_REQUEST_BYTES_MOST else WebBundleLimits.ACTION_BYTES_MOST
                require(raw.encodeToByteArray().size <= limit)
                if (kind != "query") require(message["gesture"] == JsonPrimitive(true) && gesture.consume(now))
                dispatch(kind, message.getValue("name").jsonPrimitive.content, message["params"])
            } catch (cancelled: CancellationException) {
                throw cancelled
            } catch (failure: Exception) {
                if (failure is HubCodedFailure && failure.status in setOf(403, 404, 409) && failure.code != "web_bundle_copy_ref_gone") {
                    stop()
                    onInvalid()
                    return@launch
                }
                null
            }
            ensureActive()
            post {
                put("id", id)
                put("ok", value != null)
                if (value != null) put("value", value)
            }
        }
    }

    private suspend fun dispatch(kind: String, name: String, params: JsonElement?): JsonElement {
        if (kind == "copy") {
            val options = requireNotNull(params).jsonObject
            val text = options.getValue("text").jsonPrimitive
            require(text.isString && text.content.length in 1..4096)
            val sensitive = options["sensitive"]?.jsonPrimitive?.let { require(!it.isString); it.boolean }
            val seconds = options["clearAfterSeconds"]?.jsonPrimitive?.let { require(!it.isString && it.int in 5..300); it.int }
            require(copy(ExtensionCopyAction(text.content, sensitive, seconds)))
            return JsonPrimitive(true)
        }
        val binding = status.binding()
        val (extension, page, manager) = status.identity
        if (kind == "query") {
            require(name in status.queries)
            return api.queryWebBundleData(extension, page, name, WebBundleQuery(binding, params), manager).data
        }
        require(kind in setOf("action", "legacy") && name in status.actions.allowed)
        val payload = if (kind == "legacy") requireNotNull(params).jsonObject.mapValues { (_, value) ->
            require(value.jsonPrimitive.isString)
            value.jsonPrimitive.content
        } else null
        val destructive = name in status.actions.destructive
        val method = when (name) {
            in status.biometricActions -> verify(name, destructive, allowConfirmation = false)
            in status.biometricOrConfirmActions -> verify(name, destructive, allowConfirmation = true)
            else -> null
        }
        val confirmed = method != null || destructive || name in status.actions.confirm
        if (confirmed && method == null) require(confirm(name, destructive))
        scope.ensureActive()
        val request = WebBundleAction(binding, userGesture = true, confirmed = confirmed,
            params = params.takeIf { payload == null }, payload = payload, verificationMethod = method)
        val result = api.invokeWebBundleAction(extension, page, name, request, manager)
        result.protectedCopy?.let { return applyProtectedCopy(binding, it.ref) }
        return buildJsonObject {
            result.toast?.let { put("toast", it) }
            result.state?.let { put("state", it) }
            result.data?.let { put("data", it) }
        }
    }

    private suspend fun applyProtectedCopy(binding: WebBundleBinding, ref: String): JsonObject {
        scope.ensureActive()
        val (extension, page, manager) = status.identity
        return try {
            val delivery = api.consumeWebBundleCopyRef(extension, page, ref, binding, manager)
            scope.ensureActive()
            require(delivery.sensitive == true && delivery.clearAfterSeconds in 5..300 && delivery.text.encodeToByteArray().size in 1..4096)
            require(listOfNotNull(delivery.label, delivery.toast).none { delivery.text in it || ref in it })
            check(copy(delivery))
            buildJsonObject {
                put("copied", true)
                put("protectedCopyApplied", true)
                delivery.label?.let { put("label", it) }
                delivery.toast?.let { put("toast", it) }
            }
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (failure: Exception) {
            reportError(R.string.settings_ext_copy_failed)
            throw failure
        }
    }

    private suspend fun verify(name: String, destructive: Boolean, allowConfirmation: Boolean): WebBundleVerificationMethod {
        val outcome = try {
            biometrics.verify(name)
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: RuntimeException) {
            BiometricOutcome.Failed
        }
        scope.ensureActive()
        val reason = when (outcome) {
            BiometricOutcome.Verified -> return WebBundleVerificationMethod.Biometric
            BiometricOutcome.Unavailable -> {
                if (allowConfirmation) {
                    require(confirm(name, destructive))
                    return WebBundleVerificationMethod.OwnerConfirm
                }
                R.string.settings_bundle_biometric_unavailable
            }
            BiometricOutcome.Cancelled -> R.string.settings_bundle_biometric_cancelled
            BiometricOutcome.Failed -> R.string.settings_bundle_biometric_failed
        }
        reportError(reason)
        error("Verification declined")
    }

    fun updateTheme(next: HtmlThemeTokens) {
        if (theme == next) return
        theme = next
        publishTheme(next)
    }

    private fun publishTheme(next: HtmlThemeTokens) = post {
        put("kind", "theme")
        put("theme", next.toJsonObject())
    }

    fun invalidate() {
        invalidated = channel == null
        post { put("kind", "ui.invalidate") }
    }

    private fun post(body: JsonObjectBuilder.() -> Unit) {
        if (scope.isActive) channel?.invoke(buildJsonObject { put("nonce", nonce); body() }.toString())
    }
}
