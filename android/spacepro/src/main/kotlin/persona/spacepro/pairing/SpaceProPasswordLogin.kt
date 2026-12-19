package persona.spacepro.pairing

import android.content.Context
import android.content.Intent
import android.net.Uri
import android.os.Build
import kotlinx.coroutines.CompletableDeferred
import kotlinx.coroutines.Dispatchers
import kotlinx.coroutines.withContext
import kotlinx.coroutines.withTimeout
import kotlinx.serialization.json.Json
import kotlinx.serialization.json.booleanOrNull
import kotlinx.serialization.json.buildJsonObject
import kotlinx.serialization.json.jsonObject
import kotlinx.serialization.json.jsonPrimitive
import kotlinx.serialization.json.put
import okhttp3.HttpUrl
import okhttp3.HttpUrl.Companion.toHttpUrlOrNull
import okhttp3.MediaType.Companion.toMediaType
import okhttp3.OkHttpClient
import okhttp3.Request
import okhttp3.RequestBody.Companion.toRequestBody
import persona.spacepro.remote.HubScreenPage
import java.security.MessageDigest
import java.security.SecureRandom
import java.security.cert.X509Certificate
import java.util.Base64
import java.util.concurrent.TimeUnit

/**
 * OPAQUE browser-assisted password login with RFC 7636 PKCE binding for remote HTTPS Persona Hubs.
 * Mirrors `PasswordBrowserLogin` in `:app` so Space Pro keeps manual QR, link paste, and OPAQUE login intact.
 */
object SpaceProPasswordLogin {
    private val lock = Any()
    private var pending: Pair<String, CompletableDeferred<Uri>>? = null

    private val http: OkHttpClient by lazy {
        OkHttpClient.Builder()
            .followRedirects(false)
            .followSslRedirects(false)
            .connectTimeout(10, TimeUnit.SECONDS)
            .readTimeout(15, TimeUnit.SECONDS)
            .build()
    }

    /** Completes a pending PKCE login when `LaunchActivity` receives `persona://password-login?state=...&code=...`. */
    fun complete(uri: Uri): Boolean = synchronized(lock) {
        val current = pending ?: return false
        if (
            uri.scheme != "persona" ||
            uri.host != "password-login" ||
            uri.getQueryParameters("state").size != 1 ||
            uri.getQueryParameters("code").size != 1 ||
            uri.getQueryParameter("state") != current.first
        ) {
            return false
        }
        current.second.complete(uri)
    }

    fun normalizeHttpsHubAddress(rawAddress: String): HttpUrl? {
        val trimmed = rawAddress.trim()
        if (trimmed.isEmpty()) return null
        val normalized = PairingInputParser.normalizeUrl(trimmed) ?: return null
        val parsed = normalized.toHttpUrlOrNull() ?: return null
        if (
            !parsed.isHttps ||
            parsed.username.isNotEmpty() ||
            parsed.password.isNotEmpty() ||
            parsed.query != null ||
            parsed.fragment != null ||
            parsed.encodedPath != "/"
        ) {
            return null
        }
        return parsed
    }

    suspend fun login(context: Context, rawAddress: String): ParsedPairingInput {
        val base = normalizeHttpsHubAddress(rawAddress)
            ?: throw IllegalArgumentException("invalid_https_address")
        val state = randomUrlSafe()
        val verifier = randomUrlSafe()
        val challenge = encodeUrlSafe(
            MessageDigest.getInstance("SHA-256").digest(verifier.toByteArray(Charsets.US_ASCII)),
        )
        val callback = CompletableDeferred<Uri>()
        synchronized(lock) {
            check(pending == null) { "password_login_in_progress" }
            pending = state to callback
        }
        try {
            val stateRequest = Request.Builder().url("${base}api/v1/auth/password/state").build()
            execute(stateRequest) { response ->
                check(response.isSuccessful) { "password_login_unavailable" }
                val payload = Json.parseToJsonElement(response.body?.string().orEmpty()).jsonObject
                check(payload["enabled"]?.jsonPrimitive?.booleanOrNull == true) { "password_login_disabled" }
            }

            val deviceName = "${Build.MANUFACTURER} ${Build.MODEL}".trim().ifEmpty { "PICO Space Pro" }.take(70)
            val loginPage = Uri.parse("${base}login/device").buildUpon().fragment(
                Uri.Builder()
                    .appendQueryParameter("state", state)
                    .appendQueryParameter("challenge", challenge)
                    .appendQueryParameter("kind", "phone")
                    .appendQueryParameter("name", deviceName)
                    .build()
                    .encodedQuery,
            ).build()

            withContext(Dispatchers.Main) {
                val intent = Intent(Intent.ACTION_VIEW, loginPage).addFlags(Intent.FLAG_ACTIVITY_NEW_TASK)
                context.startActivity(intent)
            }

            val callbackUri = withTimeout(5 * 60 * 1000L) { callback.await() }
            val code = callbackUri.getQueryParameter("code")
                ?.takeIf { it.matches(Regex("[A-Za-z0-9_-]{43}")) }
                ?: throw IllegalStateException("password_login_invalid_code")

            val exchangeBody = buildJsonObject {
                put("code", code)
                put("verifier", verifier)
            }.toString()
            val exchangeReq = Request.Builder()
                .url("${base}api/v1/auth/password/exchange")
                .post(exchangeBody.toRequestBody("application/json".toMediaType()))
                .build()

            return execute(exchangeReq) { response ->
                check(response.isSuccessful) { "password_login_expired" }
                val data = Json.parseToJsonElement(response.body?.string().orEmpty()).jsonObject
                val leaf = response.handshake?.peerCertificates?.firstOrNull() as? X509Certificate
                    ?: throw IllegalStateException("password_login_certificate")
                val fingerprint = encodeUrlSafe(
                    MessageDigest.getInstance("SHA-256").digest(leaf.publicKey.encoded),
                )
                val token = data["token"]?.jsonPrimitive?.content.orEmpty()
                val deviceId = data["id"]?.jsonPrimitive?.content.orEmpty()
                val hubId = data["hub_id"]?.jsonPrimitive?.content.orEmpty()
                check(token.startsWith("jd_") && deviceId.startsWith("dev_") && hubId.isNotBlank()) {
                    "password_login_protocol"
                }
                val baseUrl = base.toString().trimEnd('/')
                val systemOrigins = setOfNotNull(HubScreenPage.originKey(baseUrl))
                ParsedPairingInput(
                    url = baseUrl,
                    token = token,
                    hubId = hubId,
                    fingerprint = fingerprint,
                    systemOrigins = systemOrigins,
                    deviceId = deviceId,
                )
            }
        } finally {
            synchronized(lock) {
                if (pending?.first == state) pending = null
            }
            callback.cancel()
        }
    }

    private suspend fun <T> execute(request: Request, reader: (okhttp3.Response) -> T): T =
        withContext(Dispatchers.IO) {
            http.newCall(request).execute().use(reader)
        }

    private fun encodeUrlSafe(bytes: ByteArray): String =
        Base64.getUrlEncoder().withoutPadding().encodeToString(bytes)

    private fun randomUrlSafe(): String =
        encodeUrlSafe(ByteArray(32).also { SecureRandom().nextBytes(it) })
}
