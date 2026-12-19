package persona.feature.settings

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Assert.fail
import org.junit.Test
import persona.core.contracts.api.PairingException
import persona.core.contracts.api.PairingFailure
import persona.core.hub.HubPairingLink
import java.net.URLEncoder
import java.nio.charset.StandardCharsets

/**
 * Covers repeatable `via=` and `via_fp=` link parsing, strict validation, deduplication, candidate cap,
 * and backward compatibility (#22445).
 */
class PairingInputTest {
    private val primaryFp = "A".repeat(43)
    private val memberFp1 = "B".repeat(42) + "A"
    private val memberFp2 = "C".repeat(42) + "A"

    private fun enc(value: String): String = URLEncoder.encode(value, StandardCharsets.UTF_8.name())

    private fun baseLink(
        url: String = "http://hub.local:18660",
        hub: String? = "center-hub",
        fp: String? = primaryFp,
        tls: Int? = 18662,
        extras: String = "",
    ): String = buildString {
        append("persona://pair?url=").append(enc(url))
        append("&token=jp_fixture")
        if (hub != null) append("&hub=").append(enc(hub))
        if (fp != null) append("&fp=").append(enc(fp))
        if (tls != null) append("&tls=").append(tls)
        append(extras)
    }

    private fun assertInvalid(link: String) {
        try {
            PairingInput.parse(link)
            fail("Expected InvalidCode for $link")
        } catch (error: PairingException) {
            assertEquals("Expected InvalidCode for $link", PairingFailure.InvalidCode, error.reason)
        }
    }

    @Test fun parsesZeroOneTwoAndFourRepeatableViaParameters() {
        val zero = PairingInput.parse(baseLink())
        assertTrue(zero.via.isEmpty())
        assertTrue(zero.viaFp.isEmpty())

        val one = PairingInput.parse(
            baseLink(extras = "&via=${enc("https://m1.example.com:18662")}&via_fp=$memberFp1"),
        )
        assertEquals(listOf("https://m1.example.com:18662"), one.via)
        assertEquals(listOf(memberFp1), one.viaFp)

        val twoWithoutPins = PairingInput.parse(
            baseLink(
                extras = "&via=${enc("https://m1.example.com:443")}&via=${enc("https://m2.example.com:443")}",
            ),
        )
        assertEquals(listOf("https://m1.example.com", "https://m2.example.com"), twoWithoutPins.via)
        assertTrue(twoWithoutPins.viaFp.isEmpty())

        val fourMixed = PairingInput.parse(
            baseLink(
                extras = "&via=${enc("https://proxy-a.example.com:443")}" +
                    "&via=${enc("https://[2001:db8::a1]:18662")}" +
                    "&via=${enc("https://direct-b.example.com:18662")}" +
                    "&via=${enc("https://203.0.113.20:18662")}" +
                    "&via_fp=&via_fp=$memberFp1&via_fp=$memberFp2&via_fp=$memberFp2",
            ),
        )
        assertEquals(
            listOf(
                "https://proxy-a.example.com",
                "https://[2001:db8::a1]:18662",
                "https://direct-b.example.com:18662",
                "https://203.0.113.20:18662",
            ),
            fourMixed.via,
        )
        assertEquals(listOf("", memberFp1, memberFp2, memberFp2), fourMixed.viaFp)
    }

    @Test fun deduplicatesAndEnforcesClientCandidateCapKeepingAlignment() {
        val extras = buildString {
            append("&via=").append(enc("https://m0.example.com:18662/"))
            append("&via=").append(enc("https://M0.Example.com:18662"))
            for (i in 1..10) {
                append("&via=").append(enc("https://m$i.example.com:18662"))
            }
            append("&via_fp=").append(memberFp1)
            append("&via_fp=").append(memberFp1)
            for (i in 1..10) {
                append("&via_fp=").append(if (i % 2 == 0) memberFp2 else "")
            }
        }
        val parsed = PairingInput.parse(baseLink(extras = extras))
        assertEquals(HubPairingLink.MAX_VIA_CANDIDATES, parsed.via.size)
        assertEquals(HubPairingLink.MAX_VIA_CANDIDATES, parsed.viaFp.size)
        assertEquals("https://m0.example.com:18662", parsed.via.first())
        assertEquals(memberFp1, parsed.viaFp.first())
        assertEquals("https://m7.example.com:18662", parsed.via.last())
        assertEquals("", parsed.viaFp.last())
    }

    @Test fun rejectsNonHttpsViaAndMalformedOrMisalignedViaFp() {
        // Non-HTTPS via schemes and malformed URLs
        assertInvalid(baseLink(extras = "&via=${enc("http://member.example.com:18660")}"))
        assertInvalid(baseLink(extras = "&via=${enc("http://127.0.0.1:18660")}"))
        assertInvalid(baseLink(extras = "&via=${enc("ftp://member.example.com:18662")}"))
        assertInvalid(baseLink(extras = "&via=${enc("https://user:pass@member.example.com:18662")}"))
        assertInvalid(baseLink(extras = "&via=${enc("https://member.example.com:18662?x=1")}"))

        // Malformed via_fp pins (never silently downgraded), including non-canonical trailing base64url bits
        assertInvalid(baseLink(extras = "&via=${enc("https://m1.example.com:18662")}&via_fp=not-a-valid-pin"))
        assertInvalid(baseLink(extras = "&via=${enc("https://m1.example.com:18662")}&via_fp=${"A".repeat(42)}"))
        assertInvalid(baseLink(extras = "&via=${enc("https://m1.example.com:18662")}&via_fp=${"B".repeat(43)}"))

        // Misaligned via_fp counts (0 vs 1, 2 vs 1, 1 vs 2)
        assertInvalid(baseLink(extras = "&via_fp=$memberFp1"))
        assertInvalid(
            baseLink(
                extras = "&via=${enc("https://m1.example.com:18662")}&via=${enc("https://m2.example.com:18662")}&via_fp=$memberFp1",
            ),
        )
        assertInvalid(
            baseLink(
                extras = "&via=${enc("https://m1.example.com:18662")}&via_fp=$memberFp1&via_fp=$memberFp2",
            ),
        )

        // Duplicate via URL with conflicting pins
        assertInvalid(
            baseLink(
                extras = "&via=${enc("https://m1.example.com:18662")}&via=${enc("https://m1.example.com:18662")}" +
                    "&via_fp=$memberFp1&via_fp=$memberFp2",
            ),
        )

        // Repeated non-repeatable keys stay rejected
        assertInvalid(baseLink(extras = "&hub=other-hub"))
        assertInvalid(baseLink(extras = "&fp=$memberFp1"))
    }

    @Test fun legacyLinksWithoutViaOrHubRemainUnchanged() {
        val legacy = PairingInput.parse("persona://pair?url=${enc("http://hub.local:18660")}&token=legacy-tok")
        assertEquals("http://hub.local:18660", legacy.url)
        assertEquals("legacy-tok", legacy.token)
        assertEquals(null, legacy.hub)
        assertTrue(legacy.via.isEmpty())
        assertTrue(legacy.viaFp.isEmpty())
    }
}
