import Testing
@testable import Persona

/// Tap selection for the basic `DataChart` follows the same slot math as Android's `JChart` and `ExtensionChartGeometry`:
/// the slot containing the tap, clamped to the categories, and a tap on the pinned slot toggles it off. The chart's
/// gesture and callout are SwiftUI, so only the extractable index/format rules are exercised here.
@MainActor
struct DataChartSelectionTests {
    @Test func categoryIndexMapsFractionsToSlots() {
        #expect(DataChart.categoryIndex(fraction: 0, count: 4) == 0)
        #expect(DataChart.categoryIndex(fraction: 0.24, count: 4) == 0)
        #expect(DataChart.categoryIndex(fraction: 0.25, count: 4) == 1)
        #expect(DataChart.categoryIndex(fraction: 0.5, count: 4) == 2)
        #expect(DataChart.categoryIndex(fraction: 0.99, count: 4) == 3)
        // The far edge truncates to `count`, then clamps to the last category.
        #expect(DataChart.categoryIndex(fraction: 1, count: 4) == 3)
    }

    @Test func categoryIndexClampsOutOfRangeFractions() {
        #expect(DataChart.categoryIndex(fraction: -0.5, count: 4) == 0)
        #expect(DataChart.categoryIndex(fraction: 1.5, count: 4) == 3)
    }

    @Test func categoryIndexOneCategoryIsAlwaysZero() {
        #expect(DataChart.categoryIndex(fraction: 0, count: 1) == 0)
        #expect(DataChart.categoryIndex(fraction: 0.99, count: 1) == 0)
        #expect(DataChart.categoryIndex(fraction: 1, count: 1) == 0)
    }

    @Test func categoryIndexRejectsEmptyAndNonFiniteInput() {
        #expect(DataChart.categoryIndex(fraction: 0.5, count: 0) == nil)
        #expect(DataChart.categoryIndex(fraction: .nan, count: 4) == nil)
        #expect(DataChart.categoryIndex(fraction: .infinity, count: 4) == nil)
    }

    @Test func tapSlotMapsPlotLocalXToSlots() {
        #expect(DataChart.tapSlotIndex(atX: 0, width: 100, count: 4) == 0)
        #expect(DataChart.tapSlotIndex(atX: 24, width: 100, count: 4) == 0)
        #expect(DataChart.tapSlotIndex(atX: 25, width: 100, count: 4) == 1)
        #expect(DataChart.tapSlotIndex(atX: 99, width: 100, count: 4) == 3)
        // The far plot edge still belongs to the last slot.
        #expect(DataChart.tapSlotIndex(atX: 100, width: 100, count: 4) == 3)
    }

    @Test func tapSlotClearsOutsidePlotInsteadOfClampingToEdge() {
        // The leading Y-axis gutter is negative plot-local x: nil so the tap clears, never slot zero.
        #expect(DataChart.tapSlotIndex(atX: -1, width: 100, count: 4) == nil)
        #expect(DataChart.tapSlotIndex(atX: -50, width: 100, count: 4) == nil)
        // The trailing edge outside the plot is outside too.
        #expect(DataChart.tapSlotIndex(atX: 101, width: 100, count: 4) == nil)
        #expect(DataChart.tapSlotIndex(atX: 150, width: 100, count: 4) == nil)
    }

    @Test func tapSlotRejectsInvalidGeometryAndEmptyCategories() {
        #expect(DataChart.tapSlotIndex(atX: 10, width: 0, count: 4) == nil)
        #expect(DataChart.tapSlotIndex(atX: 10, width: -1, count: 4) == nil)
        #expect(DataChart.tapSlotIndex(atX: 10, width: 100, count: 0) == nil)
    }

    @Test func dragClampedMappingStillPicksEdgeSlotsInGutter() {
        // Scrubbing keeps the clamped fraction mapping, so gutter coordinates still pick the edge slot, unlike taps.
        #expect(DataChart.categoryIndex(fraction: -0.1, count: 4) == 0)
        #expect(DataChart.categoryIndex(fraction: 1.1, count: 4) == 3)
    }

    @Test func toggledSelectionPicksMovesAndClears() {
        #expect(DataChart.toggledSelection(current: nil, tapped: 2) == 2)
        #expect(DataChart.toggledSelection(current: 1, tapped: 2) == 2)
        // Tapping the already pinned category lets it go (Android JChart's tap-clears).
        #expect(DataChart.toggledSelection(current: 2, tapped: 2) == nil)
    }

    @Test func seriesTextUsesDisplayThenFormatThenEmpty() {
        let unit: (Double) -> String = { DataChart.compact($0) + " tokens" }
        let s = DataChart.Series(name: "tokens", color: nil, values: [1_200_000, 42, 7],
                                 displays: ["1.2M tokens", nil, ""])
        #expect(s.text(0, unit) == "1.2M tokens")
        // A nil display falls back to the formatted value with its unit.
        #expect(s.text(1, unit) == "42 tokens")
        // An empty display is treated as absent and also falls back to the formatted value.
        #expect(s.text(2, unit) == "7 tokens")
        // Beyond the values the callout has nothing to read.
        #expect(s.text(3, unit) == "")
    }

    @Test func seriesTextWithoutDisplaysFormatsEveryIndex() {
        let s = DataChart.Series(name: "a", color: nil, values: [1.5, 2.0])
        #expect(s.text(0, { "\($0)" }) == "1.5")
        #expect(s.text(1, { "\($0)" }) == "2.0")
    }
}
