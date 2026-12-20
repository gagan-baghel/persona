import CoreGraphics
import SwiftUI
import Testing
@testable import Persona

/// Arc support for the V14 SVG path allowlist (`A`/`a`) plus the diagram `landscape` aspect mapping.
/// Geometry expectations come from the SVG 1.1 endpoint-to-center parameterization; the cubic slices use
/// the standard kappa fit and stay within ~2e-4 of the true ellipse in practice.
struct SVGPathParserTests {
    private func approx(_ actual: CGFloat, _ expected: CGFloat, tolerance: CGFloat = 1e-3) -> Bool {
        abs(actual - expected) <= tolerance
    }

    private func approxPoint(_ actual: CGPoint, _ expected: CGPoint, tolerance: CGFloat = 1e-3) -> Bool {
        approx(actual.x, expected.x, tolerance: tolerance) && approx(actual.y, expected.y, tolerance: tolerance)
    }

    private func cubicPoint(_ segment: SVGPathParser.ArcCubicSegment, t: Double) -> CGPoint {
        let u = 1 - t
        let x = u * u * u * Double(segment.start.x)
            + 3 * u * u * t * Double(segment.control1.x)
            + 3 * u * t * t * Double(segment.control2.x)
            + t * t * t * Double(segment.end.x)
        let y = u * u * u * Double(segment.start.y)
            + 3 * u * u * t * Double(segment.control1.y)
            + 3 * u * t * t * Double(segment.control2.y)
            + t * t * t * Double(segment.end.y)
        return CGPoint(x: CGFloat(x), y: CGFloat(y))
    }

    /// Signed squared-distance residual against the resolved ellipse in its rotated frame.
    private func ellipseResidual(_ point: CGPoint, _ arc: SVGPathParser.ResolvedArc, rotationDegrees: CGFloat) -> Double {
        let phi = Double(rotationDegrees) * .pi / 180
        let dx = Double(point.x - arc.center.x)
        let dy = Double(point.y - arc.center.y)
        let xPrime = cos(phi) * dx + sin(phi) * dy
        let yPrime = -sin(phi) * dx + cos(phi) * dy
        return abs(pow(xPrime / Double(arc.radiusX), 2) + pow(yPrime / Double(arc.radiusY), 2) - 1)
    }

    @Test func quarterCircleArcUsesKappaCubicsAndExactEndpoints() {
        let arc = SVGPathParser.resolveArc(
            start: CGPoint(x: 50, y: 0), end: CGPoint(x: 0, y: 50),
            rx: 50, ry: 50, xAxisRotationDegrees: 0, largeArc: false, sweep: true
        )

        #expect(approxPoint(arc.center, CGPoint(x: 0, y: 0)))
        #expect(approx(arc.radiusX, 50))
        #expect(approx(arc.radiusY, 50))
        #expect(arc.segments.count == 1)

        let segment = arc.segments[0]
        #expect(segment.start == CGPoint(x: 50, y: 0))
        #expect(segment.end == CGPoint(x: 0, y: 50))
        // kappa * 50 = 27.614237... for a 90° cubic fit.
        #expect(approxPoint(segment.control1, CGPoint(x: 50, y: 27.6142), tolerance: 1e-3))
        #expect(approxPoint(segment.control2, CGPoint(x: 27.6142, y: 50), tolerance: 1e-3))
        // The midpoint sits on the true 45° ellipse point (35.3553, 35.3553).
        #expect(approxPoint(cubicPoint(segment, t: 0.5), CGPoint(x: 35.3553, y: 35.3553), tolerance: 1e-3))
    }

    @Test func sweepAndLargeArcFlagsSelectExpectedCentersAndSegmentCounts() {
        // Chord 100 with radius 60: center offset sqrt(60^2 - 50^2) = 33.166248...
        let offset = sqrt(60.0 * 60.0 - 50.0 * 50.0)
        let start = CGPoint(x: 0, y: 0)
        let end = CGPoint(x: 100, y: 0)

        let cases: [(large: Bool, sweep: Bool, centerY: Double, count: Int)] = [
            (false, false, -offset, 2),
            (false, true, offset, 2),
            (true, false, offset, 3),
            (true, true, -offset, 3),
        ]

        for item in cases {
            let arc = SVGPathParser.resolveArc(
                start: start, end: end, rx: 60, ry: 60, xAxisRotationDegrees: 0,
                largeArc: item.large, sweep: item.sweep
            )
            #expect(approxPoint(arc.center, CGPoint(x: 50, y: CGFloat(item.centerY)), tolerance: 1e-4))
            #expect(arc.segments.count == item.count)
            #expect(arc.segments.first?.start == start)
            #expect(arc.segments.last?.end == end)
        }
    }

    @Test func largeArcSpans270DegreesInThreeSegments() {
        let arc = SVGPathParser.resolveArc(
            start: CGPoint(x: 50, y: 0), end: CGPoint(x: 0, y: 50),
            rx: 50, ry: 50, xAxisRotationDegrees: 0, largeArc: true, sweep: true
        )
        // The complementary 270° arc is centered at (50, 50).
        #expect(approxPoint(arc.center, CGPoint(x: 50, y: 50), tolerance: 1e-4))
        #expect(arc.segments.count == 3)
        #expect(arc.segments.first?.start == CGPoint(x: 50, y: 0))
        #expect(arc.segments.last?.end == CGPoint(x: 0, y: 50))
        // Middle 90° slice runs from (100, 50) to (50, 100); its midpoint is the 45° point (85.3553, 85.3553).
        let middle = cubicPoint(arc.segments[1], t: 0.5)
        #expect(approxPoint(middle, CGPoint(x: 85.3553, y: 85.3553), tolerance: 1e-3))
    }

    @Test func radiiTooSmallAreNormalizedUpToFitEndpoints() {
        // rx=30/ry=40 cannot span the 100-unit chord; spec scaling yields 50 x 66.6667.
        let arc = SVGPathParser.resolveArc(
            start: CGPoint(x: 0, y: 0), end: CGPoint(x: 100, y: 0),
            rx: 30, ry: 40, xAxisRotationDegrees: 0, largeArc: false, sweep: true
        )
        #expect(approx(arc.radiusX, 50, tolerance: 1e-4))
        #expect(approx(arc.radiusY, CGFloat(100.0 / 1.5), tolerance: 1e-3))
        #expect(approxPoint(arc.center, CGPoint(x: 50, y: 0), tolerance: 1e-3))
        #expect(arc.segments.last?.end == CGPoint(x: 100, y: 0))
    }

    @Test func negativeRadiiAreAbsolutized() {
        let arc = SVGPathParser.resolveArc(
            start: CGPoint(x: 0, y: 0), end: CGPoint(x: 100, y: 0),
            rx: -60, ry: -60, xAxisRotationDegrees: 0, largeArc: false, sweep: true
        )
        #expect(arc.radiusX == 60)
        #expect(arc.radiusY == 60)
    }

    @Test func xAxisRotationIsAppliedToEllipseGeometry() {
        let arc = SVGPathParser.resolveArc(
            start: CGPoint(x: 0, y: 0), end: CGPoint(x: 100, y: 20),
            rx: 60, ry: 30, xAxisRotationDegrees: 30, largeArc: false, sweep: true
        )
        #expect(approxPoint(arc.center, CGPoint(x: 53.9253, y: 19.0126), tolerance: 1e-3))
        #expect(approx(arc.radiusX, 60))
        #expect(approx(arc.radiusY, 30))
        #expect(arc.segments.count == 2)

        for segment in arc.segments {
            for t in [0.15, 0.35, 0.5, 0.65, 0.85] {
                let point = cubicPoint(segment, t: t)
                #expect(ellipseResidual(point, arc, rotationDegrees: 30) < 0.01)
            }
        }
    }

    @Test func cubicSlicesStayOnTheEllipseForEveryFlagCombination() {
        let cases: [(String, CGPoint, CGPoint, CGFloat, CGFloat, CGFloat, Bool, Bool)] = [
            ("small-sweep0", .init(x: 0, y: 0), .init(x: 100, y: 0), 60, 60, 0, false, false),
            ("small-sweep1", .init(x: 0, y: 0), .init(x: 100, y: 0), 60, 60, 0, false, true),
            ("large-sweep0", .init(x: 0, y: 0), .init(x: 100, y: 0), 60, 60, 0, true, false),
            ("large-sweep1", .init(x: 0, y: 0), .init(x: 100, y: 0), 60, 60, 0, true, true),
            ("quarter", .init(x: 50, y: 0), .init(x: 0, y: 50), 50, 50, 0, false, true),
            ("quarter-large", .init(x: 50, y: 0), .init(x: 0, y: 50), 50, 50, 0, true, true),
            ("rotated", .init(x: 0, y: 0), .init(x: 100, y: 20), 60, 30, 30, false, true),
            ("normalized", .init(x: 0, y: 0), .init(x: 100, y: 0), 30, 40, 0, false, true),
        ]

        for item in cases {
            let arc = SVGPathParser.resolveArc(
                start: item.1, end: item.2, rx: item.3, ry: item.4,
                xAxisRotationDegrees: item.5, largeArc: item.6, sweep: item.7
            )
            #expect(!arc.segments.isEmpty, "expected segments for \(item.0)")
            for (index, segment) in arc.segments.enumerated() {
                if index > 0 {
                    let previous = arc.segments[index - 1]
                    #expect(approxPoint(previous.end, segment.start, tolerance: 1e-5))
                }
                for t in [0.1, 0.25, 0.5, 0.75, 0.9] {
                    let point = cubicPoint(segment, t: t)
                    #expect(ellipseResidual(point, arc, rotationDegrees: item.5) < 0.01,
                            "cubic drift for \(item.0) at \(t)")
                }
            }
        }
    }

    @Test func zeroRadiusArcBecomesLineAndIdenticalEndpointsDrawNothing() {
        let line = SVGPathParser.resolveArc(
            start: CGPoint(x: 10, y: 10), end: CGPoint(x: 40, y: 10),
            rx: 0, ry: 20, xAxisRotationDegrees: 0, largeArc: false, sweep: true
        )
        #expect(line.segments.count == 1)
        #expect(line.segments[0].control1 == CGPoint(x: 10, y: 10))
        #expect(line.segments[0].control2 == CGPoint(x: 40, y: 10))
        #expect(line.segments[0].end == CGPoint(x: 40, y: 10))

        let none = SVGPathParser.resolveArc(
            start: CGPoint(x: 5, y: 5), end: CGPoint(x: 5, y: 5),
            rx: 10, ry: 10, xAxisRotationDegrees: 0, largeArc: false, sweep: true
        )
        #expect(none.segments.isEmpty)
    }

    @Test func absoluteArcParsesIntoPathEndpoint() throws {
        let path = SVGPathParser.parse("M 50 0 A 50 50 0 0 1 0 50")
        let current = try #require(path.currentPoint)
        #expect(approxPoint(current, CGPoint(x: 0, y: 50)))
    }

    @Test func relativeArcOffsetsFromCurrentPoint() throws {
        let relative = SVGPathParser.parse("M 10 10 a 50 50 0 0 1 100 0")
        let absolute = SVGPathParser.parse("M 10 10 A 50 50 0 0 1 110 10")
        #expect(relative.currentPoint == CGPoint(x: 110, y: 10))
        #expect(relative.currentPoint == absolute.currentPoint)

        // Relative arc after a line keeps the accumulated origin.
        let chained = SVGPathParser.parse("M 0 0 L 20 30 a 10 10 0 0 1 10 10")
        #expect(chained.currentPoint == CGPoint(x: 30, y: 40))
    }

    @Test func gluedArcFlagsAndCoordinatesParse() throws {
        // "01" glues large-arc=0 and sweep=1; "0150" additionally glues x=50.
        let gluedFlags = SVGPathParser.parse("M 0 0 A 50 50 0 01 100 0")
        #expect(gluedFlags.currentPoint == CGPoint(x: 100, y: 0))

        let gluedBoth = SVGPathParser.parse("M 0 0 A 50 50 0 11 100 0")
        #expect(gluedBoth.currentPoint == CGPoint(x: 100, y: 0))

        let gluedCoordinate = SVGPathParser.parse("M 0 0 A 50 50 0 0150 0")
        #expect(gluedCoordinate.currentPoint == CGPoint(x: 50, y: 0))
    }

    @Test func repeatedImplicitArcCommandsParse() throws {
        let path = SVGPathParser.parse("M 0 0 A 10 10 0 0 1 20 0 10 10 0 0 1 40 0")
        #expect(path.currentPoint == CGPoint(x: 40, y: 0))
    }

    @Test func existingLineAndCurveCommandsStillParse() throws {
        let line = SVGPathParser.parse("M 10 20 L 30 40")
        #expect(line.currentPoint == CGPoint(x: 30, y: 40))
        #expect(line.boundingRect == CGRect(x: 10, y: 20, width: 20, height: 20))

        let horizontalVertical = SVGPathParser.parse("M 0 0 H 25 V -15")
        #expect(horizontalVertical.currentPoint == CGPoint(x: 25, y: -15))

        let relativeLine = SVGPathParser.parse("M 0 0 l 5 5 h 7 v 3")
        #expect(relativeLine.currentPoint == CGPoint(x: 12, y: 8))

        let quad = SVGPathParser.parse("M 0 0 Q 10 10 20 0")
        #expect(quad.currentPoint == CGPoint(x: 20, y: 0))

        let cubic = SVGPathParser.parse("M 0 0 C 10 0 20 20 30 20")
        #expect(cubic.currentPoint == CGPoint(x: 30, y: 20))

        let closed = SVGPathParser.parse("M 0 0 L 10 0 L 10 10 Z")
        #expect(closed.boundingRect == CGRect(x: 0, y: 0, width: 10, height: 10))
        // A move after Z starts a fresh subpath at the new coordinate.
        let afterClose = SVGPathParser.parse("M 0 0 L 10 0 L 10 10 Z M 4 5 L 6 7")
        #expect(afterClose.currentPoint == CGPoint(x: 6, y: 7))
        #expect(afterClose.boundingRect == CGRect(x: 0, y: 0, width: 10, height: 10))
    }

    @Test func landscapeAspectIsPinnedToFourThirdsRegardlessOfViewBox() {
        let wideViewBox = CGRect(x: 0, y: 0, width: 160, height: 90)
        let squareViewBox = CGRect(x: 0, y: 0, width: 100, height: 100)
        let tallViewBox = CGRect(x: 0, y: 0, width: 90, height: 160)

        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "landscape", viewBox: wideViewBox) == 4.0 / 3.0)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "landscape", viewBox: squareViewBox) == 4.0 / 3.0)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "landscape", viewBox: tallViewBox) == 4.0 / 3.0)
    }

    @Test func otherAspectModesAndViewBoxDefaultArePreserved() {
        let viewBox = CGRect(x: 0, y: 0, width: 320, height: 120)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "square", viewBox: viewBox) == 1.0)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "portrait", viewBox: viewBox) == 0.75)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: nil, viewBox: viewBox) == 320.0 / 120.0)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "something-new", viewBox: viewBox) == 320.0 / 120.0)

        // Default branch keeps the iOS 0.5...6.0 clamp.
        let tinyRatio = CGRect(x: 0, y: 0, width: 100, height: 1000)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: nil, viewBox: tinyRatio) == 0.5)
        let hugeRatio = CGRect(x: 0, y: 0, width: 1000, height: 100)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: nil, viewBox: hugeRatio) == 6.0)

        // `wide` keeps its 1.6 floor and raw viewBox ratio otherwise.
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "wide", viewBox: CGRect(x: 0, y: 0, width: 100, height: 100)) == 1.6)
        #expect(ExtensionDiagramView.resolvedAspectRatio(aspect: "wide", viewBox: CGRect(x: 0, y: 0, width: 160, height: 90)) == 16.0 / 9.0)
    }
}
