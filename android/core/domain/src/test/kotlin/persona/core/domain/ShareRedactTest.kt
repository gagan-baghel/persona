package persona.core.domain

import org.junit.Assert.assertEquals
import org.junit.Assert.assertFalse
import org.junit.Assert.assertTrue
import org.junit.Test

class ShareRedactTest {
    // Synthetic hub short-lived signature shape `v1.<claims>.<mac>`, aligned with Apple ShareRedactTests (#28021).
    private val signature = "v1.eyJwIjoiL2FwaS92MSJ9.c2FtcGxlLW1hYy12YWx1ZQ"

    @Test
    fun hubLinkCredentialsMatchAppleAndWebRedactionCases() {
        val cases = listOf(
            "https://hub.example.com/api/v1/machines/m1/files/download?path=notes.txt&sig=$signature" to
                "https://hub.example.com/api/v1/machines/m1/files/download?path=notes.txt&sig=••••",
            "/file?machine=m1&path=report.pdf&download=1&sig=$signature" to
                "/file?machine=m1&path=report.pdf&download=1&sig=••••",
            "Open [the report](/file?machine=m1&path=report.pdf&sig=$signature) now" to
                "Open [the report](/file?machine=m1&path=report.pdf&sig=••••) now",
            "/api/v1/sessions/s1/image?name=a.png&SIG=$signature" to
                "/api/v1/sessions/s1/image?name=a.png&SIG=••••",
            "wss://hub.example.com/api/v1/machines/m1/ports/5900/connect?pair=p1&sig=$signature" to
                "wss://hub.example.com/api/v1/machines/m1/ports/5900/connect?pair=p1&sig=••••",
            "https://hub.example.com/api/v1/ws?token=jd_sample&features=managers" to
                "https://hub.example.com/api/v1/ws?token=••••&features=managers",
            "/file?path=a.pdf&token=jd_sample&sig=$signature" to
                "/file?path=a.pdf&token=••••&sig=••••",
        )
        for ((source, expected) in cases) {
            val matches = ShareRedact.findUrlCredentialMatches(source)
            assertTrue("Expected matches in $source", matches.isNotEmpty())
            for (match in matches) {
                val slice = source.substring(match.start, match.end)
                assertFalse("Match must only cover the value, not key/delimiter: $slice", '=' in slice || '&' in slice)
            }
            assertEquals(expected, ShareRedact.redactPlainText(source))
        }
    }

    @Test
    fun masksPercentEncodedAndMixedCaseSensitiveQueryParameters() {
        val source = "https://example.test/?token=abc&limit=10&TOKEN=def&%73ig=secret&auth=#password=fragment /view?ticket=ghi"
        val expected = "https://example.test/?token=••••&limit=10&TOKEN=••••&%73ig=••••&auth=#password=fragment /view?ticket=••••"
        assertEquals(expected, ShareRedact.redactPlainText(source))
    }

    @Test
    fun stripsTokenAndSigParametersFromUrlsWhilePreservingOtherQueryParams() {
        assertEquals(
            "https://hub.example.com/api/v1/machines/m1/file/download?path=notes.txt",
            ShareRedact.stripHubUrlCredentials("https://hub.example.com/api/v1/machines/m1/file/download?path=notes.txt&sig=$signature"),
        )
        assertEquals(
            "/file?machine=m1&path=report.pdf&download=1",
            ShareRedact.stripHubUrlCredentials("/file?machine=m1&path=report.pdf&download=1&SIG=$signature&token=jd_sample"),
        )
        assertEquals(
            "Open [the report](/file?machine=m1&path=report.pdf) and https://hub.example.com/api/v1/ws?features=managers",
            ShareRedact.stripHubCredentialsInText(
                "Open [the report](/file?machine=m1&path=report.pdf&sig=$signature) and https://hub.example.com/api/v1/ws?token=jd_sample&features=managers",
            ),
        )
        assertEquals(
            "/api/v1/sessions/s1/image?name=a.png",
            ShareRedact.stripHubUrlCredentials("/api/v1/sessions/s1/image?name=a.png&%73ig=$signature"),
        )
        assertEquals(
            "https://hub.example.com/screen/mac-1#name=Studio+Mac&embed=1",
            ShareRedact.stripHubUrlCredentials("https://hub.example.com/screen/mac-1#token=jd_legacy&name=Studio+Mac&embed=1"),
        )
        assertEquals(
            "https://docs.example.com/guide#token",
            ShareRedact.stripHubUrlCredentials("https://docs.example.com/guide#token"),
        )
    }

    @Test
    fun preservesOneTimePairingAndComputerLinkProtocolInputsByDefault() {
        val pair = "persona://pair?url=https%3A%2F%2Fhub.example.com&token=jp_one_time_code"
        val legacyPair = "jarvis://pair?url=https%3A%2F%2Fhub.example.com&token=jp_one_time_code"
        val computerLink = "persona://link?url=https%3A%2F%2Fhub.example.com&token=jp_machine_code&machine=mac-1"

        assertEquals(pair, ShareRedact.redactPlainText(pair))
        assertEquals(legacyPair, ShareRedact.redactPlainText(legacyPair))
        assertEquals(computerLink, ShareRedact.redactPlainText(computerLink))
        assertEquals(pair, ShareRedact.stripHubUrlCredentials(pair))
        assertEquals("Pair with $pair", ShareRedact.stripHubCredentialsInText("Pair with $pair"))

        // Explicit opt-out still redacts pairing links when exporting transcripts with preservePairingLinks=false.
        assertEquals(
            "persona://pair?url=https%3A%2F%2Fhub.example.com&token=••••",
            ShareRedact.redactPlainText(pair, ShareRedact.Options(preservePairingLinks = false)),
        )
    }
}
