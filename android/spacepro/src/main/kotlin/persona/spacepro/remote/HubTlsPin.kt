package persona.spacepro.remote

import java.net.InetSocketAddress
import java.net.URI
import java.security.MessageDigest
import java.security.cert.CertificateException
import java.security.cert.X509Certificate
import java.util.Base64
import javax.net.ssl.SNIHostName
import javax.net.ssl.SSLContext
import javax.net.ssl.SSLSocket
import javax.net.ssl.X509TrustManager

/** SPKI pin checks against a paired hub's TLS fingerprint, before and while the Remote Screen page loads. */
object HubTlsPin {
    /** Constant-time SPKI SHA-256 (unpadded Base64URL) match against a paired hub's pinned TLS fingerprint. */
    fun matchesSpki(spkiEncoded: ByteArray, expectedPin: String?): Boolean {
        val pin = expectedPin?.trim()?.takeIf(String::isNotEmpty) ?: return false
        val expectedBytes = runCatching { Base64.getUrlDecoder().decode(pin) }.getOrNull() ?: return false
        if (expectedBytes.size != 32) return false
        val actualDigest = MessageDigest.getInstance("SHA-256").digest(spkiEncoded)
        return MessageDigest.isEqual(expectedBytes, actualDigest)
    }

    /**
     * Performs a lightweight TLS handshake (sending zero HTTP bytes or credentials) to verify the target
     * hub's live leaf certificate matches [expectedPin] before WebView loads an authenticated Hub session.
     */
    fun verifyPinnedHubTls(hubUrl: String, expectedPin: String, timeoutMs: Int = 5_000): Boolean {
        val uri = runCatching { URI(hubUrl.trim()) }.getOrNull() ?: return false
        if (!uri.scheme.equals("https", ignoreCase = true)) return false
        val host = uri.host?.takeIf(String::isNotBlank) ?: return false
        val port = if (uri.port > 0) uri.port else 443

        val pinManager = object : X509TrustManager {
            override fun checkClientTrusted(chain: Array<X509Certificate>?, authType: String?) {
                throw CertificateException("Client auth not supported")
            }

            override fun checkServerTrusted(chain: Array<X509Certificate>?, authType: String?) {
                val leaf = chain?.firstOrNull() ?: throw CertificateException("Missing server certificate")
                if (!matchesSpki(leaf.publicKey.encoded, expectedPin)) {
                    throw CertificateException("Server SPKI fingerprint mismatch")
                }
            }

            override fun getAcceptedIssuers(): Array<X509Certificate> = emptyArray()
        }

        return runCatching {
            val sslContext = SSLContext.getInstance("TLS").apply {
                init(null, arrayOf(pinManager), null)
            }
            (sslContext.socketFactory.createSocket() as SSLSocket).use { socket ->
                socket.soTimeout = timeoutMs
                if (!isIpLiteral(host)) {
                    socket.sslParameters = socket.sslParameters.apply {
                        serverNames = listOf(SNIHostName(host))
                    }
                }
                socket.connect(InetSocketAddress(host, port), timeoutMs)
                socket.startHandshake()
                val leaf = socket.session.peerCertificates.firstOrNull() as? X509Certificate ?: return false
                matchesSpki(leaf.publicKey.encoded, expectedPin)
            }
        }.getOrDefault(false)
    }

    private fun isIpLiteral(host: String): Boolean =
        host.contains(':') || host.matches(Regex("""\d{1,3}(\.\d{1,3}){3}"""))
}
