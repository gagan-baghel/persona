package persona.core.hub


import persona.core.contracts.JsonCodec
import persona.core.contracts.api.SUBSCRIPTIONS_UI
import persona.core.contracts.api.SubscriptionSummaryLine
import persona.core.contracts.api.HubExtension
import persona.core.contracts.api.ExtensionCatalog
import persona.core.contracts.api.ExtensionConfigRejected
import persona.core.contracts.api.ExtensionSettingsMoved
import persona.core.contracts.api.ExtensionDependent
import persona.core.contracts.api.ExtensionHasDependents
import persona.core.contracts.api.ExtensionFailedMember
import persona.core.contracts.api.ExtensionPartialUninstall
import persona.core.contracts.api.ExtensionRemoval
import persona.core.contracts.api.ExtensionDetail
import persona.core.contracts.api.ExtensionListing
import persona.core.contracts.api.ExtensionManagement
import persona.core.contracts.api.ExtensionMarket
import persona.core.contracts.api.ExtensionOperation
import persona.core.contracts.api.ExtensionAuth
import persona.core.contracts.api.BindPrompt
import persona.core.contracts.api.ExtensionPreview
import persona.core.contracts.api.ExtensionUi
import persona.core.contracts.api.ExtensionUiContext
import persona.core.contracts.api.ExtensionUiForbidden
import persona.core.contracts.api.ExtensionImageExpired
import persona.core.contracts.api.ExtensionUiNotFound
import persona.core.contracts.api.ExtensionUiPlace
import persona.core.contracts.api.ExtensionUiResult
import persona.core.contracts.api.ExtensionUiUnsupported
import persona.core.contracts.api.ExtensionUploadInput
import persona.core.contracts.api.ExtensionUploadProgress
import persona.core.contracts.api.ExtensionView
import persona.core.contracts.api.ExtensionQuickPrompt
import persona.core.contracts.api.ExtensionTheme
import persona.core.contracts.api.ExtensionTriageTemplate
import persona.core.contracts.generated.ExtensionAlertCategories
import kotlinx.serialization.KSerializer
import kotlinx.coroutines.CancellationException
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.Job
import kotlinx.coroutines.NonCancellable
import kotlinx.coroutines.ensureActive
import kotlinx.coroutines.flow.Flow
import kotlinx.coroutines.flow.flowOf
import kotlinx.coroutines.flow.map
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeoutOrNull
import kotlinx.serialization.SerializationException
import kotlinx.serialization.builtins.ListSerializer
import kotlinx.serialization.json.JsonArray
import kotlinx.serialization.json.JsonElement
import kotlinx.serialization.json.JsonObject
import kotlinx.serialization.json.JsonPrimitive
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.contentOrNull
import kotlinx.serialization.json.intOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.put
import kotlinx.serialization.json.putJsonObject
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.RequestBody
import okhttp3.RequestBody.Companion.toRequestBody
import okhttp3.Response
import okio.BufferedSink
import java.io.IOException
import kotlin.coroutines.coroutineContext

/**
 * Settings › Extensions over the pairing's connection (docs/extensions/extensions.md "Hub API"). The hub's own routes are under the
 * reserved `-` segment of an extension (`/api/v1/extensions/{id}/-/…`); everything else there goes to the extension. The hub-wide
 * ones (markets, the catalog, where extensions draw) are under `/api/v1/extensions/-/…`.
 *
 * A hub from before #1844 has these routes only under their old name, `/api/v1/plugins/…`, and answers with the old keys
 * (`plugins`, `plugin`, `plugin_name`): [legacy] is that hub (its hello has no `extensions` feature). The types read both.
 */
class HttpExtensionManagement internal constructor(
    private val request: suspend (String, String, RequestBody?, Long?, Long?) -> Response,
    override val available: Flow<Boolean> = flowOf(true),
    /** The app's side of every view's context: time zone, language, platform, UI version (read on each call). */
    private val device: () -> ExtensionUiContext = { deviceContext() },
    /** The hub answers only under `/api/v1/plugins` (before #1844). */
    private val legacy: Boolean = false,
    private val streamConnection: OkHttpHubConnection? = null,
    private val iconBase: () -> String? = { streamConnection?.route?.value?.endpoint?.url },
    private val webBundleCapable: Boolean = false,
    private val discover: (suspend (String, Map<String, String>) -> Response)? = null,
) : ExtensionManagement {
    internal constructor(
        request: suspend (String, String, RequestBody?, Long?) -> Response,
        available: Flow<Boolean> = flowOf(true),
        device: () -> ExtensionUiContext = { deviceContext() },
        legacy: Boolean = false,
        streamConnection: OkHttpHubConnection? = null,
        iconBase: () -> String? = { streamConnection?.route?.value?.endpoint?.url },
        webBundleCapable: Boolean = false,
        discover: (suspend (String, Map<String, String>) -> Response)? = null,
    ) : this({ path, method, body, readTimeout, _ -> request(path, method, body, readTimeout) }, available, device, legacy,
        streamConnection, iconBase, webBundleCapable, discover)

    internal constructor(
        request: suspend (String, String, RequestBody?) -> Response,
        available: Flow<Boolean> = flowOf(true),
        device: () -> ExtensionUiContext = { deviceContext() },
        legacy: Boolean = false,
        streamConnection: OkHttpHubConnection? = null,
        iconBase: () -> String? = { streamConnection?.route?.value?.endpoint?.url },
    ) : this({ path, method, body, _, _ -> request(path, method, body) }, available, device, legacy, streamConnection, iconBase)

    override val nativeStream = streamConnection?.let { connection ->
        extensionStreamBindings(connection) { "paired" to "primary" }
    } ?: flowOf(null)
    override val webBundles: Flow<persona.core.contracts.api.ExtensionWebBundleApi?> = if (webBundleCapable && !legacy && streamConnection != null) {
        streamConnection.state.map { state ->
            if (state == persona.core.contracts.api.ConnectionState.Online) HttpExtensionWebBundleApi(streamConnection) else null
        }
    } else flowOf(null)

    constructor(connection: OkHttpHubConnection, available: Flow<Boolean>, legacy: Boolean = false, webBundleCapable: Boolean = false) : this(
        request = { path, method, body, readTimeout, writeTimeout ->
            connection.request(
                path = path,
                method = method,
                body = body,
                buffered = !persona.core.contracts.api.ExtensionIconPath.matches(path),
                readTimeoutSeconds = readTimeout,
                writeTimeoutSeconds = writeTimeout,
            )
        },
        available = available,
        legacy = legacy,
        streamConnection = connection,
        webBundleCapable = webBundleCapable,
        discover = { path, headers -> connection.request(path, headers = headers) },
    )

    private val base = if (legacy) "api/v1/plugins" else "api/v1/extensions"

    override suspend fun extensions(): List<HubExtension> = listing().extensions

    override suspend fun listing(): ExtensionListing {
        val body = parse(call(path(), "GET")) as? JsonObject ?: throw HubFailure(HubError.Protocol)
        val list = body[if (legacy) "plugins" else "extensions"] as? JsonArray ?: throw HubFailure(HubError.Protocol)
        fun flag(name: String) = (body[name] as? JsonPrimitive)?.booleanOrNull == true
        val extensions = decode { JsonCodec.decodeFromJsonElement(ListSerializer(HubExtension.serializer()), list) }
        return ExtensionListing(extensions, canInstall = flag("can_install"), markets = flag("markets"))
    }

    override suspend fun extension(id: String) = detail(call(withEntryLists(path(id, "-", "")), "GET"))

    override fun adminNetworkUrl(id: String): String? = iconBase()?.toHttpUrlOrNull()?.newBuilder()
        ?.addPathSegments("admin/extensions")
        ?.query(null)
        ?.addEncodedQueryParameter("extension", java.net.URLEncoder.encode(id, "UTF-8").replace("+", "%20"))
        ?.fragment("network")
        ?.build()?.toString()

    override suspend fun setEnabled(id: String, enabled: Boolean, cascade: Boolean) =
        detail(call(withEntryLists(path(id, "-", "enabled")), "PUT", buildJsonObject { put("enabled", enabled); if (cascade) put("cascade", true) }))

    override suspend fun setContribution(id: String, point: String, contribution: String, enabled: Boolean) =
        detail(call(withEntryLists(path(id, "-", "contributions", point.also { require(it.matches(ContributionPoint)) }, id(contribution))),
            "PUT", buildJsonObject { put("enabled", enabled) }))

    override suspend fun quickPrompts() = declared("prompts", "prompts", ExtensionQuickPrompt.serializer())
    override suspend fun themes() = declared("themes", "themes", ExtensionTheme.serializer())
    override suspend fun triageTemplates() = declared("triage-templates", "templates", ExtensionTriageTemplate.serializer())

    private suspend fun <T> declared(route: String, key: String, serializer: KSerializer<T>): List<T> = try {
        val list = (parse(call(hubPath(route), "GET")) as? JsonObject)?.get(key) as? JsonArray
            ?: throw HubFailure(HubError.Protocol)
        decode { JsonCodec.decodeFromJsonElement(ListSerializer(serializer), list) }
    } catch (failure: HubFailure) {
        if (failure.status == 404) emptyList() else throw failure
    }

    override suspend fun setConfig(id: String, config: JsonObject) = setConfig(id, config, expectedRevision = null)

    override suspend fun setConfig(id: String, config: JsonObject, expectedRevision: String?) =
        detail(call(withEntryLists(path(id, "-", "config")), "PUT", configPutBody(config, expectedRevision)))

    override suspend fun setConfigPreservingEntries(id: String, config: JsonObject) =
        setConfigPreservingEntries(id, config, expectedRevision = null)

    override suspend fun setConfigPreservingEntries(id: String, config: JsonObject, expectedRevision: String?) =
        detail(call("${withEntryLists(path(id, "-", "config"))}&preserve_entries=1", "PUT", configPutBody(config, expectedRevision)))

    private fun configPutBody(config: JsonObject, expectedRevision: String?): JsonObject = buildJsonObject {
        put("config", config)
        expectedRevision?.trim()?.takeIf { it.isNotEmpty() }?.let { put("expected_revision", it) }
    }

    override suspend fun setSecret(id: String, name: String, value: String) =
        detail(call(withEntryLists(path(id, "-", "secrets", secret(name))), "PUT", buildJsonObject { put("value", value) }))

    override suspend fun setSecretReference(id: String, name: String, reference: String) =
        detail(call(withEntryLists(path(id, "-", "secrets", secret(name))), "PUT", buildJsonObject { put("reference", reference) }))

    override suspend fun clearSecret(id: String, name: String) =
        detail(call(withEntryLists(path(id, "-", "secrets", secret(name))), "DELETE"))

    override suspend fun removeHandoffRule(id: String, rule: String) =
        detail(call(withEntryLists(path(id, "-", "handoff-rules", this@HttpExtensionManagement.id(rule))), "DELETE"))

    // ---- declarative UI (docs/extensions/extensions.md "Declarative UI")

    override suspend fun uiPlaces(placement: String, launcher: String?, machine: String?): List<ExtensionUiPlace> {
        // No placement: every slot but launcher sections (docs/extensions/extensions.md "UI slots").
        val url = hubUrl("ui").apply {
            placement.takeIf { it.isNotEmpty() }?.let { addQueryParameter("placement", it) }
            launcher?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("launcher", it) }
            machine?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("machine", it) }
        }.build()
        val path = url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")
        val headers = buildMap {
            put("X-Persona-UI-Platform", "android")
            if (webBundleCapable && !legacy) put("X-Persona-UI-Capabilities", "web_bundle")
        }
        val raw = discover?.invoke(path, headers)?.use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string() ?: throw HubFailure(HubError.Protocol)
        } ?: call(path, "GET")
        val list = (parse(raw) as? JsonObject)?.get("ui") as? JsonArray
            ?: throw HubFailure(HubError.Protocol)
        return decode { JsonCodec.decodeFromJsonElement(ListSerializer(ExtensionUiPlace.serializer()), list) }
    }

    override suspend fun renderUi(extension: String, ui: String, context: ExtensionUiContext?, state: String?): ExtensionView {
        val body = parse(uiCall(extension, ui, uiBody(extension, ui, context, state, null, null))) as? JsonObject ?: throw HubFailure(HubError.Protocol)
        val view = body["view"] as? JsonObject ?: throw HubFailure(HubError.Protocol)
        return decode { JsonCodec.decodeFromJsonElement(ExtensionView.serializer(), view) }
    }

    override suspend fun uiAction(
        extension: String, ui: String, action: String, context: ExtensionUiContext?, state: String?, values: Map<String, String>?,
    ): ExtensionUiResult = uiAction(extension, ui, action, context, state, values, uploads = null)

    override suspend fun uiAction(
        extension: String, ui: String, action: String, context: ExtensionUiContext?, state: String?, values: Map<String, String>?,
        uploads: List<String>?,
    ): ExtensionUiResult = read(uiCall(extension, ui, uiBody(extension, ui, context, state, action, values, uploads)), ExtensionUiResult.serializer())

    /**
     * Streams user-picked [files] to the manager in chunks bounded by the server's `chunk_bytes`
     * (`docs/extensions/extensions.md` "Files from the user", #29546). A hub that accepts uploads always serves
     * `/api/v1/extensions/{id}/-`, regardless of legacy feature flags. Bytes are streamed through a fixed 64 KiB
     * buffer and never loaded whole into memory; on failure or cancellation any started uploads are deleted.
     */
    override suspend fun uploadUiFiles(
        extension: String,
        ui: String,
        files: List<ExtensionUploadInput>,
        onProgress: (ExtensionUploadProgress) -> Unit,
    ): List<String> {
        require(extension.matches(ExtensionId)) { "Invalid extension id" }
        require(ui.matches(ExtensionId)) { "Invalid id" }
        if (files.isEmpty()) return emptyList()
        return withContext(Dispatchers.IO) {
            val totalBytes = files.sumOf { it.size.coerceAtLeast(0L) }
            val createdIds = mutableListOf<String>()
            var sentBytes = 0L
            try {
                for ((index, file) in files.withIndex()) {
                    ensureActive()
                    require(file.size >= 0L) { "Upload file size must be non-negative" }
                    onProgress(ExtensionUploadProgress(file.name, index, files.size, sentBytes, totalBytes))
                    val startedBody = parse(
                        call(
                            path = uploadPath(extension, "-", "ui", ui, "uploads"),
                            method = "POST",
                            body = buildJsonObject {
                                put("name", file.name)
                                put("size", file.size)
                            },
                            readTimeoutSeconds = UI_READ_TIMEOUT_SECONDS,
                        ),
                    ) as? JsonObject ?: throw HubFailure(HubError.Protocol)
                    val uploadId = startedBody.stringField("id")?.takeIf { UploadId.matches(it) }
                        ?: throw HubFailure(HubError.Protocol)
                    createdIds += uploadId
                    val chunkBytes = maxOf((startedBody["chunk_bytes"] as? JsonPrimitive)?.intOrNull ?: 0, MIN_UPLOAD_CHUNK_BYTES)
                    if (file.size > 0L) {
                        file.openInput().use { input ->
                            var offset = 0L
                            while (offset < file.size) {
                                ensureActive()
                                val chunkLen = minOf(chunkBytes.toLong(), file.size - offset)
                                val chunkStartSent = sentBytes
                                val job = coroutineContext[Job]
                                val body = object : RequestBody() {
                                    override fun contentType() = octetStream
                                    override fun contentLength(): Long = chunkLen
                                    override fun isOneShot(): Boolean = true
                                    override fun writeTo(sink: BufferedSink) {
                                        val buffer = ByteArray(UPLOAD_STREAM_BUFFER_BYTES)
                                        var written = 0L
                                        while (written < chunkLen) {
                                            if (job != null && !job.isActive) throw IOException("Upload cancelled")
                                            val toRead = minOf(chunkLen - written, buffer.size.toLong()).toInt()
                                            val read = input.read(buffer, 0, toRead)
                                            if (read < 0) throw IOException("Unexpected end of file before declared size")
                                            if (read == 0) continue
                                            sink.write(buffer, 0, read)
                                            written += read
                                            onProgress(
                                                ExtensionUploadProgress(
                                                    fileName = file.name,
                                                    fileIndex = index,
                                                    fileCount = files.size,
                                                    sentBytes = (chunkStartSent + written).coerceAtMost(totalBytes),
                                                    totalBytes = totalBytes,
                                                ),
                                            )
                                        }
                                    }
                                }
                                val chunkPath = "${uploadPath(extension, "-", "uploads", uploadId)}?offset=$offset"
                                request(chunkPath, "PUT", body, UPLOAD_CHUNK_TIMEOUT_SECONDS, UPLOAD_CHUNK_TIMEOUT_SECONDS).use { response ->
                                    if (!response.isSuccessful) throw HubFailure.from(response)
                                    val raw = response.body?.string().orEmpty()
                                    if (raw.isNotBlank()) parse(raw)
                                }
                                offset += chunkLen
                                sentBytes = (chunkStartSent + chunkLen).coerceAtMost(totalBytes)
                                onProgress(ExtensionUploadProgress(file.name, index, files.size, sentBytes, totalBytes))
                            }
                        }
                    }
                }
                createdIds.toList()
            } catch (failure: Throwable) {
                if (createdIds.isNotEmpty()) {
                    withContext(NonCancellable + Dispatchers.IO) {
                        withTimeoutOrNull(UPLOAD_CLEANUP_TIMEOUT_MILLIS) {
                            for (uploadId in createdIds) {
                                val _ = runCatching {
                                    request(uploadPath(extension, "-", "uploads", uploadId), "DELETE", null, null, null).close()
                                }
                            }
                        }
                    }
                }
                throw failure
            }
        }
    }

    /** Resolve only an exact icon route on the current connection, retaining its raw path for validation. */
    override fun iconPath(value: String): String? {
        if (persona.core.contracts.api.ExtensionIconPath.matches(value)) return value
        // URI keeps raw dot/percent segments intact. Do not authorize a URL after normalization.
        return runCatching {
            val target = java.net.URI(value)
            val base = java.net.URI(iconBase() ?: return null)
            fun port(uri: java.net.URI) = if (uri.port != -1) uri.port else if (uri.scheme == "https") 443 else 80
            if (target.scheme !in setOf("https", "http") || target.scheme != base.scheme || target.host == null ||
                !target.host.equals(base.host, ignoreCase = true) || port(target) != port(base) ||
                target.rawUserInfo != null || target.rawFragment != null) return null
            val prefix = base.rawPath.orEmpty().trimEnd('/')
            val raw = target.rawPath.orEmpty() + (target.rawQuery?.let { "?$it" } ?: "")
            if (!raw.startsWith("$prefix/api/v1/")) return null
            raw.removePrefix(prefix).takeIf(persona.core.contracts.api.ExtensionIconPath::matches)
        }.getOrNull()
    }

    /** Catalog icons have their own allowlist; the signed ui.image route stays unchanged. */
    override suspend fun icon(path: String): ByteArray = kotlinx.coroutines.withContext(kotlinx.coroutines.Dispatchers.IO) {
        require(persona.core.contracts.api.ExtensionIconPath.matches(path)) { "Invalid extension icon path" }
        request(path, "GET", null, null, null).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            val type = response.header("Content-Type").orEmpty().substringBefore(';').trim().lowercase()
            if (type != "image/png") throw HubFailure(HubError.Protocol)
            val body = response.body ?: throw HubFailure(HubError.Protocol)
            if (body.contentLength() > MaxIconBytes) throw HubFailure(HubError.Protocol)
            body.source().use { source ->
                source.request(MaxIconBytes + 1L)
                if (source.buffer.size > MaxIconBytes) throw HubFailure(HubError.Protocol)
                source.buffer.readByteArray().takeIf { it.isNotEmpty() } ?: throw HubFailure(HubError.Protocol)
            }
        }
    }

    /**
     * A picture the extension serves (UI version 6) at the path the hub signed for it. Only a path of the hub's own image
     * route is asked for (the device's credentials go to the hub and nowhere else); only a PNG, JPEG, WebP or GIF of at
     * most [MaxImageBytes] is taken. 410: the signature has expired, the page is to be drawn again.
     */
    override suspend fun uiImage(path: String): ByteArray {
        require(isImagePath(path)) { "Invalid image path" }
        return try {
            request(path, "GET", null, null, null).use { response ->
                if (!response.isSuccessful) throw HubFailure.from(response)
                val type = response.header("Content-Type").orEmpty().substringBefore(';').trim().lowercase()
                if (type !in ImageTypes) throw HubFailure(HubError.Protocol)
                val body = response.body ?: throw HubFailure(HubError.Protocol)
                if (body.contentLength() > MaxImageBytes) throw HubFailure(HubError.Protocol)
                val bytes = body.source().use { source ->
                    // read at most one byte past the limit, so a body without a length cannot run away
                    source.request(MaxImageBytes + 1L)
                    if (source.buffer.size > MaxImageBytes) throw HubFailure(HubError.Protocol)
                    source.buffer.readByteArray()
                }
                bytes.takeIf { it.isNotEmpty() } ?: throw HubFailure(HubError.Protocol)
            }
        } catch (failure: HubFailure) {
            if (failure.status == 410) throw ExtensionImageExpired()
            throw failure
        }
    }

    /**
     * Every call says where and for whom it draws (docs/extensions/extensions.md "UI slots" "Context"): the caller's launcher, machine,
     * inbox item and size, and this app's time zone, language, platform and UI version ([UI_VERSION]). An older hub
     * ignores what it does not know, and takes the lower of its version and the app's.
     */
    private fun uiBody(
        extension: String, ui: String, context: ExtensionUiContext?, state: String?, action: String?,
        values: Map<String, String>?, uploads: List<String>? = null,
    ) = buildJsonObject {
        val app = device()
        putJsonObject("context") {
            context?.launcher?.takeIf { it.isNotEmpty() }?.let { put("launcher", it) }
            context?.machine?.takeIf { it.isNotEmpty() }?.let { put("machine", it) }
            context?.item?.takeIf { it.isNotEmpty() }?.let { put("item", it) }
            context?.size?.takeIf { it.isNotEmpty() }?.let { put("size", it) }
            (context?.tz ?: app.tz)?.takeIf { it.isNotEmpty() }?.let { put("tz", it) }
            (context?.locale ?: app.locale)?.takeIf { it.isNotEmpty() }?.let { put("locale", it) }
            (context?.platform ?: app.platform)?.takeIf { it.isNotEmpty() }?.let { put("platform", it) }
            (context?.uiVersion ?: app.uiVersion)?.let { put("ui_version", it) }
            context?.conversation?.presentations(extension, ui)?.let { names ->
                put("conversation_presentations", JsonArray(names.map { JsonPrimitive(it) }))
            }
            val unsupported = (app.unsupported.orEmpty() + context?.unsupported.orEmpty()).distinct()
            if (unsupported.isNotEmpty()) put("unsupported", JsonArray(unsupported.map { JsonPrimitive(it) }))
            // Inbox Sources (#5278, #5661): the key itself, even "", says this app opens Set Up with ….
            // Only those pages set it. Empty is not dropped: without the key the pages leave the row out.
            context?.assistant?.let { put("assistant", it) }
        }
        state?.takeIf { it.isNotEmpty() }?.let { put("state", it) }
        action?.let { put("action", it) }
        values?.let { v -> putJsonObject("values") { v.forEach { (key, value) -> put(key, value) } } }
        uploads?.takeIf { it.isNotEmpty() }?.let { ids -> put("uploads", JsonArray(ids.map { JsonPrimitive(it) })) }
    }

    /**
     * An extension that says the launcher's gateway is not its own answers 404 `unsupported`: the section is hidden.
     * 404 `unsupported_client` means the view does not support this client platform: [ExtensionUiUnsupported] carries
     * [ExtensionUiUnsupported.clientMessage] so direct pages show the hub's notice while embedded slots still hide.
     * 404 `not_found` is a machine (or extension) the hub does not know: [ExtensionUiNotFound]. 403 is a device that
     * may only read and answer: [ExtensionUiForbidden].
     */
    private suspend fun uiCall(extension: String, ui: String, body: JsonObject): String = try {
        // the source subscription pages (#2041) are the manager's own, drawn and pressed as an extension's page
        call(if (extension == SUBSCRIPTIONS_UI) "/api/v1/subscriptions/-/ui" else path(extension, "-", "ui", id(ui)), "POST", body,
            readTimeoutSeconds = UI_READ_TIMEOUT_SECONDS)
    } catch (failure: HubFailure) {
        if (failure.status == 404 && failure.code == "unsupported") throw ExtensionUiUnsupported()
        if (failure.status == 404 && failure.code == "unsupported_client") {
            val clientMessage = failure.message.takeUnless { it.isBlank() || it == "HTTP ${failure.status}" }.orEmpty()
            throw ExtensionUiUnsupported(message = clientMessage.ifEmpty { "unsupported_client" }, clientMessage = clientMessage)
        }
        if (failure.status == 404 && failure.code == "not_found") throw ExtensionUiNotFound(failure.message)
        if (failure.status == 403) throw ExtensionUiForbidden(failure.message)
        throw failure
    }

    // ---- extension markets (docs/extensions/extensions.md "Extension market")

    override suspend fun markets(): List<ExtensionMarket> {
        val list = (parse(call(hubPath("markets"), "GET")) as? JsonObject)?.get("markets") as? JsonArray
            ?: throw HubFailure(HubError.Protocol)
        return decode { JsonCodec.decodeFromJsonElement(ListSerializer(ExtensionMarket.serializer()), list) }
    }

    override suspend fun addMarket(spec: String, token: String?): ExtensionMarket =
        read(call(hubPath("markets"), "POST", buildJsonObject {
            put("spec", spec)
            token?.takeIf { it.isNotEmpty() }?.let { put("token", it) }
        }), ExtensionMarket.serializer())

    override suspend fun removeMarket(id: String) { call(hubPath("markets", id(id)), "DELETE") }

    override suspend fun refreshMarket(id: String): ExtensionMarket =
        // OkHttp sends no POST without a body: an empty object.
        read(call(hubPath("markets", id(id), "refresh"), "POST", JsonObject(emptyMap())), ExtensionMarket.serializer())

    override suspend fun setMarketToken(id: String, token: String): ExtensionMarket =
        read(call(hubPath("markets", id(id), "token"), "PUT", buildJsonObject { put("token", token) }), ExtensionMarket.serializer())

    override suspend fun catalog(query: String, market: String?, refresh: Boolean): ExtensionCatalog {
        val url = hubUrl("catalog").apply {
            query.trim().takeIf { it.isNotEmpty() }?.let { addQueryParameter("q", it) }
            market?.takeIf { it.isNotEmpty() }?.let { addQueryParameter("market", it) }
            if (refresh) addQueryParameter("refresh", "1")
        }.build()
        val path = url.encodedPath + (url.encodedQuery?.let { "?$it" } ?: "")
        return read(call(path, "GET"), ExtensionCatalog.serializer())
    }

    override suspend fun previewFromMarket(market: String, extension: String): ExtensionPreview =
        read(call(hubPath("catalog", "preview"), "POST", buildJsonObject { put("market", market); put(if (legacy) "plugin" else "extension", extension) }),
            ExtensionPreview.serializer())

    override suspend fun install(preview: ExtensionPreview): ExtensionDetail =
        detail(call(hubPath("install"), "POST", agreed(preview)))

    override suspend fun upgrade(id: String, preview: ExtensionPreview): ExtensionDetail =
        detail(call(path(id, "-", "upgrade"), "POST", agreed(preview)))

    override suspend fun uninstall(id: String, keepData: Boolean, cascade: Boolean, members: Boolean): ExtensionRemoval {
        val query = uninstallQuery(keepData, cascade, members).joinToString("&")
        val body = call(path(id, "-", "") + if (query.isNotEmpty()) "?$query" else "", "DELETE")
        return runCatching { JsonCodec.decodeFromString<ExtensionRemoval>(body) }.getOrDefault(ExtensionRemoval())
    }

    private fun uninstallQuery(keepData: Boolean, cascade: Boolean, members: Boolean) =
        listOfNotNull(if (keepData) "keep_data=1" else "keep_data=0", "cascade=1".takeIf { cascade }, "members=1".takeIf { members })

    // ---- signing in (#4507): the extension's own sign-in, a step at a time; the values go to the extension only.

    override suspend fun auth(id: String): ExtensionAuth = read(call(path(id, "-", "auth"), "GET"), ExtensionAuth.serializer())

    override suspend fun authStep(id: String, step: String, values: Map<String, String>): BindPrompt =
        authStep(id, step, values, null)

    override suspend fun authStep(id: String, step: String, values: Map<String, String>, callbackUrl: String?): BindPrompt =
        read(call(path(id, "-", "auth", "step"), "POST", buildJsonObject {
            put("step", step)
            put("values", buildJsonObject { values.forEach { (k, v) -> put(k, v) } })
            callbackUrl?.takeIf { it.isNotBlank() }?.let { put("callback_url", it) }
        }), BindPrompt.serializer())

    override suspend fun authLogout(id: String): ExtensionAuth =
        read(call(path(id, "-", "auth", "logout"), "POST", JsonObject(emptyMap())), ExtensionAuth.serializer())

    // ---- in steps (docs/protocol/protocol.md "Extension install, upgrade and uninstall progress"): 202 `{operation}`

    override suspend fun startFromMarket(market: String, extension: String): ExtensionOperation =
        accepted(call(hubPath("catalog", "preview"), "POST", buildJsonObject {
            put("market", market); put("extension", extension); put("async", true)
        }))

    override suspend fun agree(preview: ExtensionPreview, upgradeOf: String?): ExtensionOperation {
        val body = JsonObject(agreed(preview) + ("async" to JsonPrimitive(true)))
        return accepted(call(if (upgradeOf != null) path(upgradeOf, "-", "upgrade") else hubPath("install"), "POST", body))
    }

    override suspend fun startUninstall(id: String, keepData: Boolean, cascade: Boolean, members: Boolean): ExtensionOperation {
        val query = (listOf("async=1") + uninstallQuery(keepData, cascade, members)).joinToString("&")
        return accepted(call(path(id, "-", "") + "?$query", "DELETE"))
    }

    override suspend fun operations(): List<ExtensionOperation> {
        val list = (parse(call(hubPath("operations"), "GET")) as? JsonObject)?.get("operations") as? JsonArray ?: return emptyList()
        return decode { JsonCodec.decodeFromJsonElement(ListSerializer(ExtensionOperation.serializer()), list) }
    }

    override suspend fun operation(id: String): ExtensionOperation = read(call(hubPath("operations", opId(id)), "GET"), ExtensionOperation.serializer())

    override suspend fun retryOperation(id: String): ExtensionOperation =
        accepted(call(hubPath("operations", opId(id), "retry"), "POST", JsonObject(emptyMap())))

    override suspend fun cancelOperation(id: String) { call(hubPath("operations", opId(id)), "DELETE") }

    private fun accepted(body: String): ExtensionOperation {
        val op = (parse(body) as? JsonObject)?.get("operation") ?: throw HubFailure(HubError.Protocol)
        return decode { JsonCodec.decodeFromJsonElement(ExtensionOperation.serializer(), op) }
    }

    // ---- auto-upgrades (docs/extensions/extensions.md "Auto-upgrade")

    override suspend fun setAutoUpgrade(id: String, auto: Boolean) =
        detail(call(withEntryLists(path(id, "-", "auto-upgrade")), "PUT", buildJsonObject { put("auto", auto) }))

    /** A hub without auto-upgrades has no route (404): null, and the switch is not shown. */
    override suspend fun autoUpgrades(): Boolean? = try {
        autoOf(call(hubPath("upgrades"), "GET"))
    } catch (failure: HubFailure) {
        if (failure.status == 404) null else throw failure
    }

    override suspend fun setAutoUpgrades(auto: Boolean): Boolean =
        autoOf(call(hubPath("upgrades"), "PUT", buildJsonObject { put("auto", auto) })) ?: throw HubFailure(HubError.Protocol)

    private fun autoOf(body: String): Boolean? = ((parse(body) as? JsonObject)?.get("auto") as? JsonPrimitive)?.booleanOrNull

    /** The preview and the permissions the user saw and agreed to. */
    private fun agreed(preview: ExtensionPreview) = buildJsonObject {
        require(preview.dependenciesReady) { "Unresolved extension dependencies" }
        put("preview_id", preview.previewId)
        put("permissions_digest", preview.permissionsDigest)
        if (preview.bundle.isNotEmpty()) put("bundle", JsonArray(preview.bundle.map { p -> buildJsonObject {
            put("preview_id", p.previewId)
            put("permissions_digest", p.permissionsDigest)
        } }))
    }

    private fun <T> read(body: String, serializer: KSerializer<T>): T = decode { JsonCodec.decodeFromJsonElement(serializer, parse(body)) }

    private fun detail(body: String): ExtensionDetail = decode { ExtensionDetail.decode(parse(body)) }

    private fun parse(body: String): JsonElement = try { JsonCodec.parseToJsonElement(body) }
    catch (error: SerializationException) { throw HubFailure(HubError.Protocol, cause = error) }

    /** Decoding errors are the hub's protocol, not the network's. */
    private inline fun <T> decode(block: () -> T): T = try { block() }
    catch (error: IllegalArgumentException) { throw HubFailure(HubError.Protocol, cause = error) }

    // The pairing's connection throws a HubFailure for a status that is not 2xx; a bare request returns it.
    override suspend fun subscriptionSummary(): List<SubscriptionSummaryLine> {
        val body = JsonCodec.parseToJsonElement(call("/api/v1/subscriptions/summary", "GET")) as? JsonObject ?: return emptyList()
        val lines = body["connectors"] as? JsonArray ?: return emptyList()
        return lines.mapNotNull { runCatching { JsonCodec.decodeFromJsonElement(SubscriptionSummaryLine.serializer(), it) }.getOrNull() }
    }

    /**
     * The extension alert category list (#13402) at the hub-wide `-` route. The route is new, so an older hub or
     * manager answers 404; a transport failure or a malformed body is likewise "no list". Returning null lets the
     * channel sync skip reconciliation entirely: it must never delete channels from a failed or untrustworthy answer.
     *
     * The body is validated on the raw JSON tree before the lenient [JsonCodec] decodes it: that codec sets
     * `coerceInputValues` and every generated row field has a default, so `{}`, `{"categories":null}` and
     * `{"categories":[{}]}` would otherwise decode into an authoritative empty/default list and reconciliation would
     * delete every existing `ext.*` channel. [parseNotificationCategories] rejects any shape that is not a complete,
     * schema-typed list with non-blank channel-safe ids, and the caller maps every failure to null.
     */
    override suspend fun notificationCategories(): ExtensionAlertCategories? =
        try {
            parseNotificationCategories(call(hubPath("notification-categories"), "GET"))
        } catch (cancelled: CancellationException) {
            throw cancelled
        } catch (_: Exception) {
            null
        }

    /**
     * Strictly parses the category list, returning null for any malformed successful body. The root must be an object
     * with a `categories` array, and every row must carry all schema-required fields with their JSON types and
     * non-blank ids that form a safe `ext.<extension>.<category>` channel segment (the same rule Notifier applies
     * before routing an alert). One bad row rejects the whole answer: reconciling a partial list could delete the
     * channels of the rows that were dropped. Unknown priority strings are still accepted (the generated serializer
     * keeps them as [ExtensionAlertPriority.Unknown], matching the closed-enum forward-compat contract).
     */
    internal fun parseNotificationCategories(body: String): ExtensionAlertCategories? {
        val root = runCatching { JsonCodec.parseToJsonElement(body) }.getOrNull() as? JsonObject ?: return null
        val categories = root["categories"] as? JsonArray ?: return null
        if (categories.any { !validNotificationCategoryRow(it) }) return null
        return runCatching {
            JsonCodec.decodeFromJsonElement(ExtensionAlertCategories.serializer(), root)
        }.getOrNull()
    }

    private fun validNotificationCategoryRow(element: JsonElement): Boolean {
        val row = element as? JsonObject ?: return false
        // Non-blank ids must be channel-safe segments (the server's manifest slug is a stricter lowercase subset).
        if (row.stringField("extension")?.let { ExtensionId.matches(it) } != true) return false
        if (row.stringField("id")?.let { ExtensionId.matches(it) } != true) return false
        // Required localized text: present JSON strings (the plan falls back to the id only for a blank title).
        if (row.stringField("extension_name") == null || row.stringField("title") == null) return false
        // Priority is a string; P0/P1/P2 and a newer unknown value all decode safely.
        if (row.stringField("priority") == null) return false
        // Booleans must be real JSON booleans. kotlinx-serialization 1.12's JsonPrimitive.booleanOrNull parses
        // the *strings* "true"/"false" too (its content check does not reject isString), so a quoted boolean would
        // pass here and decode as a Boolean through the lenient codec; reject string primitives explicitly.
        if ((row["enabled"] as? JsonPrimitive)?.strictBooleanOrNull() == null) return false
        if ((row["can_disable"] as? JsonPrimitive)?.strictBooleanOrNull() == null) return false
        return true
    }

    /** A real JSON boolean only: unlike [JsonPrimitive.booleanOrNull], the quoted strings `"true"`/`"false"` fail. */
    private fun JsonPrimitive.strictBooleanOrNull(): Boolean? = if (isString) null else booleanOrNull

    /** A required JSON string field: missing, non-string or JSON-null all yield null (never the lenient default). */
    private fun JsonObject.stringField(key: String): String? =
        (this[key] as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull

    private suspend fun call(path: String, method: String, body: JsonObject? = null, readTimeoutSeconds: Long? = null): String = try {
        request(path, method, body?.toString()?.toRequestBody(json), readTimeoutSeconds, null).use { response ->
            if (!response.isSuccessful) throw HubFailure.from(response)
            response.body?.string().orEmpty()
        }
    } catch (failure: HubFailure) {
        throw rejected(failure) ?: failure
    }

    /**
     * 400 `{code: "invalid_config", field, message}`: the field the hub refused and why. 409 `{code: "has_dependents",
     * dependents: [{id, name}]}`: the extensions that would be switched off too (#5192).
     */
    private fun rejected(failure: HubFailure): Exception? = when {
        failure.status == 400 && failure.code == "invalid_config" ->
            ExtensionConfigRejected(failure.field.orEmpty(), failure.detail?.takeIf { it.isNotBlank() } ?: failure.message)
        failure.status == 409 && (failure.code == "settings_moved" || failure.code == "configuration_conflict") -> {
            val current = runCatching {
                (JsonCodec.parseToJsonElement(failure.body.orEmpty()) as? JsonObject)?.get("current") as? JsonObject
            }.getOrNull()
            val revision = (current?.get("revision") as? JsonPrimitive)?.takeIf { it.isString }?.contentOrNull?.trim()?.takeIf { it.isNotEmpty() }
            val config = current?.get("config") as? JsonObject
            ExtensionSettingsMoved(failure.message, currentRevision = revision, currentConfig = config)
        }
        failure.status == 409 && failure.code == "has_dependents" -> {
            val list = runCatching { (JsonCodec.parseToJsonElement(failure.body.orEmpty()) as? JsonObject)?.get("dependents") as? JsonArray }.getOrNull()
            ExtensionHasDependents(list?.let { runCatching { JsonCodec.decodeFromJsonElement(ListSerializer(ExtensionDependent.serializer()), it) }.getOrNull() }.orEmpty(),
                failure.message)
        }
        // A pack's members partly uninstalled (#1154): which went, which didn't and why, which weren't tried.
        failure.status == 409 && failure.code == "partial_uninstall" -> {
            val body = runCatching { JsonCodec.parseToJsonElement(failure.body.orEmpty()) as? JsonObject }.getOrNull()
            fun ids(key: String) = (body?.get(key) as? JsonArray)?.mapNotNull { (it as? JsonPrimitive)?.contentOrNull }.orEmpty()
            val failed = (body?.get("failed_members") as? JsonArray)?.let {
                runCatching { JsonCodec.decodeFromJsonElement(ListSerializer(ExtensionFailedMember.serializer()), it) }.getOrNull()
            }.orEmpty()
            ExtensionPartialUninstall(ids("removed_members"), failed, ids("remaining_members"), failure.message)
        }
        else -> null
    }

    /** Every detail-returning settings request opts into entry lists and plain object lists so responses never hide those editors. */
    private fun withEntryLists(path: String): String = "$path${if ('?' in path) '&' else '?'}entry_lists=1&object_lists=1"

    /** `/api/v1/extensions[/id/…]` (or `/api/v1/plugins`); an empty last segment keeps the trailing slash the detail route has. */
    private fun path(id: String? = null, vararg rest: String): String {
        if (id != null) require(id.matches(ExtensionId)) { "Invalid extension id" }
        return HttpUrl.Builder().scheme("https").host("example.com").addPathSegments(base).apply {
            if (id != null) addPathSegment(id)
            rest.forEach(::addPathSegment)
        }.build().encodedPath
    }

    /** Canonical `/api/v1/extensions/{id}/…` path for upload routes (supported only on hubs with `/extensions`). */
    private fun uploadPath(id: String, vararg rest: String): String {
        require(id.matches(ExtensionId)) { "Invalid extension id" }
        return HttpUrl.Builder().scheme("https").host("example.com").addPathSegments("api/v1/extensions").apply {
            addPathSegment(id)
            rest.forEach(::addPathSegment)
        }.build().encodedPath
    }

    /** `/api/v1/extensions/-/…`: the hub's own routes for all extensions. */
    private fun hubUrl(vararg rest: String) = HttpUrl.Builder().scheme("https").host("example.com")
        .addPathSegments(base).addPathSegment("-").apply { rest.forEach(::addPathSegment) }

    private fun hubPath(vararg rest: String): String = hubUrl(*rest).build().encodedPath

    // Market and UI ids come from the hub; anything else must not become a path.
    private fun id(value: String): String = value.also { require(it.matches(ExtensionId)) { "Invalid id" } }

    // Operation ids come from the hub (`op-…`); anything else must not become a path.
    private fun opId(value: String): String = value.also { require(it.matches(OperationId)) { "Invalid operation id" } }

    // Secret names come from the extension's manifest; anything else must not become a path ("..").
    private fun secret(name: String): String = name.also { require(it.matches(SecretName)) { "Invalid secret name" } }

    companion object {
        /**
         * The UI version this app draws: 2 has charts, stat grids, segmented controls and `refresh_after`; 3 markdown,
         * tables, empty and loading states, a row's picture, search, filter, "Load more", push / pop and `ui.invalidate`; 4 the
         * code hosting components (header, breadcrumb, file tree, code, diff, comments, composer), tabs, split views and
         * an action's values; 5 code review (a diff's hidden lines, viewed marks, drafts and the review's bar, #3136); 6
         * pictures, controls in rows, candlesticks / areas / donuts / pies and sparks, a row's actions, grids and carousels,
         * date / time / multichoice / multiline fields, title styles, named colours and more icons (#5464); 7 a section's
         * key, which only the native stream reads; 8 the columns layout of a dashboard page and a section's span, icon,
         * link and rows side by side (#9158); 9 gauge rings on grid and carousel tiles (#9337); 10 native graph canvases
         * (#9727); 11 native scenes (#12544); 12 interactive maps; 13 code go-to-definition; 14 reactive DataModel,
         * $expr bindings, Action.set, cell_strip, matrix_grid, diagram, formula, control_bar, and stream protocol 2;
         * 15 visibility, graph steps and sortable tables; 16 optional header thumbnails; 17 chart reference lines and
         * bands, per-series kind and axis, right_unit, and missing points.
         */
        const val UI_VERSION = ExtensionUi.SupportedVersion
        /** Exceeds the hub's 20 s uiTimeout (server/internal/extmgr/extension_ui.go) and matches iOS APIClient / ExtensionUIStreamController (30 s). */
        internal const val UI_READ_TIMEOUT_SECONDS = 30L
        /** Per-chunk socket read/write timeout for streaming extension page uploads (up to 8 MiB per chunk). */
        internal const val UPLOAD_CHUNK_TIMEOUT_SECONDS = 120L
        /** Minimum chunk size matching Web (`extension-upload.ts`: `1 << 16`). */
        internal const val MIN_UPLOAD_CHUNK_BYTES = 64 * 1024
        private const val UPLOAD_STREAM_BUFFER_BYTES = 64 * 1024
        private const val UPLOAD_CLEANUP_TIMEOUT_MILLIS = 5_000L

        /** The hub's own picture route (UI version 6), the one path a view's picture is fetched from with credentials. */
        private val ImagePath = Regex("/api/v1/extensions/[A-Za-z0-9_-]{1,64}/-/image/[A-Za-z0-9_.-]{1,1900}")
        fun isImagePath(path: String?): Boolean = path != null && ImagePath.matches(path)
        private val ImageTypes = setOf("image/png", "image/jpeg", "image/webp", "image/gif")
        /** The hub takes at most 4 MB from an extension; a little room over it. */
        private const val MaxIconBytes = 2L * 1024 * 1024
        const val MaxImageBytes = 5L * 1024 * 1024

        /** This phone's time zone (IANA) and the app's language with the phone's region (a BCP 47 tag), the platform and the UI version it draws. */
        fun deviceContext() = ExtensionUiContext(tz = java.util.TimeZone.getDefault().id, locale = persona.core.contracts.ClientLanguage.localeTag(),
            platform = "android", uiVersion = UI_VERSION)

        private val json = "application/json; charset=utf-8".toMediaType()
        private val octetStream = "application/octet-stream".toMediaType()
        private val ExtensionId = Regex("[A-Za-z0-9_-]{1,64}")
        // A hub point, or another extension's exported one as the hub checks it: <extension id>.<point> (#5193).
        private val ContributionPoint = Regex("[a-z][a-z0-9_-]{0,63}|[a-z0-9][a-z0-9_-]{0,31}\\.[a-z][a-z0-9_]{0,31}")
        private val OperationId = Regex("[A-Za-z0-9_.-]{1,128}")
        private val UploadId = Regex("[A-Za-z0-9_.-]{1,128}")
        private val SecretName = Regex("[A-Za-z][A-Za-z0-9_]{0,63}")
    }
}
