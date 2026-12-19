import Foundation
import PersonaWire
import Testing
@testable import Persona

struct ExtensionChartGeometryTests {
    private func series(_ values: [Double?], _ kind: ExtensionChartSeriesKind? = nil,
                        _ axis: ExtensionChartAxis? = nil) -> ExtensionChartSeries {
        .init(points: values.enumerated().map { index, value in
            .init(label: String(index), value: value ?? 0, missing: value == nil ? true : nil)
        }, kind: kind, axis: axis)
    }

    @Test func olderHubAndExplicitDefaultsKeepTheLegacyRenderer() throws {
        let bytes = Data(#"{"kind":"line","series":[{"points":[{"label":"Mon","value":1}]}]}"#.utf8)
        var item = try JSONDecoder().decode(ExtensionChartComponent.self, from: bytes)
        #expect(item.rightUnit == nil && item.referenceLines == nil && item.referenceBands == nil)
        #expect(item.series[0].kind == nil && item.series[0].axis == nil && item.series[0].points[0].missing == nil)
        #expect(ExtensionChartGeometry(item) == nil)
        item.series[0].axis = .left
        item.series[0].points[0].missing = false
        item.referenceBands = []
        item.referenceLines = []
        item.rightUnit = ""
        #expect(ExtensionChartGeometry(item) == nil)
    }

    @Test func everyV17FieldSelectsOnlyXYCharts() {
        let plain = ExtensionChartComponent(kind: "bar", series: [series([1, 2])])
        var variants = Array(repeating: plain, count: 6)
        variants[0].referenceLines = [.init(value: 4)]
        variants[1].referenceBands = [.init(from: 2, to: 3)]
        variants[2].rightUnit = "h"
        variants[3].series[0].kind = .bar
        variants[4].series[0].axis = .right
        variants[5].series[0].points[0].missing = true
        for var chart in variants {
            #expect(ExtensionChartGeometry(chart) != nil)
            chart.kind = "donut"
            #expect(ExtensionChartGeometry(chart) == nil)
        }
    }

    @Test func decodeLayersGapsAndIndependentAxes() throws {
        let raw = #"""
        {"kind":"bar","unit":"steps","right_unit":"h",
         "series":[{"kind":"line","axis":"right","points":[{"value":6},{"value":0,"missing":true},{"value":8}]},
                   {"kind":"area","points":[{"value":0,"missing":true},{"value":100},{"value":0,"missing":true}]},
                   {"points":[{"value":1000},{"value":0,"missing":true},{"value":2000}]}],
         "reference_lines":[{"value":9,"axis":"right"}],"reference_bands":[{"from":-100,"to":20,"axis":"right"}]}
        """#
        let item = try JSONDecoder().decode(ExtensionChartComponent.self, from: Data(raw.utf8))
        #expect(item.unit == "steps" && item.rightUnit == "h")
        let model = try #require(ExtensionChartGeometry(item))
        #expect(model.layers.map(\.id) == [2, 1, 0])
        #expect(model.layers.map(\.kind) == [.bar, .area, .line])
        #expect(model.layers[0].runs.flatMap { $0.map(\.index) } == [0, 2])
        #expect(model.layers[1].runs.map { $0.map(\.index) } == [[1]])
        #expect(model.layers[2].runs.map { $0.map(\.index) } == [[0], [2]])
        let left = try #require(model.scales[.left])
        let right = try #require(model.scales[.right])
        #expect(left.low == 0 && left.high == 2000)
        #expect(right.low == 6 && right.high == 9)
        #expect(right.fraction(-100) == 0 && right.fraction(20) == 1)
    }

    @Test func nonFiniteValuesBreakRunsAndColumns() throws {
        for kind: ExtensionChartSeriesKind in [.line, .area, .bar] {
            let chart = ExtensionChartComponent(kind: kind.rawValue, series: [series([1, .nan, 3, 4, .infinity, 5])])
            let model = try #require(ExtensionChartGeometry(chart))
            #expect(model.layers[0].runs.map { $0.map(\.index) } == [[0], [2, 3], [5]])
        }
    }

    @Test func stacksRespectKindAxisSignAndGaps() throws {
        var chart = ExtensionChartComponent(kind: "bar", series: [
            series([3, -2, nil]), series([4, -5, 6]), series([2, 3, 4], .bar, .right),
            series([2, nil, 3], .area)
        ], stacked: true)
        let model = try #require(ExtensionChartGeometry(chart))
        #expect(model.barSlotCount == 2)
        #expect(model.layers.map(\.barSlot).prefix(3) == [0, 0, 1])
        #expect(model.layers[1].runs[0].map(\.base) == [3, -2, 0])
        #expect(model.layers[3].runs.flatMap { $0.map(\.base) } == [0, 0])
        #expect(model.scales[.left]?.low == -7 && model.scales[.left]?.high == 7)
        #expect(model.scales[.right]?.high == 4)
        chart.stacked = false
        #expect(ExtensionChartGeometry(chart)?.barSlotCount == 3)
    }

    @Test func stackedAreasKeepIndependentRunsAndCumulativeBoundaries() throws {
        let chart = ExtensionChartComponent(kind: "area", series: [
            series([2, nil, 3]), series([1, 2, nil]), series([4, 5, 6], .area, .right)
        ], stacked: true)
        let model = try #require(ExtensionChartGeometry(chart))
        #expect(model.layers[0].runs.map { $0.map(\.index) } == [[0], [2]])
        #expect(model.layers[1].runs[0].map(\.base) == [2, 0])
        #expect(model.layers[1].runs[0].map(\.end) == [3, 2])
        #expect(model.layers[2].runs[0].map(\.base) == [0, 0, 0])
    }

    @Test func hitTestingKeepsMissingAndRepeatedLabelsInPlace() throws {
        var chart = ExtensionChartComponent(kind: "line", series: [series([1, nil, 3])])
        chart.series[0].points[2].label = "0"
        let model = try #require(ExtensionChartGeometry(chart))
        #expect(model.labels == ["0", "1", "0"])
        #expect(model.category(at: -0.1) == 0 && model.category(at: 1.1) == 2)
        for index in model.labels.indices { #expect(model.category(at: model.x(index)) == index) }
    }

    @Test func flatAndWideDomainsHaveFiniteCoordinates() {
        for value in [-4.0, 0, 4] {
            let scale = ExtensionChartGeometry.Scale(extent: value...value)
            #expect(scale.low < scale.high && scale.fraction(value).isFinite)
        }
        let limit = Double.greatestFiniteMagnitude
        #expect(ExtensionChartGeometry.Scale(extent: -limit...limit).fraction(0) == 0.5)
    }
}
