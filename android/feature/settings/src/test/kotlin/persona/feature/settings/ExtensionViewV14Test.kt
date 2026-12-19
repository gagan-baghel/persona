package persona.feature.settings

import org.junit.Assert.assertEquals
import org.junit.Assert.assertTrue
import org.junit.Test
import kotlin.math.cos
import kotlin.math.sin
import kotlin.math.sqrt

/**
 * Parser-level coverage for the bounded SVG path subset in [ExtensionViewV14.kt], including the
 * `A`/`a` arc conversion. The parser core emits through [SvgPathSink], so these tests run as
 * plain JVM unit tests without Robolectric or a Compose [androidx.compose.ui.graphics.Path].
 */
class ExtensionViewV14Test {

    private sealed class Op {
        data class MoveTo(val x: Float, val y: Float) : Op()
        data class LineTo(val x: Float, val y: Float) : Op()
        data class QuadTo(
            val x0: Float, val y0: Float,
            val x1: Float, val y1: Float,
            val x2: Float, val y2: Float,
        ) : Op()
        data class CubicTo(
            val x0: Float, val y0: Float,
            val x1: Float, val y1: Float,
            val x2: Float, val y2: Float,
            val x3: Float, val y3: Float,
        ) : Op()
        data object Close : Op()
    }

    private class RecordingSink : SvgPathSink {
        val ops = mutableListOf<Op>()
        private var curX = 0f
        private var curY = 0f

        override fun moveTo(x: Float, y: Float) {
            ops += Op.MoveTo(x, y)
            curX = x; curY = y
        }

        override fun lineTo(x: Float, y: Float) {
            ops += Op.LineTo(x, y)
            curX = x; curY = y
        }

        override fun quadraticTo(x1: Float, y1: Float, x2: Float, y2: Float) {
            ops += Op.QuadTo(curX, curY, x1, y1, x2, y2)
            curX = x2; curY = y2
        }

        override fun cubicTo(x1: Float, y1: Float, x2: Float, y2: Float, x3: Float, y3: Float) {
            ops += Op.CubicTo(curX, curY, x1, y1, x2, y2, x3, y3)
            curX = x3; curY = y3
        }

        override fun close() {
            ops += Op.Close
        }
    }

    private fun parse(
        d: String,
        originX: Float = 0f,
        originY: Float = 0f,
        scale: Float = 1f,
    ): RecordingSink = RecordingSink().also { parseSvgPathInto(d, originX, originY, scale, it) }

    private fun cubics(sink: RecordingSink): List<Op.CubicTo> =
        sink.ops.filterIsInstance<Op.CubicTo>()

    private fun assertFloat(expected: Float, actual: Float, delta: Float = 1e-4f) {
        assertEquals(expected.toDouble(), actual.toDouble(), delta.toDouble())
    }

    /** Standard kappa for a 90-degree circular arc. */
    private val kappa = 0.55228475f

    @Test
    fun absoluteArcQuarterBecomesKnownCubic() {
        // Unit circle quarter from (1,0) to (0,1), sweep=1: one 90-degree cubic.
        val sink = parse("M 1 0 A 1 1 0 0 1 0 1")

        assertEquals(2, sink.ops.size)
        assertTrue(sink.ops[0] is Op.MoveTo)
        val cubic = sink.ops[1] as Op.CubicTo
        assertFloat(1f, cubic.x0)
        assertFloat(0f, cubic.y0)
        assertFloat(1f, cubic.x1, 1e-5f)
        assertFloat(kappa, cubic.y1, 1e-5f)
        assertFloat(kappa, cubic.x2, 1e-5f)
        assertFloat(1f, cubic.y2, 1e-5f)
        assertFloat(0f, cubic.x3, 1e-5f)
        assertFloat(1f, cubic.y3, 1e-5f)
    }

    @Test
    fun relativeArcMatchesEquivalentAbsoluteArc() {
        val absolute = parse("M 10 10 A 1 1 0 0 1 9 11")
        val relative = parse("M 10 10 a 1 1 0 0 1 -1 1")

        assertEquals(absolute.ops, relative.ops)
    }

    @Test
    fun repeatedArcCommandReusesArcParameters() {
        // The second arc omits the command letter: A's parameters repeat implicitly.
        val implicit = parse("M 0 0 A 5 5 0 0 1 8 0 5 5 0 0 1 16 0")
        val explicit = parse("M 0 0 A 5 5 0 0 1 8 0 A 5 5 0 0 1 16 0")
        assertEquals(explicit.ops, implicit.ops)
        // Two arc invocations, each a two-segment minor arc.
        assertEquals(4, cubics(implicit).size)
        assertFloat(16f, cubics(implicit).last().x3)
        assertFloat(0f, cubics(implicit).last().y3)
    }

    @Test
    fun arcFlagCombinationsSelectTheCorrectArc() {
        // Endpoints (0,0) and (8,0) with r=5 leave two possible centers (4, +/-3).
        // (largeArc, sweep) -> (centerY, expected apex, expected cubic count).
        val cases = listOf(
            Triple(0, 0, ArcExpectation(centerY = -3f, apexY = 2f, segments = 2)),
            Triple(0, 1, ArcExpectation(centerY = 3f, apexY = -2f, segments = 2)),
            Triple(1, 0, ArcExpectation(centerY = 3f, apexY = 8f, segments = 3)),
            Triple(1, 1, ArcExpectation(centerY = -3f, apexY = -8f, segments = 3)),
        )
        cases.forEach { (large, sweep, expected) ->
            val sink = parse("M 0 0 A 5 5 0 $large $sweep 8 0")
            val segments = cubics(sink)
            assertEquals("large=$large sweep=$sweep segment count", expected.segments, segments.size)
            assertFloat(8f, segments.last().x3)
            assertFloat(0f, segments.last().y3, 1e-4f)

            val samples = sampleCubics(segments)
            samples.forEach { (x, y) ->
                val distanceToCenter = sqrt((x - 4f).let { it * it } + (y - expected.centerY).let { it * it })
                assertTrue(
                    "large=$large sweep=$sweep point ($x,$y) not on circle centered (4,${expected.centerY})",
                    kotlin.math.abs(distanceToCenter - 5f) < 0.02f,
                )
            }
            val nearestApex = samples.minOf { (x, y) ->
                sqrt((x - 4f) * (x - 4f) + (y - expected.apexY) * (y - expected.apexY))
            }
            assertTrue(
                "large=$large sweep=$sweep arc misses apex y=${expected.apexY}, nearest=$nearestApex",
                nearestApex < 0.15f,
            )
        }
    }

    @Test
    fun rotatedEllipseArcAppliesXAxisRotation() {
        // rx=2 (local x) ry=1 (local y), rotated 90 degrees: the local major axis maps to world y.
        // Semicircle from (0,-2) to (0,2); sweep=1 bulges through (1,0), sweep=0 through (-1,0).
        val sweepOne = parse("M 0 -2 A 2 1 90 0 1 0 2")
        val oneSegments = cubics(sweepOne)
        assertEquals(2, oneSegments.size)
        assertFloat(0f, oneSegments.last().x3)
        assertFloat(2f, oneSegments.last().y3, 1e-4f)
        sampleCubics(oneSegments).forEach { (x, y) ->
            // Inverse 90-degree rotation about the origin: localX = y, localY = -x.
            val ellipseValue = (y * y) / 4f + (x * x) / 1f
            assertEquals("point ($x,$y) off rotated ellipse", 1.0, ellipseValue.toDouble(), 0.03)
        }
        assertTrue(oneSegments.any { it.x3 > 0.9f && kotlin.math.abs(it.y3) < 0.2f })

        val sweepZero = parse("M 0 -2 A 2 1 90 0 0 0 2")
        assertTrue(cubics(sweepZero).any { it.x3 < -0.9f && kotlin.math.abs(it.y3) < 0.2f })
    }

    @Test
    fun radiusCorrectionScalesRadiiToReachEndpoints() {
        // rx=2, ry=1 cannot span the (0,0)-(10,0) chord: lambda = 6.25, so F.6.6 scales both
        // radii by sqrt(6.25) = 2.5 -> corrected rx=5, ry=2.5, center (5,0), preserving the 2:1 ratio.
        val sink = parse("M 0 0 A 2 1 0 0 1 10 0")
        val segments = cubics(sink)
        assertEquals(2, segments.size)
        // The final endpoint is pinned to the exact requested coordinates.
        assertEquals(10f, segments.last().x3)
        assertEquals(0f, segments.last().y3)

        sampleCubics(segments).forEach { (x, y) ->
            val ellipseValue = ((x - 5f) * (x - 5f)) / (5f * 5f) +
                (y * y) / (2.5f * 2.5f)
            assertEquals("point ($x,$y) off radius-corrected ellipse", 1.0, ellipseValue.toDouble(), 0.03)
        }
        // sweep=1 takes the lower half, reaching the corrected apex (5,-2.5).
        val nearestApex = sampleCubics(segments).minOf { (x, y) ->
            sqrt((x - 5f) * (x - 5f) + (y + 2.5f) * (y + 2.5f))
        }
        assertTrue("corrected arc misses apex (5,-2.5), nearest=$nearestApex", nearestApex < 0.15f)
    }

    @Test
    fun rotatedNonSemicircleArcCounterRotatesCenter() {
        // Non-semicircle rotated arcs (phi=30/45) with lambda<1 have cxp,cyp != 0; the center must
        // be counter-rotated back into path space. Expected centers come from the W3C F.6.5 math.
        data class Case(val phi: Int, val centerX: Float, val centerY: Float)
        val cases = listOf(
            Case(30, 5.2199f, 2.9580f),
            Case(45, 5.0336f, 2.6874f),
        )
        cases.forEach { c ->
            val sink = parse("M 0 0 A 6 4 ${c.phi} 0 1 8 0")
            val segments = cubics(sink)
            assertEquals("phi=${c.phi} segment count", 2, segments.size)
            assertEquals(8f, segments.last().x3)
            assertEquals(0f, segments.last().y3)

            val phi = Math.toRadians(c.phi.toDouble())
            val cosPhi = cos(phi)
            val sinPhi = sin(phi)
            sampleCubics(segments).forEach { (x, y) ->
                // Inverse rotation of the corrected center offset into the ellipse local frame.
                val dx = x - c.centerX
                val dy = y - c.centerY
                val localX = cosPhi * dx + sinPhi * dy
                val localY = -sinPhi * dx + cosPhi * dy
                val ellipseValue = (localX * localX) / (6f * 6f) + (localY * localY) / (4f * 4f)
                assertEquals(
                    "phi=${c.phi} point ($x,$y) off rotated ellipse centered (${c.centerX},${c.centerY})",
                    1.0,
                    ellipseValue,
                    0.03,
                )
            }
        }
    }

    @Test
    fun identicalEndpointsTakePrecedenceOverZeroRadius() {
        // W3C F.6.2 ordering / iOS #35137: identical endpoints are omitted entirely, even when the
        // radii are zero, so no zero-length lineTo is emitted.
        val sink = parse("M 0 0 A 0 0 0 0 1 0 0")
        assertEquals(listOf(Op.MoveTo(0f, 0f)), sink.ops)
    }

    @Test
    fun nonFiniteNumericTokensStopParsingWithoutInfinity() {
        // "1e40" overflows to Float.POSITIVE_INFINITY; the finite guard rejects it instead of
        // writing non-finite coordinates into the path.
        val lineOverflow = parse("M 0 0 L 1e40 0")
        assertEquals(listOf(Op.MoveTo(0f, 0f)), lineOverflow.ops)

        val arcOverflow = parse("M 0 0 A 2 1 0 0 1 1e40 0")
        assertEquals(listOf(Op.MoveTo(0f, 0f)), arcOverflow.ops)
    }

    @Test
    fun arcConversionRejectsDegenerateAndNonFiniteInputs() {
        assertEquals(
            emptyList<SvgArcCubic>(),
            svgArcToCubics(0f, 0f, 0f, 0f, 5f, 5f, 0f, largeArcFlag = false, sweepFlag = true),
        )
        assertEquals(
            emptyList<SvgArcCubic>(),
            svgArcToCubics(0f, 0f, 1f, 0f, Float.NaN, 5f, 0f, largeArcFlag = false, sweepFlag = true),
        )
        assertEquals(
            emptyList<SvgArcCubic>(),
            svgArcToCubics(
                0f, 0f, 1f, 0f, 5f, Float.POSITIVE_INFINITY, 0f,
                largeArcFlag = false, sweepFlag = true,
            ),
        )
    }

    @Test
    fun zeroRadiusArcBecomesLineToAndIdenticalEndpointsAreSkipped() {
        val zeroRadius = parse("M 0 0 A 0 5 0 0 1 10 0")
        assertEquals(
            listOf(Op.MoveTo(0f, 0f), Op.LineTo(10f, 0f)),
            zeroRadius.ops,
        )

        val identicalEndpoints = parse("M 0 0 A 5 5 0 0 1 0 0")
        assertEquals(listOf(Op.MoveTo(0f, 0f)), identicalEndpoints.ops)
    }

    @Test
    fun negativeRadiiAreTreatedAsPositive() {
        val withNegative = parse("M 1 0 A -1 -1 0 0 1 0 1")
        val normal = parse("M 1 0 A 1 1 0 0 1 0 1")
        assertEquals(normal.ops, withNegative.ops)
    }

    @Test
    fun arcCoordinatesFollowOriginAndScale() {
        val sink = parse("M 1 0 A 1 1 0 0 1 0 1", originX = 10f, originY = 20f, scale = 2f)
        assertEquals(Op.MoveTo(12f, 20f), sink.ops[0])
        val cubic = sink.ops[1] as Op.CubicTo
        assertFloat(12f, cubic.x1)
        assertFloat(20f + 2f * kappa, cubic.y1, 1e-5f)
        assertFloat(10f + 2f * kappa, cubic.x2, 1e-5f)
        assertFloat(22f, cubic.y2, 1e-5f)
        assertFloat(10f, cubic.x3, 1e-5f)
        assertFloat(22f, cubic.y3, 1e-5f)
    }

    @Test
    fun existingUpperCaseCommandsAreUnchanged() {
        val sink = parse("M 0 0 L 10 0 H 20 V 20 Q 30 30 40 40 C 50 50 60 60 70 70 Z")
        assertEquals(
            listOf(
                Op.MoveTo(0f, 0f),
                Op.LineTo(10f, 0f),
                Op.LineTo(20f, 0f),
                Op.LineTo(20f, 20f),
                Op.QuadTo(20f, 20f, 30f, 30f, 40f, 40f),
                Op.CubicTo(40f, 40f, 50f, 50f, 60f, 60f, 70f, 70f),
                Op.Close,
            ),
            sink.ops,
        )
    }

    @Test
    fun existingLowerCaseRelativeCommandsAreUnchanged() {
        val sink = parse("m 1 1 l 2 2 h 3 v 4 q 1 1 2 2 c 1 1 2 2 3 3 z")
        assertEquals(
            listOf(
                Op.MoveTo(1f, 1f),
                Op.LineTo(3f, 3f),
                Op.LineTo(6f, 3f),
                Op.LineTo(6f, 7f),
                Op.QuadTo(6f, 7f, 7f, 8f, 8f, 9f),
                Op.CubicTo(8f, 9f, 9f, 10f, 10f, 11f, 11f, 12f),
                Op.Close,
            ),
            sink.ops,
        )
    }

    @Test
    fun implicitLinetoPairsAfterMRemainSupported() {
        val sink = parse("M 0 0 5 5 10 10")
        assertEquals(
            listOf(
                Op.MoveTo(0f, 0f),
                Op.LineTo(5f, 5f),
                Op.LineTo(10f, 10f),
            ),
            sink.ops,
        )
    }

    @Test
    fun compactGluedArcFlagsAreReadCharacterByCharacter() {
        // "01" glues large=0 and sweep=1; "0110" additionally glues the endpoint x=10.
        val gluedFlags = parse("M 0 0 A 5 5 0 01 8 0")
        val separatedFlags = parse("M 0 0 A 5 5 0 0 1 8 0")
        assertEquals(separatedFlags.ops, gluedFlags.ops)

        val gluedEndpoint = parse("M 0 0 A 5 5 0 0110 0")
        val separatedEndpoint = parse("M 0 0 A 5 5 0 0 1 10 0")
        assertEquals(separatedEndpoint.ops, gluedEndpoint.ops)
    }

    @Test
    fun malformedArcParametersStopParsingWithoutThrowing() {
        // Missing endpoint numbers: the parser must stop rather than throw or emit garbage.
        val sink = parse("M 0 0 A 5 5 0 0 1")
        assertEquals(listOf(Op.MoveTo(0f, 0f)), sink.ops)
    }

    private data class ArcExpectation(val centerY: Float, val apexY: Float, val segments: Int)

    /** Densely samples every cubic so flag selection can be checked geometrically. */
    private fun sampleCubics(cubics: List<Op.CubicTo>, steps: Int = 240): List<Pair<Float, Float>> {
        val points = mutableListOf<Pair<Float, Float>>()
        cubics.forEach { c ->
            for (step in 0..steps) {
                val t = step.toFloat() / steps
                val mt = 1f - t
                val x = mt * mt * mt * c.x0 +
                    3f * mt * mt * t * c.x1 +
                    3f * mt * t * t * c.x2 +
                    t * t * t * c.x3
                val y = mt * mt * mt * c.y0 +
                    3f * mt * mt * t * c.y1 +
                    3f * mt * t * t * c.y2 +
                    t * t * t * c.y3
                points += x to y
            }
        }
        return points
    }
}
